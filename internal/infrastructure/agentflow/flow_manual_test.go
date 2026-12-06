package agentflow

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"chandao/zentaotray/internal/domain"
	"chandao/zentaotray/internal/infrastructure/agentcli"
	"chandao/zentaotray/internal/infrastructure/gitrepo"
)

// realCLISpec 是真机测试共用的准备：读环境变量、挑 CLI；本机没有它的命令就
// 跳过。返回 CLI 定义、模型（留空用 CLI 默认）、记录目录的根（留空用临时目录）。
//
// CHANDAO_REAL_FLOW=1 才跑；CHANDAO_REAL_FLOW_CLI 选 CLI（zcode，默认 /
// workbuddy 国内版 / workbuddy-ai 国际版）。不碰任何禅道。
func realCLISpec(t *testing.T) (agentcli.Spec, string, string) {
	t.Helper()
	if os.Getenv("CHANDAO_REAL_FLOW") != "1" {
		t.Skip("设置 CHANDAO_REAL_FLOW=1 用真实 CLI 跑端到端")
	}
	kind := agentcli.Kind(strings.TrimSpace(os.Getenv("CHANDAO_REAL_FLOW_CLI")))
	if kind == "" {
		kind = agentcli.KindZCode
	}
	spec, ok := agentcli.SpecFor(kind)
	if !ok {
		t.Fatalf("CHANDAO_REAL_FLOW_CLI 不认识：%q", kind)
	}
	if _, err := exec.LookPath(spec.Executable); err != nil {
		t.Skipf("本机没有 %s CLI", spec.Executable)
	}
	return spec, strings.TrimSpace(os.Getenv("CHANDAO_REAL_FLOW_MODEL")), strings.TrimSpace(os.Getenv("CHANDAO_REAL_FLOW_DIR"))
}

