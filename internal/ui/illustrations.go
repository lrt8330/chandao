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
