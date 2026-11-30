package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// TopToasts 把内嵌提示放进 Topmost 覆盖层：对话框、菜单等模态层打开时，
// 「已复制」「导出已打开」这类反馈仍然保持在最上面。
func TopToasts(toaster *ui.Toaster, testID string) core.Node {
	return core.Overlay{
		Topmost:       true,
		PointerEvents: core.PointerEventsBoxNone,
		Style: core.Style{
			Position: core.Absolute, Left: core.Pt(0), Top: core.Pt(0),
			Width: core.Pct(100), Height: core.Pct(100),
		},
		Children: []core.Node{ui.Toasts{Toaster: toaster, Placement: ui.ToastBottom, TestID: testID, CloseLabel: "关闭提示"}},
	}
}
