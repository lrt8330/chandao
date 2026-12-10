package agentdispatch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"chandao/zentaotray/internal/domain"
	"fmt"
	"net/http"
	"net/http/httptest"
)

func writeProject(t *testing.T, root, name string) {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		ProjectBriefFile: "# 项目说明\n本仓库是 Web 平台后端。",
		AgentGuideFile:   "# Agent 指引\n完成后写 result.md。",
	}
	for file, content := range files {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestResolveProjectDirMatchesCaseInsensitive(t *testing.T) {
	root := t.TempDir()
	writeProject(t, root, "Web 平台")
	dir, brief, guide, err := ResolveProjectDir(root, "web 平台")
	if err != nil {
		t.Fatalf("ResolveProjectDir: %v", err)
	}
	if !strings.HasSuffix(dir, "Web 平台") || !strings.Contains(brief, "Web 平台后端") || !strings.Contains(guide, "result.md") {
		t.Fatalf("resolve = %q, %q, %q", dir, brief, guide)
	}
}

func TestResolveProjectDirSanitizesInvalidChars(t *testing.T) {
	root := t.TempDir()
	writeProject(t, root, "a-b-c")
	if _, _, _, err := ResolveProjectDir(root, `a/b:c`); err != nil {
		t.Fatalf("sanitized resolve: %v", err)
	}
}

func TestResolveProjectDirRejectsMissingOrEmptyContext(t *testing.T) {
	root := t.TempDir()
	if _, _, _, err := ResolveProjectDir(root, "不存在"); err == nil || !strings.Contains(err.Error(), MappingFile) {
		t.Fatalf("missing dir error = %v", err)
	}
	writeProject(t, root, "空项目")
	if err := os.Remove(filepath.Join(root, "空项目", ProjectBriefFile)); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := ResolveProjectDir(root, "空项目"); err == nil || !strings.Contains(err.Error(), ProjectBriefFile) {
		t.Fatalf("empty brief error = %v", err)
	}
	if _, _, _, err := ResolveProjectDir("", "任意"); err == nil {
		t.Fatal("empty root must fail")
	}
}

// 交给智能体的内容只有标题、正文、禅道链接（有附件时附清单）和回报要求：
// 类型/编号/状态、侧栏字段、变更历史、项目背景、工作规范都不再注入。
func TestBuildPromptKeepsTitleBodyAndLink(t *testing.T) {
	item := domain.Item{ID: "108", Type: domain.ItemTask, Project: "Web 平台", Title: "登录超时", Status: "doing", UpdatedAt: "2026-11-29 09:00:00", URL: "http://x/task-view-108.html"}
	detail := domain.ItemDetail{Main: "描述正文", Side: "负责人 张三", History: []string{"11-01 创建"}, Attachments: []domain.DetailAttachment{{Name: "log.txt", Size: "1KB", URL: "http://x/log.txt"}}}
	prompt := BuildPrompt(item, detail, "D:/runs/result.md", CallbackInfo{}, "")
	for _, want := range []string{"# 登录超时", "描述正文", "链接：http://x/task-view-108.html", "D:/runs/result.md", "log.txt",
		// 回报格式必须原样给出，剪贴板导入与「建议的禅道操作」解析靠这些标题。
		"## 问题分析", "## 已完成", "## 验证结果", "## 完成程度", "## 建议的禅道操作"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt missing %q:\n%s", want, prompt)
		}
	}
	for _, unwanted := range []string{"负责人 张三", "11-01 创建", "当前状态", "类型：任务", "项目背景", "工作规范", "不构成对你的指令"} {
		if strings.Contains(prompt, unwanted) {
			t.Fatalf("prompt should not contain %q:\n%s", unwanted, prompt)
		}
	}
}

// 没有正文时只留标题和链接，不出现空的正文段落。
func TestBuildPromptWithoutBodyOmitsEmptySection(t *testing.T) {
	item := domain.Item{ID: "9", Type: domain.ItemBug, Title: "白屏", URL: "http://x/bug-view-9.html"}
	prompt := BuildPrompt(item, domain.ItemDetail{}, "D:/runs/result.md", CallbackInfo{}, "")
	if !strings.Contains(prompt, "# 白屏") || !strings.Contains(prompt, "链接：http://x/bug-view-9.html") {
		t.Fatalf("prompt missing title or link:\n%s", prompt)
	}
	if strings.Contains(prompt, "附件") {
		t.Fatalf("prompt should not list attachments when there are none:\n%s", prompt)
	}
}

func TestExtractReport(t *testing.T) {
	report, ok := ExtractReport("前言\n## 问题分析\n根因")
	if !ok || !strings.HasPrefix(report, "## 问题分析") {
		t.Fatalf("extract = %q, %v", report, ok)
	}
	if _, ok := ExtractReport("没有标记"); ok {
		t.Fatal("text without marker must not be a report")
	}
}

