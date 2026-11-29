//go:build windows

// Windows 平台的窗口注入实现：枚举窗口、聚焦、剪贴板粘贴。
package agentdispatch

import (
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

func (s *Service) installPlatform() {
	s.launchApp = launchAppExec
	s.findWindow = findWindowByTitle
	s.focusWindow = focusWindowWin
	s.setClipboard = setClipboardWin
	s.paste = pasteClipboardWin
	s.pressEnter = pressEnterWin
}

func launchAppExec(exePath string) error {
	cmd := exec.Command(exePath)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动 %s: %w", exePath, err)
	}
	return nil
}

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	ntdll    = syscall.NewLazyDLL("ntdll.dll")

	procEnumWindows          = user32.NewProc("EnumWindows")
	procGetWindowTextW       = user32.NewProc("GetWindowTextW")
	procGetWindowTextLengthW = user32.NewProc("GetWindowTextLengthW")
	procIsWindowVisible      = user32.NewProc("IsWindowVisible")
	procIsIconic             = user32.NewProc("IsIconic")
	procShowWindow           = user32.NewProc("ShowWindow")
	procSetForegroundWindow  = user32.NewProc("SetForegroundWindow")
	procGetForegroundWindow  = user32.NewProc("GetForegroundWindow")
	procBringWindowToTop     = user32.NewProc("BringWindowToTop")
	procGetWindowThreadProc  = user32.NewProc("GetWindowThreadProcessId")
	procAttachThreadInput    = user32.NewProc("AttachThreadInput")
	procKeybdEvent           = user32.NewProc("keybd_event")
	procOpenClipboard        = user32.NewProc("OpenClipboard")
	procCloseClipboard       = user32.NewProc("CloseClipboard")
	procEmptyClipboard       = user32.NewProc("EmptyClipboard")
	procSetClipboardData     = user32.NewProc("SetClipboardData")
	procGetClipboardData     = user32.NewProc("GetClipboardData")
	procIsClipboardFormat    = user32.NewProc("IsClipboardFormatAvailable")

	procGetCurrentThreadId = kernel32.NewProc("GetCurrentThreadId")
	procGlobalAlloc        = kernel32.NewProc("GlobalAlloc")
	procGlobalLock         = kernel32.NewProc("GlobalLock")
	procGlobalUnlock       = kernel32.NewProc("GlobalUnlock")
	procGlobalSize         = kernel32.NewProc("GlobalSize")
	procRtlMoveMemory      = ntdll.NewProc("RtlMoveMemory")
)

const (
	swRestore      = 9
	cfUnicodeText  = 13
	gmemFixed      = 0x0000
	vkControl      = 0x11
	vkV            = 0x56
	vkReturn       = 0x0D
	vkMenu         = 0x12
	keyeventfKeyup = 0x0002
)

func callBool(proc *syscall.LazyProc, args ...uintptr) bool {
	r1, _, _ := proc.Call(args...)
	return r1 != 0
}

func findWindowByTitle(titleKeyword string, wait time.Duration) (uintptr, bool) {
	keyword := strings.ToLower(strings.TrimSpace(titleKeyword))
	if keyword == "" {
		return 0, false
	}
	deadline := time.Now().Add(wait)
	for {
		if hwnd := scanWindowByTitle(keyword); hwnd != 0 {
			return hwnd, true
		}
		if time.Now().After(deadline) {
			return 0, false
		}
		time.Sleep(300 * time.Millisecond)
	}
}

func scanWindowByTitle(keyword string) uintptr {
	var found uintptr
	callback := syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
		if found != 0 {
			return 1
		}
		if !callBool(procIsWindowVisible, hwnd) {
			return 1
		}
		title := windowTitle(hwnd)
		if strings.Contains(strings.ToLower(title), keyword) {
			found = hwnd
		}
		return 1
	})
	procEnumWindows.Call(callback, 0)
	return found
}

