package ui

import (
	"fmt"
	"strings"

	"chandao/zentaotray/internal/domain"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

const (
	itemExportWindowWidth  = 900
	itemExportWindowHeight = 700
)

type itemExportViewData struct {
	Item    domain.Item
	Detail  domain.ItemDetail
	Loading bool
	Error   string
}

// ItemExportWindow is an independent window for copying a complete item to an AI model.
type ItemExportWindow struct {
	cx     *core.Scope
	window *desktop.Window
	data   *core.Signal[itemExportViewData]
}

func NewItemExportWindow(cx *core.Scope) *ItemExportWindow {
	return &ItemExportWindow{cx: cx}
}

func (w *ItemExportWindow) Open(item domain.Item) {
	if w == nil {
		return
	}
	if w.window != nil && !w.window.Closed() {
		w.data.Set(itemExportViewData{Item: item, Loading: true})
		w.window.Show()
		w.window.Focus()
		return
	}
	w.data = core.NewSignalFunc(w.cx, itemExportViewData{Item: item, Loading: true}, nil)
	w.window = desktop.OpenWindow(w.cx, desktop.WindowOptions{
		Key:    "item-export",
		Title:  "导出事项 · 禅道助手",
		Width:  itemExportWindowWidth,
		Height: itemExportWindowHeight,
	}, func(windowCx *core.Scope) core.Node {
		return WindowChrome(windowCx, "导出事项 · 禅道助手", itemExportWindowBody(windowCx, w.data, func() {
			if w.window != nil {
				w.window.Close()
			}
		}))
	})
}

func (w *ItemExportWindow) SetResult(detail domain.ItemDetail, errMessage string) {
	if w == nil || w.data == nil {
		return
	}
	w.cx.Post(func() {
		w.data.Update(func(current itemExportViewData) itemExportViewData {
			current.Detail = detail
			current.Loading = false
			current.Error = errMessage
			return current
		})
	})
}

func (w *ItemExportWindow) Close() {
	if w == nil {
		return
	}
	if w.window != nil && !w.window.Closed() {
		w.window.Close()
	}
	w.window = nil
}

func itemExportWindowBody(cx *core.Scope, data *core.Signal[itemExportViewData], close func()) core.Node {
	useWorkbenchTheme(cx)
	colors := ui.ColorsOf(cx)
	toaster := ui.NewToaster(cx)
	return core.View{
		TestID: "item-export-window",
		Style: core.Style{
			FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0),
			Padding: core.All(20), Gap: 12,
		},
		StyleFunc: func() core.Style {
			style := paperSurface(cx)
			style.Color = colors.Text()
			return style
		},
		Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween}, Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
					core.Icon{SVG: lucide.Download(), Label: "", Style: core.Style{FontSize: 16}, StyleFunc: ui.Colored(colors.Accent)},
					core.Text{ContentFunc: func() string {
						current := data.Get()
						return fmt.Sprintf("导出事项 · #%s", current.Item.ID)
					}, Role: core.RoleHeader, Style: ui.TypeHeading},
				}},
				ui.Button{Text: "关闭", TestID: "close-item-export", Variant: ui.ButtonGhost, OnPress: close},
			}},
			core.Dynamic(func(cx *core.Scope) core.Node {
				current := data.Get()
				if current.Loading {
					return core.View{TestID: "item-export-loading", Style: core.Style{Padding: core.All(24), AlignItems: core.AlignCenter}, Children: []core.Node{
						core.Text{Content: "正在读取事项正文…", Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)},
					}}
				}
				if current.Error != "" {
					return core.View{TestID: "item-export-error", Style: core.Style{Padding: core.All(16), Gap: 8, CornerRadius: ui.RadiusControl}, StyleFunc: func() core.Style {
						return core.Style{Background: ui.Alpha(colors.Danger(), 0.08), BorderColor: ui.Alpha(colors.Danger(), 0.25)}
					}, Children: []core.Node{
						core.Text{Content: current.Error, Role: core.RoleAlert, Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Danger)},
					}}
				}
				return ui.ScrollView{
					TestID:       "item-export-scroll",
					Style:        ui.FillRest,
					ContentStyle: core.Style{Padding: core.Edges{Right: 8}, Gap: 8},
					Children: []core.Node{
						core.Text{
							TestID: "item-export-content",
							ContentFunc: func() string {
								current := data.Get()
								return formatItemExport(current.Item, current.Detail)
							},
							Selectable: core.SelectableOn,
							Style:      ui.TypeBody.Merge(core.Style{MinWidth: core.Pt(0)}),
							StyleFunc:  ui.Colored(colors.Text),
						},
					},
				}
			}),
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 12}, Children: []core.Node{
				core.Text{Content: "只导出标题与正文，可直接粘贴给 AI", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
				ui.Button{
					Text: "复制标题与正文", TestID: "copy-item-export", Variant: ui.ButtonPrimary, Icon: lucide.Copy,
					Disabled: func() bool { current := data.Get(); return current.Loading || current.Error != "" },
					OnPress: func() {
						current := data.Get()
						if !current.Loading && current.Error == "" {
							cx.SetClipboard(formatItemExport(current.Item, current.Detail))
							showFeedback(toaster, ui.ToastSuccess, "复制成功", "标题与正文已复制到剪贴板")
						}
					},
				},
			}},
			TopToasts(toaster, "item-export-toasts"),
		},
	}
}

// formatItemExport 只导出标题与正文。导出窗口的用途是把这条事项讲清楚交给
// AI：类型/编号/状态、侧栏字段、历史、附件链接对模型没有增量信息，反而把
// 正文淹没，因此不导出。
func formatItemExport(item domain.Item, detail domain.ItemDetail) string {
	title := strings.TrimSpace(item.Title)
	body := strings.TrimSpace(detail.Main)
	switch {
	case title == "":
		return body
	case body == "":
		return "# " + title
	}
	return "# " + title + "\n\n" + body
}
