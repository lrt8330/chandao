package agentflow

import (
	"context"
	"errors"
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

// fakeRunner 顶替 CLI：记下每次调用的参数与提示词，输出由 respond 决定。
type fakeRunner struct {
	calls   []agentcli.Options
	prompts []string
	respond func(call int, prompt, workdir string) (string, error)
}

func (r *fakeRunner) Run(_ context.Context, _ agentcli.Spec, opts agentcli.Options, prompt, workdir string) (agentcli.Result, error) {
	call := len(r.calls)
	r.calls = append(r.calls, opts)
	r.prompts = append(r.prompts, prompt)
	output, err := r.respond(call, prompt, workdir)
	return agentcli.Result{Command: "fake-cli --run", Stdout: output, ExitCode: 0}, err
}

// fakeVerify 顶替验证命令：第 n 次（从 0 数）的退出码与输出取 results[n]，
// 用完后重复最后一项。
type fakeVerify struct {
	calls   []string
	results []fakeRun
}

type fakeRun struct {
	exitCode int
	output   string
	err      error
}

func (v *fakeVerify) run(_ context.Context, _, command string, _ int64) (RunResult, error) {
	index := len(v.calls)
	v.calls = append(v.calls, command)
	if index >= len(v.results) {
		index = len(v.results) - 1
	}
	run := v.results[index]
	return RunResult{ExitCode: run.exitCode, Output: run.output}, run.err
}

// fixedCalc 是修好的 src/calc.go。
const fixedCalc = "package calc\n\nfunc Add(a, b int) int {\n\treturn a + b\n}\n\n// 剩下的行让「文件:行」能对上。\n// 7\n// 8\n// 9\n// 10\n// 11\n// 12\n"

// fixCalc 让假 CLI 在执行时把 src/calc.go 改好，并给出合规的结尾。
func fixCalc(_ int, _, workdir string) (string, error) {
	return goodOutcome, os.WriteFile(filepath.Join(workdir, "src", "calc.go"), []byte(fixedCalc), 0o644)
}

const (
	calcFile = "package calc\n\nfunc Add(a, b int) int {\n\treturn a - b\n}\n\n// 剩下的行让「文件:行」能对上。\n// 7\n// 8\n// 9\n// 10\n// 11\n// 12\n"
	// goodReport 是九个小节齐全、证据有效的梳理报告。
	goodReport = "## 问题\n\n期望 Add(1, 2) 得 3，实际得到 -1。\n\n" +
		"## 现状\n\n根因（确定）：加减号写反了。\n\n- src/calc.go:4 返回 a - b。\n\n" +
		"## 影响面\n\n- 调用 Add 的地方全部受影响。\n\n" +
		"## 验证思路\n\n加一个测试：Add(1, 2) 应该等于 3。\n\n" +
		"## 方案\n\n推荐：把 a - b 改成 a + b。\n\n分步：\n1. 改 src/calc.go:4。\n2. 跑测试。\n\n" +
		"## 验收标准\n\n- go test ./... 通过\n- Add(1, 2) == 3\n\n" +
		"## 假设\n\n- 无\n\n" +
		"## 需要你确认\n\n- 无\n\n" +
		"## 范围外\n\n- 减法的实现。\n"
	// goodOutcome 是结尾四小节齐全的执行输出。
	goodOutcome = "改完了。\n\n## 已完成\n- src/calc.go:4 改成 a + b\n\n## 验证结果\n- go test ./... 通过\n\n## 偏离方案\n- 无\n\n## 需要你决定\n- 无\n"
)

func gitAvailable() bool {
	_, err := exec.LookPath("git")
	return err == nil
}

func gitAt(t *testing.T, dir string, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = dir
	out, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func writeFile(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// newRepo 建一个带一次提交的临时仓库：src/calc.go 里有一个写错的加法。
func newRepo(t *testing.T) *gitrepo.Repo {
	t.Helper()
	if !gitAvailable() {
		t.Skip("本机没有 git")
	}
	dir := t.TempDir()
	gitAt(t, dir, "init", "-q")
	gitAt(t, dir, "config", "user.email", "test@example.invalid")
	gitAt(t, dir, "config", "user.name", "test")
	gitAt(t, dir, "config", "commit.gpgsign", "false")
	gitAt(t, dir, "config", "core.autocrlf", "false")
	writeFile(t, dir, "src/calc.go", calcFile)
	writeFile(t, dir, "README.md", "demo\n")
	gitAt(t, dir, "add", "-A")
	gitAt(t, dir, "commit", "-qm", "base")
	repo, err := gitrepo.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return repo
}

func bug() domain.Item {
	return domain.Item{ID: "312151", Type: domain.ItemBug, Title: "加法算成了减法", Project: "演示项目", URL: "http://zentao/bug-view-312151.html"}
}

func read(t *testing.T, store Store, record Record, rel string) string {
	t.Helper()
	data, err := store.Read(record, rel)
	if err != nil {
		t.Fatalf("读 %s：%v", rel, err)
	}
	return string(data)
}

func mustStage(t *testing.T, record Record, want Stage) {
	t.Helper()
	if record.Stage != want {
		t.Fatalf("阶段 = %s（%s），应为 %s", record.Stage, record.Error, want)
	}
}

// newFlow 组一条流程：梳理输出与执行输出由调用方给，验证默认通过。
func newFlow(t *testing.T, repo *gitrepo.Repo, runner *fakeRunner, verify *fakeVerify) *Flow {
	t.Helper()
	if verify == nil {
		verify = &fakeVerify{results: []fakeRun{{exitCode: 0, output: "ok\n"}}}
	}
	flow := &Flow{
		Store:         Store{Root: t.TempDir()},
		Repo:          repo,
		Runner:        runner,
		Spec:          agentcli.Spec{Kind: agentcli.KindZCode, ReadOnlyArgs: []string{"--mode", "build"}},
		Options:       agentcli.Options{Model: "m1"},
		VerifyCommand: "go test ./...",
		VerifyTimeout: time.Minute,
		Item:          bug(),
		Detail:        domain.ItemDetail{Main: "正文", History: []string{"2026-12-06 张三 创建"}},
		RunCommand:    verify.run,
	}
	return flow
}

// investigated 让流程走到方案待确认：第一次梳理给出 goodReport。
func investigated(t *testing.T) (*Flow, *fakeRunner, *fakeVerify, Record) {
	t.Helper()
	repo := newRepo(t)
	runner := &fakeRunner{}
	runner.respond = func(call int, _, _ string) (string, error) { return goodReport, nil }
	verify := &fakeVerify{results: []fakeRun{{exitCode: 0, output: "ok\n"}}}
	flow := newFlow(t, repo, runner, verify)
	record, err := flow.Start(context.Background(), bug())
	if err != nil {
		t.Fatal(err)
	}
	mustStage(t, record, StagePlanReview)
	return flow, runner, verify, record
}

func approvedPlan() Plan {
	return Plan{Text: "把 a - b 改成 a + b。", Acceptance: []string{"go test ./... 通过", "Add(1, 2) == 3"}}
}

func acceptedResults(plan Plan) []AcceptanceResult {
	results := make([]AcceptanceResult, 0, len(plan.Acceptance))
	for _, criterion := range plan.Acceptance {
		results = append(results, AcceptanceResult{Criterion: criterion, Status: AcceptancePassed, Evidence: "测试输出与代码核对"})
	}
	return results
}

func TestStartStopsAtPlanReview(t *testing.T) {
	repo := newRepo(t)
	runner := &fakeRunner{}
	runner.respond = func(int, string, string) (string, error) { return goodReport, nil }
	flow := newFlow(t, repo, runner, nil)
	record, err := flow.Start(context.Background(), bug())
	if err != nil {
		t.Fatal(err)
	}
	mustStage(t, record, StagePlanReview)

	if len(runner.calls) != 1 {
		t.Fatalf("CLI 被调用 %d 次，应为 1 次", len(runner.calls))
	}
	if !runner.calls[0].ReadOnly || runner.calls[0].Model != "m1" {
		t.Errorf("梳理应当只读并沿用设置的模型，实际 %+v", runner.calls[0])
	}
	prompt := runner.prompts[0]
	for _, want := range []string{"加法算成了减法", "正文", "张三 创建", "go test ./...", "src/", "README.md", " base"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("提示词里没有 %q", want)
		}
	}
	if got := record.Report.Section("方案"); !strings.Contains(got, "a + b") {
		t.Errorf("方案小节解析不对：%q", got)
	}
	if len(record.Checks) != 0 {
		t.Errorf("报告合格时不该有校验提示，实际 %+v", record.Checks)
	}
	if len(record.Evidence) == 0 || !record.Evidence[0].OK {
		t.Errorf("证据应当核对通过，实际 %+v", record.Evidence)
	}
	if record.Branch == "" || record.BaseCommit == "" || record.BaselineTree == "" || len(record.Log) != 1 {
		t.Errorf("起点没记全：%+v", record)
	}
	step, ok := record.LastStep()
	if !ok || step.Name != "investigate" || step.From == "" || step.To == "" || record.Pending != nil {
		t.Fatalf("梳理这一步没记对：%+v", step)
	}
	if !strings.Contains(read(t, flow.Store, record, "steps/01-investigate.prompt.md"), "只读") {
		t.Error("梳理的提示词没有存盘")
	}
	if !strings.Contains(read(t, flow.Store, record, "steps/01-investigate.output.txt"), "## 问题") {
		t.Error("梳理的输出没有存盘")
	}
	if !strings.Contains(read(t, flow.Store, record, "plan/draft.md"), "a + b") {
		t.Error("草稿方案没有存盘")
	}
	if !strings.Contains(read(t, flow.Store, record, "item.md"), "加法算成了减法") {
		t.Error("事项没有存盘")
	}
	events, err := flow.Store.Timeline(record)
	if err != nil || len(events) == 0 || events[0].Event != "start" || events[len(events)-1].Event != "plan_ready" {
		t.Errorf("时间线不对：%v %+v", err, events)
	}
	// 记录落盘后能读回来，字段不丢。
	records, err := flow.Store.List()
	if err != nil || len(records) != 1 || records[0].ItemKey != "bug:312151" || records[0].Report.Section("问题") == "" {
		t.Errorf("落盘的记录读不回来：%v %+v", err, records)
	}
	// 工作目录和暂存区都没有被碰。
	if out := gitAt(t, repo.Dir, "status", "--porcelain"); out != "" {
		t.Errorf("梳理后工作目录变了：%q", out)
	}
}

func TestFlowInjectsReviewedParkingKnowledgeIntoPrompts(t *testing.T) {
	repo := newRepo(t)
	runner := &fakeRunner{}
	runner.respond = func(int, string, string) (string, error) { return goodReport, nil }
	verify := &fakeVerify{results: []fakeRun{{exitCode: 0, output: "ok\n"}}}
	knowledge := KnowledgeStore{ProjectDir: t.TempDir()}
	if _, err := knowledge.SeedCuratedKnowledge(); err != nil {
		t.Fatal(err)
	}
	flow := newFlow(t, repo, runner, verify)
	flow.KnowledgeStore = &knowledge
	flow.TargetVersion = "v5.4"
	flow.Item.Project = "智慧停车平台"
	flow.Item.Title = "收费详情显示已出场未支付订单的出场时间"
	flow.Detail.Main = "状态 204 显示出场时间，时间缺失显示暂无；在场订单隐藏该行。"
	record, err := flow.Start(context.Background(), flow.Item)
	if err != nil {
		t.Fatal(err)
	}
	prompt := runner.prompts[0]
	for _, want := range []string{"已审核业务知识", "sp-v54-outtime-display", "硬约束与状态规则", "证据"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("flow prompt missing %q: %s", want, prompt)
		}
	}
	if record.KnowledgePrompt == nil || strings.Contains(*record.KnowledgePrompt, "华为支付") || strings.Contains(*record.KnowledgePrompt, "钱包余额") {
		t.Fatal("unexpected snapshot", record.KnowledgePrompt)
	}
	t.Logf("selected section: %d bytes", len(*record.KnowledgePrompt))
	if err := knowledge.SetStatus("sp-v54-outtime-display", KnowledgeRejected); err != nil {
		t.Fatal(err)
	}
	_, err = flow.Approve(context.Background(), record, approvedPlan())
	if err != nil {
		t.Fatal(err)
	}
	if len(runner.prompts) != 2 || !strings.Contains(runner.prompts[1], *record.KnowledgePrompt) {
		t.Fatal("approved knowledge changed before execution")
	}
}

func TestKnowledgeReadWarningClearsAfterReinvestigation(t *testing.T) {
	runner := &fakeRunner{respond: func(int, string, string) (string, error) { return goodReport, nil }}
	f := newFlow(t, newRepo(t), runner, nil)
	f.Item.Project = "停车"
	f.KnowledgeStore = &KnowledgeStore{DBPath: t.TempDir()}
	ctx := context.Background()
	r, err := f.Start(ctx, f.Item)
	if err != nil || r.Stage != StagePlanReview || r.KnowledgeReadError == "" {
		t.Fatalf("stage=%v warning=%q err=%v", r.Stage, r.KnowledgeReadError, err)
	}
	saved, err := f.Store.List()
	if err != nil || len(saved) != 1 || saved[0].KnowledgeReadError != r.KnowledgeReadError {
		t.Fatal("读取失败原因未保存在流程中", err)
	}
	f.KnowledgeStore = &KnowledgeStore{ProjectDir: t.TempDir()}
	r, err = f.Reinvestigate(ctx, saved[0], "复核")
	if err != nil || r.Stage != StagePlanReview || r.KnowledgeReadError != "" || r.KnowledgePrompt == nil || *r.KnowledgePrompt != "" {
		t.Fatalf("stage=%v warning=%q err=%v", r.Stage, r.KnowledgeReadError, err)
	}
}

func TestStartRequiresReadonlyCLI(t *testing.T) {
	repo := newRepo(t)
	runner := &fakeRunner{}
	flow := newFlow(t, repo, runner, nil)
	flow.Spec.ReadOnlyArgs = nil
	if _, err := flow.Start(context.Background(), bug()); err == nil || !strings.Contains(err.Error(), "只读") {
		t.Fatalf("Start without a verifiable read-only mode = %v", err)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("CLI must not run when read-only mode is unavailable: %d calls", len(runner.calls))
	}
}

func TestLeaseRoundTripAndStopRequest(t *testing.T) {
	repo := newRepo(t)
	flow := newFlow(t, repo, &fakeRunner{}, nil)
	record := Record{ID: "20261207-010000", ItemKey: "bug:1", ItemType: "bug", ItemID: "1", Stage: StageExecuting}
	if err := flow.Store.Save(&record); err != nil {
		t.Fatal(err)
	}
	finish, err := flow.BeginLease(record)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := flow.Store.LoadLease(record)
	if err != nil || !lease.Active || lease.HeartbeatAt.IsZero() {
		t.Fatalf("active lease = %+v, err=%v", lease, err)
	}
	if err := flow.Store.RequestLeaseStop(record); err != nil {
		t.Fatal(err)
	}
	lease, err = flow.Store.LoadLease(record)
	if err != nil || !lease.StopRequested {
		t.Fatalf("stop request = %+v, err=%v", lease, err)
	}
	if err := finish(); err != nil {
		t.Fatal(err)
	}
	lease, err = flow.Store.LoadLease(record)
	if err != nil || lease.Active || !lease.StopRequested {
		t.Fatalf("finished lease = %+v, err=%v", lease, err)
	}
}

func TestStartChecksReport(t *testing.T) {
	repo := newRepo(t)
	runner := &fakeRunner{}
	runner.respond = func(int, string, string) (string, error) {
		return "## 问题\n\n有个问题。\n\n## 现状\n\n根因（推测）：可能是 src/missing.go:12 那里，也可能是 src/calc.go:999。\n\n" +
			"## 方案\n\n改一下。\n\n## 验收标准\n\n- 测试通过\n\n## 需要你确认\n\n- 要不要兼容旧接口？\n\n", nil
	}
	flow := newFlow(t, repo, runner, nil)
	record, err := flow.Start(context.Background(), bug())
	if err != nil {
		t.Fatal(err)
	}
	mustStage(t, record, StagePlanReview)
	kinds := map[string]bool{}
	for _, check := range record.Checks {
		kinds[check.Kind] = true
	}
	for _, want := range []string{"missing", "evidence", "assumption", "question"} {
		if !kinds[want] {
			t.Errorf("校验清单里应当有 %s，实际 %+v", want, record.Checks)
		}
	}
	if len(record.Evidence) != 2 || record.Evidence[0].OK || record.Evidence[1].OK ||
		record.Evidence[0].Note != "文件不存在" || !strings.Contains(record.Evidence[1].Note, "只有 13 行") {
		t.Errorf("证据核对不对：missing.go 应不存在，calc.go:999 行号应超界，实际 %+v", record.Evidence)
	}
}

func TestStartFlagsReadOnlyViolation(t *testing.T) {
	repo := newRepo(t)
	runner := &fakeRunner{}
	runner.respond = func(_ int, _, workdir string) (string, error) {
		return goodReport, os.WriteFile(filepath.Join(workdir, "src", "calc.go"), []byte("package calc\n"), 0o644)
	}
	flow := newFlow(t, repo, runner, nil)
	record, err := flow.Start(context.Background(), bug())
	if err != nil {
		t.Fatal(err)
	}
	mustStage(t, record, StagePlanReview)
	if !record.ReadOnlyViolated {
		t.Error("梳理改了文件，应当标出只读被违反")
	}
	step, _ := record.LastStep()
	if len(step.Changes) != 1 || step.Changes[0].Path != "src/calc.go" {
		t.Errorf("这一步的改动清单不对：%+v", step.Changes)
	}
	if step.PatchFile == "" || !strings.Contains(read(t, flow.Store, record, step.PatchFile), "package calc") {
		t.Error("改动应当存成补丁")
	}
	found := false
	for _, check := range record.Checks {
		if check.Kind == "readonly" {
			found = true
		}
	}
	if !found {
		t.Errorf("校验清单里应当有只读提示，实际 %+v", record.Checks)
	}
}

func TestStartCLIFailure(t *testing.T) {
	repo := newRepo(t)
	runner := &fakeRunner{}
	runner.respond = func(int, string, string) (string, error) {
		return "写到一半的输出", errors.New("CLI 超时")
	}
	flow := newFlow(t, repo, runner, nil)
	record, err := flow.Start(context.Background(), bug())
	if err != nil {
		t.Fatalf("梳理失败应当落在流程里，不返回错误：%v", err)
	}
	mustStage(t, record, StageExecFailed)
	if record.FailedAt != FailedAtInvestigate || !strings.Contains(record.Error, "CLI 超时") {
		t.Errorf("失败位置或原因不对：%s %s", record.FailedAt, record.Error)
	}
	step, _ := record.LastStep()
	if step.Err == "" || !strings.Contains(read(t, flow.Store, record, "steps/01-investigate.output.txt"), "写到一半") {
		t.Errorf("失败的这一步也要留记录：%+v", step)
	}
	// 梳理失败可以从「执行失败」带意见重查。
	runner.respond = func(int, string, string) (string, error) { return goodReport, nil }
	record, err = flow.Execute(context.Background(), record, "模型没选对，重来")
	if err != nil {
		t.Fatal(err)
	}
	mustStage(t, record, StagePlanReview)
	if !strings.Contains(runner.prompts[1], "模型没选对") || record.Investigations != 2 {
		t.Errorf("重查应当带上意见：%q", runner.prompts[1])
	}
	// 没人批准就不能往下走。
	if _, err := flow.Execute(context.Background(), record, ""); !errors.Is(err, ErrWrongStage) {
		t.Errorf("方案待确认时不应允许执行：%v", err)
	}
	if _, err := flow.Accept(record); !errors.Is(err, ErrWrongStage) {
		t.Errorf("方案待确认时不应允许接受：%v", err)
	}
}

func TestStartUnparsableOutput(t *testing.T) {
	repo := newRepo(t)
	runner := &fakeRunner{}
	runner.respond = func(int, string, string) (string, error) { return "好的，我来看看。\n", nil }
	flow := newFlow(t, repo, runner, nil)
	record, err := flow.Start(context.Background(), bug())
	if err != nil {
		t.Fatal(err)
	}
	mustStage(t, record, StageExecFailed)
	if record.FailedAt != FailedAtInvestigate || !strings.Contains(record.Error, "没有认得出的小节") {
		t.Errorf("输出不合规应当算梳理失败：%s %s", record.FailedAt, record.Error)
	}
}

func TestStartPreconditions(t *testing.T) {
	repo := newRepo(t)
	runner := &fakeRunner{}
	flow := newFlow(t, repo, runner, nil)
	flow.VerifyCommand = " "
	if _, err := flow.Start(context.Background(), bug()); !errors.Is(err, ErrNoVerify) {
		t.Errorf("没有验证命令时应当拒绝发起：%v", err)
	}
	flow.VerifyCommand = "go test ./..."
	// 有进行到一半的合并时不发起，也不调用 CLI。
	if err := os.WriteFile(filepath.Join(repo.Dir, ".git", "MERGE_HEAD"), []byte("abc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := flow.Start(context.Background(), bug()); err == nil || !strings.Contains(err.Error(), "合并") {
		t.Errorf("合并进行中应当拒绝发起：%v", err)
	}
	if len(runner.calls) != 0 {
		t.Errorf("前置检查没过就不该调用 CLI，实际调了 %d 次", len(runner.calls))
	}
}

func TestApproveRunsToEnd(t *testing.T) {
	flow, runner, verify, record := investigated(t)
	runner.respond = fixCalc
	record, err := flow.Approve(context.Background(), record, approvedPlan())
	if err != nil {
		t.Fatal(err)
	}
	mustStage(t, record, StageResultReview)
	if record.Error != "" {
		t.Errorf("验证通过时不该有错误说明：%s", record.Error)
	}

	if len(runner.calls) != 2 || !runner.calls[1].Execute || runner.calls[1].ReadOnly {
		t.Errorf("执行应当带执行开关、不带只读开关，实际调用 %d 次，options %+v", len(runner.calls), runner.calls)
	}
	prompt := runner.prompts[1]
	for _, want := range []string{"把 a - b 改成 a + b。", "go test ./... 通过", "Add(1, 2) == 3", "不要提交"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("执行提示词里没有 %q", want)
		}
	}
	if strings.Contains(prompt, "## 上一轮意见") {
		t.Error("没有意见时不该带「上一轮意见」")
	}
	// 基线在前、执行、整体验证在后。
	if len(verify.calls) != 2 || verify.calls[0] != "go test ./..." || verify.calls[1] != "go test ./..." {
		t.Errorf("验证命令的执行不对：%v", verify.calls)
	}
	if record.BaselineVerify == nil || !record.BaselineVerify.OK || record.FinalVerify == nil || !record.FinalVerify.OK {
		t.Errorf("两次验证的结果都要记：%+v %+v", record.BaselineVerify, record.FinalVerify)
	}
	if record.BaselineVerify.File != "verify/baseline.txt" || record.FinalVerify.File != "verify/final.txt" {
		t.Errorf("验证输出文件名不对：%s %s", record.BaselineVerify.File, record.FinalVerify.File)
	}
	if got := read(t, flow.Store, record, "verify/final.txt"); got != "ok\n" {
		t.Errorf("验证输出没有存盘：%q", got)
	}
	if record.Attempts != 1 || record.Plan.Text != "把 a - b 改成 a + b。" || record.PlanApprovedAt.IsZero() {
		t.Errorf("方案与执行次数没记对：%+v", record.Plan)
	}
	if len(record.Steps) != 2 {
		t.Fatalf("应当有两步，实际 %+v", record.Steps)
	}
	step := record.Steps[1]
	if step.Name != "execute" || step.Label != "执行" || len(step.Changes) != 1 || step.Changes[0].Path != "src/calc.go" {
		t.Errorf("执行这一步的改动清单不对：%+v", step)
	}
	patch := read(t, flow.Store, record, step.PatchFile)
	if step.PatchFile != "steps/02-execute.diff.patch" || !strings.Contains(patch, "+\treturn a + b") || !strings.Contains(patch, "-\treturn a - b") {
		t.Errorf("执行这一步的补丁不对：%s\n%s", step.PatchFile, patch)
	}
	if outcome := record.LastOutcome(); outcome.Done == "" || outcome.Verified == "" || outcome.HasDecisions() {
		t.Errorf("执行结论解析不对：%+v", outcome)
	}
	if !strings.Contains(read(t, flow.Store, record, "plan/approved.md"), "- Add(1, 2) == 3") {
		t.Error("批准的方案没有存盘")
	}
}

// 换成 WorkBuddy Code CLI：梳理是只读调用，提示词按它自己的只读说明写（只能读
// 和搜索）；人批准后的执行带执行开关，它的无界面模式默认可什么都不让改。
func TestWorkBuddyCallsCarryTheirSwitches(t *testing.T) {
	for name, kind := range map[string]agentcli.Kind{"国内版": agentcli.KindWorkBuddy, "国际版": agentcli.KindWorkBuddyAI} {
		repo := newRepo(t)
		runner := &fakeRunner{}
		runner.respond = func(call int, _, workdir string) (string, error) {
			if call == 0 {
				return goodReport, nil
			}
			return fixCalc(call, "", workdir)
		}
		flow := newFlow(t, repo, runner, nil)
		spec, _ := agentcli.SpecFor(kind)
		flow.Spec = spec
		record, err := flow.Start(context.Background(), bug())
		if err != nil {
			t.Fatalf("%s：%v", name, err)
		}
		mustStage(t, record, StagePlanReview)
		if len(runner.calls) != 1 || !runner.calls[0].ReadOnly || runner.calls[0].Execute {
			t.Fatalf("%s：梳理应当是只读调用：%+v", name, runner.calls)
		}
		if !strings.Contains(runner.prompts[0], spec.ReadOnlyNote) || strings.Contains(runner.prompts[0], "git show") {
			t.Errorf("%s：梳理提示词应当按 WorkBuddy 的只读说明写", name)
		}
		record, err = flow.Approve(context.Background(), record, approvedPlan())
		if err != nil {
			t.Fatalf("%s：%v", name, err)
		}
		mustStage(t, record, StageResultReview)
		if len(runner.calls) != 2 || !runner.calls[1].Execute || runner.calls[1].ReadOnly {
			t.Fatalf("%s：执行应当带执行开关：%+v", name, runner.calls)
		}
	}
}

// 项目约定每次调用都带：第一次梳理、带意见的重查、批准后的执行。业务文档只列
// 索引；只读梳理时把文档目录和附件目录交给 CLI（只给这两个目录，不给整个项目
// 目录），执行调用不用交。CLI 读了业务文档后会把结论写成「结算.md:3」，核对
// 证据时也要找得到这份代码目录之外的文件。
func TestProjectNotesReachEveryCall(t *testing.T) {
	repo := newRepo(t)
	runner := &fakeRunner{}
	// 第一次梳理的报告引用了业务文档；重查的那份没有。
	citing := strings.Replace(goodReport, "加减号写反了。", "加减号写反了（见 结算.md:3）。", 1)
	runner.respond = func(call int, _, workdir string) (string, error) {
		switch call {
		case 0:
			return citing, nil
		case 1:
			return goodReport, nil
		}
		return fixCalc(call, "", workdir)
	}
	flow := newFlow(t, repo, runner, nil)
	flow.Spec, _ = agentcli.SpecFor(agentcli.KindWorkBuddy)
	projectDir := t.TempDir()
	writeFile(t, projectDir, "处理配置.json", "{}")
	writeFile(t, projectDir, DocsDirName+"/结算.md", "# 结算\n\n> 涉及结算时读\n")
	flow.ProjectDir, flow.ProjectNotes = projectDir, "改计算相关的代码前先读业务文档。"
	flow.FetchAttachments = func(dir string) ([]Attachment, error) {
		path := filepath.Join(dir, "01-截图.png")
		writeFile(t, dir, "01-截图.png", "png")
		return []Attachment{{Name: "截图.png", Path: path}}, nil
	}
	record, err := flow.Start(context.Background(), bug())
	if err != nil {
		t.Fatal(err)
	}
	mustStage(t, record, StagePlanReview)
	docsDir, attachmentsDir := filepath.Join(projectDir, DocsDirName), filepath.Join(record.Dir, "attachments")
	readable := attachmentsDir + "|" + docsDir
	if got := strings.Join(runner.calls[0].ExtraReadDirs, "|"); got != readable {
		t.Fatalf("只读梳理可读的目录 = %q，应为 %q", got, readable)
	}
	check := func(name, prompt, lead string) {
		t.Helper()
		for _, want := range []string{"## 项目约定", "改计算相关的代码前先读业务文档。", "### 业务文档（按需阅读）", lead, "- 结算：" + filepath.Join(docsDir, "结算.md") + "（涉及结算时读）"} {
			if !strings.Contains(prompt, want) {
				t.Errorf("%s的提示词里没有 %q", name, want)
			}
		}
		if strings.Contains(prompt, "处理配置.json") {
			t.Errorf("%s的提示词里不该带项目目录下的其它文件", name)
		}
	}
	check("第一次梳理", runner.prompts[0], "梳理前先读和这条事项相关的业务文档")
	for _, check := range record.Checks {
		if check.Kind == "evidence" {
			t.Errorf("引用代码目录之外的业务文档不该被标成证据指不到：%+v", check)
		}
	}
	cited := false
	for _, evidence := range record.Evidence {
		if evidence.Ref == "结算.md:3" {
			cited = evidence.OK
		}
	}
	if !cited {
		t.Errorf("引用业务文档的证据应当核对得上：%+v", record.Evidence)
	}

	record, err = flow.Reinvestigate(context.Background(), record, "影响面再看细一点")
	if err != nil {
		t.Fatal(err)
	}
	mustStage(t, record, StagePlanReview)
	if len(runner.calls) != 2 || !runner.calls[1].ReadOnly || strings.Join(runner.calls[1].ExtraReadDirs, "|") != readable {
		t.Fatalf("重查也应是带可读目录的只读调用：%+v", runner.calls)
	}
	check("重查", runner.prompts[1], "梳理前先读和这条事项相关的业务文档")

	record, err = flow.Approve(context.Background(), record, approvedPlan())
	if err != nil {
		t.Fatal(err)
	}
	mustStage(t, record, StageResultReview)
	if len(runner.calls) != 3 || !runner.calls[2].Execute || len(runner.calls[2].ExtraReadDirs) != 0 {
		t.Fatalf("执行调用不用交额外目录：%+v", runner.calls)
	}
	check("执行", runner.prompts[2], "需要业务细节时先读相关的业务文档")
}

func TestApproveRejectsEmptyPlan(t *testing.T) {
	flow, runner, _, record := investigated(t)
	for name, plan := range map[string]Plan{
		"没有正文":     {Acceptance: []string{"测试通过"}},
		"没有验收标准":   {Text: "改一下"},
		"验收标准只有空白": {Text: "改一下", Acceptance: []string{"  ", ""}},
	} {
		if _, err := flow.Approve(context.Background(), record, plan); err == nil {
			t.Errorf("%s 时应当拒绝批准", name)
		}
	}
	if len(runner.calls) != 1 {
		t.Errorf("批准没通过校验时不该执行，CLI 实际被调用 %d 次", len(runner.calls))
	}
	mustStage(t, record, StagePlanReview)
}

func TestApproveRejectsUnresolvedBusinessDecisions(t *testing.T) {
	flow, runner, _, record := investigated(t)
	record.Report.Sections["需要你确认"] = "- 要不要兼容旧接口？"
	record.Report.Sections["假设"] = "- 空值只来自旧版本客户端"
	record.Checks = []Check{{Kind: "question", Text: "有 1 个问题需要你回答"}}
	if _, err := flow.Approve(context.Background(), record, approvedPlan()); !errors.Is(err, ErrInvalidPlan) || !strings.Contains(err.Error(), "还没有回答") {
		t.Fatalf("未决业务问题应阻断批准：%v", err)
	}
	if len(runner.calls) != 1 || record.Stage != StagePlanReview {
		t.Fatalf("未决问题不应启动后续步骤：calls=%d stage=%s", len(runner.calls), record.Stage)
	}

	plan := approvedPlan()
	plan.Answers = []QA{{Question: "要不要兼容旧接口？", Answer: "保持兼容", Status: QAAnswered}}
	if _, err := flow.Approve(context.Background(), record, plan); !errors.Is(err, ErrInvalidPlan) || !strings.Contains(err.Error(), "假设") {
		t.Fatalf("未决假设应阻断批准：%v", err)
	}
	plan.Assumptions = []AssumptionDecision{{Assumption: "空值只来自旧版本客户端", Status: AssumptionConfirmed, Note: "已从调用方约束确认"}}
	if _, err := flow.Approve(context.Background(), record, plan); err != nil {
		t.Fatalf("完整业务决策应允许批准：%v", err)
	}
}

// resultReached 让流程走到结果待确认：基线通过，执行把 calc 改好，整体验证按
// finalVerify 给的结果。
func resultReached(t *testing.T, baseline, final fakeRun) (*Flow, *fakeRunner, *fakeVerify, Record) {
	t.Helper()
	flow, runner, verify, record := investigated(t)
	verify.results = []fakeRun{baseline, final}
	runner.respond = fixCalc
	var err error
	if record, err = flow.Approve(context.Background(), record, approvedPlan()); err != nil {
		t.Fatal(err)
	}
	mustStage(t, record, StageResultReview)
	return flow, runner, verify, record
}

func TestBaselineFailureStopsForHuman(t *testing.T) {
	flow, runner, verify, record := investigated(t)
	verify.results = []fakeRun{{exitCode: 1, output: "FAIL\tdemo\n"}, {exitCode: 0, output: "ok\n"}}
	runner.respond = fixCalc
	record, err := flow.Approve(context.Background(), record, approvedPlan())
	if err != nil {
		t.Fatal(err)
	}
	mustStage(t, record, StageBaselineFailed)
	if !strings.Contains(record.Error, "改动之前就存在") || record.BaselineVerify == nil || record.BaselineVerify.OK {
		t.Errorf("基线失败的说明不对：%s %+v", record.Error, record.BaselineVerify)
	}
	if got := read(t, flow.Store, record, "verify/baseline.txt"); got != "FAIL\tdemo\n" {
		t.Errorf("基线验证的输出没有存盘：%q", got)
	}
	if len(runner.calls) != 1 {
		t.Errorf("基线没过就不该执行，CLI 实际被调用 %d 次", len(runner.calls))
	}
	if _, err := flow.Accept(record); !errors.Is(err, ErrWrongStage) {
		t.Errorf("基线失败时不应允许接受：%v", err)
	}
	record, err = flow.ContinueAfterBaseline(context.Background(), record)
	if err != nil {
		t.Fatal(err)
	}
	mustStage(t, record, StageResultReview)
	if record.BaselineVerify.OK || !record.FinalVerify.OK || record.Attempts != 1 || record.Error != "" {
		t.Errorf("带着已知失败继续后应当走完：%+v", record)
	}
}

func TestBaselineTimeoutCountsAsFailure(t *testing.T) {
	flow, _, verify, record := investigated(t)
	verify.results = []fakeRun{{exitCode: 0, output: "partial", err: context.DeadlineExceeded}}
	record, err := flow.Approve(context.Background(), record, approvedPlan())
	if err != nil {
		t.Fatal(err)
	}
	mustStage(t, record, StageBaselineFailed)
	if record.BaselineVerify == nil || record.BaselineVerify.OK || record.BaselineVerify.Err == "" {
		t.Errorf("超时应当算基线失败并写明原因：%+v", record.BaselineVerify)
	}
}

func TestFinalVerifyFailureIsShown(t *testing.T) {
	flow, _, _, record := resultReached(t, fakeRun{exitCode: 0, output: "ok\n"}, fakeRun{exitCode: 1, output: "FAIL\n"})
	mustStage(t, record, StageResultReview)
	if record.Error != "整体验证没有通过" || record.FinalVerify.OK {
		t.Errorf("整体验证没过要写明：%s %+v", record.Error, record.FinalVerify)
	}
	// 验证没过时只能重做或放弃，不能直接接受。
	if _, err := flow.Accept(record); !errors.Is(err, ErrResultBlocked) || !strings.Contains(err.Error(), "最终验证未通过") {
		t.Errorf("验证没过应当阻断接受：%v", err)
	}
}

func TestAutoRepairStopsWhenFailureSetDoesNotProgress(t *testing.T) {
	flow, runner, verify, record := resultReached(t, fakeRun{exitCode: 0, output: "ok\n"}, fakeRun{exitCode: 1, output: "--- FAIL: TestAlpha (0.01s)\n"})
	verify.results = []fakeRun{{exitCode: 0, output: "ok\n"}, {exitCode: 1, output: "--- FAIL: TestAlpha (0.01s)\n"}, {exitCode: 1, output: "--- FAIL: TestAlpha (0.02s)\n"}}
	runner.respond = fixCalc
	record, progressed := flow.AutoRepairAfterVerify(context.Background(), record)
	if progressed || record.AutoRepairState != AutoRepairStateBlocked || !strings.Contains(record.AutoRepairReason, "没有减少") {
		t.Fatalf("no-progress repair = progressed=%v state=%s reason=%s", progressed, record.AutoRepairState, record.AutoRepairReason)
	}
	if len(record.AutoRepairHistory) != 1 || !record.AutoRepairHistory[0].Progress.Comparable || record.AutoRepairHistory[0].Progress.Reduction != 0 {
		t.Fatalf("no-progress history = %#v", record.AutoRepairHistory)
	}
}

func TestAutoRepairContinuesWhenFailureSetShrinks(t *testing.T) {
	flow, runner, verify, record := resultReached(t, fakeRun{exitCode: 0, output: "ok\n"}, fakeRun{exitCode: 1, output: "--- FAIL: TestAlpha (0.01s)\n--- FAIL: TestBeta (0.01s)\n"})
	verify.results = []fakeRun{{exitCode: 0, output: "ok\n"}, {exitCode: 1, output: "--- FAIL: TestAlpha (0.01s)\n--- FAIL: TestBeta (0.01s)\n"}, {exitCode: 1, output: "--- FAIL: TestBeta (0.02s)\n"}}
	runner.respond = fixCalc
	record, progressed := flow.AutoRepairAfterVerify(context.Background(), record)
	if !progressed || record.AutoRepairState != AutoRepairStateRecovered || record.AutoRepairHistory[0].Progress.Reduction != 1 {
		t.Fatalf("progressing repair = progressed=%v state=%s history=%#v", progressed, record.AutoRepairState, record.AutoRepairHistory)
	}
}

func TestAcceptRequiresPerCriterionEvidence(t *testing.T) {
	flow, _, _, record := resultReached(t, fakeRun{exitCode: 0, output: "ok\n"}, fakeRun{exitCode: 0, output: "ok\n"})
	if _, err := flow.AcceptWithResults(record, []AcceptanceResult{{Criterion: record.Plan.Acceptance[0], Status: AcceptancePassed, Evidence: "go test 输出"}}); !errors.Is(err, ErrResultBlocked) || !strings.Contains(err.Error(), "验收记录不完整") {
		t.Fatalf("缺少验收记录应阻断接受：%v", err)
	}
	results := acceptedResults(record.Plan)
	results[1].Status = AcceptancePartial
	if _, err := flow.AcceptWithResults(record, results); !errors.Is(err, ErrResultBlocked) || !strings.Contains(err.Error(), "第 2 条") {
		t.Fatalf("部分通过应阻断接受：%v", err)
	}
	accepted, err := flow.AcceptWithResults(record, acceptedResults(record.Plan))
	if err != nil || accepted.Stage != StageWriteback || len(accepted.AcceptanceResults) != len(record.Plan.Acceptance) {
		t.Fatalf("完整验收证据应允许接受：stage=%s results=%d err=%v", accepted.Stage, len(accepted.AcceptanceResults), err)
	}
}

func TestExecuteNonCompliantOutputFails(t *testing.T) {
	flow, runner, _, record := investigated(t)
	runner.respond = func(int, string, string) (string, error) { return "我改好了。", nil }
	record, err := flow.Approve(context.Background(), record, approvedPlan())
	if err != nil {
		t.Fatal(err)
	}
	mustStage(t, record, StageExecFailed)
	if record.FailedAt != FailedAtExecute || !strings.Contains(record.Error, "输出不合规") {
		t.Errorf("不合规的输出应当算执行失败：%s %s", record.FailedAt, record.Error)
	}
	// 没做整体验证。
	if record.FinalVerify != nil {
		t.Errorf("执行失败后不该做整体验证：%+v", record.FinalVerify)
	}
	// 梳理失败的位置不能用在执行失败上。
	if _, err := flow.Reinvestigate(context.Background(), record, ""); !errors.Is(err, ErrWrongStage) {
		t.Errorf("执行失败时应走重试而不是重查：%v", err)
	}
}

func TestRetryAndLimits(t *testing.T) {
	flow, runner, _, record := investigated(t)
	runner.respond = func(int, string, string) (string, error) { return "", errors.New("CLI 超时") }
	record, err := flow.Approve(context.Background(), record, approvedPlan())
	if err != nil {
		t.Fatal(err)
	}
	mustStage(t, record, StageExecFailed)

	runner.respond = fixCalc
	record, err = flow.Execute(context.Background(), record, "上次超时了")
	if err != nil {
		t.Fatal(err)
	}
	mustStage(t, record, StageResultReview)
	if record.Retries != 1 || record.Attempts != 2 || record.Redos != 0 {
		t.Errorf("重试计数不对：重试 %d 执行 %d 重做 %d", record.Retries, record.Attempts, record.Redos)
	}
	prompt := runner.prompts[2]
	for _, want := range []string{"上一轮没有做完：执行失败：CLI 超时", "先看清现状", "上次超时了", "## 上一轮意见"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("重试提示词里没有 %q", want)
		}
	}
	last := record.Steps[len(record.Steps)-1]
	if last.Name != "execute-retry" || last.Label != "重试" {
		t.Errorf("重试这一步没标出来：%+v", last)
	}
	if last.PatchFile != "steps/03-execute-retry.diff.patch" {
		t.Errorf("重试的补丁文件名不对：%s", last.PatchFile)
	}
}

