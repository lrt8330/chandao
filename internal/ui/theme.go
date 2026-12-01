package ui

import (
	"chandao/zentaotray/internal/domain"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	nsgoui "github.com/nsgo-dev/nsgo/ui"
)

// 云白钴蓝主题，对齐 imgSaas /tv 现行 cloud-cobalt 皮肤的颜色角色：
// 云白画布、白卡描边、钴蓝主操作与软芯片、小字等宽代号、衬线大数字。
// 参考皮肤声明 color-scheme: light，因此这里把浅色调色板同时应用到
// Light 和 Dark 外观，应用不随系统深色模式变黑。
// 大数字与代号的字体族在此统一定义，供各视图取用。
const (
	cloudCanvas      = 0xEEF2F8
	cloudSurface     = 0xFFFFFF
	cloudSoft        = 0xF4F6FA
	cloudInk         = 0x1C2C47
	cloudMuted       = 0x495A73
	cloudDim         = 0x5B6880
	cloudLine        = 0xD3DCE9
	cloudLineHard    = 0x99ABC3
	cobalt           = 0x3558B2
	cobaltDark       = 0x29478E
	cobaltSoft       = 0xEAF0FF
	cobaltChipLine   = 0xAFBFE9
	cloudSuccess     = 0x216848
	cloudSuccessSoft = 0xE8F6EF
	cloudWarning     = 0x875719
	cloudDanger      = 0xA03E38
	bugInk           = 0x994536
	bugSoftFill      = 0xFBEEE7
	bugSoftLine      = 0xDAB4A6
	storyInk         = 0x24675C
	storySoftFill    = 0xE5F3ED
	storySoftLine    = 0xA2C9BB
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
	default:
		return chipTone{cobaltSoft, cobaltChipLine, cobaltDark}
	}
}

func workbenchTheme() *core.Theme {
	theme := core.DefaultTheme().Clone()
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
	palette.Background = core.RGB(cloudCanvas)
	palette.Surface = core.RGB(cloudSurface)
	palette.SurfaceHover = core.RGB(cobaltSoft)
	palette.SurfacePressed = core.RGB(0xDBE3FF)
	palette.Border = core.RGB(cloudLine)
	palette.Text = core.RGB(cloudInk)
	palette.TextMuted = core.RGB(cloudMuted)
	palette.Accent = core.RGB(cobalt)
	palette.AccentHover = core.RGB(cobaltDark)
	palette.AccentPressed = core.RGB(0x20386F)
	palette.AccentText = core.RGB(cloudSurface)
	palette.Success = core.RGB(cloudSuccess)
	palette.Warning = core.RGB(cloudWarning)
	palette.Danger = core.RGB(cloudDanger)
	palette.Selection = core.RGBA(cobalt, 0.10)
	palette.Focus = core.RGBA(cobalt, 0.78)
	palette.Scrollbar = core.RGB(cloudMuted).Faded(0.24)

	palette.SetColor("inset", core.RGB(cloudSoft))
	palette.SetColor("raised", core.RGB(cloudSurface))
	palette.SetColor("field", core.RGB(cloudSurface))
	palette.SetColor("fieldBorder", core.RGB(cloudLineHard))
	palette.SetColor("line", core.RGB(cloudLine))
	palette.SetColor("faint", core.RGB(cloudDim))
	palette.SetColor("accentFill", core.RGB(cobalt))
	palette.SetColor("light", core.RGB(cobalt))
	palette.SetColor("onLight", core.RGB(cloudSurface))
	palette.SetColor("track", core.RGBA(cloudInk, 0.14))
	palette.SetColor("knob", core.RGB(cloudSurface))
	palette.SetColor("code", core.RGB(cloudInk))
	palette.SetColor("info", core.RGB(cobaltDark))
	palette.SetColor("down", core.RGB(bugInk))
}
