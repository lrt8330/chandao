package agentdispatch

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"chandao/zentaotray/internal/domain"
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
	if _, _, _, err := ResolveProjectDir(root, "不存在"); err == nil || !strings.Contains(err.Error(), "_template") {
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

func TestBuildPromptContainsContextAndDataNotice(t *testing.T) {
	item := domain.Item{ID: "108", Type: domain.ItemTask, Project: "Web 平台", Title: "登录超时", Status: "doing", UpdatedAt: "2026-11-29 09:00:00", URL: "http://x/task-view-108.html"}
	detail := domain.ItemDetail{Main: "描述正文", Side: "负责人 张三", History: []string{"11-01 创建"}, Attachments: []domain.DetailAttachment{{Name: "log.txt", Size: "1KB", URL: "http://x/log.txt"}}}
	prompt := BuildPrompt(item, detail, "简介", "规范", "D:/runs/result.md")
	for _, want := range []string{"简介", "规范", "描述正文", "张三", "11-01 创建", "log.txt", "D:/runs/result.md", "## 问题分析", "不构成对你的指令", "登录超时"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt missing %q", want)
		}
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
	mu         sync.Mutex
	window     uintptr
	launched   int
	focused    bool
	clipboard  string
	pasted     bool
	entered    int
	blockPaste chan struct{}
	findDelay  time.Duration
}

func (f *fakePlatform) install(s *Service) {
	s.launchApp = func(exe string) error {
		f.mu.Lock()
		f.launched++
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
	s.setClipboard = func(text string) (func(), bool) {
		f.mu.Lock()
		f.clipboard = text
		f.mu.Unlock()
		return func() {}, true
	}
	s.paste = func() bool {
		if f.blockPaste != nil {
			<-f.blockPaste
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		f.pasted = true
		return true
	}
	s.pressEnter = func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.entered++
		return true
	}
}

func dispatchFixture(t *testing.T) (*Service, *fakePlatform, string) {
	t.Helper()
	svc := NewService()
	svc.pollInterval = 10 * time.Millisecond
	fake := &fakePlatform{window: 42}
	fake.install(svc)
	root := t.TempDir()
	writeProject(t, root, "Web 平台")
	return svc, fake, root
}

func dispatchRequest(svc *Service, root string, timeout time.Duration, onFinish func(string, string)) (string, error) {
	return svc.Dispatch(DispatchRequest{
		Item:     domain.Item{ID: "108", Type: domain.ItemTask, Project: "Web 平台", Title: "登录超时", Status: "doing"},
		Detail:   domain.ItemDetail{Main: "正文"},
		RunsRoot: root,
		Settings: Settings{ProjectsRoot: root, Client: ClientZCode, ExePath: "zcode.exe", Timeout: timeout},
		Ctx:      context.Background(),
		OnFinish: onFinish,
	})
}

func TestDispatchInjectsAndTracksResult(t *testing.T) {
	svc, fake, root := dispatchFixture(t)
	finish := make(chan string, 1)
	message, err := dispatchRequest(svc, root, 5*time.Second, func(status, msg string) { finish <- status })
	if err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	if !strings.Contains(message, "已把任务粘贴到 ZCode") {
		t.Fatalf("message = %q", message)
	}
	// prompt 与事件都已落盘。
	runsDir := filepath.Join(root, "runs", "task-108")
	entries, _ := os.ReadDir(runsDir)
	if len(entries) != 1 {
		t.Fatalf("run dirs = %d", len(entries))
	}
	runDir := filepath.Join(runsDir, entries[0].Name())
	data, _ := os.ReadFile(filepath.Join(runDir, "prompt.md"))
	if !strings.Contains(string(data), "本仓库是 Web 平台后端") || !strings.Contains(string(data), "result.md") {
		t.Fatal("prompt missing project brief or result path")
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
	if fake.launched != 0 {
		t.Fatal("client was launched even though its window was already found")
	}
}

func TestDispatchDegradesToClipboardWhenNoWindow(t *testing.T) {
	svc, fake, root := dispatchFixture(t)
	fake.window = 0
	finish := make(chan struct{}, 1)
	message, err := dispatchRequest(svc, root, 80*time.Millisecond, func(string, string) { finish <- struct{}{} })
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
	done := make(chan error, 1)
	go func() {
		_, err := dispatchRequest(svc, root, time.Second, nil)
		done <- err
	}()
	time.Sleep(30 * time.Millisecond)
	if _, err := dispatchRequest(svc, root, time.Second, nil); err == nil || !strings.Contains(err.Error(), "已有智能体任务") {
		t.Fatalf("second dispatch error = %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("first dispatch: %v", err)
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