// realScratchDir 在 base 下建一个本次运行专用的目录；base 留空时用临时目录。
func realScratchDir(t *testing.T, base, prefix, stamp string) string {
	t.Helper()
	var err error
	if base == "" {
		if base, err = os.MkdirTemp("", "chandao-real-flow-"); err != nil {
			t.Fatal(err)
		}
	} else if err = os.MkdirAll(base, 0o755); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, prefix+"-"+stamp)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func realWrite(t *testing.T, root, rel, body string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// realGitInit 把 dir 初始化成一个带一次提交的仓库。
func realGitInit(t *testing.T, dir string) {
	t.Helper()
	gitAt(t, dir, "init", "-q")
	gitAt(t, dir, "config", "user.email", "test@example.invalid")
	gitAt(t, dir, "config", "user.name", "test")
	gitAt(t, dir, "config", "commit.gpgsign", "false")
	gitAt(t, dir, "add", "-A")
	gitAt(t, dir, "commit", "-qm", "base")
}

// 真机端到端：用真实的 CLI 把一条 Bug 走完「梳理 → 批准 → 基线验证 → 执行 →
// 整体验证」。场景是一个带失败测试的小仓库，所以基线验证不过，走「带着已知
// 失败继续」。项目目录里放了一份业务文档（事项正文用到的术语在那里定义），
// 事项带一个附件（复现步骤），两样都在代码目录之外，只读梳理时要读得到。
// 记录目录与代码目录放在 CHANDAO_REAL_FLOW_DIR 指定的地方（默认是系统临时
// 目录下新建的一个），不落在源码树里；CHANDAO_REAL_FLOW_MODEL 指定模型，留空
// 用 CLI 的默认模型。
func TestRealCLIFlowEndToEnd(t *testing.T) {
	spec, model, base := realCLISpec(t)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Minute)
	defer cancel()

	stamp := time.Now().Format("20060102-150405")
	// 带失败测试的仓库：Add 把加法算成了减法。
	repoDir := realScratchDir(t, base, "repo", stamp)
	realWrite(t, repoDir, "go.mod", "module demo\n\ngo 1.22\n")
	realWrite(t, repoDir, "calc/calc.go", "package calc\n\n// Add 返回两个整数的和。\nfunc Add(a, b int) int {\n\treturn a - b\n}\n")
	realWrite(t, repoDir, "calc/calc_test.go", "package calc\n\nimport \"testing\"\n\nfunc TestAdd(t *testing.T) {\n\tif got := Add(1, 2); got != 3 {\n\t\tt.Fatalf(\"Add(1, 2) = %d, want 3\", got)\n\t}\n}\n")
	realGitInit(t, repoDir)
	repo, err := gitrepo.Open(repoDir)
	if err != nil {
		t.Fatal(err)
	}

	// 应用这边的项目目录：业务文档按主题拆开，事项正文里的「合计」在那里定义。
	projectDir := realScratchDir(t, base, "project", stamp)
	realWrite(t, projectDir, DocsDirName+"/计算约定.md",
		"# 计算约定\n\n> 改 calc 包里的函数时读\n\n## 术语\n\n- 「合计」：本项目文档里的「合计」指两个整数相加的结果，也就是加法。\n\n## 约定\n\n- 改完 calc 包里的函数后，函数注释要与实际行为一致。\n")
	docsDir := filepath.Join(projectDir, DocsDirName)
	root := realScratchDir(t, base, "flow", stamp)
	flow := &Flow{
		Store:  Store{Root: root},
		Repo:   repo,
		Runner: agentcli.Runner{},
		Spec:   spec,
		Options: agentcli.Options{
			Timeout: 12 * time.Minute,
			Model:   model,
		},
		VerifyCommand: "go test ./...",
		VerifyTimeout: 3 * time.Minute,
		ProjectNotes:  "这是一个演示项目：只有一个 calc 包。验证命令是 go test ./...。",
		ProjectDir:    projectDir,
		FetchAttachments: func(dir string) ([]Attachment, error) {
			path := filepath.Join(dir, "01-steps.txt")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, err
			}
			if err := os.WriteFile(path, []byte("复现步骤：\n1. 调用 calc.Add(1, 2)\n期望：3（即 1 与 2 的合计）\n实际：-1\n"), 0o644); err != nil {
				return nil, err
			}
			return []Attachment{{Name: "steps.txt", Path: path}}, nil
		},
		OnUpdate: func(record Record) {
			t.Logf("[%s] 阶段=%s 步骤=%d 原因=%s", time.Now().Format("15:04:05"), record.Stage, len(record.Steps), record.Error)
		},
		Item: domain.Item{ID: "1", Type: domain.ItemBug, Title: "加法算成了减法：Add(1, 2) 返回 -1", Project: "演示项目"},
		Detail: domain.ItemDetail{
			Main:    "复现步骤见附件 steps.txt。现象：调用 calc.Add(1, 2)，得到的不是两个数的「合计」。\n\ncalc/calc_test.go 里的 TestAdd 现在是失败的。",
			History: []string{"2026-12-06 测试人员 创建 Bug"},
		},
	}
	t.Logf("记录目录：%s；代码目录：%s；项目目录：%s", root, repoDir, projectDir)

	record, err := flow.Start(ctx, flow.Item)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Logf("梳理结束：阶段=%s 只读被违反=%v 校验=%+v 证据=%+v", record.Stage, record.ReadOnlyViolated, record.Checks, record.Evidence)
	for _, title := range ReportSections {
		t.Logf("── %s ──\n%s", title, strings.TrimSpace(record.Report.Section(title)))
	}
	if record.Stage != StagePlanReview {
		t.Fatalf("梳理没有停在方案待确认：%s %s", record.Stage, record.Error)
	}
	if record.ReadOnlyViolated {
		t.Errorf("梳理期间工作目录被改了：%+v", record.Steps)
	}
	if len(record.Checks) != 0 {
		t.Logf("工具的校验有话说（见上），人需要在面板里处理")
	}
	// 只读调用把附件目录和 业务/ 交给了 CLI：记录下来的命令里看得到。
	command := record.Steps[0].Command
	if index := strings.Index(command, " --tools"); index >= 0 {
		t.Logf("梳理命令的开关部分：%s", command[index:])
	}
	if len(spec.ReadDirsArgs) > 0 {
		for _, want := range []string{"--add-dir", filepath.Join(flow.Store.Dir(record), "attachments"), docsDir} {
			if !strings.Contains(command, want) {
				t.Errorf("只读梳理的命令里没有 %q：%s", want, command[max(0, len(command)-400):])
			}
		}
	}

	// 人批准：方案和验收标准照报告里的。
	plan := Plan{Text: record.Report.Section("方案"), Acceptance: record.Report.List("验收标准")}
	record, err = flow.Approve(ctx, record, plan)
	if err != nil {
		t.Fatalf("Approve: %v", err)
	}
	t.Logf("批准后：阶段=%s 基线=%s", record.Stage, verifyLine(record.BaselineVerify))
	if record.Stage != StageBaselineFailed {
		t.Fatalf("基线验证应当不过（仓库里带着失败测试）：%s", record.Stage)
	}
	record, err = flow.ContinueAfterBaseline(ctx, record)
	if err != nil {
		t.Fatalf("ContinueAfterBaseline: %v", err)
	}
	outcome := record.LastOutcome()
	t.Logf("执行结束：阶段=%s 原因=%s 整体验证=%s", record.Stage, record.Error, verifyLine(record.FinalVerify))
	for _, step := range record.Steps {
		t.Logf("第 %d 步 %s：用时 %s 退出码 %d 改动 %v 越界 %v 违规 %v 错误 %q 补丁 %s",
			step.Seq, step.Label, step.FinishedAt.Sub(step.StartedAt).Round(time.Second), step.ExitCode,
			flowPathsOf(step.Changes), step.Protected, step.Violations, step.Err, step.PatchFile)
	}
	t.Logf("── CLI 的结论 ──\n已完成：%s\n验证结果：%s\n偏离方案：%s\n需要你决定：%s", outcome.Done, outcome.Verified, outcome.Deviations, outcome.Decisions)
	t.Logf("写回备注预览：\n%s", DefaultWritebackComment(record))
	if record.Stage != StageResultReview || record.FinalVerify == nil || !record.FinalVerify.OK {
		t.Fatalf("没有走到结果待确认且验证通过：%s %s %+v", record.Stage, record.Error, record.FinalVerify)
	}
	if gitStatusOf(t, repoDir) == "" {
		t.Error("执行后工作目录应当有改动")
	}
	if branch, commit, _ := repo.Head(ctx); commit != record.BaseCommit || branch != record.Branch {
		t.Errorf("执行动了提交或分支：%s %s → %s %s", record.Branch, record.BaseCommit, branch, commit)
	}
}

