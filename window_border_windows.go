//go:build windows

package main

import (
	"context"
	"math"
	"os"
	"syscall"
	"time"
	"unsafe"
)

// Windows 11 的窗口边框由 DWM 绘制（1px，默认取系统强调色或深灰），应用
// 主题管不到它。这里用 DwmSetWindowAttribute(DWMWA_BORDER_COLOR) 直接改，
// 并按正弦在香槟金与深金之间缓慢流动。
const (
	dwmwaBorderColor = 34
	// dwmwaColorNone 是「交给系统决定」的取值。
	dwmwaColorNone = 0xFFFFFFFF
)

var (
	user32EnumWindows     = syscall.NewLazyDLL("user32.dll").NewProc("EnumWindows")
	user32GetWindowThread = syscall.NewLazyDLL("user32.dll").NewProc("GetWindowThreadProcessId")
	user32IsWindowVisible = syscall.NewLazyDLL("user32.dll").NewProc("IsWindowVisible")
	user32GetWindowRect   = syscall.NewLazyDLL("user32.dll").NewProc("GetWindowRect")
	dwmSetWindowAttribute = syscall.NewLazyDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute")
)

type winRect struct{ Left, Top, Right, Bottom int32 }

// mainWindowHandle 按当前进程 PID 找主窗口句柄：可见、尺寸像主窗口的第一个。
func mainWindowHandle() uintptr {
	pid := uint32(os.Getpid())
	var found uintptr
	callback := syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
		var owner uint32
		user32GetWindowThread.Call(hwnd, uintptr(unsafe.Pointer(&owner)))
		if owner != pid {
			return 1
		}
		if visible, _, _ := user32IsWindowVisible.Call(hwnd); visible == 0 {
			return 1
		}
		var rect winRect
		if ok, _, _ := user32GetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rect))); ok == 0 {
			return 1
		}
		if rect.Right-rect.Left < 400 || rect.Bottom-rect.Top < 300 {
			return 1
		}
		found = hwnd
		return 0 // 找到就停止枚举
	})
	user32EnumWindows.Call(callback, 0)
	return found
}

// setWindowBorderColor 设置 DWM 边框色；返回 HRESULT，0 表示成功。
// DWMWA_BORDER_COLOR 只有 Windows 11 支持，Windows 10 返回 E_INVALIDARG。
func setWindowBorderColor(hwnd uintptr, rgb uint32) uintptr {
	// COLORREF 是 0x00BBGGRR，与 RGB 的字节序相反。
	ref := rgb&0x0000FF<<16 | rgb&0x00FF00 | rgb>>16&0x0000FF
	result, _, _ := dwmSetWindowAttribute.Call(hwnd, dwmwaBorderColor, uintptr(unsafe.Pointer(&ref)), 4)
	return result
}

// animateWindowBorder 把主窗口边框改成缓慢流动的香槟金；返回 HRESULT，
// 0 表示成功，非 0 表示系统不支持（Windows 10）。
func animateWindowBorder(ctx context.Context, reduceMotion bool) uintptr {
	var hwnd uintptr
	for attempt := 0; attempt < 40 && hwnd == 0; attempt++ {
		select {
		case <-ctx.Done():
			return 0
		case <-time.After(250 * time.Millisecond):
		}
		hwnd = mainWindowHandle()
	}
	if hwnd == 0 {
		return 0x80004005 // E_FAIL：没找到窗口
	}
	if reduceMotion {
		return setWindowBorderColor(hwnd, champagneBorder)
	}
	const (
		light = uint32(0xDCC49A) // 香槟金
		deep  = uint32(0xC2A470) // 深金
		cycle = 6 * time.Second
	)
	started := time.Now()
	ticker := time.NewTicker(120 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return 0
		case <-ticker.C:
			// 0→1→0 的正弦，缓慢在两种金之间来回，不刺眼。
			phase := 0.5 + 0.5*math.Sin(2*math.Pi*float64(time.Since(started)%cycle)/float64(cycle))
			if hr := setWindowBorderColor(hwnd, blendColor(light, deep, float32(phase))); hr != 0 {
				// 系统不认这个属性（Windows 10 等），别继续空转。
				return hr
			}
		}
	}
}

// blendColor 在两个 RGB 之间按 t（0..1）插值。
func blendColor(from, to uint32, t float32) uint32 {
	channel := func(shift uint) uint32 {
		a := float32(from >> shift & 0xFF)
		b := float32(to >> shift & 0xFF)
		return uint32(a+(b-a)*t) & 0xFF
	}
	return channel(16)<<16 | channel(8)<<8 | channel(0)
}

const champagneBorder = uint32(0xDCC49A)