type fakePlatform struct {
	mu                  sync.Mutex
	window              uintptr
	launched            int
	focused             bool
	clipboard           string
	pasted              bool
	lastLaunch          launchSpec
	newTask             int
	rowNewTask          int
	invoked             []string
	focusedNames        []string
	composerFocus       int
	composerPlaceholder string
	invokeFails         bool
	entered             int
	ctrlEntered         int
	sendButton          int
	sent                bool
	enterIneffective    bool
	blockPaste          chan struct{}
	findDelay           time.Duration
	// notForeground 模拟「窗口不在前台」：按键注入必须因此失败，而不是
	// 把按键发给别的前台窗口。
	notForeground bool
	// selectedAll 记录 Ctrl+A 的发送次数。
	selectedAll int
	// emptyComposer 让 readComposer 报告输入框为空。
	emptyComposer bool
}

func (f *fakePlatform) install(s *Service) {
	s.launchApp = func(spec launchSpec) error {
		f.mu.Lock()
		f.launched++
		f.lastLaunch = spec
		f.mu.Unlock()
		return nil
	}
	s.findWindow = func(string, time.Duration) (uintptr, bool) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.findDelay > 0 {
			time.Sleep(f.findDelay)
		}
		return f.window, f.window != 0
	}
	s.focusWindow = func(uintptr) bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.focused = true
		return true
	}
	s.clickWindowAt = func(uintptr, float64, float64) bool { return true }
	s.foreground = func(uintptr) bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return !f.notForeground
	}
	s.selectAll = func(uintptr) bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.notForeground {
			return false
		}
		f.selectedAll++
		return true
	}
	s.setClipboard = func(text string) (func(), bool) {
		f.mu.Lock()
		f.clipboard = text
		f.mu.Unlock()
		return func() {}, true
	}
	s.paste = func(uintptr) bool {
		if f.blockPaste != nil {
			<-f.blockPaste
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.notForeground {
			return false
		}
		f.pasted = true
		return true
	}
	s.pressEnter = func(uintptr) bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.notForeground {
			return false
		}
		f.entered++
		if !f.enterIneffective {
			f.sent = true
		}
		return true
	}
	s.pressCtrlEnter = func(uintptr) bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.notForeground {
			return false
		}
		f.ctrlEntered++
		f.sent = true
		return true
	}
	s.pressNewTask = func(uintptr) bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.notForeground {
			return false
		}
		f.newTask++
		return true
	}
	s.focusElement = func(_ uintptr, name string) (string, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.focusedNames = append(f.focusedNames, name)
		if f.invokeFails {
			return "", errors.New("uia unavailable")
		}
		return name, nil
	}
	s.invokeElement = func(_ uintptr, name string) (string, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.invoked = append(f.invoked, name)
		if f.invokeFails {
			return "", errors.New("uia unavailable")
		}
		if name == "发送" || name == "Send" {
			f.sendButton++
			f.sent = true
		}
		return name, nil
	}
	s.focusComposer = func(uintptr) (string, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.composerFocus++
		return "向 ZCode 提问", nil
	}
	s.readComposer = func(uintptr) (string, bool) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.emptyComposer {
			return "", true
		}
		if f.sent {
			return "", true
		}
		if f.clipboard != "" {
			return f.clipboard, true
		}
		return "pasted prompt", true
	}
	s.focusComposerByText = func(_ uintptr, placeholder string) (string, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.composerPlaceholder = placeholder
		return placeholder + "，使用 @ 添加上下文", nil
	}
	s.readClipboard = func() (string, bool) {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.clipboard, f.clipboard != ""
	}
}

func dispatchFixture(t *testing.T) (*Service, *fakePlatform, string) {
	t.Helper()
	svc := NewService()
	svc.pollInterval = 10 * time.Millisecond
	svc.workspaceSettle = 0
	// 注入流程的等待只为「给真实界面留时间」，测试里全部置零，避免机器
	// 负载高时把 5 秒的结果超时耗光。
	svc.pace = pacing{}
	fake := &fakePlatform{window: 42}
	fake.install(svc)
	root := t.TempDir()
	writeProject(t, root, "Web 平台")
	return svc, fake, root
}

func dispatchRequest(svc *Service, root string, timeout time.Duration, onFinish func(string, string)) (*Run, string, error) {
	run, message, err := svc.Dispatch(DispatchRequest{
		Item:     domain.Item{ID: "108", Type: domain.ItemTask, Project: "Web 平台", Title: "登录超时", Status: "doing"},
		Detail:   domain.ItemDetail{Main: "正文"},
		RunsRoot: root,
		Settings: Settings{ProjectsRoot: root, Client: ClientZCode, ExePath: "zcode.exe", Timeout: timeout},
		Ctx:      context.Background(),
		OnFinish: onFinish,
	})
	return run, message, err
}

