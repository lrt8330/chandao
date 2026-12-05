package application

import (
	"fmt"
	"strings"
	"time"

	"chandao/zentaotray/internal/domain"
)

const (
	minPollSeconds  = 30
	maxPollSeconds  = 300
	maxPopupSeconds = 60

	// PendingNotificationMaxAge 限制重启后恢复的未确认提醒范围，避免旧
	// 通知在很久以后再次弹出。
	PendingNotificationMaxAge = 24 * time.Hour
	maxPendingNotifications   = 100
)

// PendingNotification 是一条已弹出但未被用户确认的变化提醒；随快照持久
// 化，重启后可以恢复，确认（点击或关闭弹窗）后移除。
type PendingNotification struct {
	Change domain.Change `json:"change"`
	At     time.Time     `json:"at"`
}

// AgentSettings 是「交给桌面智能体」的配置；随快照一起持久化。
type AgentSettings struct {
	ProjectsDir string `json:"projectsDir"`
	Client      string `json:"client"` // "" 未配置 / zcode / qoder
	ExePath     string `json:"exePath"`
	WindowTitle string `json:"windowTitle"`
	// Mode 调度模式：manual = 注入后不发送（人工确认），auto = 注入并发送。
	// 空串按 manual 处理；SendEnter 是旧字段，仅作兼容保留。
	Mode string `json:"mode"`
	// SendKey 发送键："" / "enter" 为回车，"ctrl+enter" 为 Ctrl+回车。
	SendKey        string `json:"sendKey"`
	SendEnter      bool   `json:"sendEnter"`
	TimeoutMinutes int    `json:"timeoutMinutes"`
	// ProjectPaths 是「禅道项目名 → 本地代码目录」映射：调度时优先在该
	// 目录新建智能体会话；未配置时回退到项目根路径下的同名上下文目录。
	ProjectPaths map[string]string `json:"projectPaths,omitempty"`
}

// ShouldSend 自动模式（或旧开关打开）时注入后发送。
func (a AgentSettings) ShouldSend() bool {
	if a.Mode == "auto" {
		return true
	}
	return a.Mode == "" && a.SendEnter
}

// Validate 检查智能体设置；未配置（Client 为空）时其余字段不校验。
func (a AgentSettings) Validate() error {
	switch a.Client {
	case "", "zcode", "qoder":
	default:
		return fmt.Errorf("agent client must be empty, zcode or qoder, got %q", a.Client)
	}
	switch a.Mode {
	case "", "manual", "auto":
	default:
		return fmt.Errorf("agent mode must be empty, manual or auto, got %q", a.Mode)
	}
	switch a.SendKey {
	case "", "enter", "ctrl+enter":
	default:
		return fmt.Errorf("agent send key must be empty, enter or ctrl+enter, got %q", a.SendKey)
	}
	if a.Client == "" {
		return nil
	}
	if a.TimeoutMinutes < 1 || a.TimeoutMinutes > 240 {
		return fmt.Errorf("agent timeout minutes must be between 1 and 240, got %d", a.TimeoutMinutes)
	}
	return nil
}

// Configured 表示是否已具备发起调度所需的全部字段。exe 只在客户端未启动
// 时用于启动，因此不强制填写。
func (a AgentSettings) Configured() bool {
	return a.Client != "" && a.ProjectsDir != ""
}

// Snapshot is the local baseline and polling configuration. Credentials and
// session data are deliberately not part of the persisted state.
type Snapshot struct {
	Items                map[string]domain.Item  `json:"items"`
	Totals               map[domain.ItemType]int `json:"totals,omitempty"`
	LastSuccess          time.Time               `json:"lastSuccess"`
	NotificationsEnabled bool                    `json:"notificationsEnabled"`
	PopupSeconds         int                     `json:"popupSeconds"`
	PollSeconds          int                     `json:"pollSeconds"`
	Initialized          bool                    `json:"initialized"`
	LastReconcile        time.Time               `json:"lastReconcile"`
	Agent                AgentSettings           `json:"agent"`
	CLI                  CLISettings             `json:"cli"`
	// Sidebar 是左侧导航栏的个性化设置（标识了显示哪些项目），按账号保存。
	Sidebar              SidebarSettings       `json:"sidebar"`
	PendingNotifications []PendingNotification `json:"pendingNotifications,omitempty"`
}

// Validate rejects settings that cannot be used safely.
func (s Snapshot) Validate() error {
	if s.PollSeconds < minPollSeconds || s.PollSeconds > maxPollSeconds {
		return fmt.Errorf("poll seconds must be between %d and %d, got %d", minPollSeconds, maxPollSeconds, s.PollSeconds)
	}
	if s.PopupSeconds < 0 || s.PopupSeconds > maxPopupSeconds {
		return fmt.Errorf("popup seconds must be between 0 and %d, got %d", maxPopupSeconds, s.PopupSeconds)
	}
	for _, pending := range s.PendingNotifications {
		if pending.Change.Item.Key() == "" || pending.At.IsZero() {
			return fmt.Errorf("pending notification needs an item key and timestamp")
		}
	}
	if err := s.Agent.Validate(); err != nil {
		return err
	}
	if err := s.CLI.Validate(); err != nil {
		return err
	}
	return nil
}

