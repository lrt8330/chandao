package agentdispatch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
)

// pacing 汇总注入流程里各阶段的等待时长。这些都是「给界面留时间」的经验
// 值，生产用 defaultPacing()；测试整体置零，让调度立即完成——否则固定
// sleep 会让测试在并行跑、机器繁忙时超时抖动。
type pacing struct {
	// session 是 Qoder 新建会话后等界面渲染的时长。
	session time.Duration
	// newTask 是 Ctrl+N 后等新会话输入框渲染的时长。
	newTask time.Duration
	// focus 是窗口聚焦后等焦点落到输入框的时长。
	focus time.Duration
	// selectAll 是全选旧草稿后、粘贴前的间隔。
	selectAll time.Duration
	// verify 是粘贴后读回输入框前的等待。
	verify time.Duration
	// retry 是粘贴失败重试前后的间隔。
	retry time.Duration
	// poll 是聚焦/读回这类轮询的间隔。
	poll time.Duration
	// clipboard 是粘贴后延迟恢复剪贴板的时长：webview 异步读取剪贴板，
	// 立刻恢复会让粘贴落空。
	clipboard time.Duration
}

func defaultPacing() pacing {
	return pacing{
		session:   900 * time.Millisecond,
		newTask:   1200 * time.Millisecond,
		focus:     1500 * time.Millisecond,
		selectAll: 150 * time.Millisecond,
		verify:    600 * time.Millisecond,
		retry:     300 * time.Millisecond,
		poll:      250 * time.Millisecond,
		clipboard: 900 * time.Millisecond,
	}
}

// sleepFor 是带零值判断的等待：pacing 置零时立即返回。
func sleepFor(d time.Duration) {
	if d > 0 {
		time.Sleep(d)
	}
}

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

// launchSpec 是一次客户端启动：ZCode 用 --open-workspace 精确打开项目，
// 其他客户端把工作目录作为首个参数（多数 Electron 客户端会打开该目录）。
type launchSpec struct {
	Exe  string
	Args []string
	Dir  string
}

// Service 串起「解析项目 → 组装 prompt → 落盘 run → 注入客户端窗口 →
// 跟踪 result.md」。全局同时只允许一个调度。
type Service struct {
	mu      sync.Mutex
	running bool
	// pollInterval 是 result.md 的轮询周期；测试可调小。
	pollInterval time.Duration
	// workspaceSettle 是切换工作区后等待界面稳定的时间；测试设为 0。
	workspaceSettle time.Duration
	// pace 是注入各阶段的等待时长；测试整体置零。
	pace pacing

	// processRunning 检查客户端进程是否已在运行；存在则不重复启动。
	processRunning func(exePath string) bool
	// readClipboard 读取剪贴板文本（剪贴板导入结果用）。
	readClipboard func() (string, bool)

	// 注入接缝：测试时替换；生产实现见 inject_windows.go。
	launchApp     func(spec launchSpec) error
	findWindow    func(titleKeyword string, wait time.Duration) (uintptr, bool)
	focusWindow   func(hwnd uintptr) bool
	clickWindowAt func(hwnd uintptr, rx, ry float64) bool
	// foreground 判断 hwnd 是否前台窗口：键盘事件只发给前台窗口，发键前
	// 必须复核，否则按键会落到别人窗口里。
	foreground   func(hwnd uintptr) bool
	setClipboard func(text string) (restore func(), ok bool)
	// 以下按键注入都带 hwnd：实现侧先校验前台再投递，测试替身据此断言。
	paste          func(hwnd uintptr) bool
	pressEnter     func(hwnd uintptr) bool
	pressCtrlEnter func(hwnd uintptr) bool
	// selectAll 在输入框聚焦后全选已有文字；粘贴会覆盖旧草稿。
	selectAll func(hwnd uintptr) bool
	// prepareSession 在 Qoder 侧栏按工作目录新建会话；其他客户端为 nil。
	prepareSession func(hwnd uintptr, workdir string) (workspace string, err error)
	pressNewTask   func(hwnd uintptr) bool
	// newTaskInProject 在指定项目行内点「新建任务」；ZCode 4 多项目时用它
	// 保证新会话归属目标项目（Ctrl+N 会落到当前活动项目）。
	newTaskInProject func(hwnd uintptr, projectName string) (string, error)
	// focusElement 按名称把焦点移到应用侧栏；focusComposer 聚焦输入框。
	focusElement  func(hwnd uintptr, namePart string) (string, error)
	focusComposer func(hwnd uintptr) (string, error)
	// invokeElement 按名称点击可访问性元素（ZCode 的「发送」按钮）。
	invokeElement func(hwnd uintptr, namePart string) (string, error)
	// focusComposerByText 按占位文案聚焦输入框（更精确）。
	focusComposerByText func(hwnd uintptr, placeholder string) (string, error)
	// readComposer 读取当前输入框文本（粘贴后校验）。
	readComposer func(hwnd uintptr) (string, bool)
}

