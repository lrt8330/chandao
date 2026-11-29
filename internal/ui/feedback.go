package ui

import (
	"time"

	"github.com/nsgo-dev/nsgo/ui"
)

func showFeedback(toaster *ui.Toaster, kind ui.ToastType, title, description string) {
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