func windowTitle(hwnd uintptr) string {
	length, _, _ := procGetWindowTextLengthW.Call(hwnd)
	if length == 0 {
		return ""
	}
	buf := make([]uint16, length+1)
	procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(length+1))
	return syscall.UTF16ToString(buf)
}

func focusWindowWin(hwnd uintptr) bool {
	if callBool(procIsIconic, hwnd) {
		procShowWindow.Call(hwnd, uintptr(swRestore))
	}
	foreground, _, _ := procGetForegroundWindow.Call()
	ourThread, _, _ := procGetCurrentThreadId.Call()
	targetThread, _, _ := procGetWindowThreadProc.Call(foreground, 0)
	if foreground != 0 && foreground != hwnd && targetThread != 0 && targetThread != ourThread &&
		callBool(procAttachThreadInput, ourThread, targetThread, 1) {
		defer procAttachThreadInput.Call(ourThread, targetThread, 0)
	}
	procBringWindowToTop.Call(hwnd)
	procSetForegroundWindow.Call(hwnd)
	time.Sleep(120 * time.Millisecond)
	current, _, _ := procGetForegroundWindow.Call()
	return current == hwnd
}

// setClipboardWin 保存旧剪贴板内容，写入 text；restore() 恢复旧内容。
func setClipboardWin(text string) (func(), bool) {
	saved, hasSaved := readClipboardWin()
	if !writeClipboardWin(text) {
		return func() {}, false
	}
	restore := func() {
		if hasSaved {
			_ = writeClipboardWin(saved)
		} else {
			_ = writeClipboardWin("")
		}
	}
	return restore, true
}

func openClipboardWithRetry() bool {
	for attempt := 0; attempt < 5; attempt++ {
		if callBool(procOpenClipboard, 0) {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}

func readClipboardWin() (string, bool) {
	if !openClipboardWithRetry() {
		return "", false
	}
	defer procCloseClipboard.Call()
	if !callBool(procIsClipboardFormat, uintptr(cfUnicodeText)) {
		return "", false
	}
	handle, _, _ := procGetClipboardData.Call(uintptr(cfUnicodeText))
	if handle == 0 {
		return "", false
	}
	locked, _, _ := procGlobalLock.Call(handle)
	if locked == 0 {
		return "", false
	}
	defer procGlobalUnlock.Call(handle)
	size, _, _ := procGlobalSize.Call(handle)
	if size == 0 || size > 1<<24 {
		return "", false
	}
	buf := make([]uint16, size/2)
	procRtlMoveMemory.Call(uintptr(unsafe.Pointer(&buf[0])), locked, size)
	return syscall.UTF16ToString(buf), true
}

func writeClipboardWin(text string) bool {
	if !openClipboardWithRetry() {
		return false
	}
	defer procCloseClipboard.Call()
	procEmptyClipboard.Call()
	encoded, err := syscall.UTF16FromString(text)
	if err != nil {
		return false
	}
	size := uintptr(len(encoded) * 2)
	handle, _, _ := procGlobalAlloc.Call(uintptr(gmemFixed), size)
	if handle == 0 {
		return false
	}
	procRtlMoveMemory.Call(handle, uintptr(unsafe.Pointer(&encoded[0])), size)
	return callBool(procSetClipboardData, uintptr(cfUnicodeText), handle)
}

func pasteClipboardWin() bool {
	procKeybdEvent.Call(uintptr(vkControl), 0, 0, 0)
	procKeybdEvent.Call(uintptr(vkV), 0, 0, 0)
	procKeybdEvent.Call(uintptr(vkV), 0, uintptr(keyeventfKeyup), 0)
	procKeybdEvent.Call(uintptr(vkControl), 0, uintptr(keyeventfKeyup), 0)
	return true
}

func pressEnterWin() bool {
	procKeybdEvent.Call(uintptr(vkReturn), 0, 0, 0)
	procKeybdEvent.Call(uintptr(vkReturn), 0, uintptr(keyeventfKeyup), 0)
	return true
}
