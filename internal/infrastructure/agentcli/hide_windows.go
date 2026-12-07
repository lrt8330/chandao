//go:build windows

package agentcli

import (
	"os/exec"
	"syscall"
)

// hideWindow 不让 CLI 的控制台窗口在桌面上弹出来。处理流程在后台跑，
// 一个黑窗口挂着会被当成「卡住了」——实际输出走管道，窗口里什么也看不到。
func hideWindow(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}