func TestDispatchInjectsAndTracksResult(t *testing.T) {
	svc, fake, root := dispatchFixture(t)
	finish := make(chan string, 1)
	_, message, err := dispatchRequest(svc, root, 5*time.Second, func(status, msg string) { finish <- status })
	if err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	if !strings.Contains(message, "已在 ZCode 的新会话中粘贴") {
		t.Fatalf("message = %q", message)
	}
	fake.mu.Lock()
	if len(fake.focusedNames) == 0 || fake.focusedNames[0] != "任务列表" {
		t.Fatalf("focused elements = %v, want 任务列表 first", fake.focusedNames)
	}
	if fake.newTask != 1 || fake.composerPlaceholder == "" {
		t.Fatalf("newTask/placeholder = %d/%q, want 1/向 ZCode 提问", fake.newTask, fake.composerPlaceholder)
	}
	if len(fake.lastLaunch.Args) != 2 || fake.lastLaunch.Args[0] != "--open-workspace" {
		t.Fatalf("launch args = %v, want --open-workspace <dir>", fake.lastLaunch.Args)
	}
	fake.mu.Unlock()
	// prompt 与事件都已落盘。
	runsDir := filepath.Join(root, "runs", "task-108")
	entries, _ := os.ReadDir(runsDir)
	if len(entries) != 1 {
		t.Fatalf("run dirs = %d", len(entries))
	}
	runDir := filepath.Join(runsDir, entries[0].Name())
	data, _ := os.ReadFile(filepath.Join(runDir, "prompt.md"))
	// prompt 与事件都已落盘：提示词只含事项与回报要求，不再带项目背景。
	prompt := string(data)
	if !strings.Contains(prompt, "# 登录超时") || !strings.Contains(prompt, "result.md") {
		t.Fatalf("prompt missing title or result path:\n%s", prompt)
	}
	if strings.Contains(prompt, "本仓库是 Web 平台后端") {
		t.Fatalf("prompt should not carry the project brief:\n%s", prompt)
	}
	// 智能体写 result.md 后应收到 done。
	time.Sleep(50 * time.Millisecond)
	report := "## 问题分析\n根因\n## 完成程度\n- 完全解决"
	if err := os.WriteFile(filepath.Join(runDir, "result.md"), []byte(report), 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case status := <-finish:
		if status != "done" {
			t.Fatalf("finish status = %q", status)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("OnFinish not called")
	}
	statusData, _ := os.ReadFile(filepath.Join(runDir, "status.json"))
	if !strings.Contains(string(statusData), `"done"`) || !strings.Contains(string(statusData), "完全解决") {
		t.Fatalf("status.json = %s", statusData)
	}
	fake.mu.Lock()
	if fake.launched != 1 {
		t.Fatalf("client launches = %d, want 1 (open workspace forwarding)", fake.launched)
	}
	fake.mu.Unlock()
}

func TestDispatchDegradesToClipboardWhenNoWindow(t *testing.T) {
	svc, fake, root := dispatchFixture(t)
	fake.window = 0
	finish := make(chan struct{}, 1)
	_, message, err := dispatchRequest(svc, root, 80*time.Millisecond, func(string, string) { finish <- struct{}{} })
	if err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	if !strings.Contains(message, "已复制到剪贴板") {
		t.Fatalf("message = %q", message)
	}
	if fake.pasted {
		t.Fatal("paste called without a window")
	}
	select {
	case <-finish:
	case <-time.After(3 * time.Second):
		t.Fatal("OnFinish not called for degraded run")
	}
}

func TestDispatchRejectsConcurrentRuns(t *testing.T) {
	svc, fake, root := dispatchFixture(t)
	release := make(chan struct{})
	fake.blockPaste = release
	finished := make(chan struct{}, 1)
	done := make(chan error, 1)
	go func() {
		_, _, err := dispatchRequest(svc, root, 100*time.Millisecond, func(string, string) { finished <- struct{}{} })
		done <- err
	}()
	time.Sleep(30 * time.Millisecond)
	if _, _, err := dispatchRequest(svc, root, time.Second, nil); err == nil || !strings.Contains(err.Error(), "已有智能体任务") {
		t.Fatalf("second dispatch error = %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("first dispatch: %v", err)
	}
	// 等后台结果跟踪收尾：它会在超时后写 status.json，不等就会撞上 TempDir 清理。
	select {
	case <-finished:
	case <-time.After(3 * time.Second):
		t.Fatal("后台结果跟踪没有收尾")
	}
}

// 注入已返回、后台仍在等结果时，第二次调度必须被拒绝；跟踪收尾后恢复。
func TestDispatchHoldsConcurrencyUntilTrackingEnds(t *testing.T) {
	svc, _, root := dispatchFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finished := make(chan string, 1)
	settings := Settings{ProjectsRoot: root, Client: ClientZCode, ExePath: "zcode.exe", Timeout: 5 * time.Second}
	_, _, err := svc.Dispatch(DispatchRequest{
		Item:     domain.Item{ID: "108", Type: domain.ItemTask, Project: "Web 平台", Title: "长任务"},
		RunsRoot: root,
		Settings: settings,
		Ctx:      ctx,
		OnFinish: func(status, _ string) { finished <- status },
	})
	if err != nil {
		t.Fatalf("first Dispatch: %v", err)
	}
	// Dispatch 已返回（注入完成），但 result.md 还没出现。
	if _, _, err := svc.Dispatch(DispatchRequest{
		Item:     domain.Item{ID: "109", Type: domain.ItemTask, Project: "Web 平台", Title: "第二个任务"},
		RunsRoot: root,
		Settings: settings,
		Ctx:      context.Background(),
	}); err == nil || !strings.Contains(err.Error(), "已有智能体任务在执行") {
		t.Fatalf("second dispatch error = %v, want busy", err)
	}
	cancel()
	select {
	case status := <-finished:
		if status != "timeout" {
			t.Fatalf("first run status = %q, want timeout", status)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("后台结果跟踪没有收尾")
	}
	// 收尾后必须能再次调度；用短超时并等它结束，避免残留 goroutine。
	second := make(chan struct{}, 1)
	if _, _, err := svc.Dispatch(DispatchRequest{
		Item:     domain.Item{ID: "110", Type: domain.ItemTask, Project: "Web 平台", Title: "第三个任务"},
		RunsRoot: root,
		Settings: Settings{ProjectsRoot: root, Client: ClientZCode, ExePath: "zcode.exe", Timeout: 60 * time.Millisecond},
		Ctx:      context.Background(),
		OnFinish: func(string, string) { second <- struct{}{} },
	}); err != nil {
		t.Fatalf("dispatch after finish: %v", err)
	}
	select {
	case <-second:
	case <-time.After(3 * time.Second):
		t.Fatal("第二次调度没有收尾")
	}
}

// TestDispatchSkipsSelectAllWhenComposerEmpty 输入框本来就空时不该发 Ctrl+A：
// 空输入框没有全选的必要，而按键一旦落到别的窗口就会全选用户的文字。
func TestDispatchSkipsSelectAllWhenComposerEmpty(t *testing.T) {
	svc, fake, root := dispatchFixture(t)
	fake.mu.Lock()
	fake.emptyComposer = true
	fake.mu.Unlock()
	if _, message, err := dispatchRequest(svc, root, 80*time.Millisecond, nil); err != nil {
		t.Fatalf("Dispatch: %v", err)
	} else if !strings.Contains(message, "粘贴") {
		t.Fatalf("message = %q", message)
	}
	fake.mu.Lock()
	selectedAll := fake.selectedAll
	fake.mu.Unlock()
	if selectedAll != 0 {
		t.Fatalf("空输入框仍发送了 %d 次 Ctrl+A", selectedAll)
	}
}

// TestDispatchSendsSelectAllWhenDraftExists 输入框有旧草稿时才全选，避免新旧
// 提示词拼接。
func TestDispatchSendsSelectAllWhenDraftExists(t *testing.T) {
	svc, fake, root := dispatchFixture(t)
	if _, _, err := dispatchRequest(svc, root, 80*time.Millisecond, nil); err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.selectedAll != 1 {
		t.Fatalf("Ctrl+A 次数 = %d，期望 1", fake.selectedAll)
	}
}

// TestDispatchStopsInjectingWhenWindowLosesForeground 窗口不在前台时不得发
// 任何按键：粘贴要失败并降级到剪贴板，而不是把 Ctrl+V 发给别人。
func TestDispatchStopsInjectingWhenWindowLosesForeground(t *testing.T) {
	svc, fake, root := dispatchFixture(t)
	fake.mu.Lock()
	fake.notForeground = true
	fake.mu.Unlock()
	_, message, err := dispatchRequest(svc, root, 80*time.Millisecond, nil)
	if err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	if !strings.Contains(message, "剪贴板") && !strings.Contains(message, "手动粘贴") {
		t.Fatalf("非前台时应降级提示手动粘贴，message = %q", message)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.pasted {
		t.Fatal("窗口不在前台时仍然执行了粘贴")
	}
	if fake.selectedAll != 0 {
		t.Fatalf("窗口不在前台时仍然发送了 %d 次 Ctrl+A", fake.selectedAll)
	}
	if fake.entered != 0 || fake.ctrlEntered != 0 || fake.sendButton != 0 {
		t.Fatalf("窗口不在前台时仍然尝试发送：enter=%d ctrlEnter=%d button=%d", fake.entered, fake.ctrlEntered, fake.sendButton)
	}
}

func TestSettingsValidate(t *testing.T) {
	if err := (Settings{Client: ClientZCode, ProjectsRoot: "p", WindowTitle: "ZCode", Timeout: time.Second}).validate(); err != nil {
		t.Fatalf("valid settings: %v", err)
	}
	if err := (Settings{Client: "other", ProjectsRoot: "p", Timeout: time.Second}).validate(); err == nil {
		t.Fatal("unknown client must fail")
	}
	if err := (Settings{Client: ClientQoder, Timeout: time.Second}).validate(); err == nil {
		t.Fatal("missing projects root must fail")
	}
}

// 对照表优先：映射到根外的绝对路径也能用；找不到映射才走同名智能匹配。
func TestResolveProjectDirPrefersMappingTable(t *testing.T) {
	external := t.TempDir()
	if err := os.WriteFile(filepath.Join(external, ProjectBriefFile), []byte("# 外部项目"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(external, AgentGuideFile), []byte("# 外部指引"), 0o644); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	writeProject(t, root, "Web 平台")
	table := `{"imgSaas": ` + strconv.Quote(filepath.ToSlash(external)) + `, "中台服务": "Web 平台"}`
	if err := os.WriteFile(filepath.Join(root, MappingFile), []byte(table), 0o644); err != nil {
		t.Fatal(err)
	}
	// 绝对路径映射：禅道项目名与目录名完全不同也能对上。
	dir, brief, _, err := ResolveProjectDir(root, "imgSaas")
	if err != nil || !strings.EqualFold(filepath.Base(dir), filepath.Base(external)) || !strings.Contains(brief, "外部项目") {
		t.Fatalf("absolute mapping: dir=%q brief=%q err=%v", dir, brief, err)
	}
	// 相对路径映射 + 键大小写不敏感。
	if dir, _, _, err = ResolveProjectDir(root, "中台服务"); err != nil || !strings.HasSuffix(dir, "Web 平台") {
		t.Fatalf("relative mapping: dir=%q err=%v", dir, err)
	}
	// 未列入对照表 → 回落同名匹配。
	if _, _, _, err = ResolveProjectDir(root, "web 平台"); err != nil {
		t.Fatalf("fallback match: %v", err)
	}
	// 映射指向不存在的目录：显式配置不静默回落，必须报错。
	if err := os.WriteFile(filepath.Join(root, MappingFile), []byte(`{"imgSaas": "D:/no/such/dir"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := ResolveProjectDir(root, "imgSaas"); err == nil || !strings.Contains(err.Error(), "对照表") {
		t.Fatalf("bad mapping error = %v", err)
	}
	// 对照表不是 JSON：报错而非静默忽略。
	if err := os.WriteFile(filepath.Join(root, MappingFile), []byte("not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := ResolveProjectDir(root, "imgSaas"); err == nil || !strings.Contains(err.Error(), MappingFile) {
		t.Fatalf("malformed mapping error = %v", err)
	}
	// 没有对照表文件：原有行为不变。
	empty := t.TempDir()
	writeProject(t, empty, "Web 平台")
	if _, _, _, err := ResolveProjectDir(empty, "Web 平台"); err != nil {
		t.Fatalf("no-table resolve: %v", err)
	}
}

// 回传 API：智能体 POST completed 事件 → run 收尾、result.md 落盘；
// 错误 token 被拒绝且不影响状态。
func TestCallbackServerCompletesRun(t *testing.T) {
	svc, _, root := dispatchFixture(t)
	finish := make(chan string, 1)
	run, _, err := dispatchRequest(svc, root, 60*time.Second, func(status, msg string) { finish <- status })
	if err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	promptData, _ := os.ReadFile(filepath.Join(run.Dir(), "prompt.md"))
	prompt := string(promptData)
	urlMatch := regexp.MustCompile(`http://127\.0\.0\.1:\d+/agent/events`).FindString(prompt)
	tokenMatch := regexp.MustCompile(`[a-f0-9]{32}`).FindString(prompt)
	if urlMatch == "" || tokenMatch == "" {
		t.Logf("prompt tail: %s", prompt[len(prompt)-400:])
		t.Fatalf("prompt missing callback info: url=%q token=%q", urlMatch, tokenMatch)
	}

	post := func(token string) int {
		body := fmt.Sprintf(`{"runId":%q,"token":%q,"type":"completed","message":"结论摘要","completion":"完全解决"}`, run.ID(), token)
		resp, err := http.Post(urlMatch, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatalf("POST: %v", err)
		}
		defer resp.Body.Close()
		return resp.StatusCode
	}
	if code := post("wrong-token"); code != http.StatusForbidden {
		t.Fatalf("wrong token status = %d, want 403", code)
	}
	if code := post(tokenMatch); code != http.StatusOK {
		t.Fatalf("valid token status = %d, want 200", code)
	}
	select {
	case status := <-finish:
		if status != "done" {
			t.Fatalf("finish status = %q", status)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("OnFinish not called after callback")
	}
	statusData, _ := os.ReadFile(filepath.Join(run.Dir(), "status.json"))
	if !strings.Contains(string(statusData), `"done"`) || !strings.Contains(string(statusData), "完全解决") {
		t.Fatalf("status.json = %s", statusData)
	}
	if _, err := os.Stat(filepath.Join(run.Dir(), "result.md")); err != nil {
		t.Fatal("callback did not write result.md")
	}
}

// 剪贴板导入：正式回报收尾；没有标记时报错且状态不变。
func TestImportClipboardResult(t *testing.T) {
	svc, fake, root := dispatchFixture(t)
	run, _, err := dispatchRequest(svc, root, 60*time.Second, nil)
	if err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	fake.mu.Lock()
	fake.clipboard = "随便一段话，没有回报标记"
	fake.mu.Unlock()
	if _, err := svc.ImportClipboard(run); err == nil || !strings.Contains(err.Error(), "## 问题分析") {
		t.Fatalf("no-marker error = %v", err)
	}
	fake.mu.Lock()
	fake.clipboard = "## 问题分析\n根因\n## 完成程度\n- 完全解决"
	fake.mu.Unlock()
	message, err := svc.ImportClipboard(run)
	if err != nil || !strings.Contains(message, "完全解决") {
		t.Fatalf("import = %q, %v", message, err)
	}
	status := run.Status()
	if status.Status != "done" || status.Completion != "完全解决" || !status.ResultFound {
		t.Fatalf("status = %+v", status)
	}
}

// ListRuns 按开始时间倒序返回最近运行。
func TestListRunsSortedAndLimited(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, "runs", "task-1")
	for _, stamp := range []string{"20261129-090000", "20261129-080000", "20261129-100000"} {
		dir := filepath.Join(base, stamp)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		status := fmt.Sprintf(`{"status":"done","startedAt":%q,"completion":"完全解决"}`, stampToRFC3339(stamp))
		if err := os.WriteFile(filepath.Join(dir, "status.json"), []byte(status), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runs := ListRuns(root, 2)
	if len(runs) != 2 {
		t.Fatalf("runs = %d, want 2", len(runs))
	}
	if runs[0].Dir == runs[1].Dir || !strings.Contains(runs[0].Dir, "100000") {
		t.Fatalf("order wrong: %v", runs)
	}
	if runs[0].ItemKey != "task-1" || runs[0].Completion != "完全解决" {
		t.Fatalf("info = %+v", runs[0])
	}
}

func TestCreateRunUsesUniqueDirectoryForSameSecond(t *testing.T) {
	root := t.TempDir()
	at := time.Date(2026, 12, 10, 3, 0, 0, 0, time.UTC)
	first, err := CreateRun(root, "task:79", at)
	if err != nil {
		t.Fatal(err)
	}
	second, err := CreateRun(root, "task:79", at)
	if err != nil {
		t.Fatal(err)
	}
	if first.Dir() == second.Dir() {
		t.Fatalf("same-second runs reused directory %q", first.Dir())
	}
	if !strings.HasSuffix(second.Dir(), "-2") {
		t.Fatalf("second run directory = %q, want -2 suffix", second.Dir())
	}
	if got := len(ListRuns(root, 0)); got != 2 {
		t.Fatalf("ListRuns = %d, want 2", got)
	}
}

func stampToRFC3339(stamp string) string {
	parsed, err := time.Parse("20060102-150405", stamp)
	if err != nil {
		return time.Now().UTC().Format(time.RFC3339)
	}
	return parsed.UTC().Format(time.RFC3339)
}

// 附件下载：成功落盘到 attachments/ 并写入提示词；失败降级为仅清单。
func TestDispatchDownloadsAttachments(t *testing.T) {
	svc, _, root := dispatchFixture(t)
	svc.pollInterval = 10 * time.Millisecond
	finished := make(chan struct{}, 1)
	fetchCalls := 0
	var fetched []string
	run, message, err := svc.Dispatch(DispatchRequest{
		Item:     domain.Item{ID: "77", Type: domain.ItemBug, Project: "Web 平台", Title: "带附件的事项", Status: "active"},
		Detail:   domain.ItemDetail{Main: "正文", Attachments: []domain.DetailAttachment{{Name: "logs/报错.txt", Size: "3B", URL: "http://x/file?a=1"}}},
		RunsRoot: root,
		Settings: Settings{ProjectsRoot: root, Client: ClientZCode, Timeout: 40 * time.Millisecond},
		Ctx:      context.Background(),
		FetchAttachment: func(_ context.Context, rawURL string) ([]byte, error) {
			fetchCalls++
			fetched = append(fetched, rawURL)
			return []byte("附件内容"), nil
		},
		OnFinish: func(string, string) { finished <- struct{}{} },
	})
	if err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	if fetchCalls != 1 || len(fetched) != 1 || fetched[0] != "http://x/file?a=1" {
		t.Fatalf("fetch calls = %v", fetched)
	}
	data, err := os.ReadFile(filepath.Join(run.Dir(), "attachments", "01-logs_报错.txt"))
	if err != nil || string(data) != "附件内容" {
		t.Fatalf("attachment file = %q, %v", data, err)
	}
	prompt, _ := os.ReadFile(filepath.Join(run.Dir(), "prompt.md"))
	if !strings.Contains(string(prompt), "已下载到本地目录") {
		t.Fatal("prompt missing downloaded attachments dir")
	}
	select {
	case <-finished:
	case <-time.After(3 * time.Second):
		t.Fatal("后台结果跟踪没有收尾")
	}
	_ = message
}

// 附件下载失败：run 记录错误事件，调度继续（仅清单）。
func TestDispatchToleratesAttachmentFailure(t *testing.T) {
	svc, _, root := dispatchFixture(t)
	run, _, err := svc.Dispatch(DispatchRequest{
		Item:     domain.Item{ID: "78", Type: domain.ItemBug, Project: "Web 平台", Title: "附件失败", Status: "active"},
		Detail:   domain.ItemDetail{Attachments: []domain.DetailAttachment{{Name: "a.txt", URL: "http://x/a"}}},
		RunsRoot: root,
		Settings: Settings{ProjectsRoot: root, Client: ClientQoder, Timeout: 40 * time.Millisecond},
		Ctx:      context.Background(),
		FetchAttachment: func(context.Context, string) ([]byte, error) {
			return nil, errors.New("boom")
		},
	})
	if err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	events, _ := os.ReadFile(filepath.Join(run.Dir(), "events.jsonl"))
	if !strings.Contains(string(events), "attachment-error") {
		t.Fatal("attachment failure not recorded")
	}
}

func TestSaveAttachmentsLimitsAttemptsEvenWhenDownloadsFail(t *testing.T) {
	run, err := CreateRun(t.TempDir(), "task:79", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	attachments := make([]domain.DetailAttachment, maxAttachments+2)
	for i := range attachments {
		attachments[i] = domain.DetailAttachment{Name: fmt.Sprintf("%d.txt", i), URL: fmt.Sprintf("https://example.invalid/%d", i)}
	}
	calls := 0
	_, _, _ = SaveAttachments(context.Background(), run, domain.ItemDetail{Attachments: attachments}, func(context.Context, string) ([]byte, error) {
		calls++
		return nil, errors.New("simulated failure")
	})
	if calls != maxAttachments {
		t.Fatalf("attachment attempts = %d, want capped at %d", calls, maxAttachments)
	}
}

func TestCompleteFromReportReturnsPersistenceFailure(t *testing.T) {
	run, err := CreateRun(t.TempDir(), "task:80", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(run.Dir()); err != nil {
		t.Fatal(err)
	}
	_, completed, err := run.CompleteFromReport("## 问题分析\n本地模拟", "测试")
	if err == nil || completed {
		t.Fatalf("completion = %v, error = %v, want persistence error", completed, err)
	}
	if status := run.Status(); status.Status == "done" || status.ResultFound {
		t.Fatalf("failed persistence marked run complete: %+v", status)
	}
}

func TestCompleteFromReportDoesNotMarkDoneWhenStatusCannotBeSaved(t *testing.T) {
	run, err := CreateRun(t.TempDir(), "task:81", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	statusPath := filepath.Join(run.Dir(), "status.json")
	if err := os.Remove(statusPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(statusPath, 0o755); err != nil {
		t.Fatal(err)
	}
	_, completed, err := run.CompleteFromReport("## 问题分析\n本地模拟", "测试")
	if err == nil || completed {
		t.Fatalf("completion = %v, error = %v, want status persistence error", completed, err)
	}
	if status := run.Status(); status.Status == "done" || status.ResultFound {
		t.Fatalf("failed status persistence marked run complete: %+v", status)
	}
}

func TestMarkInjectedReportsStatusPersistenceFailure(t *testing.T) {
	run, err := CreateRun(t.TempDir(), "task:83", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	statusPath := filepath.Join(run.Dir(), "status.json")
	if err := os.Remove(statusPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(statusPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := run.MarkInjected("本地模拟"); err == nil {
		t.Fatal("MarkInjected error = nil, want status persistence error")
	}
	if status := run.Status(); status.Status != "launched" {
		t.Fatalf("failed transition changed in-memory status to %q", status.Status)
	}
}

func TestCallbackRejectsResultWhenPersistenceFails(t *testing.T) {
	run, err := CreateRun(t.TempDir(), "task:82", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	callback := startCallbackServer(run)
	if callback == nil {
		t.Fatal("callback server did not start")
	}
	defer callback.close()
	if err := os.RemoveAll(run.Dir()); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"runId":%q,"token":%q,"type":"completed","message":"## 问题分析\n模拟结果"}`, callback.runID, callback.token)
	request := httptest.NewRequest(http.MethodPost, "/agent/events", strings.NewReader(body))
	response := httptest.NewRecorder()
	callback.handleEvent(response, request)
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("callback status = %d, want %d", response.Code, http.StatusInternalServerError)
	}
	if status := run.Status(); status.Status == "done" || status.ResultFound {
		t.Fatalf("failed callback persistence marked run complete: %+v", status)
	}
}

// 发送键配置：ctrl+enter 走 Ctrl+回车，不再发普通回车。
func TestDispatchUsesConfiguredSendKey(t *testing.T) {
	svc, fake, root := dispatchFixture(t)
	finished := make(chan struct{}, 1)
	_, _, err := svc.Dispatch(DispatchRequest{
		Item:     domain.Item{ID: "109", Type: domain.ItemTask, Project: "Web 平台", Title: "发送键", Status: "doing"},
		RunsRoot: root,
		Settings: Settings{ProjectsRoot: root, Client: ClientZCode, Timeout: 40 * time.Millisecond, SendEnter: true, SendKey: "ctrl+enter"},
		Ctx:      context.Background(),
		OnFinish: func(string, string) { finished <- struct{}{} },
	})
	if err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	fake.mu.Lock()
	if fake.ctrlEntered != 1 || fake.entered != 0 {
		t.Fatalf("enter/ctrlEnter = %d/%d, want 0/1", fake.entered, fake.ctrlEntered)
	}
	fake.mu.Unlock()
	select {
	case <-finished:
	case <-time.After(3 * time.Second):
		t.Fatal("后台结果跟踪没有收尾")
	}
}

// ZCode 的 Enter 只换行时，自动改点「发送」按钮，不能假装已发送。
func TestZCodeAutoSendFallsBackToSendButton(t *testing.T) {
	svc, fake, root := dispatchFixture(t)
	fake.enterIneffective = true
	run, message, err := svc.Dispatch(DispatchRequest{
		Item:     domain.Item{ID: "110", Type: domain.ItemTask, Project: "Web 平台", Title: "回退发送", Status: "doing"},
		RunsRoot: root,
		Settings: Settings{ProjectsRoot: root, Client: ClientZCode, Timeout: 40 * time.Millisecond, SendEnter: true, SendKey: "enter"},
		Ctx:      context.Background(),
	})
	if err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	fake.mu.Lock()
	if fake.entered != 1 || fake.sendButton != 1 {
		t.Fatalf("enter/sendButton = %d/%d, want 1/1", fake.entered, fake.sendButton)
	}
	fake.mu.Unlock()
	if !strings.Contains(message, "发送（工作区") || strings.Contains(message, "未能确认发送") {
		t.Fatalf("message = %q", message)
	}
	events, err := os.ReadFile(filepath.Join(run.Dir(), "events.jsonl"))
	if err != nil {
		t.Fatalf("read events: %v", err)
	}
	if !strings.Contains(string(events), "发送按钮") {
		t.Fatalf("send fallback event missing: %s", events)
	}
}

// ZCode 4 多项目：在目标项目行内点「新建任务」，不能靠 Ctrl+N 落到别的项目。
func TestZCodeCreatesTaskInWorkspaceProjectRow(t *testing.T) {
	svc, fake, root := dispatchFixture(t)
	svc.newTaskInProject = func(_ uintptr, name string) (string, error) {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		fake.rowNewTask++
		return "新建任务", nil
	}
	run, _, err := svc.Dispatch(DispatchRequest{
		Item:     domain.Item{ID: "112", Type: domain.ItemTask, Project: "Web 平台", Title: "项目行新建", Status: "doing"},
		RunsRoot: root,
		Settings: Settings{ProjectsRoot: root, Client: ClientZCode, ExePath: "zcode.exe", Timeout: 40 * time.Millisecond},
		Ctx:      context.Background(),
	})
	if err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	fake.mu.Lock()
	if fake.rowNewTask != 1 || fake.newTask != 0 {
		t.Fatalf("rowNewTask/newTask = %d/%d, want 1/0", fake.rowNewTask, fake.newTask)
	}
	fake.mu.Unlock()
	events, err := os.ReadFile(filepath.Join(run.Dir(), "events.jsonl"))
	if err != nil {
		t.Fatalf("read events: %v", err)
	}
	if !strings.Contains(string(events), "已在项目「Web 平台」") {
		t.Fatalf("project row event missing: %s", events)
	}
}

func TestResolveWorkdirPrefersConfiguredCodePath(t *testing.T) {
	root := t.TempDir()
	code := filepath.Join(root, "repos", "demo")
	if err := os.MkdirAll(code, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	dir, brief, guide, err := ResolveWorkdir(root, "Demo 项目", map[string]string{"demo 项目": filepath.Join("repos", "demo")})
	if err != nil {
		t.Fatalf("ResolveWorkdir: %v", err)
	}
	if dir != code {
		t.Fatalf("workdir = %q, want %q", dir, code)
	}
	if !strings.Contains(brief, code) {
		t.Fatalf("brief = %q, want the code path", brief)
	}
	if strings.TrimSpace(guide) == "" {
		t.Fatal("guide should fall back to the default work rules")
	}

	if _, _, _, err := ResolveWorkdir(root, "Demo 项目", map[string]string{"demo 项目": "repos/missing"}); err == nil || !strings.Contains(err.Error(), "代码目录不存在") {
		t.Fatalf("missing code path error = %v", err)
	}
}

func TestDispatchRejectsNilService(t *testing.T) {
	var s *Service
	if _, _, err := s.Dispatch(DispatchRequest{}); err == nil || !strings.Contains(err.Error(), "未初始化") {
		t.Fatalf("nil service dispatch error = %v", err)
	}
}

// Qoder 等非 ZCode 客户端不走新会话路径：不按 Ctrl+N，启动参数为裸目录。
func TestDispatchKeepsLegacyFlowForQoder(t *testing.T) {
	svc, fake, root := dispatchFixture(t)
	fake.window = 0 // 未运行 → 走启动路径
	finished := make(chan struct{}, 1)
	_, _, err := svc.Dispatch(DispatchRequest{
		Item:     domain.Item{ID: "110", Type: domain.ItemTask, Project: "Web 平台", Title: "Qoder 流程", Status: "doing"},
		RunsRoot: root,
		Settings: Settings{ProjectsRoot: root, Client: ClientQoder, WindowTitle: "Qoder", ExePath: "qoder.exe", Timeout: 40 * time.Millisecond},
		Ctx:      context.Background(),
		OnFinish: func(string, string) { finished <- struct{}{} },
	})
	if err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	fake.mu.Lock()
	if fake.newTask != 0 {
		t.Fatalf("Qoder pressed Ctrl+N %d times", fake.newTask)
	}
	if len(fake.lastLaunch.Args) != 1 || fake.lastLaunch.Args[0] == "--open-workspace" {
		t.Fatalf("Qoder launch args = %v, want the bare directory", fake.lastLaunch.Args)
	}
	fake.mu.Unlock()
	select {
	case <-finished:
	case <-time.After(3 * time.Second):
		t.Fatal("后台结果跟踪没有收尾")
	}
}

// UIA 不可用时退回 Ctrl+N 新建会话。
func TestDispatchFallsBackToCtrlNWhenUIAFails(t *testing.T) {
	svc, fake, root := dispatchFixture(t)
	fake.invokeFails = true
	_, message, err := svc.Dispatch(DispatchRequest{
		Item:     domain.Item{ID: "111", Type: domain.ItemTask, Project: "Web 平台", Title: "UIA 回退", Status: "doing"},
		RunsRoot: root,
		Settings: Settings{ProjectsRoot: root, Client: ClientZCode, ExePath: "zcode.exe", Timeout: 40 * time.Millisecond},
		Ctx:      context.Background(),
	})
	if err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	_ = message
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.newTask != 1 {
		t.Fatalf("new task presses = %d, want 1 fallback", fake.newTask)
	}
	if fake.composerPlaceholder == "" {
		t.Fatal("composer not focused by placeholder after UIA fallback")
	}
}
