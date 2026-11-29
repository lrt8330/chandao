//go:build windows

package applock

import "golang.org/x/sys/windows"

// processAlive 用进程句柄查询退出码：STILL_ACTIVE 视为存活。
func processAlive(pid int) bool {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(handle)
	var exitCode uint32
	if err := windows.GetExitCodeProcess(handle, &exitCode); err != nil {
		return false
	}
	const stillActive = 259 // STATUS_PENDING
	return exitCode == stillActive
}
