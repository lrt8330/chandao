//go:build windows

package agentdispatch

import (
	"os"
	"testing"
	"time"

	"chandao/zentaotray/internal/infrastructure/uia"
)

// 真机探针：CHANDAO_REAL_ZCODE=1 时在运行中的 ZCode 窗口按名称点击
// 「新的任务」验证 UIA 路径（会打开新会话页，不发送任何内容）。
func TestManualZCodeInvokeNewTask(t *testing.T) {
	if os.Getenv("CHANDAO_REAL_ZCODE") != "1" {
		t.Skip("设置 CHANDAO_REAL_ZCODE=1 运行真机 UIA 探针")
	}
	hwnd, ok := findWindowByTitle("ZCode", 5*time.Second)
	if !ok {
		t.Fatal("未找到 ZCode 窗口")
	}
	names, total, err := uia.Names(hwnd, 60)
	if err != nil {
		t.Fatalf("Names: %v", err)
	}
	t.Logf("元素总数 %d，前 %d 个名称: %v", total, len(names), names)
	// 对照：任意可见原生窗口（CHANDAO_UIA_TITLE，如 记事本）验证 UIA 实现。
	if title := os.Getenv("CHANDAO_UIA_TITLE"); title != "" {
		if nativeHwnd, ok := findWindowByTitle(title, 3*time.Second); ok {
			nativeNames, nativeTotal, nerr := uia.Names(nativeHwnd, 10)
			t.Logf("对照窗口 %q 元素总数 %d，样本 %v（err=%v）", title, nativeTotal, nativeNames, nerr)
		} else {
			t.Logf("对照窗口 %q 未找到", title)
		}
	}
	candidates, derr := uia.DescribeByName(hwnd, "新建任务", 12)
	t.Logf("候选元素（name|type|invoke|legacy）：%v（err=%v）", candidates, derr)
	// 组合路径：UIA 聚焦侧栏 → Ctrl+N → 聚焦输入框。
	if name, err := uia.FocusByName(hwnd, "任务列表"); err == nil {
		t.Logf("已聚焦侧栏元素：%s", name)
	} else {
		t.Fatalf("聚焦侧栏失败：%v", err)
	}
	if !pressNewTaskWin(hwnd) {
		t.Fatalf("Ctrl+N 未发出：窗口不在前台")
	}
	time.Sleep(1500 * time.Millisecond)
	if name, err := uia.FocusFirstEdit(hwnd); err == nil {
		t.Logf("已聚焦输入框：%s", name)
	} else {
		t.Logf("聚焦输入框失败：%v", err)
	}
}
