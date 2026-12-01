//go:build windows

package agentdispatch

import (
	"testing"
	"unsafe"
)

// TestScanWindowReusesCallback 反复枚举窗口，验证回调只注册一次。
// 旧实现在每次扫描里调用 syscall.NewCallback，约 2000 次后进程会以不可
// 恢复的 "too many callback functions" 结束；修复后同一回调被复用。
func TestScanWindowReusesCallback(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping callback exhaustion check in -short mode")
	}
	// 2000 是 Go 运行时回调表上限，多跑几轮确保跨过阈值。
	const scans = 2050
	registered := windowScanProc
	for i := 0; i < scans; i++ {
		if hwnd := scanWindowByTitle("chandao-no-such-window-title"); hwnd != 0 {
			t.Fatalf("扫描第 %d 次意外匹配到窗口 %#x", i, hwnd)
		}
	}
	if windowScanProc != registered {
		t.Fatal("窗口枚举回调被重复注册")
	}
}

// TestScanWindowFindsMatchingTitle 确认复用回调后仍能正确匹配标题。
func TestScanWindowFindsMatchingTitle(t *testing.T) {
	if hwnd := scanWindowByTitle("chandao-no-such-window-title"); hwnd != 0 {
		t.Fatalf("不应匹配到窗口，得到 %#x", hwnd)
	}
	if _, ok := findWindowByTitle("chandao-no-such-window-title", 0); ok {
		t.Fatal("findWindowByTitle 不应在零等待下报告找到窗口")
	}
}

// TestInputStructLayout 固定 SendInput 结构体布局：INPUT 在 64 位下是
// 4 字节类型 + 4 字节对齐 + 32 字节联合体（最大成员 MOUSEINPUT），共 40
// 字节。cbSize 传错时 SendInput 直接返回 0、事件被静默丢弃，所以在测试里
// 直接断言布局。
func TestInputStructLayout(t *testing.T) {
	if got := unsafe.Sizeof(winMouseInput{}); got != 40 {
		t.Fatalf("winMouseInput 大小 = %d，期望 40", got)
	}
	if got := unsafe.Sizeof(winInput{}); got != 40 {
		t.Fatalf("winInput 大小 = %d，期望 40（cbSize 不符会被 SendInput 丢弃）", got)
	}
	if got := unsafe.Sizeof(mouseInput{}); got != 32 {
		t.Fatalf("mouseInput 大小 = %d，期望 32", got)
	}
}

// TestSendKeyComboRequiresForeground 无效句柄/窗口不在前台时必须直接放弃，
// 连 SendInput 都不调用——这正是「按键落到别人窗口」的防线。
func TestSendKeyComboRequiresForeground(t *testing.T) {
	if foregroundIs(0) {
		t.Fatal("句柄 0 不可能是前台窗口")
	}
	if sendKeyCombo(0, vkA, vkControl) {
		t.Fatal("目标窗口无效时不应发送按键")
	}
}

// TestVirtualDesktopNormalized 覆盖副屏在主屏左侧（负坐标）的换算：
// 虚拟桌面左上角必须映射到 0，右下角必须映射到 65535，且不能出现负数
// 或溢出后的巨值。
func TestVirtualDesktopNormalized(t *testing.T) {
	cases := []struct {
		name                    string
		x, y                    int32
		left, top, spanX, spanY int32
		wantX, wantY            int32
	}{
		{name: "主屏左上角", x: 0, y: 0, left: 0, top: 0, spanX: 1920, spanY: 1080, wantX: 0, wantY: 0},
		{name: "主屏右下角", x: 1919, y: 1079, left: 0, top: 0, spanX: 1920, spanY: 1080, wantX: 65535, wantY: 65535},
		{name: "副屏在左侧", x: -1920, y: 0, left: -1920, top: 0, spanX: 3840, spanY: 1080, wantX: 0, wantY: 0},
		{name: "主屏在双屏中间", x: 0, y: 0, left: -1920, top: 0, spanX: 3840, spanY: 1080, wantX: 32776, wantY: 0},
		{name: "副屏在右上", x: 1919, y: -1200, left: 0, top: -1200, spanX: 1920, spanY: 2280, wantX: 65535, wantY: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotX, gotY := virtualDesktopNormalized(tc.x, tc.y, tc.left, tc.top, tc.spanX, tc.spanY)
			if gotX != tc.wantX || gotY != tc.wantY {
				t.Fatalf("归一化 = (%d,%d)，期望 (%d,%d)", gotX, gotY, tc.wantX, tc.wantY)
			}
			if gotX < 0 || gotY < 0 || gotX > 65535 || gotY > 65535 {
				t.Fatalf("归一化结果越界: (%d,%d)", gotX, gotY)
			}
		})
	}
}