func NewService() *Service {
	s := &Service{pollInterval: 3 * time.Second, workspaceSettle: 1500 * time.Millisecond, pace: defaultPacing()}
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

	// 注入完成后 Dispatch 就返回，但结果跟踪还在后台；并发标志由
	// trackResult 收尾释放。解析目录、建 run、写 prompt 失败属于早退，
	// 在这里释放，避免一次失败把服务永久锁死。
	handedOff := false
	defer func() {
		if !handedOff {
			s.releaseRunning()
		}
	}()

	workdir, _, _, err := ResolveWorkdir(req.Settings.ProjectsRoot, req.Item.Project, req.Settings.ProjectPaths)
	if err != nil {
		return nil, "", err
	}
	now := time.Now()
	run, err := CreateRun(req.RunsRoot, req.Item.Key(), now)
	if err != nil {
		return nil, "", err
	}
	// 附件先落盘（失败降级为仅清单），提示词里指向本地目录。
	attachmentsDir, savedFiles, attachErr := SaveAttachments(req.Ctx, run, req.Detail, req.FetchAttachment)
	if attachErr != nil {
		_ = run.Event(time.Now(), "attachments", "附件下载全部失败: "+attachErr.Error())
	}

	// 回传服务先起（失败自动降级），提示词里带连接信息。
	callback := startCallbackServer(run)
	prompt := BuildPrompt(req.Item, req.Detail, run.ResultPath(), CallbackInfo{
		URL: callbackURL(callback), Token: callbackToken(callback), RunID: callbackRunID(callback),
	}, attachmentsDirFor(attachmentsDir, savedFiles))
	if err := run.WritePrompt(prompt); err != nil {
		callback.close()
		return nil, "", err
	}

	message, injected := s.inject(req.Settings, run, prompt, workdir)
	var statusError error
	if injected {
		statusError = run.MarkInjected(message)
	} else {
		statusError = run.MarkDegraded(message)
	}
	if statusError != nil {
		message += "（运行状态保存失败：" + statusError.Error() + "）"
	}

	handedOff = true
	go s.trackResult(req, run, callback, injected, message)
	return run, message, nil
}

