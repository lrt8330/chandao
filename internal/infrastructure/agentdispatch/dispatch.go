package agentdispatch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"chandao/zentaotray/internal/domain"
)

// ClientKind 支持的桌面智能体客户端。
type ClientKind string

const (
	ClientZCode ClientKind = "zcode"
	ClientQoder ClientKind = "qoder"
)

// DefaultWindowTitle 各客户端默认的窗口标题关键字。
var DefaultWindowTitle = map[ClientKind]string{
	ClientZCode: "ZCode",
	ClientQoder: "Qoder",
}

const (
	windowWaitTotal = 30 * time.Second
	windowWaitQuick = 3 * time.Second

	// defaultClickX/Y 是粘贴前点击的窗口相对位置（Electron 聊天客户端的
	// 输入框通常在底部居中）。置为负数可禁用点击。
	defaultClickX = 0.50
	defaultClickY = 0.85

	// focusSettle 等待窗口内部完成初始化并把焦点交给输入框。
	focusSettle = 1500 * time.Millisecond
)

// Settings 是调度所需的全部配置；来自应用设置。
type Settings struct {
	ProjectsRoot string
	Client       ClientKind
	ExePath      string
	WindowTitle  string
	Timeout      time.Duration
	SendEnter    bool
	// SendKey 发送键："" / "enter" 回车，"ctrl+enter" Ctrl+回车。
	SendKey string
	// ClickX/ClickY 覆盖默认点击比例；负数禁用点击。
	ClickX float64
	ClickY float64
	// ProjectPaths 是禅道项目名 → 本地代码目录；调度时在该目录新建会话。
	ProjectPaths map[string]string
}

func (s Settings) windowTitle() string {
	if title := strings.TrimSpace(s.WindowTitle); title != "" {
		return title
	}
	if title, ok := DefaultWindowTitle[s.Client]; ok {
		return title
	}
	return ""
}

func (s Settings) validate() error {
	switch s.Client {
	case ClientZCode, ClientQoder:
	default:
		return errors.New("智能体客户端必须是 zcode 或 qoder")
	}
	if strings.TrimSpace(s.ProjectsRoot) == "" {
		return errors.New("未配置项目目录根路径")
	}
	if s.windowTitle() == "" {
		return errors.New("未配置客户端窗口标题关键字")
	}
	if s.Timeout <= 0 {
		return errors.New("结果等待超时必须大于 0")
	}
	return nil
}

// DispatchRequest 是一次调度的全部输入。
type DispatchRequest struct {
	Item     domain.Item
	Detail   domain.ItemDetail
	RunsRoot string
	Settings Settings
	Ctx      context.Context
	OnFinish func(status, message string)
	// FetchAttachment 下载同源附件（运行时经网关注入）；nil 跳过下载。
	FetchAttachment func(ctx context.Context, rawURL string) ([]byte, error)
}

// Service 串起「解析项目 → 组装 prompt → 落盘 run → 注入客户端窗口 →
// 跟踪 result.md」。全局同时只允许一个调度。
type Service struct {
	mu      sync.Mutex
	running bool
	// pollInterval 是 result.md 的轮询周期；测试可调小。
	pollInterval time.Duration

	// processRunning 检查客户端进程是否已在运行；存在则不重复启动。
	processRunning func(exePath string) bool
	// readClipboard 读取剪贴板文本（剪贴板导入结果用）。
	readClipboard func() (string, bool)

	// 注入接缝：测试时替换；生产实现见 inject_windows.go。
	launchApp      func(exePath, workdir string) error
	findWindow     func(titleKeyword string, wait time.Duration) (uintptr, bool)
	focusWindow    func(hwnd uintptr) bool
	clickWindowAt  func(hwnd uintptr, rx, ry float64) bool
	setClipboard   func(text string) (restore func(), ok bool)
	paste          func() bool
	pressEnter     func() bool
	pressCtrlEnter func() bool
	// prepareSession 在 Qoder 侧栏按工作目录新建会话；其他客户端为 nil。
	prepareSession func(hwnd uintptr, workdir string) (workspace string, err error)
}

func NewService() *Service {
	s := &Service{pollInterval: 3 * time.Second}
	s.installPlatform()
	return s
}

