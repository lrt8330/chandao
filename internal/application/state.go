package application

import (
	"fmt"
	"time"

	"chandao/zentaotray/internal/domain"
)

const (
	minPollSeconds  = 30
	maxPollSeconds  = 300
	maxPopupSeconds = 60
)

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

// Configured 表示是否已具备发起调度所需的全部字段。
func (a AgentSettings) Configured() bool {
	return a.Client != "" && a.ProjectsDir != "" && a.ExePath != ""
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
}

// Validate rejects settings that cannot be used safely.
func (s Snapshot) Validate() error {
	if s.PollSeconds < minPollSeconds || s.PollSeconds > maxPollSeconds {
		return fmt.Errorf("poll seconds must be between %d and %d, got %d", minPollSeconds, maxPollSeconds, s.PollSeconds)
	}
	if s.PopupSeconds < 0 || s.PopupSeconds > maxPopupSeconds {
		return fmt.Errorf("popup seconds must be between 0 and %d, got %d", maxPopupSeconds, s.PopupSeconds)
	}
	if err := s.Agent.Validate(); err != nil {
		return err
	}
	return nil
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
