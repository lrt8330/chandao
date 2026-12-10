package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"chandao/zentaotray/internal/application"
	"chandao/zentaotray/internal/domain"
	"chandao/zentaotray/internal/infrastructure/agentcli"
	"chandao/zentaotray/internal/infrastructure/agentflow"
	"chandao/zentaotray/internal/infrastructure/gitrepo"
	"chandao/zentaotray/internal/infrastructure/storage"
	"chandao/zentaotray/internal/ui"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// flowGateway 在 fixedGateway 之上记下写备注与下载附件。
type flowGateway struct {
	fixedGateway
	comments       []string
	downloads      []string
	commentBlock   chan struct{}
	commentStarted chan struct{}
}

func (g *flowGateway) AddComment(ctx context.Context, _ domain.ItemType, id, comment string) error {
	g.comments = append(g.comments, id+":"+comment)
	if g.commentStarted != nil {
		select {
		case g.commentStarted <- struct{}{}:
		default:
		}
	}
	if g.commentBlock != nil {
		select {
		case <-g.commentBlock:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func (g *flowGateway) DownloadAttachment(_ context.Context, rawURL string, _ int64) ([]byte, error) {
	g.downloads = append(g.downloads, rawURL)
	return []byte("png"), nil
}

// cliLine 是 scriptedCLI 对第 n 次调用的安排。
type cliLine struct {
	output string
	edit   func(workdir string) error
	err    error
}

// scriptedCLI 顶替 CLI：按调用顺序给出输出，并记下每次是不是只读、提示词
// 是什么。
type scriptedCLI struct {
	calls   []agentcli.Options
	prompts []string
	script  []cliLine
}

func (c *scriptedCLI) Run(_ context.Context, _ agentcli.Spec, opts agentcli.Options, prompt, workdir string) (agentcli.Result, error) {
	index := len(c.calls)
	c.calls = append(c.calls, opts)
	c.prompts = append(c.prompts, prompt)
	var line cliLine
	if index < len(c.script) {
		line = c.script[index]
	}
	if line.edit != nil {
		if err := line.edit(workdir); err != nil {
			return agentcli.Result{}, err
		}
	}
	return agentcli.Result{Command: "fake-cli --run", Stdout: line.output, ExitCode: 0}, line.err
}

// verifyRecorder 顶替验证命令。
type verifyRecorder struct {
	calls []string
	fail  bool
}

func (v *verifyRecorder) run(_ context.Context, _, command string, _ int64) (agentflow.RunResult, error) {
	v.calls = append(v.calls, command)
	if v.fail {
		return agentflow.RunResult{ExitCode: 1, Output: "FAIL\tdemo\n"}, nil
	}
	return agentflow.RunResult{ExitCode: 0, Output: "ok\n"}, nil
}

// flowFixture 是一个配好处理流程的运行时：项目目录里有处理配置，指向一个
// 临时 git 仓库。
type flowFixture struct {
	app     *nsgotest.App
	runtime *workbenchRuntime
	data    *core.Signal[ui.WorkbenchData]
	gateway *flowGateway
	cli     *scriptedCLI
	verify  *verifyRecorder
	// root 是项目根路径，repo 是代码目录。
	root, repo string
}

const (
	flowProject     = "演示项目"
	flowCalcContent = "package calc\n\nfunc Add(a, b int) int {\n\treturn a - b\n}\n\n// 7\n// 8\n// 9\n// 10\n// 11\n// 12\n// 13\n"
	// flowReport 是九个小节齐全的梳理报告。
	flowReport = "## 问题\n\n期望 Add(1, 2) 得 3，实际得到 -1。\n\n" +
		"## 现状\n\n根因（确定）：加减号写反了。\n\n- src/calc.go:4 返回 a - b。\n\n" +
		"## 影响面\n\n- 调用 Add 的地方。\n\n" +
		"## 验证思路\n\n加一个测试。\n\n" +
		"## 方案\n\n推荐：把 a - b 改成 a + b。\n\n" +
		"## 验收标准\n\n- go test ./... 通过\n\n" +
		"## 假设\n\n- 无\n\n" +
		"## 需要你确认\n\n- 无\n\n" +
		"## 范围外\n\n- 无\n"
	// flowOutcome 是结尾四小节齐全的执行输出。
	flowOutcome = "改完了。\n\n## 已完成\n- src/calc.go:4 改成 a + b\n\n## 验证结果\n- go test ./... 通过\n\n## 偏离方案\n- 无\n\n## 需要你决定\n- 无\n"
)

func gitFor(t *testing.T, dir string, args ...string) {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = dir
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// flowTestRepo 建一个带一次提交的临时仓库：src/calc.go 里有一个写错的加法。
func flowTestRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("本机没有 git")
	}
	dir := t.TempDir()
	gitFor(t, dir, "init", "-q")
	gitFor(t, dir, "config", "user.email", "test@example.invalid")
	gitFor(t, dir, "config", "user.name", "test")
	gitFor(t, dir, "config", "commit.gpgsign", "false")
	gitFor(t, dir, "config", "core.autocrlf", "false")
	if err := os.MkdirAll(filepath.Join(dir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "src", "calc.go"), []byte(flowCalcContent), 0o644); err != nil {
		t.Fatal(err)
	}
	gitFor(t, dir, "add", "-A")
	gitFor(t, dir, "commit", "-qm", "base")
	return dir
}

func newFlowFixture(t *testing.T) *flowFixture {
	t.Helper()
	root := t.TempDir()
	repo := flowTestRepo(t)
	exe := filepath.Join(t.TempDir(), "fake-cli.exe")
	if err := os.WriteFile(exe, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFlowConfig(t, root, `{"repo": `+jsonString(repo)+`, "verify": "go test ./..."}`)
	app, runtime, data, _ := startBaseURLRuntime(t, ui.WorkbenchData{
		BaseURL: "http://zentao.example/biz/", Account: "alice", Connected: true, Items: testRuntimeItems(),
		PollSeconds: 90, PopupSeconds: 12, NotificationsEnabled: false,
		CLI:   application.CLISettings{Enabled: true, Client: "zcode", ExePath: exe},
		Agent: application.AgentSettings{ProjectsDir: root},
	}, t.TempDir())
	fx := &flowFixture{app: app, runtime: runtime, data: data, gateway: &flowGateway{}, cli: &scriptedCLI{}, verify: &verifyRecorder{}, root: root, repo: repo}
	detail := domain.ItemDetail{Main: "正文：一点加号就错了", Attachments: []domain.DetailAttachment{{Name: "截图.png", URL: "http://zentao.example/file-1.png"}}}
	app.Post(func() {
		controller, err := application.NewController(context.Background(), fx.gateway, storage.FileSnapshotStore{Path: filepath.Join(t.TempDir(), "state.json")}, silentNotifier{})
		if err != nil {
			t.Errorf("NewController: %v", err)
			return
		}
		runtime.session = &accountSession{account: "alice", gateway: fx.gateway, controller: controller}
		runtime.flowCli = fx.cli
		runtime.flowVerifyCommand = fx.verify.run
		runtime.flowFetchDetail = func(domain.Item) (domain.ItemDetail, error) { return detail, nil }
	})
	return fx
}

func jsonString(value string) string {
	data, _ := json.Marshal(value)
	return string(data)
}

func writeFlowConfig(t *testing.T, root, body string) string {
	t.Helper()
	dir := filepath.Join(root, flowProject)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, agentflow.ConfigFileName)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func flowBug() domain.Item {
	return domain.Item{ID: "312130", Type: domain.ItemBug, Title: "加法算成了减法", Project: flowProject, Status: "active", URL: "http://zentao.example/bug-view-312130.html"}
}

// messageLog 收集 done 交回的说明。done 在界面线程上交回，而界面线程靠
// WaitUntil 驱动，所以等的时候不能干等。
type messageLog struct {
	app      *nsgotest.App
	received chan string
	values   []string
}

func newMessageLog(app *nsgotest.App) *messageLog {
	return &messageLog{app: app, received: make(chan string, 16)}
}

func (l *messageLog) done(message string) { l.received <- message }

func (l *messageLog) wait(t *testing.T, count int) {
	t.Helper()
	l.app.WaitUntil(30*time.Second, func() bool {
		for {
			select {
			case message := <-l.received:
				l.values = append(l.values, message)
				continue
			default:
			}
			break
		}
		return len(l.values) >= count
	})
	if len(l.values) < count {
		t.Fatalf("done was called %d times, want %d: %v", len(l.values), count, l.values)
	}
}

// ui 在界面线程上跑一段代码并等它跑完：信号只能在界面线程上写，测试协程
// 要读界面上的东西也得等它落地。界面线程靠 WaitUntil 驱动。
func (fx *flowFixture) ui(t *testing.T, run func()) {
	t.Helper()
	var done atomic.Bool
	fx.app.Post(func() {
		run()
		done.Store(true)
	})
	fx.app.WaitUntil(30*time.Second, done.Load)
}

// waitFlow 等界面上的某条流程满足条件，并把它交回来。
func (fx *flowFixture) waitFlow(t *testing.T, key string, ready func(agentflow.Record) bool) agentflow.Record {
	t.Helper()
	var record agentflow.Record
	fx.app.WaitUntil(30*time.Second, func() bool {
		for _, current := range fx.data.Get().Flows {
			if current.Key() == key && ready(current) {
				record = current
				return true
			}
		}
		return false
	})
	if record.Key() != key {
		t.Fatalf("flow %s did not reach the expected state", key)
	}
	return record
}

func (fx *flowFixture) startFlow(t *testing.T, item domain.Item) agentflow.Record {
	t.Helper()
	messages := newMessageLog(fx.app)
	fx.app.Post(func() { fx.runtime.startFlow(item, messages.done) })
	messages.wait(t, 1)
	if messages.values[0] != "" {
		t.Fatalf("startFlow = %q, want success", messages.values[0])
	}
	if len(fx.data.Get().Flows) != 1 {
		t.Fatalf("flows = %+v", fx.data.Get().Flows)
	}
	record := fx.data.Get().Flows[0]
	fx.waitFlow(t, record.Key(), func(current agentflow.Record) bool { return !current.Stage.Busy() })
	return record
}

// 发起：前置检查通过后读详情、下附件，CLI 以只读方式梳理，停在方案待确认；
// 代码目录没有被碰。
func TestStartFlowInvestigatesAndWaitsForApproval(t *testing.T) {
	fx := newFlowFixture(t)
	fx.cli.script = []cliLine{{output: flowReport}}
	item := flowBug()

	record := fx.startFlow(t, item)

	if record.Stage != agentflow.StagePlanReview || record.Investigations != 1 || record.ReadOnlyViolated {
		t.Fatalf("stage = %s（%s） investigations = %d readonly-violated = %v", record.Stage, record.Error, record.Investigations, record.ReadOnlyViolated)
	}
	if len(fx.cli.calls) != 1 || !fx.cli.calls[0].ReadOnly {
		t.Fatalf("investigation must be one read-only CLI call: %+v", fx.cli.calls)
	}
	for _, want := range []string{item.Title, "正文：一点加号就错了", "截图.png", "go test ./...", flowProject} {
		if !strings.Contains(fx.cli.prompts[0], want) {
			t.Errorf("investigation prompt lacks %q", want)
		}
	}
	if len(fx.gateway.downloads) != 1 || fx.gateway.downloads[0] != "http://zentao.example/file-1.png" {
		t.Errorf("attachments downloaded = %v", fx.gateway.downloads)
	}
	if record.Repo != fx.repo || record.VerifyCommand != "go test ./..." || record.Branch == "" || record.BaseCommit == "" {
		t.Errorf("baseline not recorded: %+v", record)
	}
	for _, rel := range []string{"item.json", "item.md", "baseline.json", "plan/draft.md", "steps/01-investigate.prompt.md", "timeline.jsonl"} {
		if _, err := os.Stat(filepath.Join(record.Dir, filepath.FromSlash(rel))); err != nil {
			t.Errorf("%s is missing from the record dir: %v", rel, err)
		}
	}
	if out := gitStatus(t, fx.repo); out != "" {
		t.Errorf("the investigation touched the working tree: %q", out)
	}
	if fx.runtime.flows.busy() {
		t.Error("the single slot is still held after the investigation")
	}
	if len(fx.verify.calls) != 0 {
		t.Errorf("verification ran before approval: %v", fx.verify.calls)
	}
}

func gitStatus(t *testing.T, dir string) string {
	t.Helper()
	command := exec.Command("git", "status", "--porcelain")
	command.Dir = dir
	out, _ := command.CombinedOutput()
	return string(out)
}

// 选的是 WorkBuddy 而命令行没装：除了说找不到，还要带上怎么装、怎么登录；
// 两个版本各自提自己那个环境变量（登录也要带着它去，否则会登错版本）。
func TestFlowPreflightExplainsWorkBuddySetup(t *testing.T) {
	editions := map[string]string{"workbuddy": "internal", "workbuddy-ai": "external"}
	for name, client := range map[string]string{"国内版": "workbuddy", "国际版": "workbuddy-ai"} {
		fx := newFlowFixture(t)
		var message string
		fx.ui(t, func() {
			fx.data.Update(func(data ui.WorkbenchData) ui.WorkbenchData {
				data.CLI.Client, data.CLI.ExePath = client, filepath.Join(fx.root, "nope", "codebuddy.exe")
				return data
			})
			_, _, message = fx.runtime.flowPreflight(flowBug())
		})
		for _, want := range []string{"找不到 CLI 可执行文件", "npm install -g @tencent-ai/codebuddy-code", "/login"} {
			if !strings.Contains(message, want) {
				t.Errorf("%s：preflight message = %q，应包含 %q", name, message, want)
			}
		}
		other := "external"
		if editions[client] == "external" {
			other = "internal"
		}
		if want := "CODEBUDDY_INTERNET_ENVIRONMENT=" + editions[client]; !strings.Contains(message, want) {
			t.Errorf("%s：preflight message = %q，应包含 %q", name, message, want)
		}
		if strings.Contains(message, "CODEBUDDY_INTERNET_ENVIRONMENT="+other) {
			t.Errorf("%s：preflight message = %q，不该提另一个版本的变量值 %s", name, message, other)
		}
	}
}

// 前置检查不过时说明怎么补，并且不留记录、不调 CLI。
func TestFlowPreflightExplainsWhatIsMissing(t *testing.T) {
	cases := []struct {
		name    string
		arrange func(t *testing.T, fx *flowFixture, item *domain.Item)
		want    string
	}{
		{name: "配置齐全", want: ""},
		{name: "处理流程没打开", arrange: func(_ *testing.T, fx *flowFixture, _ *domain.Item) {
			fx.data.Update(func(data ui.WorkbenchData) ui.WorkbenchData { data.CLI.Enabled = false; return data })
		}, want: "请先在设置里打开「处理流程」的开关"},
		{name: "没选 CLI", arrange: func(_ *testing.T, fx *flowFixture, _ *domain.Item) {
			fx.data.Update(func(data ui.WorkbenchData) ui.WorkbenchData { data.CLI.Client = "cursor"; return data })
		}, want: "请先在设置里选择 CLI"},
		{name: "找不到可执行文件", arrange: func(_ *testing.T, fx *flowFixture, _ *domain.Item) {
			fx.data.Update(func(data ui.WorkbenchData) ui.WorkbenchData {
				data.CLI.ExePath = filepath.Join(fx.root, "nope", "cli.exe")
				return data
			})
		}, want: "找不到 CLI 可执行文件"},
		{name: "事项已完结", arrange: func(_ *testing.T, _ *flowFixture, item *domain.Item) { item.Status = "closed" }, want: "已经完结"},
		{name: "禅道待办", arrange: func(_ *testing.T, _ *flowFixture, item *domain.Item) { item.Type = domain.ItemTodo }, want: "只有 Bug、任务和需求能生成方案"},
		{name: "读不到项目名", arrange: func(_ *testing.T, _ *flowFixture, item *domain.Item) { item.Project = "" }, want: "读不到项目名"},
		{name: "没有项目目录", arrange: func(_ *testing.T, _ *flowFixture, item *domain.Item) { item.Project = "没有的项目" }, want: "找不到项目「没有的项目」的目录"},
		{name: "处理配置缺验证命令", arrange: func(t *testing.T, fx *flowFixture, _ *domain.Item) {
			writeFlowConfig(t, fx.root, `{"repo": `+jsonString(fx.repo)+`}`)
		}, want: "还不能处理：处理配置里没有填验证命令"},
		{name: "代码目录不是 git 仓库", arrange: func(t *testing.T, fx *flowFixture, _ *domain.Item) {
			writeFlowConfig(t, fx.root, `{"repo": `+jsonString(t.TempDir())+`, "verify": "go test ./..."}`)
		}, want: "代码目录不可用"},
		{name: "同一事项已有流程", arrange: func(_ *testing.T, fx *flowFixture, item *domain.Item) {
			fx.runtime.flows.put(agentflow.Record{ID: "20261206-090000", ItemKey: item.Key(), ItemType: string(item.Type), ItemID: item.ID, Stage: agentflow.StagePlanReview})
		}, want: "已经有一条处理流程（方案待确认）"},
		{name: "同一代码目录已有流程", arrange: func(_ *testing.T, fx *flowFixture, item *domain.Item) {
			fx.runtime.flows.put(agentflow.Record{ID: "20261206-090000", ItemKey: "bug:1", ItemType: "bug", ItemID: "1", Repo: fx.repo, Stage: agentflow.StagePlanReview})
			item.ID = "312131"
		}, want: "代码目录上已有一条处理流程"},
		{name: "已结束的流程不占着", arrange: func(_ *testing.T, fx *flowFixture, item *domain.Item) {
			fx.runtime.flows.put(agentflow.Record{ID: "20261206-090000", ItemKey: item.Key(), ItemType: string(item.Type), ItemID: item.ID, Repo: fx.repo, Stage: agentflow.StageArchived})
		}, want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := newFlowFixture(t)
			item := flowBug()
			var message string
			// 改设置、登记记录都要在界面线程上做。
			fx.ui(t, func() {
				if tc.arrange != nil {
					tc.arrange(t, fx, &item)
				}
				_, _, message = fx.runtime.flowPreflight(item)
			})
			if !strings.Contains(message, tc.want) || (message == "") != (tc.want == "") {
				t.Fatalf("preflight message = %q, want it to contain %q", message, tc.want)
			}
			if len(fx.cli.calls) != 0 {
				t.Fatalf("a refused start must not call the CLI: %d calls", len(fx.cli.calls))
			}
			fx.ui(t, func() {
				if len(fx.data.Get().Flows) != 0 {
					t.Errorf("a refused start left a record: %+v", fx.data.Get().Flows)
				}
			})
		})
	}
}

// 批准之后才动代码：基线验证、执行、整体验证都由工具跑，结果回来等人；
// 写回逐项由人触发并记账，最后归档。
func TestFlowRunsAfterApprovalAndWritesBackByHand(t *testing.T) {
	fx := newFlowFixture(t)
	fx.cli.script = []cliLine{{output: flowReport}, {output: flowOutcome, edit: func(workdir string) error {
		return os.WriteFile(filepath.Join(workdir, "src", "calc.go"), []byte(strings.Replace(flowCalcContent, "a - b", "a + b", 1)), 0o644)
	}}}
	item := flowBug()
	record := fx.startFlow(t, item)
	key := record.Key()
	messages := newMessageLog(fx.app)

	fx.app.Post(func() {
		fx.runtime.approveFlow(key, agentflow.Plan{Text: "把 a - b 改成 a + b。", Acceptance: []string{"go test ./... 通过"}}, messages.done)
	})
	messages.wait(t, 1)
	if messages.values[0] != "" {
		t.Fatalf("approveFlow = %q", messages.values[0])
	}
	record = fx.waitFlow(t, key, func(current agentflow.Record) bool { return current.Stage == agentflow.StageResultReview })

	if len(fx.cli.calls) != 2 || fx.cli.calls[1].ReadOnly {
		t.Errorf("execution must be a second, writable CLI call: %+v", fx.cli.calls)
	}
	for _, want := range []string{"把 a - b 改成 a + b。", "- go test ./... 通过", "不要提交"} {
		if !strings.Contains(fx.cli.prompts[1], want) {
			t.Errorf("execution prompt lacks %q", want)
		}
	}
	if strings.Join(fx.verify.calls, "|") != "go test ./...|go test ./..." {
		t.Errorf("verification calls = %v, want baseline then final", fx.verify.calls)
	}
	if record.Attempts != 1 || record.FinalVerify == nil || !record.FinalVerify.OK || record.Error != "" {
		t.Errorf("result not recorded: %+v %+v", record.FinalVerify, record.Error)
	}
	if len(record.Steps) != 2 || len(record.Steps[1].Changes) != 1 || record.Steps[1].Changes[0].Path != "src/calc.go" {
		t.Errorf("execution changes not recorded: %+v", record.Steps)
	}
	// 接受之前不会自己往写回走。
	if record.Stage != agentflow.StageResultReview || len(fx.gateway.comments) != 0 {
		t.Fatalf("flow advanced or wrote back on its own: %s %v", record.Stage, fx.gateway.comments)
	}

	fx.app.Post(func() {
		fx.runtime.acceptFlowWithResults(key, []agentflow.AcceptanceResult{{Criterion: "go test ./... 通过", Status: agentflow.AcceptancePassed, Evidence: "go test 输出 ok"}}, messages.done)
	})
	messages.wait(t, 2)
	fx.waitFlow(t, key, func(current agentflow.Record) bool { return current.Stage == agentflow.StageWriteback })
	if len(fx.gateway.comments) != 0 {
		t.Fatal("accepting the result must not write to ZenTao")
	}

	fx.app.Post(func() { fx.runtime.commentFlow(key, "已修：加减号写反了，已人工确认", messages.done) })
	messages.wait(t, 3)
	if messages.values[2] != "" {
		t.Fatalf("commentFlow = %q", messages.values[2])
	}
	record = fx.waitFlow(t, key, func(current agentflow.Record) bool { return len(current.Writeback) == 1 })
	if strings.Join(fx.gateway.comments, "|") != "312130:已修：加减号写反了，已人工确认" {
		t.Errorf("comments sent to ZenTao = %v", fx.gateway.comments)
	}
	if record.Writeback[0].Err != "" || record.Writeback[0].Kind != agentflow.WritebackComment {
		t.Errorf("write-back not recorded: %+v", record.Writeback)
	}
	// A second click after the external write has completed must not send a
	// duplicate comment; the local attempt reservation is deliberately
	// conservative because the remote request and local ledger are not atomic.
	fx.app.Post(func() { fx.runtime.commentFlow(key, "重复点击", messages.done) })
	messages.wait(t, 4)
	if messages.values[3] == "" || !strings.Contains(messages.values[3], "已经发起过") {
		t.Fatalf("duplicate comment result = %q", messages.values[3])
	}
	if len(fx.gateway.comments) != 1 {
		t.Fatalf("duplicate comment was sent to ZenTao: %v", fx.gateway.comments)
	}
	var ledger []agentflow.Writeback
	if data, err := os.ReadFile(filepath.Join(record.Dir, "writeback.json")); err != nil || json.Unmarshal(data, &ledger) != nil || len(ledger) != 1 {
		t.Errorf("writeback.json = %v %v", ledger, err)
	}

	// 人在详情页改了状态：记到同一条流程里。
	fx.app.Post(func() {
		fx.runtime.noteItemWriteback(item, agentflow.Writeback{Kind: agentflow.WritebackStatus, Summary: "已执行：解决"})
	})
	record = fx.waitFlow(t, key, func(current agentflow.Record) bool { return len(current.Writeback) == 2 })
	if record.Writeback[1].Summary != "已执行：解决" {
		t.Errorf("status write-back not recorded: %+v", record.Writeback)
	}

	fx.app.Post(func() { fx.runtime.finishFlow(key, messages.done) })
	messages.wait(t, 4)
	record = fx.waitFlow(t, key, func(current agentflow.Record) bool { return current.Stage == agentflow.StageArchived })
	if !record.Stage.Finished() || len(fx.gateway.comments) != 1 {
		t.Fatalf("archiving wrote something extra: %s %v", record.Stage, fx.gateway.comments)
	}
}

// 项目约定在后面的步骤里也要带：批准后的执行是另一个入口组装的流程对象，
// 那里同样要读到项目说明和业务文档的索引。只读梳理把附件目录和 业务/ 交给
// CLI；执行调用不用交。
func TestFlowCarriesProjectNotesInLaterSteps(t *testing.T) {
	fx := newFlowFixture(t)
	projectDir := filepath.Join(fx.root, flowProject)
	docsDir := filepath.Join(projectDir, agentflow.DocsDirName)
	if err := os.MkdirAll(docsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{
		filepath.Join(projectDir, "项目说明.md"): "改 src/calc.go 之前先读业务文档。",
		filepath.Join(docsDir, "计算.md"):      "# 计算\n\n> 改 Add 时读\n",
	} {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fx.cli.script = []cliLine{{output: flowReport}, {output: flowOutcome, edit: func(workdir string) error {
		return os.WriteFile(filepath.Join(workdir, "src", "calc.go"), []byte(strings.Replace(flowCalcContent, "a - b", "a + b", 1)), 0o644)
	}}}
	check := func(name, prompt string) {
		t.Helper()
		for _, want := range []string{"## 项目约定", "改 src/calc.go 之前先读业务文档。", "### 业务文档（按需阅读）", "- 计算：" + filepath.Join(docsDir, "计算.md") + "（改 Add 时读）"} {
			if !strings.Contains(prompt, want) {
				t.Errorf("%s提示词里没有 %q", name, want)
			}
		}
	}

	record := fx.startFlow(t, flowBug())
	key := record.Key()
	if readable := filepath.Join(record.Dir, "attachments") + "|" + docsDir; strings.Join(fx.cli.calls[0].ExtraReadDirs, "|") != readable {
		t.Errorf("只读梳理可读的目录 = %v，应为 %q", fx.cli.calls[0].ExtraReadDirs, readable)
	}
	check("梳理", fx.cli.prompts[0])

	messages := newMessageLog(fx.app)
	fx.app.Post(func() {
		fx.runtime.approveFlow(key, agentflow.Plan{Text: "把 a - b 改成 a + b。", Acceptance: []string{"go test ./... 通过"}}, messages.done)
	})
	messages.wait(t, 1)
	if messages.values[0] != "" {
		t.Fatalf("approveFlow = %q", messages.values[0])
	}
	fx.waitFlow(t, key, func(current agentflow.Record) bool { return current.Stage == agentflow.StageResultReview })
	if len(fx.cli.calls) != 2 || len(fx.cli.calls[1].ExtraReadDirs) != 0 {
		t.Fatalf("执行调用不该带额外目录：%+v", fx.cli.calls)
	}
	check("执行", fx.cli.prompts[1])
}

// 流程不在「写回待定」时，详情页的写操作不记账；备注为空、禅道只读时不发。
func TestFlowWritebackGuards(t *testing.T) {
	fx := newFlowFixture(t)
	fx.cli.script = []cliLine{{output: flowReport}}
	item := flowBug()
	record := fx.startFlow(t, item)
	key := record.Key()

	fx.ui(t, func() {
		fx.runtime.noteItemWriteback(item, agentflow.Writeback{Kind: agentflow.WritebackStatus, Summary: "已执行：解决"})
	})
	var message string
	fx.ui(t, func() { fx.runtime.commentFlow(key, "   ", func(result string) { message = result }) })
	if message != "请先填写备注内容。" {
		t.Fatalf("empty comment = %q", message)
	}
	fx.ui(t, func() { fx.runtime.commentFlow("bug-0/1", "备注", func(result string) { message = result }) })
	if message != flowMissingMessage {
		t.Fatalf("unknown flow = %q", message)
	}
	time.Sleep(50 * time.Millisecond)
	if current, _ := fx.runtime.flows.get(key); current.Stage != agentflow.StagePlanReview || len(current.Writeback) != 0 {
		t.Fatalf("a flow outside the write-back stage was changed: %s %+v", current.Stage, current.Writeback)
	}
	if len(fx.gateway.comments) != 0 {
		t.Fatalf("comments sent = %v", fx.gateway.comments)
	}
}

func TestAutoRecoveryOnlyRunsLocalCLI(t *testing.T) {
	fx := newFlowFixture(t)
	fx.cli.script = []cliLine{{output: flowReport}, {output: flowReport}}
	item := flowBug()
	record := fx.startFlow(t, item)
	key := record.Key()
	// 构造一个本地租约过期的梳理中流程；自动恢复使用假 CLI，网关没有任何写接口调用。
	record.Stage = agentflow.StageInvestigating
	record.Pending = &agentflow.Step{Seq: 2, Name: "investigate", Label: "梳理", StartedAt: time.Now().Add(-time.Minute)}
	if err := fx.runtime.flowStore().Save(&record); err != nil {
		t.Fatal(err)
	}
	lease := agentflow.Lease{ID: "stale", Stage: agentflow.StageInvestigating, StartedAt: time.Now().Add(-time.Minute), HeartbeatAt: time.Now().Add(-time.Minute), Active: true}
	if err := fx.runtime.flowStore().SaveLease(record, lease); err != nil {
		t.Fatal(err)
	}
	fx.ui(t, func() { fx.runtime.flows.put(record); fx.runtime.checkInterruptedFlows() })
	fx.waitFlow(t, key, func(current agentflow.Record) bool {
		return current.AutoRecoveryCount == 1 && !current.Stage.Busy()
	})
	fx.app.WaitUntil(5*time.Second, func() bool {
		lease, err := fx.runtime.flowStore().LoadLease(record)
		return err == nil && !lease.Active
	})
	if len(fx.gateway.comments) != 0 {
		t.Fatalf("automatic recovery must not write ZenTao comments: %v", fx.gateway.comments)
	}
}

// 上次退出时还在执行的流程，启动时收尾成失败：中断前后的差异照样算出来。
func TestLoadFlowsRecoversInterruptedFlow(t *testing.T) {
	fx := newFlowFixture(t)
	item := flowBug()
	record := fx.startFlow(t, item)
	// 模拟程序退出时执行到一半：只留下「正在执行」的标记。
	repo, err := gitrepo.Open(fx.repo)
	if err != nil {
		t.Fatal(err)
	}
	before, err := repo.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	record.Stage = agentflow.StageExecuting
	record.Pending = &agentflow.Step{Seq: 2, Name: "execute", Label: "执行", From: before, StartedAt: time.Now()}
	if err := os.WriteFile(filepath.Join(fx.repo, "src", "calc.go"), []byte("package calc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fx.ui(t, func() {
		fx.runtime.flows = &flowState{}
		if err := fx.runtime.flowStore().Save(&record); err != nil {
			t.Errorf("Save: %v", err)
		}
		// 界面上的旧记录清掉，模拟刚启动。
		fx.runtime.publishFlows()
		fx.runtime.loadFlows()
	})
	record = fx.waitFlow(t, record.Key(), func(current agentflow.Record) bool { return current.Stage == agentflow.StageExecFailed })
	if record.FailedAt != agentflow.FailedAtExecute || record.Pending != nil || len(record.Steps) != 2 || len(record.Steps[1].Changes) != 1 {
		t.Fatalf("interrupted flow not recovered: failedAt=%s pending=%v steps=%+v", record.FailedAt, record.Pending, record.Steps)
	}
	if !strings.Contains(record.Error, "程序退出时") {
		t.Errorf("recovery message = %q", record.Error)
	}
}

// 提醒只针对能处理的事项：未完结、项目配好了处理配置、还没有流程、这次
// 运行里没提醒过。同一条只提醒一次。
func TestRemindFlowCandidatesOnlyForReadyItems(t *testing.T) {
	fx := newFlowFixture(t)
	items := []domain.Item{
		{ID: "1", Type: domain.ItemBug, Title: "能处理", Project: flowProject, Status: "active"},
		{ID: "2", Type: domain.ItemBug, Title: "项目没配置", Project: "别的项目", Status: "active"},
		{ID: "3", Type: domain.ItemTask, Title: "能处理的任务", Project: flowProject, Status: "wait"},
		{ID: "4", Type: domain.ItemBug, Title: "已完结", Project: flowProject, Status: "closed"},
		{ID: "5", Type: domain.ItemTodo, Title: "待办不处理", Project: "禅道待办", Status: "wait"},
	}
	var got string
	remind := func() {
		fx.ui(t, func() {
			fx.runtime.remindFlowCandidates()
			var keys []string
			for key := range fx.runtime.flowReminded {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			got = strings.Join(keys, "|")
		})
	}
	fx.ui(t, func() {
		fx.data.Update(func(data ui.WorkbenchData) ui.WorkbenchData { data.Items = items; return data })
	})
	remind()
	if got != "bug:1|task:3" {
		t.Fatalf("reminded = %q, want bug:1|task:3", got)
	}
	remind()
	if got != "bug:1|task:3" {
		t.Fatalf("a second pass changed the reminded set: %q", got)
	}
	// 从列表里消失的事项忘掉，再出现时重新提醒。
	fx.ui(t, func() {
		fx.data.Update(func(data ui.WorkbenchData) ui.WorkbenchData { data.Items = items[2:]; return data })
		fx.runtime.remindFlowCandidates()
	})
	fx.ui(t, func() {
		if len(fx.runtime.flowReminded) != 1 || !fx.runtime.flowReminded["task:3"] {
			t.Errorf("reminded = %v, want only task:3", fx.runtime.flowReminded)
		}
	})
	// 已经有流程的事项不再提醒。
	fx.ui(t, func() {
		fx.data.Update(func(data ui.WorkbenchData) ui.WorkbenchData { data.Items = items[:1]; return data })
		fx.runtime.flows.put(agentflow.Record{ID: "20261206-090000", ItemKey: "bug:1", ItemType: "bug", ItemID: "1", Stage: agentflow.StagePlanReview})
		fx.runtime.remindFlowCandidates()
		if fx.runtime.flowReminded["bug:1"] {
			t.Errorf("an item that already has a flow was reminded: %v", fx.runtime.flowReminded)
		}
	})
}

func TestFlowHelpers(t *testing.T) {
	if got := writebackActionLabel("resolve"); got != "解决" {
		t.Errorf("writebackActionLabel(resolve) = %q", got)
	}
	if got := writebackActionLabel("somethingElse"); got != "somethingElse" {
		t.Errorf("writebackActionLabel(somethingElse) = %q", got)
	}
	if got := firstLine("  " + strings.Repeat("长", 80) + string(rune(10)) + "第二行"); !strings.HasSuffix(got, "…") || strings.Contains(got, string(rune(10))) {
		t.Errorf("firstLine = %q", got)
	}
	if got := firstLine("短"); got != "短" {
		t.Errorf("firstLine = %q", got)
	}
	if got := flowFileName("../../a:b*c?.png"); strings.ContainsAny(got, "/\\:*?") {
		t.Errorf("flowFileName = %q", got)
	}
	if got := flowFileName("  ...  "); got != "attachment" {
		t.Errorf("flowFileName = %q", got)
	}
	// 截点落在一个字的任何一个字节之后，都退回这个字的前面，不留半个字。
	if got := cutAtRune("a说b", 2); got != "a" {
		t.Errorf("cutAtRune after a lead byte = %q", got)
	}
	if got := cutAtRune("a说b", 3); got != "a" {
		t.Errorf("cutAtRune after a continuation byte = %q", got)
	}
	if got := cutAtRune("a说b", 4); got != "a说" {
		t.Errorf("cutAtRune on a boundary = %q", got)
	}
	if got := cutAtRune("a说b", 99); got != "a说b" {
		t.Errorf("cutAtRune without cutting = %q", got)
	}
	// 项目说明原样进提示词；太长的按整字截断并注明。
	notesDir := t.TempDir()
	brief := filepath.Join(notesDir, "项目说明.md")
	if err := os.WriteFile(brief, []byte("验证命令是 go test ./..."), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := projectNotes(notesDir); got != "### 项目说明.md"+string(rune(10))+"验证命令是 go test ./..." {
		t.Errorf("projectNotes = %q", got)
	}
	if err := os.WriteFile(brief, []byte(strings.Repeat("说", maxProjectNotesBytes)), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := projectNotes(notesDir); !strings.HasSuffix(got, "说"+string(rune(10))+string(rune(10))+"…（说明太长，已截断）") {
		t.Errorf("a long brief was not clipped on a character boundary: %q", got[len(got)-48:])
	} else {
		body := strings.TrimSuffix(got, string(rune(10))+string(rune(10))+"…（说明太长，已截断）")
		body = strings.TrimPrefix(body, "### 项目说明.md"+string(rune(10)))
		if kept := strings.Count(body, "说"); kept != maxProjectNotesBytes/3 {
			t.Errorf("kept %d characters, want %d", kept, maxProjectNotesBytes/3)
		}
	}
	if cliInstalled("") {
		t.Error("an empty exe is not installed")
	}
	if !cliInstalled(os.Args[0]) {
		t.Errorf("the test binary should count as installed: %s", os.Args[0])
	}
	if notice, _ := waitingNotice(agentflow.Record{Stage: agentflow.StageArchived}, false); notice != "" {
		t.Error("a finished flow needs no notification")
	}
	if notice, _ := waitingNotice(agentflow.Record{Stage: agentflow.StagePlanReview, Title: "白屏"}, true); notice != "" {
		t.Error("a flow that was already waiting needs no second notification")
	}
	if notice, body := waitingNotice(agentflow.Record{Stage: agentflow.StagePlanReview, Title: "白屏"}, false); notice != "方案待确认" || !strings.Contains(body, "白屏") {
		t.Errorf("plan notice = %q %q", notice, body)
	}
}

func TestFlowStateActionReservationIsExclusive(t *testing.T) {
	s := &flowState{records: map[string]agentflow.Record{
		"bug:1/20261207-010000": {ID: "20261207-010000", ItemKey: "bug:1", ItemType: "bug", ItemID: "1", Stage: agentflow.StagePlanReview},
	}}
	if _, ok := s.reserveAction("bug:1/20261207-010000", nil); !ok {
		t.Fatal("first action reservation should succeed")
	}
	if _, ok := s.reserveAction("bug:1/20261207-010000", nil); ok {
		t.Fatal("second action reservation should be rejected while the first is active")
	}
	s.release()
	if _, ok := s.reserveAction("bug:1/20261207-010000", nil); !ok {
		t.Fatal("reservation should be reusable after release")
	}
	s.release()
}

func TestFlowStateCancelDoesNotCallUnderLock(t *testing.T) {
	s := &flowState{records: map[string]agentflow.Record{
		"bug:1/20261207-010000": {ID: "20261207-010000", ItemKey: "bug:1", ItemType: "bug", ItemID: "1", Stage: agentflow.StageExecuting},
	}}
	cancelled := make(chan struct{})
	if _, ok := s.reserveAction("bug:1/20261207-010000", func() {
		_ = s.busy()
		close(cancelled)
	}); !ok {
		t.Fatal("reservation should succeed")
	}
	if !s.cancel("bug:1/20261207-010000") {
		t.Fatal("cancel should find the active action")
	}
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("cancel callback was blocked by flowState.mu")
	}
	s.release()
}

// 设置页的「项目处理配置」表读写：回显现有配置、保存时建目录写文件、缺说明
// 时放模板、表格里删掉的项目只删配置不删目录，手填字段原样保留。
func TestFlowProjectsRoundTrip(t *testing.T) {
	fx := newFlowFixture(t)
	// 原有配置里加一个手填字段，保存后必须还在。
	configPath := filepath.Join(fx.root, flowProject, agentflow.ConfigFileName)
	body, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(body, &fields); err != nil {
		t.Fatal(err)
	}
	fields["protectedPaths"] = []string{".git"}
	if data, err := json.Marshal(fields); err != nil {
		t.Fatal(err)
	} else if err := os.WriteFile(configPath, data, 0o644); err != nil {
		t.Fatal(err)
	}

	list := fx.runtime.flowProjects()
	if len(list) != 1 || list[0].Name != flowProject || list[0].Repo != fx.repo || list[0].Verify != "go test ./..." {
		t.Fatalf("flowProjects = %#v", list)
	}

	message := fx.runtime.saveFlowProjects([]application.FlowProjectConfig{
		{Name: flowProject, Repo: fx.repo, Verify: "go build ./...", Brief: "# 演示项目说明\n\n后端服务，Go 写的。"},
		{Name: "新项目", Repo: "E:/work/new", Verify: "npm test"},
	})
	if message != "" {
		t.Fatalf("saveFlowProjects: %s", message)
	}

	// 原有项目：verify 更新、手填字段保留。
	saved, err := agentflow.LoadConfig(filepath.Join(fx.root, flowProject))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if saved.Verify != "go build ./..." || len(saved.ProtectedPaths) != 1 || saved.ProtectedPaths[0] != ".git" {
		t.Fatalf("saved = %#v", saved)
	}
	// 新项目：目录、配置、说明模板都建好。
	newDir := filepath.Join(fx.root, "新项目")
	if _, err := os.Stat(filepath.Join(newDir, agentflow.ConfigFileName)); err != nil {
		t.Fatalf("新项目处理配置: %v", err)
	}
	brief, err := os.ReadFile(filepath.Join(newDir, "项目说明.md"))
	if err != nil {
		t.Fatalf("项目说明模板: %v", err)
	}
	if !strings.Contains(string(brief), "E:/work/new") || !strings.Contains(string(brief), "npm test") {
		t.Fatalf("项目说明模板内容 = %q", brief)
	}
	// 人改过的说明写进文件；再保存一次时 Brief 留空，文件不该被清掉。
	edited, err := os.ReadFile(filepath.Join(fx.root, flowProject, "项目说明.md"))
	if err != nil {
		t.Fatalf("项目说明: %v", err)
	}
	if !strings.Contains(string(edited), "后端服务，Go 写的") {
		t.Fatalf("人改过的项目说明没写进去 = %q", edited)
	}
	if message := fx.runtime.saveFlowProjects([]application.FlowProjectConfig{
		{Name: flowProject, Repo: fx.repo, Verify: "go build ./..."},
		{Name: "新项目", Repo: "E:/work/new", Verify: "npm test"},
	}); message != "" {
		t.Fatalf("saveFlowProjects = %q", message)
	}
	again, err := os.ReadFile(filepath.Join(fx.root, flowProject, "项目说明.md"))
	if err != nil || !strings.Contains(string(again), "后端服务，Go 写的") {
		t.Fatalf("Brief 留空时不该清掉已有说明: %v %q", err, again)
	}

	// 表格里删掉的项目：只删处理配置，目录和说明留着。
	if message := fx.runtime.saveFlowProjects([]application.FlowProjectConfig{
		{Name: "新项目", Repo: "E:/work/new", Verify: "npm test"},
	}); message != "" {
		t.Fatalf("saveFlowProjects = %q", message)
	}
	if _, err := os.Stat(configPath); !os.IsNotExist(err) {
		t.Fatalf("被删项目的处理配置应删除，err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(fx.root, flowProject)); err != nil {
		t.Fatalf("项目目录不该被删: %v", err)
	}

	// 缺代码目录或验证命令时给出明确原因，不写半截配置。
	if got := fx.runtime.saveFlowProjects([]application.FlowProjectConfig{{Name: "半截", Repo: "E:/x"}}); !strings.Contains(got, "验证命令") {
		t.Fatalf("缺验证命令时的提示 = %q", got)
	}
}

// 项目根路径落在 git 仓库里时，处理配置会被提交，保存要拦下来。
func TestPathInsideGitRepo(t *testing.T) {
	dir := t.TempDir()
	if inside, _ := pathInsideGitRepo(dir); inside {
		t.Fatal("普通临时目录不该被识别成仓库内")
	}
	if err := exec.Command("git", "init", dir).Run(); err != nil {
		t.Skipf("git 不可用: %v", err)
	}
	inside, top := pathInsideGitRepo(dir)
	if !inside || top == "" {
		t.Fatalf("git init 后应识别为仓库内：inside=%v top=%q", inside, top)
	}
}
