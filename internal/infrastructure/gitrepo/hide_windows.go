//go:build windows

package gitrepo

import (
	"os/exec"
	"syscall"
)

// hideWindow 不让 git 的控制台窗口在桌面上闪一下。
func hideWindow(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}
