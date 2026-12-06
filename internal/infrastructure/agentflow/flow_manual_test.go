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

// 真机端到端：CHANDAO_REAL_FLOW=1 时用真实的 CLI 把一条 Bug 走完「梳理 →
// 批准 → 基线验证 → 执行 → 整体验证」。场景是一个带失败测试的小仓库，所以
// 基线验证不过，走「带着已知失败继续」。记录目录与代码目录放在
// CHANDAO_REAL_FLOW_DIR 指定的地方（默认是系统临时目录下新建的一个），不落
// 在源码树里；CHANDAO_REAL_FLOW_MODEL 指定模型，留空用 CLI 的默认模型；
// CHANDAO_REAL_FLOW_CLI 选 CLI（zcode，默认 / workbuddy 国内版 / workbuddy-ai
// 国际版），本机找不到它的命令就跳过。不碰任何禅道。
func TestRealCLIFlowEndToEnd(t *testing.T) {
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
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Minute)
	defer cancel()

	// 带失败测试的仓库：Add 把加法算成了减法。
	base := strings.TrimSpace(os.Getenv("CHANDAO_REAL_FLOW_DIR"))
	var err error
	if base == "" {
		if base, err = os.MkdirTemp("", "chandao-real-flow-"); err != nil {
			t.Fatal(err)
		}
	} else if err = os.MkdirAll(base, 0o755); err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().Format("20060102-150405")
	repoDir := filepath.Join(base, "repo-"+stamp)
	if err := os.MkdirAll(filepath.Join(repoDir, "calc"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(rel, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repoDir, filepath.FromSlash(rel)), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module demo\n\ngo 1.22\n")
	write("calc/calc.go", "package calc\n\n// Add 返回两个整数的和。\nfunc Add(a, b int) int {\n\treturn a - b\n}\n")
	write("calc/calc_test.go", "package calc\n\nimport \"testing\"\n\nfunc TestAdd(t *testing.T) {\n\tif got := Add(1, 2); got != 3 {\n\t\tt.Fatalf(\"Add(1, 2) = %d, want 3\", got)\n\t}\n}\n")
	gitAt(t, repoDir, "init", "-q")
	gitAt(t, repoDir, "config", "user.email", "test@example.invalid")
	gitAt(t, repoDir, "config", "user.name", "test")
	gitAt(t, repoDir, "config", "commit.gpgsign", "false")
	gitAt(t, repoDir, "add", "-A")
	gitAt(t, repoDir, "commit", "-qm", "base")
	repo, err := gitrepo.Open(repoDir)
	if err != nil {
		t.Fatal(err)
	}

	root := filepath.Join(base, "flow-"+stamp)
	flow := &Flow{
		Store:  Store{Root: root},
		Repo:   repo,
		Runner: agentcli.Runner{},
		Spec:   spec,
		Options: agentcli.Options{
			Timeout: 12 * time.Minute,
			Model:   strings.TrimSpace(os.Getenv("CHANDAO_REAL_FLOW_MODEL")),
		},
		VerifyCommand: "go test ./...",
		VerifyTimeout: 3 * time.Minute,
		ProjectNotes:  "这是一个演示项目：只有一个 calc 包。验证命令是 go test ./...。",
		OnUpdate: func(record Record) {
			t.Logf("[%s] 阶段=%s 步骤=%d 原因=%s", time.Now().Format("15:04:05"), record.Stage, len(record.Steps), record.Error)
		},
		Item: domain.Item{ID: "1", Type: domain.ItemBug, Title: "加法算成了减法：Add(1, 2) 返回 -1", Project: "演示项目"},
		Detail: domain.ItemDetail{
			Main:    "复现步骤：\n1. 调用 calc.Add(1, 2)\n期望 3，实际 -1。\n\ncalc/calc_test.go 里的 TestAdd 现在是失败的。",
			History: []string{"2026-12-06 测试人员 创建 Bug"},
		},
	}
	t.Logf("记录目录：%s；代码目录：%s", root, repoDir)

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
