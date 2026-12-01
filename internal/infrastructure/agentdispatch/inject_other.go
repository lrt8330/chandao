//go:build !windows

// 非 Windows 平台仅保留降级行为：复制到剪贴板都不可用，调度返回提示。
package agentdispatch

import (
	"errors"
	"time"
)

func (s *Service) installPlatform() {
	s.processRunning = func(string) bool { return false }
	s.readClipboard = func() (string, bool) { return "", false }
	s.launchApp = func(string, string) error { return errors.New("桌面智能体调度仅支持 Windows") }
	s.findWindow = func(string, time.Duration) (uintptr, bool) { return 0, false }
	s.focusWindow = func(uintptr) bool { return false }
	s.foreground = func(uintptr) bool { return false }
	s.clickWindowAt = func(uintptr, float64, float64) bool { return false }
	s.setClipboard = func(string) (func(), bool) { return func() {}, false }
	s.paste = func(uintptr) bool { return false }
	s.pressEnter = func(uintptr) bool { return false }
	s.pressCtrlEnter = func(uintptr) bool { return false }
	s.pressNewTask = func(uintptr) bool { return false }
	s.selectAll = func(uintptr) bool { return false }
	s.focusElement = func(uintptr, string) (string, error) { return "", errors.New("uia: only windows") }
	s.focusComposer = func(uintptr) (string, error) { return "", errors.New("uia: only windows") }
	s.readComposer = func(uintptr) (string, bool) { return "", false }
	s.focusComposerByText = func(uintptr, string) (string, error) { return "", errors.New("uia: only windows") }
}
