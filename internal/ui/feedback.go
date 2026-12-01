package ui

import (
	"time"

	"github.com/nsgo-dev/nsgo/ui"
)

func showFeedback(toaster *ui.Toaster, kind ui.ToastType, title, description string) {
	// 优先用桌面级置顶小窗：窗口内的浮层会被别的程序、以及本应用自己的
	// 置顶面板（变化弹窗）盖住。面板开不出来时才退回窗口内提示。
	if feedbackWindow != nil && feedbackWindow.Show(kind, title, description) {
		return
	}
	if toaster == nil {
		return
	}
	toaster.Show(ui.ToastContent{
		Type:        kind,
		Title:       title,
		Description: description,
		Duration:    3 * time.Second,
	})
}