// releaseRunning 释放全局并发标志；重复调用无害。
func (s *Service) releaseRunning() {
	s.mu.Lock()
	s.running = false
	s.mu.Unlock()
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
// ZCode 桌面端走专门路径：--open-workspace 精确打开项目工作区，Ctrl+N
// 新建会话后再注入（源码确认：--open-workspace 由 kn(argv) 解析，单实例
// 转发给运行中的窗口）。
func (s *Service) inject(settings Settings, run *Run, prompt, workdir string) (string, bool) {
	title := settings.windowTitle()
	hwnd, found := s.findWindow(title, windowWaitQuick)
	openedWorkspace := false

	if settings.Client == ClientZCode && strings.TrimSpace(settings.ExePath) != "" && workdir != "" {
		// 无论 ZCode 是否已运行，都先让它打开/切换到目标工作区。
		// 路径必须是 Windows 原生分隔符：ZCode 用字符串比较项目根与任务
		// cwd，正斜杠会导致 project.cwd-not-in-roots。
		nativeWorkdir := filepath.FromSlash(workdir)
		if err := s.launchApp(launchSpec{Exe: settings.ExePath, Args: []string{"--open-workspace", nativeWorkdir}, Dir: workdir}); err != nil {
			_ = run.Event(time.Now(), "open-failed", "打开工作区失败: "+err.Error())
			if !found {
				if s.copyOnly(prompt) {
					return fmt.Sprintf("启动 %s 失败，prompt 已复制到剪贴板，请手动粘贴。", title), false
				}
				return "启动客户端失败，prompt 已保存在 " + run.Dir(), false
			}
		} else {
			openedWorkspace = true
			_ = run.Event(time.Now(), "opened", "已请求 ZCode 打开工作区 "+workdir)
			if !found {
				hwnd, found = s.findWindow(title, windowWaitTotal)
			}
		}
	} else if !found && strings.TrimSpace(settings.ExePath) != "" {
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
			spec := launchSpec{Exe: settings.ExePath, Dir: workdir}
			if workdir != "" {
				spec.Args = []string{workdir}
			}
			if err := s.launchApp(spec); err != nil {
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
	// Qoder：按工作目录在侧栏新建项目会话（工作区映射 + UIA）。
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
		_ = run.Event(time.Now(), "session", "已在 Qoder 工作区 "+name+" 新建会话")
		sleepFor(s.pace.session)
	}

	if settings.Client == ClientZCode {
		// 工作区切换是异步的：过早新建任务会挂到旧项目，发送时 ZCode
		// 报 project.cwd-not-in-roots。给界面留出切换时间。
		if openedWorkspace && s.workspaceSettle > 0 {
			time.Sleep(s.workspaceSettle)
		}
		createdInProject := false
		projectName := filepath.Base(filepath.Clean(workdir))
		if s.newTaskInProject != nil && projectName != "" && projectName != "." {
			name, err := s.newTaskInProject(hwnd, projectName)
			if err == nil {
				createdInProject = true
				_ = run.Event(time.Now(), "new-task", "已在项目「"+projectName+"」点击「"+name+"」")
			} else {
				_ = run.Event(time.Now(), "new-task-fallback", "项目行内新建任务失败，回退 Ctrl+N："+err.Error())
			}
		}
		// 回退路径：先把键盘焦点移到应用侧栏（脱离内嵌 webview），再发
		// Ctrl+N——直接发会被 webview 吞掉（实测）。切工作区有过渡，聚焦
		// 要轮询重试。Ctrl+N 建在当前活动项目，多项目时可能落到别的项目。
		focusedSidebar := false
		if !createdInProject {
			if s.focusElement != nil {
				for attempt := 0; attempt < 12 && !focusedSidebar; attempt++ {
					for _, name := range []string{"任务列表", "项目"} {
						if hit, err := s.focusElement(hwnd, name); err == nil {
							focusedSidebar = true
							_ = run.Event(time.Now(), "new-task", "已聚焦「"+hit+"」")
							break
						}
					}
					if !focusedSidebar {
						sleepFor(s.pace.poll)
					}
				}
			}
			if s.pressNewTask != nil {
				if !s.pressNewTask(hwnd) {
					_ = run.Event(time.Now(), "new-task", "Ctrl+N 未发出：窗口不在前台")
				} else {
					_ = run.Event(time.Now(), "new-task", "已发送 Ctrl+N 新建会话")
				}
			}
			if !focusedSidebar {
				_ = run.Event(time.Now(), "new-task", "未能聚焦侧栏，Ctrl+N 可能未生效")
			}
		}
		sleepFor(s.pace.newTask)
		// 等新会话输入框就绪后再聚焦（能读到编辑控件说明已渲染）。
		if s.readComposer != nil {
			for attempt := 0; attempt < 20; attempt++ {
				if _, ok := s.readComposer(hwnd); ok {
					break
				}
				sleepFor(s.pace.poll)
			}
		}
		composerFocused := false
		if s.focusComposerByText != nil {
			for _, placeholder := range []string{"向 ZCode 提问", "Ask ZCode"} {
				if name, err := s.focusComposerByText(hwnd, placeholder); err == nil {
					composerFocused = true
					_ = run.Event(time.Now(), "composer", "已聚焦输入框："+name)
					break
				}
			}
		}
		if !composerFocused && s.focusComposer != nil {
			if name, err := s.focusComposer(hwnd); err == nil {
				composerFocused = true
				_ = run.Event(time.Now(), "composer", "已聚焦首个可编辑控件："+name)
			}
		}
		// UIA 报告「已聚焦」只说明找到了控件并调用了 SetFocus，不代表键盘
		// 焦点真的落在输入框上。继续发键前复核前台窗口，否则 Ctrl+A/Ctrl+V
		// 会落到当时真正的前台窗口。
		if composerFocused && s.foreground != nil && !s.foreground(hwnd) {
			composerFocused = false
			_ = run.Event(time.Now(), "composer-unfocused", "输入框已定位但窗口不在前台，停止注入按键")
		}
		// 复用任务页时输入框可能残留旧草稿：先全选再粘贴覆盖，避免新旧
		// 提示词拼在一起。只在输入框确有内容时才发 Ctrl+A——空输入框没有
		// 全选的必要，而误发到别的窗口会全选用户的文字。
		if composerFocused && s.selectAll != nil && s.readComposer != nil {
			if text, ok := s.readComposer(hwnd); ok && strings.TrimSpace(text) != "" {
				if !s.selectAll(hwnd) {
					_ = run.Event(time.Now(), "select-all-skipped", "窗口不在前台，跳过全选")
				}
				sleepFor(s.pace.selectAll)
			}
		}
	} else {
		sleepFor(s.pace.focus)
		// Qoder 的新任务页会把焦点交给输入框；再点一次可能落到模型/分支
		// 工具栏上把焦点带走，所以新建会话后直接粘贴。
		if workspace == "" {
			clickX, clickY := settings.ClickX, settings.ClickY
			if clickX == 0 && clickY == 0 {
				clickX, clickY = defaultClickX, defaultClickY
			}
			if clickX >= 0 && clickY >= 0 && !s.clickWindowAt(hwnd, clickX, clickY) {
				_ = run.Event(time.Now(), "click-failed", "输入框点击失败，粘贴可能落空")
			}
		}
	}
	restore, ok := s.setClipboard(prompt)
	if !ok {
		return "剪贴板不可用，prompt 已保存在 " + run.Dir(), false
	}
	pasted := s.paste(hwnd)
	// ZCode：粘贴后读回输入框校验；为空则重试一次，仍为空按失败降级，
	// 不能乐观报成功（提示词留在剪贴板等人工粘贴）。
	if pasted && settings.Client == ClientZCode && s.readComposer != nil && s.focusComposer != nil {
		sleepFor(s.pace.verify)
		if text, ok := s.readComposer(hwnd); !ok || strings.TrimSpace(text) == "" {
			_ = run.Event(time.Now(), "composer-retry", "粘贴未落进输入框，重试一次")
			s.focusComposer(hwnd)
			sleepFor(s.pace.retry)
			pasted = s.paste(hwnd)
			sleepFor(s.pace.retry)
			if final, ok := s.readComposer(hwnd); !ok || strings.TrimSpace(final) == "" {
				_ = s.copyOnly(prompt)
				return "ZCode 新会话已打开，但未能确认输入框收到内容；prompt 已复制到剪贴板，请手动粘贴。", false
			}
		}
		_ = run.Event(time.Now(), "composer-verified", "输入框已确认收到提示词")
	}
	sendConfirmed := true
	if pasted && settings.SendEnter {
		sendConfirmed = s.sendPrompt(hwnd, settings, prompt, run)
	}
	if pasted {
		// webview 异步读取剪贴板：立刻恢复旧内容会抢在读取之前，导致粘贴
		// 落空。延迟恢复；降级路径（copyOnly）则完全不恢复。
		time.AfterFunc(s.pace.clipboard, restore)
	} else {
		restore()
	}
	if !pasted {
		return fmt.Sprintf("粘贴失败，prompt 已复制到剪贴板，请在 %s 中手动粘贴（Ctrl+V）。", title), false
	}
	if workspace != "" {
		if settings.SendEnter {
			if !sendConfirmed {
				return fmt.Sprintf("已在 Qoder 工作区 %s 中新建会话并填入任务，但未能确认发送（目标代码目录 %s）；请在 Qoder 中检查后手动发送。", workspace, workdir), true
			}
			return fmt.Sprintf("已在 Qoder 工作区 %s 中新建会话并发送（目标代码目录 %s）；result.md 出现后会通知你。", workspace, workdir), true
		}
		return fmt.Sprintf("已在 Qoder 工作区 %s 中新建会话并粘贴任务（目标代码目录 %s，未发送，请人工确认后再发送）；result.md 出现后会通知你。", workspace, workdir), true
	}
	channel := "中"
	if settings.Client == ClientZCode {
		channel = " 的新会话中"
	}
	if settings.SendEnter {
		if !sendConfirmed {
			return fmt.Sprintf("已在 %s%s填入任务，但未能确认发送（工作区 %s）；请在 %s 中检查后手动发送。", title, channel, workdir, title), true
		}
		return fmt.Sprintf("已在 %s%s发送（工作区 %s）；result.md 出现后会通知你。", title, channel, workdir), true
	}
	return fmt.Sprintf("已在 %s%s粘贴（工作区 %s，未发送，请人工确认后再发送）；result.md 出现后会通知你。", title, channel, workdir), true
}

// sendPrompt 在自动模式下发送输入框内容。各客户端/版本的发送键不同，
// 单一按键可能只换行或落空：先按配置发送，再依次尝试「发送」按钮、
// Ctrl+Enter、Enter，直到输入框清空（或焦点离开输入框）。
func (s *Service) sendPrompt(hwnd uintptr, settings Settings, prompt string, run *Run) bool {
	type attempt struct {
		name string
		send func() bool
	}
	var attempts []attempt
	if settings.SendKey == "ctrl+enter" {
		attempts = append(attempts, attempt{"Ctrl+Enter", func() bool { return s.pressCtrlEnter(hwnd) }})
	} else {
		attempts = append(attempts, attempt{"Enter", func() bool { return s.pressEnter(hwnd) }})
	}
	button := s.invokeElement
	if settings.Client != ClientZCode {
		button = nil
	}
	if button != nil {
		attempts = append(attempts, attempt{"发送按钮", func() bool {
			_, err := button(hwnd, "发送")
			if err != nil {
				_, err = button(hwnd, "Send")
			}
			return err == nil
		}})
	}
	if settings.SendKey != "ctrl+enter" {
		attempts = append(attempts, attempt{"Ctrl+Enter", func() bool { return s.pressCtrlEnter(hwnd) }})
	} else {
		attempts = append(attempts, attempt{"Enter", func() bool { return s.pressEnter(hwnd) }})
	}
	for _, candidate := range attempts {
		if candidate.send == nil || !candidate.send() {
			continue
		}
		if s.composerCleared(hwnd, prompt) {
			_ = run.Event(time.Now(), "sent", "已通过「"+candidate.name+"」发送")
			return true
		}
	}
	_ = run.Event(time.Now(), "send-unconfirmed", "提示词仍在输入框，未能确认发送")
	return false
}

// composerCleared 轮询读回输入框：清空或已不含提示词开头即视为已发送。
// 焦点被发送按钮带走时读不到，先按占位文案重新聚焦再读，避免把
// 「发送失败、文字还在」误判成已发送。
func (s *Service) composerCleared(hwnd uintptr, prompt string) bool {
	if s.readComposer == nil {
		return true
	}
	marker := strings.TrimSpace(prompt)
	if runes := []rune(marker); len(runes) > 40 {
		marker = string(runes[:40])
	}
	cleared := func(text string) bool {
		return strings.TrimSpace(text) == "" || !strings.Contains(text, marker)
	}
	for attempt := 0; attempt < 4; attempt++ {
		sleepFor(s.pace.poll)
		text, ok := s.readComposer(hwnd)
		if ok {
			if cleared(text) {
				return true
			}
			continue
		}
		if s.focusComposerByText == nil {
			return false
		}
		if _, err := s.focusComposerByText(hwnd, "向 ZCode 提问"); err != nil {
			if _, err := s.focusComposerByText(hwnd, "Ask ZCode"); err != nil {
				continue
			}
		}
		sleepFor(s.pace.retry)
		if text, ok := s.readComposer(hwnd); ok && cleared(text) {
			return true
		}
	}
	return false
}

// ImportClipboard 从剪贴板导入回报，作为最近一次运行的结果收尾。
// 剪贴板里必须有以「## 问题分析」开头的正式回报。
func (s *Service) ImportClipboard(run *Run) (string, error) {
	text, ok := s.readClipboard()
	if !ok {
		return "", errors.New("无法读取剪贴板内容")
	}
	completion, ok, err := run.CompleteFromReport(text, "剪贴板导入")
	if err != nil {
		return "", err
	}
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

	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(s.releaseRunning) }
	// 兜底：异常返回也不能把并发标志留在 true。
	defer release()

	finish := func(status, message string) {
		// 先释放再回调：OnFinish 里可以直接发起下一次调度。
		release()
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
			if err := run.Finish("timeout", message, "", false, time.Now()); err != nil {
				finish("error", "运行超时状态未能保存："+err.Error())
				return
			}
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
			completion, completed, err := run.CompleteFromReport(report, "result.md")
			if err != nil {
				finish("error", "结果已读取，但运行记录保存失败："+err.Error())
				return
			}
			if !completed {
				continue
			}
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
