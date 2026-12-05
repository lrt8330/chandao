package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/ui"
)

const windowTitleBarHeight = 40

// WindowSubtitle 是标题栏里跟在应用名后面的说明，位置同参考应用的
// 「工作助手 文件夹与项目索引」。
const WindowSubtitle = "禅道待办与桌面智能体"

// WindowChrome 隐藏系统标题栏，改用与「工作助手」同款的自绘标题栏：品牌
// 图标、应用名、可选的副标题；系统的最小化/最大化/关闭按钮仍由 NSGo 绘制，
// 标题栏本身是可拖动区域。
func WindowChrome(cx *core.Scope, title string, body core.Node, subtitle ...string) core.Node {
	// 标题栏先于工作台渲染，必须先应用主题，否则首帧会跟着系统深色。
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
					return core.Style{Background: colors.Surface(), BorderColor: colors.Line(), Borders: core.Edges{Bottom: 1}}
				},
				Children: []core.Node{
					// 标题栏用矢量品牌图标：松绿渐变圆角底，白色常规字重「禅」，
					// 字内的「田」化作一枚小太极——字形路径来自字体轮廓，太极
					// 原位嵌入，随 DPI 缩放仍清晰。
					illustration("brand-mark", brandMark, 25, 25),
					core.Text{Content: title, MaxLines: 1, PointerEvents: core.PointerEventsNone,
						Style:     core.Style{FontSize: 12.5, FontWeight: ui.Semibold},
						StyleFunc: ui.Colored(colors.Text)},
					core.Show{When: func() bool { return len(subtitle) > 0 && subtitle[0] != "" }, Then: func(*core.Scope) core.Node {
						return core.Text{Content: subtitle[0], MaxLines: 1, PointerEvents: core.PointerEventsNone,
							Style:     core.Style{FontSize: 11.5},
							StyleFunc: ui.Colored(colors.Muted)}
					}},
				},
			},
			core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0)}, Children: []core.Node{body}},
		},
	}
}