func TestRetryLimit(t *testing.T) {
	flow, runner, _, record := investigated(t)
	runner.respond = func(int, string, string) (string, error) { return "", errors.New("CLI 超时") }
	record, err := flow.Approve(context.Background(), record, approvedPlan())
	if err != nil {
		t.Fatal(err)
	}
	for round := 0; round < 3; round++ {
		if record, err = flow.Execute(context.Background(), record, ""); err != nil {
			t.Fatalf("第 %d 次重试应当允许：%v", round+1, err)
		}
		mustStage(t, record, StageExecFailed)
	}
	if _, err = flow.Execute(context.Background(), record, ""); !errors.Is(err, ErrLimit) {
		t.Errorf("第四次重试应当拒绝：%v", err)
	}
	if len(runner.calls) != 5 {
		t.Errorf("梳理 1 次 + 执行 4 次 = 5 次调用，实际 %d", len(runner.calls))
	}
	// 重试用完了还能放弃。
	record, err = flow.Abandon(record, "不修了")
	if err != nil {
		t.Errorf("重试用完后应当允许放弃：%v", err)
	}
	mustStage(t, record, StageAbandoned)
}

func TestRedoCarriesPreviousRound(t *testing.T) {
	flow, runner, _, record := resultReached(t, fakeRun{exitCode: 0, output: "ok\n"}, fakeRun{exitCode: 1, output: "FAIL\n"})
	runner.respond = fixCalc
	record, err := flow.Execute(context.Background(), record, "边界情况没处理")
	if err != nil {
		t.Fatal(err)
	}
	mustStage(t, record, StageResultReview)
	if record.Redos != 1 || record.Attempts != 2 || record.Retries != 0 {
		t.Errorf("重做计数不对：重做 %d 执行 %d 重试 %d", record.Redos, record.Attempts, record.Retries)
	}
	prompt := runner.prompts[2]
	for _, want := range []string{"上一轮你已经做了下面这些", "src/calc.go:4 改成 a + b", "边界情况没处理"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("重做提示词里没有 %q", want)
		}
	}
	if last := record.Steps[len(record.Steps)-1]; last.Label != "重做" {
		t.Errorf("重做这一步没标出来：%+v", last)
	}
	// 重做两次后到上限。
	for range 1 {
		if record, err = flow.Execute(context.Background(), record, ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = flow.Execute(context.Background(), record, ""); !errors.Is(err, ErrLimit) {
		t.Errorf("第三次重做应当拒绝：%v", err)
	}
}

func TestProtectedPathsAreRecorded(t *testing.T) {
	flow, runner, _, record := investigated(t)
	flow.ProtectedPaths = []string{"docs/"}
	record.ProtectedPaths = flow.ProtectedPaths
	runner.respond = func(_ int, _, workdir string) (string, error) {
		if err := os.MkdirAll(filepath.Join(workdir, "docs"), 0o755); err != nil {
			return "", err
		}
		if err := os.WriteFile(filepath.Join(workdir, "docs", "guide.md"), []byte("改了文档\n"), 0o644); err != nil {
			return "", err
		}
		return goodOutcome, os.WriteFile(filepath.Join(workdir, "src", "calc.go"), []byte(fixedCalc), 0o644)
	}
	record, err := flow.Approve(context.Background(), record, approvedPlan())
	if err != nil {
		t.Fatal(err)
	}
	mustStage(t, record, StageExecFailed)
	if !strings.Contains(runner.prompts[1], "docs/") {
		t.Error("执行提示词里要写明不允许改动的路径")
	}
	last := record.Steps[len(record.Steps)-1]
	if len(last.Changes) != 2 || len(last.Protected) != 1 || last.Protected[0] != "docs/guide.md" {
		t.Errorf("碰到不允许的路径要记下来：改动 %+v，越界 %+v", last.Changes, last.Protected)
	}
	if _, err := flow.Accept(record); !errors.Is(err, ErrWrongStage) {
		t.Errorf("保护路径违规后不应进入接受：%v", err)
	}
}

func TestPlanCanAddProtectedPaths(t *testing.T) {
	flow, runner, _, record := investigated(t)
	plan := approvedPlan()
	plan.ProtectedPaths = []string{"README.md"}
	runner.respond = func(_ int, _, workdir string) (string, error) {
		if err := os.WriteFile(filepath.Join(workdir, "README.md"), []byte("顺手改了说明\n"), 0o644); err != nil {
			return "", err
		}
		return fixCalc(0, "", workdir)
	}
	record, err := flow.Approve(context.Background(), record, plan)
	if err != nil {
		t.Fatal(err)
	}
	mustStage(t, record, StageExecFailed)
	if !strings.Contains(runner.prompts[1], "不要改这些路径：README.md") {
		t.Error("方案里追加的路径要写进执行提示词")
	}
	last := record.Steps[len(record.Steps)-1]
	if len(last.Protected) != 1 || last.Protected[0] != "README.md" {
		t.Errorf("方案里追加的路径也要机械检查：%+v", last.Protected)
	}
	if !strings.Contains(read(t, flow.Store, record, "plan/approved.md"), "- README.md") {
		t.Error("批准的方案里要写下追加的路径")
	}
}

func TestProtectedHits(t *testing.T) {
	changes := []gitrepo.Change{{Path: "docs/a.md"}, {Path: "DOCS/b/c.md"}, {Path: "docs.md"}, {Path: "src/docs/x.go"}, {Path: "config.yml"}}
	hits := protectedHits(changes, []string{"docs/", "config.yml", "/", ""})
	want := []string{"docs/a.md", "DOCS/b/c.md", "config.yml"}
	if strings.Join(hits, "|") != strings.Join(want, "|") {
		t.Errorf("protectedHits = %v，应为 %v", hits, want)
	}
}

func TestHumanGatesEnforceStage(t *testing.T) {
	flow, _, _, record := investigated(t)
	if _, err := flow.Abandon(record, "先不弄了"); err != nil {
		t.Errorf("方案待确认时应当允许放弃：%v", err)
	}
	record, err := flow.Reject(record, "方案不对")
	if err != nil {
		t.Fatal(err)
	}
	mustStage(t, record, StageRejected)
	if !record.Stage.Finished() || record.Stage.Waiting() || record.Stage.Busy() {
		t.Error("驳回后流程应当结束")
	}
	for name, call := range map[string]func() error{
		"重查": func() error { _, err := flow.Reinvestigate(context.Background(), record, ""); return err },
		"批准": func() error { _, err := flow.Approve(context.Background(), record, approvedPlan()); return err },
		"放弃": func() error { _, err := flow.Abandon(record, ""); return err },
		"接受": func() error { _, err := flow.Accept(record); return err },
	} {
		if err := call(); !errors.Is(err, ErrWrongStage) {
			t.Errorf("流程结束后不该还能%s：%v", name, err)
		}
	}

	flow, runner, _, record := investigated(t)
	record, err = flow.Reinvestigate(context.Background(), record, "影响面漏了调用方")
	if err != nil {
		t.Fatal(err)
	}
	mustStage(t, record, StagePlanReview)
	if record.Investigations != 2 || !strings.Contains(runner.prompts[1], "影响面漏了调用方") {
		t.Errorf("带意见重查不对：%d 次", record.Investigations)
	}
	for range 2 {
		if record, err = flow.Reinvestigate(context.Background(), record, "再来"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = flow.Reinvestigate(context.Background(), record, "再来"); !errors.Is(err, ErrLimit) {
		t.Errorf("第五次梳理应当拒绝：%v", err)
	}
}

func TestWritebackLedger(t *testing.T) {
	flow, _, _, record := resultReached(t, fakeRun{exitCode: 0, output: "ok\n"}, fakeRun{exitCode: 0, output: "ok\n"})
	if _, err := flow.AddWriteback(record, Writeback{Kind: "comment"}); !errors.Is(err, ErrWrongStage) {
		t.Errorf("没接受就记写回应当拒绝：%v", err)
	}
	record.AcceptanceResults = acceptedResults(record.Plan)
	record, err := flow.Accept(record)
	if err != nil {
		t.Fatal(err)
	}
	mustStage(t, record, StageWriteback)
	if !record.Stage.Waiting() {
		t.Error("写回待定是在等人")
	}
	record, err = flow.AddWriteback(record, Writeback{Kind: "comment", Summary: "已写备注"})
	if err != nil {
		t.Fatal(err)
	}
	record, err = flow.AddWriteback(record, Writeback{Kind: "status", Summary: "改为已解决", Err: "没有权限"})
	if err != nil {
		t.Fatal(err)
	}
	if len(record.Writeback) != 2 || record.Writeback[0].At.IsZero() || record.Writeback[1].Err == "" {
		t.Errorf("写回没记全：%+v", record.Writeback)
	}
	record, err = flow.FinishWriteback(record)
	if err != nil {
		t.Fatal(err)
	}
	mustStage(t, record, StageArchived)
	if _, err = flow.FinishWriteback(record); !errors.Is(err, ErrWrongStage) {
		t.Errorf("归档后不该还能归档：%v", err)
	}
}

func TestWritebackRequiresAuditableResult(t *testing.T) {
	flow, _, _, record := resultReached(t, fakeRun{exitCode: 0, output: "ok\n"}, fakeRun{exitCode: 0, output: "ok\n"})
	record.AcceptanceResults = acceptedResults(record.Plan)
	record, err := flow.Accept(record)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := flow.AddWriteback(record, Writeback{Kind: "comment"}); !errors.Is(err, ErrInvalidWriteback) {
		t.Fatalf("empty writeback should be rejected, got %v", err)
	}
	if _, err := flow.AddWriteback(record, Writeback{Kind: "unknown", Summary: "x"}); !errors.Is(err, ErrInvalidWriteback) {
		t.Fatalf("unknown writeback kind should be rejected, got %v", err)
	}
	if _, err := flow.FinishWriteback(record); !errors.Is(err, ErrInvalidWriteback) {
		t.Fatalf("empty writeback ledger should not archive, got %v", err)
	}
}

// interrupted 模拟程序退出时还在执行的一条记录：只留下 Pending（起点快照）
// 和阶段，结束快照与差异都没来得及算。
func interrupted(t *testing.T) (*Flow, *fakeVerify, Record, string) {
	t.Helper()
	flow, _, verify, record := investigated(t)
	record.Plan, record.PlanApprovedAt = approvedPlan(), time.Now()
	before, err := flow.Repo.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	prompt := ExecutePrompt(flow.facts(record), record.Plan, "")
	step := flow.beginStep(record, "execute", "执行", prompt, before)
	record.Pending, record.Stage = &step, StageExecuting
	if err := flow.Store.Save(&record); err != nil {
		t.Fatal(err)
	}
	// CLI 改到一半程序退出了。
	writeFile(t, flow.Repo.Dir, "src/calc.go", fixedCalc)
	return flow, verify, record, prompt
}

func TestRecoverInterruptedExecution(t *testing.T) {
	flow, _, record, prompt := interrupted(t)
	record = flow.Recover(context.Background(), record)
	mustStage(t, record, StageExecFailed)
	if record.FailedAt != FailedAtExecute || record.Pending != nil || record.Attempts != 1 {
		t.Errorf("中断的执行应当算作失败的一次执行：%s %+v", record.FailedAt, record.Pending)
	}
	step, ok := record.LastStep()
	if !ok || step.Name != "execute" || len(step.Changes) != 1 || step.Changes[0].Path != "src/calc.go" || step.Err == "" {
		t.Fatalf("中断前后的差异要照样算出来：%+v", step)
	}
	if patch := read(t, flow.Store, record, step.PatchFile); !strings.Contains(patch, "+\treturn a + b") {
		t.Errorf("中断那一步的补丁没存盘：%s", step.PatchFile)
	}
	if !strings.Contains(read(t, flow.Store, record, "steps/02-execute.prompt.md"), prompt[:20]) {
		t.Error("中断那一步的提示词应当在开跑前就存好")
	}
	// 已经收尾的记录再收一次不变。
	again := flow.Recover(context.Background(), record)
	if again.Stage != StageExecFailed || len(again.Steps) != 2 {
		t.Errorf("不在进行中的流程不应被改动：%+v", again.Stage)
	}
	if idle := flow.Recover(context.Background(), Record{Stage: StagePlanReview}); idle.Stage != StagePlanReview {
		t.Errorf("等待中的流程原样返回：%+v", idle)
	}
}

func TestRecoverInterruptedInvestigation(t *testing.T) {
	repo := newRepo(t)
	flow := newFlow(t, repo, &fakeRunner{}, nil)
	before, err := repo.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	step := flow.beginStep(Record{}, "investigate", "梳理", "提示词", before)
	record := Record{ID: "20261206-100000", ItemKey: "bug:1", ItemType: "bug", ItemID: "1", Stage: StageInvestigating, Pending: &step}
	mustSave(t, flow, &record)
	writeFile(t, repo.Dir, "src/extra.go", "package calc\n")
	record = flow.Recover(context.Background(), record)
	mustStage(t, record, StageExecFailed)
	if record.FailedAt != FailedAtInvestigate || record.Investigations != 1 || !record.ReadOnlyViolated {
		t.Errorf("中断的梳理应当算作失败的一次梳理，并标出只读被违反：%s %d %v", record.FailedAt, record.Investigations, record.ReadOnlyViolated)
	}
}

func TestRecoverInterruptedVerify(t *testing.T) {
	// 整体验证没跑完：只补验证，不再执行一遍。
	flow, runner, verify, record := investigated(t)
	record.Plan, record.PlanApprovedAt = approvedPlan(), time.Now()
	record.Stage = StageVerifying
	writeFile(t, flow.Repo.Dir, "src/calc.go", fixedCalc)
	record = flow.Recover(context.Background(), record)
	mustStage(t, record, StageExecFailed)
	if record.FailedAt != FailedAtVerify {
		t.Fatalf("应当记成验证没跑完：%s", record.FailedAt)
	}
	var err error
	record, err = flow.Execute(context.Background(), record, "")
	if err != nil {
		t.Fatal(err)
	}
	mustStage(t, record, StageResultReview)
	if len(runner.calls) != 1 || len(verify.calls) != 1 || record.Retries != 0 || record.FinalVerify == nil || !record.FinalVerify.OK {
		t.Errorf("补验证不该再调 CLI，也不算重试：CLI %d 次，验证 %d 次，重试 %d", len(runner.calls), len(verify.calls), record.Retries)
	}

	// 基线验证没跑完：回到「基线失败」让人定。
	flow, _, _, record = investigated(t)
	record.Stage = StageBaseline
	record = flow.Recover(context.Background(), record)
	mustStage(t, record, StageBaselineFailed)
	if !strings.Contains(record.Error, "基线验证没有跑完") {
		t.Errorf("说明不对：%s", record.Error)
	}
}

func mustSave(t *testing.T, flow *Flow, record *Record) {
	t.Helper()
	if err := flow.Store.Save(record); err != nil {
		t.Fatal(err)
	}
}

func TestOnUpdateSeesEveryTransition(t *testing.T) {
	repo := newRepo(t)
	runner := &fakeRunner{}
	runner.respond = func(int, string, string) (string, error) { return goodReport, nil }
	flow := newFlow(t, repo, runner, nil)
	var stages []string
	flow.OnUpdate = func(record Record) { stages = append(stages, string(record.Stage)) }
	if _, err := flow.Start(context.Background(), bug()); err != nil {
		t.Fatal(err)
	}
	// 发起、记下起点、开始梳理、方案就绪；每次保存界面都收到一次。
	if got := strings.Join(stages, ","); got != "investigating,investigating,investigating,plan_review" {
		t.Errorf("界面收到的阶段变化不对：%s", got)
	}
}

func TestStartSavesItemFactsAndAttachments(t *testing.T) {
	repo := newRepo(t)
	runner := &fakeRunner{}
	runner.respond = func(int, string, string) (string, error) { return goodReport, nil }
	flow := newFlow(t, repo, runner, nil)
	var attachmentDir string
	flow.FetchAttachments = func(dir string) ([]Attachment, error) {
		attachmentDir = dir
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
		path := filepath.Join(dir, "01-screenshot.png")
		return []Attachment{{Name: "截图.png", Path: path}}, os.WriteFile(path, []byte("png"), 0o644)
	}
	record, err := flow.Start(context.Background(), bug())
	if err != nil {
		t.Fatal(err)
	}
	mustStage(t, record, StagePlanReview)
	if !strings.HasSuffix(attachmentDir, "attachments") {
		t.Errorf("附件应当下到记录目录下：%s", attachmentDir)
	}
	if !strings.Contains(runner.prompts[0], "截图.png") {
		t.Error("提示词里要列出附件")
	}
	// 之后每一步都从记录目录读回发起时的事项数据。
	reloaded := &Flow{Store: flow.Store}
	if err := reloaded.LoadFacts(record); err != nil {
		t.Fatal(err)
	}
	if reloaded.Item.Key() != "bug:312151" || reloaded.Detail.Main != "正文" || len(reloaded.Attachments) != 1 || reloaded.Attachments[0].Path == "" {
		t.Errorf("事项数据没存全：%+v %+v %+v", reloaded.Item, reloaded.Detail, reloaded.Attachments)
	}
	for rel, want := range map[string]string{
		"item.md":       "截图.png",
		"baseline.json": `"commit"`,
	} {
		if !strings.Contains(read(t, flow.Store, record, rel), want) {
			t.Errorf("%s 里没有 %s", rel, want)
		}
	}
	if err := (&Flow{Store: flow.Store}).LoadFacts(sampleRecord("20261206-090000", time.Now())); err == nil {
		t.Error("没有事项数据时应当报错")
	}
	// 附件下载失败不影响流程。
	flow.FetchAttachments = func(string) ([]Attachment, error) { return nil, errors.New("下载失败") }
	if record, err = flow.Start(context.Background(), bug()); err != nil {
		t.Fatal(err)
	}
	mustStage(t, record, StagePlanReview)
	events, _ := flow.Store.Timeline(record)
	found := false
	for _, event := range events {
		if event.Event == "attachment-error" {
			found = true
		}
	}
	if !found {
		t.Error("附件下载失败要记进时间线")
	}
}

func TestStartIDsDoNotCollide(t *testing.T) {
	repo := newRepo(t)
	runner := &fakeRunner{}
	runner.respond = func(int, string, string) (string, error) { return goodReport, nil }
	flow := newFlow(t, repo, runner, nil)
	flow.Now = func() time.Time { return time.Date(2026, 12, 6, 10, 0, 0, 0, time.Local) }
	first, err := flow.Start(context.Background(), bug())
	if err != nil {
		t.Fatal(err)
	}
	second, err := flow.Start(context.Background(), bug())
	if err != nil {
		t.Fatal(err)
	}
	if first.ID != "20261206-100000" || second.ID != "20261206-100000-2" || first.Key() == second.Key() {
		t.Fatalf("同一秒里的两条流程编号撞了：%s %s", first.ID, second.ID)
	}
	records, _ := flow.Store.List()
	if len(records) != 2 {
		t.Fatalf("两条记录都应当留着，实际 %d 条", len(records))
	}
}

func TestExecuteRecordsCommitViolations(t *testing.T) {
	flow, runner, _, record := investigated(t)
	runner.respond = func(_ int, _, workdir string) (string, error) {
		// CLI 不听约束：改完还提交了。
		if _, err := fixCalc(0, "", workdir); err != nil {
			return "", err
		}
		gitAt(t, workdir, "add", "-A")
		gitAt(t, workdir, "commit", "-qm", "CLI 自己提交的")
		return goodOutcome, nil
	}
	record, err := flow.Approve(context.Background(), record, approvedPlan())
	if err != nil {
		t.Fatal(err)
	}
	mustStage(t, record, StageExecFailed)
	last := record.Steps[len(record.Steps)-1]
	if len(last.Violations) != 1 || !strings.Contains(last.Violations[0], "提交变了") {
		t.Errorf("提交被改了要记下来：%v", last.Violations)
	}
	if !strings.Contains(record.Error, "违反了仓库约束") {
		t.Errorf("提交违规应阻断执行：%s", record.Error)
	}
}
