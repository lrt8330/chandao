package agentdispatch

import (
	"context"
	"errors"
	"fmt"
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
)

// Settings 是调度所需的全部配置；来自应用设置。
type Settings struct {
	ProjectsRoot string
	Client       ClientKind
	ExePath      string
	WindowTitle  string
	Timeout      time.Duration
	SendEnter    bool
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
}

// Service 串起「解析项目 → 组装 prompt → 落盘 run → 注入客户端窗口 →
// 跟踪 result.md」。全局同时只允许一个调度。
type Service struct {
	mu      sync.Mutex
	running bool
	// pollInterval 是 result.md 的轮询周期；测试可调小。
	pollInterval time.Duration

	// 注入接缝：测试时替换；生产实现见 inject_windows.go。
	launchApp    func(exePath string) error
	findWindow   func(titleKeyword string, wait time.Duration) (uintptr, bool)
	focusWindow  func(hwnd uintptr) bool
	setClipboard func(text string) (restore func(), ok bool)
	paste        func() bool
	pressEnter   func() bool
}

func NewService() *Service {
	s := &Service{pollInterval: 3 * time.Second}
	s.installPlatform()
	return s
}

// Dispatch 执行一次调度；注入阶段同步返回（可能等待窗口最长约 30 秒），
// 结果跟踪在后台 goroutine 继续，经 onFinish 通知。
func (s *Service) Dispatch(req DispatchRequest) (string, error) {
	if err := req.Settings.validate(); err != nil {
		return "", err
	}
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return "", errors.New("已有智能体任务在执行，请等它结束")
	}
	s.running = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.running = false
		s.mu.Unlock()
	}()

	dir, brief, guide, err := ResolveProjectDir(req.Settings.ProjectsRoot, req.Item.Project)
	if err != nil {
		return "", err
	}
	_ = dir
	now := time.Now()
	run, err := CreateRun(req.RunsRoot, req.Item.Key(), now)
	if err != nil {
		return "", err
	}
	prompt := BuildPrompt(req.Item, req.Detail, brief, guide, run.ResultPath())
	if err := run.WritePrompt(prompt); err != nil {
		return "", err
	}

	message, injected := s.inject(req.Settings, run, prompt)
	if injected {
		run.MarkInjected(message)
	} else {
		run.MarkDegraded(message)
	}

	go s.trackResult(req, run, injected, message)
	return message, nil
}

// inject 启动客户端（必要时）、找窗口、聚焦并粘贴；返回给用户的说明。
func (s *Service) inject(settings Settings, run *Run, prompt string) (string, bool) {
	title := settings.windowTitle()
	hwnd, found := s.findWindow(title, windowWaitQuick)
	if !found && strings.TrimSpace(settings.ExePath) != "" {
		if err := s.launchApp(settings.ExePath); err != nil {
			message := fmt.Sprintf("启动 %s 失败，prompt 已复制到剪贴板，请手动粘贴。", title)
			return message, false
		}
		run.Event(time.Now(), "launched", "已启动客户端 "+settings.ExePath)
		hwnd, found = s.findWindow(title, windowWaitTotal-windowWaitQuick)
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
	restore, ok := s.setClipboard(prompt)
	if !ok {
		return "剪贴板不可用，prompt 已保存在 " + run.Dir(), false
	}
	pasted := s.paste()
	if pasted && settings.SendEnter {
		s.pressEnter()
	}
	restore()
	if !pasted {
		return fmt.Sprintf("粘贴失败，prompt 已复制到剪贴板，请在 %s 中手动粘贴（Ctrl+V）。", title), false
	}
	suffix := ""
	if settings.SendEnter {
		suffix = " 并已发送"
	}
	return fmt.Sprintf("已把任务粘贴到 %s%s；结论请看客户端，或等 result.md 出现。", title, suffix), true
}

func (s *Service) copyOnly(text string) bool {
	restore, ok := s.setClipboard(text)
	if !ok {
		return false
	}
	restore()
	return true
}

// trackResult 跟踪 result.md 与完成状态；结束后回写 run 并回调。
func (s *Service) trackResult(req DispatchRequest, run *Run, injected bool, injectedMessage string) {
	ctx, cancel := context.WithTimeout(req.Ctx, req.Settings.Timeout)
	defer cancel()
	interval := s.pollInterval
	if interval <= 0 {
		interval = time.Second
	}
	report, found := WaitForResult(ctx, run, interval, nil)
	if !found {
		status := "timeout"
		if ctx.Err() != nil && !injected {
			status = "abandoned"
		}
		message := "等待结果超时；如已完成，请在客户端复制结论后手工整理。"
		if !injected {
			message = "任务未成功注入客户端且未出现 result.md。"
		}
		run.Finish(status, message, "", false, time.Now())
		if req.OnFinish != nil {
			req.OnFinish(status, message)
		}
		return
	}
	completion := parseCompletion(report)
	run.Finish("done", "已在 result.md 收到回报。", completion, true, time.Now())
	if req.OnFinish != nil {
		req.OnFinish("done", "智能体已回写 result.md（完成程度："+completion+"）")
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
