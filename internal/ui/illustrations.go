package ui

import (
	_ "embed"

	"github.com/nsgo-dev/nsgo/core"
)

//go:embed art/assignment-desk.svg
var assignmentDeskSource []byte

//go:embed art/inbox-at-rest.svg
var inboxAtRestSource []byte

var (
	assignmentDesk = core.MustParseSVG(assignmentDeskSource)
	inboxAtRest    = core.MustParseSVG(inboxAtRestSource)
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
