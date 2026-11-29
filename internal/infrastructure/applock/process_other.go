//go:build !windows

package applock

import (
	"os"
	"syscall"
)

// processAlive 非 Windows 平台用信号 0 探测。
func processAlive(pid int) bool {
	process, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return process.Signal(syscall.Signal(0)) == nil
}
