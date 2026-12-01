package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
)

// 置顶小窗开不出来（无窗口环境）时，反馈必须退回窗口内提示，不能静默丢失。
func TestShowFeedbackFallsBackToInlineToast(t *testing.T) {
	defer SetFeedbackWindow(nil)
	var toaster *ui.Toaster
	var window *ToastWindow
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		toaster = ui.NewToaster(cx)
		window = NewToastWindow(cx)
		SetFeedbackWindow(window)
		showFeedback(toaster, ui.ToastSuccess, "复制成功", "事项链接已复制到剪贴板")
		return TopToasts(toaster, "test-toasts")
	}, workbenchTestOptions()...)
	app.Settle()

	if window != nil && window.window != nil {
		t.Skip("this environment opens panels; the inline fallback is not exercised")
	}
	app.Find("text:复制成功")
	app.Find("text:事项链接已复制到剪贴板")
}

// 没有置顶小窗时，反馈走窗口内提示（未装配窗口的场景）。
func TestShowFeedbackWithoutToastWindowUsesInlineToast(t *testing.T) {
	SetFeedbackWindow(nil)
	var toaster *ui.Toaster
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		toaster = ui.NewToaster(cx)
		showFeedback(toaster, ui.ToastInfo, "导出已打开", "可复制完整详情内容")
		return TopToasts(toaster, "test-toasts")
	}, workbenchTestOptions()...)
	app.Settle()

	app.Find("text:导出已打开")
}
