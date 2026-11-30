//go:build windows

package ui

import (
	"os"
	"syscall"
	"unsafe"
)

var (
	user32             = syscall.NewLazyDLL("user32.dll")
	getForeground      = user32.NewProc("GetForegroundWindow")
	getWindowThreadPID = user32.NewProc("GetWindowThreadProcessId")
	releaseCapture     = user32.NewProc("ReleaseCapture")
	sendMessage        = user32.NewProc("SendMessageW")
)

const (
	wmNCLButtonDown = 0x00A1
	htCaption       = 2
)

// startNativeWindowDrag 把自绘标题栏的按下交给 Windows 的移动循环，
// 由系统完成拖动，避免逐帧 SetWindowFrame 造成的抖动。
func startNativeWindowDrag() bool {
	hwnd, _, _ := getForeground.Call()
	if hwnd == 0 {
		return false
	}
	var pid uint32
	getWindowThreadPID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid != uint32(os.Getpid()) {
		return false
	}
	releaseCapture.Call()
	sendMessage.Call(hwnd, wmNCLButtonDown, htCaption, 0)
	return true
}
