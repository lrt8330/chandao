package ui

import (
	"chandao/zentaotray/internal/domain"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	nsgoui "github.com/nsgo-dev/nsgo/ui"
)

// 松绿主题，对齐「工作助手」（officedestop）界面的颜色角色：灰绿画布、白色
// 侧栏与卡面、松绿主操作与胶囊、深松色标题卡。
// 参考应用跟随系统外观；这里的窗口金线、消息弹窗都按浅色绘制，因此把浅色
// 调色板同时应用到 Light 和 Dark 外观，应用不随系统深色模式变黑。
// 事项类型（任务 / Bug / 需求，以及「我的」页里的禅道待办 / 用例 / 测试单）另有
// 各自的识别色，与主色无关。
const (
	pageCanvas   = 0xF3F5F1
	surfaceWhite = 0xFFFFFF
	insetGray    = 0xEAF0EB
	textInk      = 0x192E29
	mutedInk     = 0x455C54
	faintInk     = 0x566A61
	accent       = 0x14634F
	accentDeep   = 0x185942
	accentDown   = 0x104936
	accentSoft   = 0xE5EEE7
	accentLine   = 0xACBDB2
	borderLine   = 0xC9D5CD
	hairline     = 0xDDE5DD
	successInk   = 0x237048
	successSoft  = 0xE8F6EF
	warningInk   = 0x845716
	dangerInk    = 0xA83931

	// pine 是内容区顶部标题卡的深松色底，卡内文字用偏米的白与灰绿。
	pine      = 0x173E38
	pineText  = 0xFAF8ED
	pineMuted = 0xC6DCD2

	taskInk       = 0x3558B2
	taskSoftFill  = 0xEAF0FF
	taskSoftLine  = 0xAFBFE9
	bugInk        = 0x994536
	bugSoftFill   = 0xFBEEE7
	bugSoftLine   = 0xDAB4A6
	storyInk      = 0x24675C
	storySoftFill = 0xE5F3ED
	storySoftLine = 0xA2C9BB
	// 禅道待办用藕紫、用例用赭黄、测试单用青蓝，与前三类（任务蓝、Bug 红棕、
	// 需求松绿）都分得开，饱和度压到同一档。
	todoInk          = 0x6A4E9E
	todoSoftFill     = 0xF2EDF9
	todoSoftLine     = 0xD2C3E6
	caseInk          = 0x8A5A12
	caseSoftFill     = 0xFBF2DF
	caseSoftLine     = 0xE3CFA2
	testtaskInk      = 0x2F6788
	testtaskSoftFill = 0xE8F1F7
	testtaskSoftLine = 0xB4CEDF

	// champagneLine 是「尊贵」描边用的香槟金：比纯金灰一点，压在白卡上不刺眼。
	champagneLine = 0xDCC49A

	// Serif 是大数字与金额的衬线族；Mono 是 kicker、代号与时间戳的等宽族。
	Serif = "Georgia, serif"
	Mono  = core.FontMonospace
)

type chipTone struct{ fill, line, ink uint32 }

func itemTone(kind domain.ItemType) chipTone {
	switch kind {
	case domain.ItemStory:
		return chipTone{storySoftFill, storySoftLine, storyInk}
	case domain.ItemBug:
		return chipTone{bugSoftFill, bugSoftLine, bugInk}
	case domain.ItemTodo:
		return chipTone{todoSoftFill, todoSoftLine, todoInk}
	case domain.ItemTestCase:
		return chipTone{caseSoftFill, caseSoftLine, caseInk}
	case domain.ItemTestTask:
		return chipTone{testtaskSoftFill, testtaskSoftLine, testtaskInk}
	default:
		return chipTone{taskSoftFill, taskSoftLine, taskInk}
	}
}

func workbenchTheme() *core.Theme {
	theme := core.DefaultTheme().Clone()
	// 圆角、字体与参考应用一致，两个应用放在一起是同一套观感。
	theme.Radius = 8
	theme.Sans = "Segoe UI Variable Text, Segoe UI, Microsoft YaHei UI, sans-serif"
	theme.Mono = "Cascadia Mono, Consolas, monospace"
	applyWorkbenchPalette(&theme.Light)
	applyWorkbenchPalette(&theme.Dark)
	return theme
}

// useWorkbenchTheme 应用调色板，并把滚动条设为常显：详情等长内容即使没有
// 滚动动作也能看到竖向滚动条，避免误以为内容到此为止。
func useWorkbenchTheme(cx *core.Scope) {
	cx.SetTheme(workbenchTheme())
	bars := nsgoui.ScrollbarTheme(cx)
	bars.Mode = base.ScrollbarAlways
	base.SetScrollbarTheme(cx, bars)
}

func applyWorkbenchPalette(palette *core.Palette) {
	palette.Background = core.RGB(pageCanvas)
	palette.Surface = core.RGB(surfaceWhite)
	palette.SurfaceHover = core.RGB(accentSoft)
	palette.SurfacePressed = core.RGB(0xD7E6DD)
	palette.Border = core.RGB(borderLine)
	palette.Text = core.RGB(textInk)
	palette.TextMuted = core.RGB(mutedInk)
	palette.Accent = core.RGB(accent)
	palette.AccentHover = core.RGB(accentDeep)
	palette.AccentPressed = core.RGB(accentDown)
	palette.AccentText = core.RGB(surfaceWhite)
	palette.Success = core.RGB(successInk)
	palette.Warning = core.RGB(warningInk)
	palette.Danger = core.RGB(dangerInk)
	palette.Selection = core.RGBA(accent, 0.16)
	palette.Focus = core.RGBA(accent, 0.70)
	palette.Scrollbar = core.RGB(mutedInk).Faded(0.28)

	palette.SetColor("inset", core.RGB(insetGray))
	palette.SetColor("raised", core.RGB(surfaceWhite))
	palette.SetColor("field", core.RGB(surfaceWhite))
	palette.SetColor("fieldBorder", core.RGB(accentLine))
	palette.SetColor("line", core.RGB(hairline))
	palette.SetColor("faint", core.RGB(faintInk))
	palette.SetColor("accentFill", core.RGB(accent))
	palette.SetColor("light", core.RGB(accent))
	palette.SetColor("onLight", core.RGB(surfaceWhite))
	palette.SetColor("track", core.RGBA(textInk, 0.18))
	palette.SetColor("knob", core.RGB(surfaceWhite))
	palette.SetColor("code", core.RGB(textInk))
	palette.SetColor("info", core.RGB(accent))
	palette.SetColor("down", core.RGB(dangerInk))
}
