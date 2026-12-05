package ui

import (
	_ "embed"

	"github.com/nsgo-dev/nsgo/core"
)

//go:embed art/assignment-desk.svg
var assignmentDeskSource []byte

//go:embed art/inbox-at-rest.svg
var inboxAtRestSource []byte

//go:embed art/day-planner.svg
var dayPlannerSource []byte

//go:embed art/quiet-mail.svg
var quietMailSource []byte

//go:embed art/agent-console.svg
var agentConsoleSource []byte

//go:embed art/report-folio.svg
var reportFolioSource []byte

//go:embed art/popup-checklist.svg
var popupChecklistSource []byte

//go:embed art/popup-book.svg
var popupBookSource []byte

//go:embed art/popup-lens.svg
var popupLensSource []byte

//go:embed art/popup-mail.svg
var popupMailSource []byte

//go:embed art/brand-mark.svg
var brandMarkSource []byte

// headerArtSource 是内容区标题卡右侧的插画，与「工作助手」的标题卡同一张
// 素材：深松色网格底上一只文件收纳盒，左缘与卡面同色、无缝衔接。
//
//go:embed art/header-archive.png
var headerArtSource []byte

var (
	popupMail      = core.MustParseSVG(popupMailSource)
	popupChecklist = core.MustParseSVG(popupChecklistSource)
	popupBook      = core.MustParseSVG(popupBookSource)
	popupLens      = core.MustParseSVG(popupLensSource)
	assignmentDesk = core.MustParseSVG(assignmentDeskSource)
	inboxAtRest    = core.MustParseSVG(inboxAtRestSource)
	dayPlanner     = core.MustParseSVG(dayPlannerSource)
	quietMail      = core.MustParseSVG(quietMailSource)
	agentConsole   = core.MustParseSVG(agentConsoleSource)
	reportFolio    = core.MustParseSVG(reportFolioSource)
	brandMark      = core.MustParseSVG(brandMarkSource)
	// headerArt 是标题卡插画，尺寸与卡面等高，靠右贴边。
	headerArt = core.ImageSource{Data: headerArtSource}
)

// illustration 以固定尺寸嵌入矢量插画；不给尺寸时视图会随容器拉伸，放大后
// 线条发虚，因此调用方按插画原始比例给出宽高。
func illustration(id string, drawing *core.SVG, width, height core.Points) core.Node {
	return core.View{TestID: id, PointerEvents: core.PointerEventsNone,
		AccessibilityElementsHidden: func() bool { return true },
		Style:                       core.Style{Width: core.Pt(width), Height: core.Pt(height), FlexShrink: 0},
		Children: []core.Node{core.SVGView{SVG: drawing,
			Style: core.Style{Width: core.Pt(width), Height: core.Pt(height)}}},
	}
}
