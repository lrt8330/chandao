package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/ui"
)

const windowTitleBarHeight = 34

// WindowChrome 隐藏系统标题栏，改用云白自绘标题栏，系统的最小化/最大化/
// 关闭按钮仍由 NSGo 绘制；标题栏本身是可拖动区域。
func WindowChrome(cx *core.Scope, title string, body core.Node) core.Node {
	desktop.SetTitleBar(cx, desktop.TitleBarHidden, windowTitleBarHeight)
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: "window-chrome",
		Style:  core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0)},
		StyleFunc: func() core.Style {
			return core.Style{Background: ui.ColorsOf(cx).Background()}
		},
		Children: []core.Node{
			core.View{
				TestID:  "window-titlebar",
				Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
				Style: core.Style{
					Height: core.Pt(windowTitleBarHeight), FlexShrink: 0,
					Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8,
					Padding: core.Edges{Left: 16, Right: 150},
				},
				StyleFunc: func() core.Style {
					colors := ui.ColorsOf(cx)
					return core.Style{Background: colors.Surface(), BorderColor: colors.Border(), Borders: core.Edges{Bottom: 1}}
				},
				Children: []core.Node{
					core.View{Style: core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: ui.RadiusFull}, StyleFunc: func() core.Style {
						return core.Style{Background: core.RGB(cobalt)}
					}},
					core.Text{Content: title, MaxLines: 1,
						Style:     ui.TypeCaption.Merge(core.Style{FontFamily: Mono, FontWeight: ui.Semibold, LetterSpacingEm: 0.08}),
						StyleFunc: ui.Colored(colors.Muted)},
				},
			},
			core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0)}, Children: []core.Node{body}},
		},
	}
}