// Dispatch 执行一次调度；注入阶段同步返回（可能等待窗口最长约 30 秒），
// 结果跟踪在后台 goroutine 继续，经 onFinish 通知。返回的 run 供界面
// 查询状态与剪贴板导入。
func (s *Service) Dispatch(req DispatchRequest) (*Run, string, error) {
	if s == nil {
		return nil, "", errors.New("智能体调度服务未初始化，请重启应用")
	}
	if err := req.Settings.validate(); err != nil {
		return nil, "", err
	}
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return nil, "", errors.New("已有智能体任务在执行，请等它结束")
	}
	s.running = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.running = false
		s.mu.Unlock()
	}()

	workdir, brief, guide, err := ResolveWorkdir(req.Settings.ProjectsRoot, req.Item.Project, req.Settings.ProjectPaths)
	if err != nil {
		return nil, "", err
	}
	now := time.Now()
	run, err := CreateRun(req.RunsRoot, req.Item.Key(), now)
	if err != nil {
		return nil, "", err
	}
	// 附件先落盘（失败降级为仅清单），提示词里指向本地目录。
	attachmentsDir, savedFiles, attachErr := SaveAttachments(run, req.Detail, req.FetchAttachment)
	if attachErr != nil {
		_ = run.Event(time.Now(), "attachments", "附件下载全部失败: "+attachErr.Error())
	}

	// 回传服务先起（失败自动降级），提示词里带连接信息。
	callback := startCallbackServer(run)
	prompt := BuildPrompt(req.Item, req.Detail, brief, guide, workdir, run.ResultPath(), CallbackInfo{
		URL: callbackURL(callback), Token: callbackToken(callback), RunID: callbackRunID(callback),
	}, attachmentsDirFor(attachmentsDir, savedFiles))
	if err := run.WritePrompt(prompt); err != nil {
		callback.close()
		return nil, "", err
	}

	message, injected := s.inject(req.Settings, run, prompt, workdir)
	if injected {
		run.MarkInjected(message)
	} else {
		run.MarkDegraded(message)
	}

	go s.trackResult(req, run, callback, injected, message)
	return run, message, nil
}

// attachmentsDirFor 返回提示词里展示的附件目录；无附件时为空。
func attachmentsDirFor(dir string, saved []string) string {
	if len(saved) == 0 {
		return ""
	}
	return dir
}

func callbackURL(cs *callbackServer) string {
	if cs == nil {
		return ""
	}
	return cs.url
}

func callbackToken(cs *callbackServer) string {
	if cs == nil {
		return ""
	}
	return cs.token
}

func callbackRunID(cs *callbackServer) string {
	if cs == nil {
		return ""
	}
	return cs.runID
}

// inject 启动客户端（必要时）、找窗口、聚焦并粘贴；返回给用户的说明。
func (s *Service) inject(settings Settings, run *Run, prompt, workdir string) (string, bool) {
	title := settings.windowTitle()
	hwnd, found := s.findWindow(title, windowWaitQuick)
	if !found && strings.TrimSpace(settings.ExePath) != "" {
		if s.processRunning(settings.ExePath) {
			// 客户端进程已在运行（可能最小化到托盘）：不重复打开，等窗口出现。
			run.Event(time.Now(), "waiting", "客户端进程已在运行，等待其窗口")
			hwnd, found = s.findWindow(title, windowWaitTotal-windowWaitQuick)
			if !found {
				if s.copyOnly(prompt) {
					return fmt.Sprintf("%s 进程在运行但窗口未出现，prompt 已复制到剪贴板，请手动粘贴。", title), false
				}
				return "客户端进程在运行但窗口未出现，prompt 已保存在 " + run.Dir(), false
			}
		} else {
			if err := s.launchApp(settings.ExePath, workdir); err != nil {
				message := fmt.Sprintf("启动 %s 失败，prompt 已复制到剪贴板，请手动粘贴。", title)
				return message, false
			}
			run.Event(time.Now(), "launched", "已启动客户端 "+settings.ExePath+"，目标目录 "+workdir)
			hwnd, found = s.findWindow(title, windowWaitTotal-windowWaitQuick)
		}
	}
	if !found {
		if s.copyOnly(prompt) {
			return fmt.Sprintf("未找到 %s 窗口，prompt 已复制到剪贴板，请手动粘贴。", title), false
		}
		return "未找到客户端窗口且剪贴板不可用，prompt 已保存在 " + run.Dir(), false
	}
	if !s.focusWindow(hwnd) {
		if s.copyOnly(prompt) {
			return fmt.Sprintf("无法聚焦 %s 窗口，prompt 已复制到剪贴板，请手动粘贴。", title), false
		}
		return "无法聚焦客户端窗口，prompt 已保存在 " + run.Dir(), false
	}
	workspace := ""
	if settings.Client == ClientQoder && strings.TrimSpace(workdir) != "" && s.prepareSession != nil {
		name, err := s.prepareSession(hwnd, workdir)
		if err != nil {
			message := fmt.Sprintf("未能在 Qoder 中新建项目会话：%v。prompt 已复制到剪贴板，可手动粘贴。", err)
			if s.copyOnly(prompt) {
				return message, false
			}
			return "未能在 Qoder 中新建项目会话，prompt 已保存在 " + run.Dir(), false
		}
		workspace = name
		run.Event(time.Now(), "session", "已在 Qoder 工作区 "+name+" 新建会话")
		time.Sleep(900 * time.Millisecond)
	}
	time.Sleep(focusSettle)
	// Qoder 的新任务页会把焦点交给输入框；再点一次可能落到模型/分支
	// 工具栏上把焦点带走，所以新建会话后直接粘贴。
	if workspace == "" {
		clickX, clickY := settings.ClickX, settings.ClickY
		if clickX == 0 && clickY == 0 {
			clickX, clickY = defaultClickX, defaultClickY
		}
		if clickX >= 0 && clickY >= 0 && !s.clickWindowAt(hwnd, clickX, clickY) {
			run.Event(time.Now(), "click-failed", "输入框点击失败，粘贴可能落空")
		}
	}
	restore, ok := s.setClipboard(prompt)
	if !ok {
		return "剪贴板不可用，prompt 已保存在 " + run.Dir(), false
	}
	pasted := s.paste()
	if pasted && settings.SendEnter {
		if settings.SendKey == "ctrl+enter" {
			s.pressCtrlEnter()
		} else {
			s.pressEnter()
		}
	}
	if pasted {
		// webview 异步读取剪贴板：立刻恢复旧内容会抢在读取之前，导致粘贴
		// 落空。延迟恢复；降级路径（copyOnly）则完全不恢复。
		time.AfterFunc(900*time.Millisecond, restore)
	} else {
		restore()
	}
	if !pasted {
		return fmt.Sprintf("粘贴失败，prompt 已复制到剪贴板，请在 %s 中手动粘贴（Ctrl+V）。", title), false
	}
	if workspace != "" {
		if settings.SendEnter {
			return fmt.Sprintf("已在 Qoder 工作区 %s 中新建会话并发送（目标代码目录 %s）；result.md 出现后会通知你。", workspace, workdir), true
		}
		return fmt.Sprintf("已在 Qoder 工作区 %s 中新建会话并粘贴任务（目标代码目录 %s，未发送，请人工确认后再发送）；result.md 出现后会通知你。", workspace, workdir), true
	}
	if settings.SendEnter {
		return fmt.Sprintf("已发送到 %s（目标代码目录 %s）；result.md 出现后会通知你。", title, workdir), true
	}
	return fmt.Sprintf("已把任务粘贴到 %s（目标代码目录 %s，未发送，请人工确认后再发送）；result.md 出现后会通知你。", title, workdir), true
}