// 真机：只读梳理时 CLI 读得到代码目录之外的文件。业务文档和附件都在代码目录
// 之外；在旁边放一份带暗号的文档，把它所在的目录交给只读调用，输出里应当有
// 暗号，代码目录不该有改动。
func TestRealCLIReadOnlyReadsOutside(t *testing.T) {
	spec, model, base := realCLISpec(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	stamp := time.Now().Format("20060102-150405")
	repoDir := realScratchDir(t, base, "readprobe-repo", stamp)
	docsDir := realScratchDir(t, base, "readprobe-docs", stamp)
	realWrite(t, repoDir, "README.md", "# scratch repo\n")
	realGitInit(t, repoDir)
	const marker = "蓝鲸-7391"
	doc := filepath.Join(docsDir, "业务说明.md")
	realWrite(t, docsDir, "业务说明.md", "# 业务\n\n第一行暗号："+marker+"\n")
	prompt := fmt.Sprintf("请用读文件的工具读取这个文件：%s\n把它含「暗号」的那一行原样输出，别的都不要说。\n读不了就把工具返回的错误原因原样输出，不要换别的办法。\n", doc)

	result, err := agentcli.Runner{}.Run(ctx, spec, agentcli.Options{
		Model: model, ReadOnly: true, ExtraReadDirs: []string{docsDir}, Timeout: 5 * time.Minute,
	}, prompt, repoDir)
	t.Logf("命令：%s", result.Command)
	t.Logf("输出：%s", strings.TrimSpace(result.Stdout))
	if err != nil {
		t.Fatalf("只读调用失败：%v（标准错误末尾：%s）", err, lastLine(result.Stderr))
	}
	if !strings.Contains(result.Stdout, marker) {
		t.Fatalf("只读调用没有读到代码目录之外的文档")
	}
	if status := gitStatusOf(t, repoDir); status != "" {
		t.Errorf("只读调用改动了代码目录：%q", status)
	}
}

func lastLine(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return lines[len(lines)-1]
}

func verifyLine(result *RunResult) string {
	if result == nil {
		return "没跑"
	}
	return fmt.Sprintf("通过=%v 退出码=%d 用时=%ds 说明=%s", result.OK, result.ExitCode, result.DurationSeconds, result.Err)
}

func flowPathsOf(changes []gitrepo.Change) []string {
	paths := make([]string, 0, len(changes))
	for _, change := range changes {
		paths = append(paths, change.Status+" "+change.Path)
	}
	return paths
}

func gitStatusOf(t *testing.T, dir string) string {
	t.Helper()
	command := exec.Command("git", "status", "--porcelain")
	command.Dir = dir
	out, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git status: %v", err)
	}
	return string(out)
}