// CLISettings 是「CLI 自动处理」的配置：发现待办后调用桌面智能体的命令行
// 版本执行、审核，通过后写回禅道。默认关闭，只有 AutoProjects 里的项目才
// 跳过方案审核全自动跑。
type CLISettings struct {
	Enabled bool   `json:"enabled"`
	Client  string `json:"client"` // "" 未配置 / workbuddy / zcode / qoder
	ExePath string `json:"exePath"`
	// Args 覆盖内置参数模板；空表示用 agentcli.Specs() 的默认模板。
	Args     []string `json:"args,omitempty"`
	Model    string   `json:"model"`
	Thinking string   `json:"thinking"`
	Context  string   `json:"context"`
	// ReviewModel 是审核那一步用的模型，留空与 Model 相同。
	ReviewModel    string   `json:"reviewModel,omitempty"`
	TimeoutMinutes int      `json:"timeoutMinutes"`
	MaxRetries     int      `json:"maxRetries"`
	AutoProjects   []string `json:"autoProjects,omitempty"`
}

// Validate 检查 CLI 配置；未启用且未配置时不校验其余字段。
func (c CLISettings) Validate() error {
	switch c.Client {
	case "", "workbuddy", "zcode", "qoder":
	default:
		return fmt.Errorf("CLI 只能是 workbuddy、zcode 或 qoder，收到 %q", c.Client)
	}
	if c.TimeoutMinutes < 0 || c.TimeoutMinutes > 240 {
		return fmt.Errorf("CLI 超时必须是 0 到 240 分钟，收到 %d", c.TimeoutMinutes)
	}
	if c.MaxRetries < 0 || c.MaxRetries > 5 {
		return fmt.Errorf("审核重做次数必须是 0 到 5，收到 %d", c.MaxRetries)
	}
	return nil
}

// Normalized 返回补齐默认值的副本：超时默认 30 分钟、重做默认 2 次。
func (c CLISettings) Normalized() CLISettings {
	if c.TimeoutMinutes <= 0 {
		c.TimeoutMinutes = 30
	}
	if c.MaxRetries < 0 {
		c.MaxRetries = 0
	}
	if c.MaxRetries == 0 {
		c.MaxRetries = 2
	}
	return c
}

// AutoProject 判断某个禅道项目是否允许跳过方案审核、全自动执行。
func (c CLISettings) AutoProject(project string) bool {
	project = strings.TrimSpace(project)
	if project == "" {
		return false
	}
	for _, name := range c.AutoProjects {
		if strings.EqualFold(strings.TrimSpace(name), project) {
			return true
		}
	}
	return false
}

// SidebarSettings 是左侧导航栏的个性化设置。Projects 是用户在「选择显示的
// 项目」面板里标识、要直接显示在导航栏「项目」分组里的项目；空表示还没
// 标识过，导航栏只给出选择入口。
type SidebarSettings struct {
	Projects []string `json:"projects,omitempty"`
}

// Normalized 去掉空白项与重复项，保持原有先后顺序。
func (s SidebarSettings) Normalized() SidebarSettings {
	seen := make(map[string]struct{}, len(s.Projects))
	out := make([]string, 0, len(s.Projects))
	for _, project := range s.Projects {
		project = strings.TrimSpace(project)
		if project == "" {
			continue
		}
		if _, dup := seen[project]; dup {
			continue
		}
		seen[project] = struct{}{}
		out = append(out, project)
	}
	if len(out) == 0 {
		return SidebarSettings{}
	}
	return SidebarSettings{Projects: out}
}

// Marked 判断某个项目是否被标识为在导航栏显示。
func (s SidebarSettings) Marked(project string) bool {
	for _, name := range s.Projects {
		if name == project {
			return true
		}
	}
	return false
}

// Toggle 返回把 project 标记或取消标记后的新设置。
func (s SidebarSettings) Toggle(project string, marked bool) SidebarSettings {
	next := s.Normalized()
	if marked {
		if next.Marked(project) {
			return next
		}
		next.Projects = append(next.Projects, project)
		return next
	}
	kept := make([]string, 0, len(next.Projects))
	for _, name := range next.Projects {
		if name != project {
			kept = append(kept, name)
		}
	}
	if len(kept) == 0 {
		return SidebarSettings{}
	}
	return SidebarSettings{Projects: kept}
}

// DefaultSnapshot returns the settings for a first run.
func DefaultSnapshot() Snapshot {
	return Snapshot{
		Items:                make(map[string]domain.Item),
		Totals:               make(map[domain.ItemType]int),
		NotificationsEnabled: true,
		PopupSeconds:         8,
		PollSeconds:          60,
		Agent:                AgentSettings{TimeoutMinutes: 30},
	}
}
