//go:build windows

package agentdispatch

import (
	"os"
	"testing"
	"time"
)

// 真机手动测试：CHANDAO_REAL_QODER=paste|type 时运行。
// paste：剪贴板+Ctrl+V；type：SendInput Unicode 直接键入。
// 运行后用屏幕截图/辅助功能树确认文本是否落入 Qoder 输入框。
func TestManualQoderWindowInjection(t *testing.T) {
	mode := os.Getenv("CHANDAO_REAL_QODER")
	if mode == "" {
		t.Skip("设置 CHANDAO_REAL_QODER=paste 或 type 以运行真机注入探针")
	}
	hwnd, ok := findWindowByTitle("Qoder", 5*time.Second)
	if !ok {
		t.Fatal("未找到 Qoder 窗口")
	}
	if !focusWindowWin(hwnd) {
		t.Fatal("聚焦失败")
	}
	time.Sleep(defaultPacing().focus)
	if !clickWindowAtWin(hwnd, defaultClickX, defaultClickY) {
		t.Fatal("点击输入框区域失败")
	}
	time.Sleep(200 * time.Millisecond)
	text := "禅道注入标记-ABC123"
	if mode == "type" {
		if !typeTextWin(hwnd, text) {
			t.Fatal("Unicode 键入失败")
		}
		return
	}
	restore, ok := setClipboardWin(text)
	if !ok {
		t.Fatal("写剪贴板失败")
	}
	defer restore()
	if !pasteClipboardWin(hwnd) {
		t.Fatal("Ctrl+V 发送失败")
	}
	time.Sleep(800 * time.Millisecond)
}