// ImportClipboard 从剪贴板导入回报，作为最近一次运行的结果收尾。
// 剪贴板里必须有以「## 问题分析」开头的正式回报。
func (s *Service) ImportClipboard(run *Run) (string, error) {
	text, ok := s.readClipboard()
	if !ok {
		return "", errors.New("无法读取剪贴板内容")
	}
	completion, ok := run.CompleteFromReport(text, "剪贴板导入")
	if !ok {
		return "", errors.New("剪贴板里没有以「## 问题分析」开头的回报")
	}
	return "已导入回报，完成程度：" + completion, nil
}

// copyOnly 降级路径：prompt 留在剪贴板里等用户手动粘贴，不恢复旧内容。
func (s *Service) copyOnly(text string) bool {
	_, ok := s.setClipboard(text)
	return ok
}

// trackResult 跟踪结果回收的三条通道（result.md 轮询、回传 API、剪贴板
// 导入），任何一条完成 run 都立即回调；超时收尾。
func (s *Service) trackResult(req DispatchRequest, run *Run, callback *callbackServer, injected bool, injectedMessage string) {
	ctx, cancel := context.WithTimeout(req.Ctx, req.Settings.Timeout)
	defer cancel()
	defer callback.close()
	ticker := time.NewTicker(s.pollInterval)
	defer ticker.Stop()
	if s.pollInterval <= 0 {
		ticker.Reset(time.Second)
	}

	finish := func(status, message string) {
		if req.OnFinish != nil {
			req.OnFinish(status, message)
		}
	}

	for {
		select {
		case <-ctx.Done():
			if st := run.Status(); st.Status == "done" {
				finish("done", st.Message)
				return
			}
			message := "等待结果超时；如已完成，请在客户端复制结论后手工整理。"
			if !injected {
				message = "任务未成功注入客户端且未出现 result.md。"
			}
			run.Finish("timeout", message, "", false, time.Now())
			finish("timeout", message)
			return
		case <-ticker.C:
			// 回传 API 或剪贴板导入可能已经收尾。
			if st := run.Status(); !st.FinishedAt.IsZero() {
				finish(st.Status, st.Message)
				return
			}
			data, err := os.ReadFile(run.ResultPath())
			if err != nil {
				continue
			}
			report, ok := ExtractReport(string(data))
			if !ok {
				continue
			}
			completion, _ := run.CompleteFromReport(report, "result.md")
			finish("done", "已在 result.md 收到回报（完成程度："+completion+"）")
			return
		}
	}
}

// parseCompletion 从回报文本里找「完成程度」一行，找不到则返回未知。
func parseCompletion(report string) string {
	for _, line := range strings.Split(report, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "- ") && strings.Contains(line, "完全解决") {
			return "完全解决"
		}
	}
	if strings.Contains(report, "完全解决") {
		return "完全解决"
	}
	if strings.Contains(report, "部分解决") {
		return "部分解决"
	}
	if strings.Contains(report, "无法解决") {
		return "无法解决"
	}
	return "未知"
}
