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
	// 标题栏先于工作台渲染，必须先应用云白主题，否则首帧会跟着系统深色。
	useWorkbenchTheme(cx)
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
				TestID:      "window-titlebar",
				OnPressDown: func(core.PressEvent) { startNativeWindowDrag() },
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
					core.View{PointerEvents: core.PointerEventsNone,
						Style: core.Style{Width: core.Pt(18), Height: core.Pt(18), FlexShrink: 0,
							AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
						Children: []core.Node{core.Text{Content: "禅", MaxLines: 1,
							Style: core.Style{FontSize: 17, LineHeight: 18, FontWeight: ui.Bold,
								FontFamily: "Microsoft YaHei, SimHei, sans-serif", Color: core.RGB(cobalt)}}}},
					core.Text{Content: title, MaxLines: 1, PointerEvents: core.PointerEventsNone,
						Style:     ui.TypeCaption.Merge(core.Style{FontFamily: Mono, FontWeight: ui.Semibold, LetterSpacingEm: 0.08}),
						StyleFunc: ui.Colored(colors.Muted)},
				},
			},
			core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0)}, Children: []core.Node{body}},
		},
	}
}
