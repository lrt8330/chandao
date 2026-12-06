package ui

import (
	"fmt"
	"slices"
	"strings"

	"chandao/zentaotray/internal/domain"
	"chandao/zentaotray/internal/infrastructure/agentflow"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

func singleViewLink(raw string) string {
	if strings.Contains(raw, "#") || !strings.Contains(raw, "/biz/") {
		return raw
	}
	return raw + "#_single"
}

// itemDetailDialog 是窄窗口的详情弹窗：窗口放不下左右两栏时，详情盖在
// 整宽的列表上。
func itemDetailDialog(cx *core.Scope, item func() domain.Item, onOpenURL func(string), close func(), actions *itemActionController, exportItem, dispatchItem func(domain.Item), dispatchLabel func() string, toaster *ui.Toaster, loadDetail func(domain.Item, func(domain.ItemDetail, string)), loadImage func(string, func([]byte, string)), addComment func(domain.Item, string, []core.File, func(string)), reload *core.Signal[int]) core.Node {
	detail, loading, errMessage := newDetailState(cx, item, loadDetail, reload)
	commentOpen := core.NewSignal(cx, false)
	editor := newCommentEditor(cx)
	// 详情关掉后，挂在它上面的备注弹窗也一起收起来。
	cx.Effect(func() {
		if item().ID == "" && commentOpen.Get() {
			commentOpen.Set(false)
		}
	})
	return ui.Dialog{
		TestID: "item-detail",
		Open:   func() bool { return item().ID != "" },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				close()
			}
		},
		Label: "事项详情",
		// 独立弹窗：宽度按正文阅读需要放大，并随窗口收窄；固定高度让长文在弹窗内滚动。
		StyleFunc: func() core.Style { return detailDialogChrome(cx) },
		Children: []core.Node{
			detailIdentity(cx, item), detailTitle(item), itemDetailBody(cx, item),
			detailScroll(cx, detail, loading, errMessage, loadImage, detailOpeners{item: actions.props.OnOpenItemByID, url: onOpenURL, toaster: actions.toaster}),
			itemCommentDialog(cx, item, commentOpen, addComment, toaster, actions.bumpReload),
			editor.dialog(cx, item, detail, actions.props.OnEditItemComment, toaster, actions.bumpReload),
		},
		Footer: []core.Node{
			detailActionRow(cx, item, detail, actions, editor, commentOpen, addComment, onOpenURL, exportItem, dispatchItem, dispatchLabel, toaster, close, core.JustifyEnd),
		},
	}
}

// itemDetailPane 是宽窗口右侧常驻的详情栏：选中事项时显示详情，没选中时
// 提示去左侧选一条。详情按事项重建（Each），换一条事项时滚动位置和图片
// 加载都从头开始，和弹窗每次重新打开一致。
func itemDetailPane(cx *core.Scope, item func() domain.Item, onOpenURL func(string), close func(), actions *itemActionController, exportItem, dispatchItem func(domain.Item), dispatchLabel func() string, toaster *ui.Toaster, loadDetail func(domain.Item, func(domain.ItemDetail, string)), loadImage func(string, func([]byte, string)), addComment func(domain.Item, string, []core.File, func(string)), reload *core.Signal[int]) core.Node {
	selected := core.NewMemoFunc(cx, func() []domain.Item {
		if current := item(); current.ID != "" {
			return []domain.Item{current}
		}
		return nil
	}, slices.Equal)
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: "detail-pane",
		Style:  core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0), Padding: core.All(18)},
		Children: []core.Node{
			core.Each(selected.Get, domain.Item.Key, func(rowCx *core.Scope, current func() domain.Item, _ func() int) core.Node {
				commentOpen := core.NewSignal(rowCx, false)
				editor := newCommentEditor(rowCx)
				detail, loading, errMessage := newDetailState(rowCx, current, loadDetail, reload)
				return core.View{
					TestID: "item-detail",
					Style:  core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0), Gap: 12},
					Children: []core.Node{
						// 收起按钮放在栏的右上角，不占底部操作区的一行。
						core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween}, Children: []core.Node{
							detailIdentity(rowCx, current),
							ui.IconButton{Icon: lucide.X, Label: "收起详情", Size: 24, IconSize: 13, Tint: colors.Muted, TestID: "close-item-detail", OnPress: close},
						}},
						detailTitle(current), detailMetaLine(rowCx, current),
						detailScroll(rowCx, detail, loading, errMessage, loadImage, detailOpeners{item: actions.props.OnOpenItemByID, url: onOpenURL, toaster: actions.toaster}),
						// 操作区压一条细线与正文分开，长文滚动时它始终留在栏底。
						core.View{Style: core.Style{Borders: core.Edges{Top: 1}, Padding: core.Edges{Top: 10}}, StyleFunc: func() core.Style {
							return core.Style{BorderColor: colors.Border()}
						}, Children: []core.Node{
							detailActionRow(rowCx, current, detail, actions, editor, commentOpen, addComment, onOpenURL, exportItem, dispatchItem, dispatchLabel, toaster, nil, core.JustifyStart),
						}},
						itemCommentDialog(rowCx, current, commentOpen, addComment, toaster, actions.bumpReload),
						editor.dialog(rowCx, current, detail, actions.props.OnEditItemComment, toaster, actions.bumpReload),
					},
				}
			}),
			core.Show{When: func() bool { return item().ID == "" }, Then: func(*core.Scope) core.Node { return detailEmptyState(cx) }},
		},
	}
}

// detailScroll 是可滚动的禅道正文。边缘渐隐铺白卡底色，而不是画布底色，
// 否则白卡上下会各露出一道偏蓝的带子。
func detailScroll(cx *core.Scope, detail func() domain.ItemDetail, loading func() bool, errorMessage func() string, loadImage func(string, func([]byte, string)), open detailOpeners) core.Node {
	colors := ui.ColorsOf(cx)
	return ui.ScrollView{Style: ui.FillRest, EdgeColor: colors.Surface, ContentStyle: core.Style{Gap: 12}, Children: []core.Node{
		zentaoDetailSections(cx, detail, loading, errorMessage, loadImage, open),
	}}
}

// detailActionRow 是详情底部的操作区：禅道操作、备注与链接，放不下时自动
// 换行。弹窗靠右对齐并在链接前带一个「关闭」；详情栏从左排起，收起按钮在
// 右上角，所以 close 传 nil。禅道操作按钮按 detail 里的操作栏链接补充；
// editor 是「修改备注」，只在禅道允许修改时出现。
func detailActionRow(cx *core.Scope, item func() domain.Item, detail func() domain.ItemDetail, actions *itemActionController, editor *commentEditor, commentOpen *core.Signal[bool], addComment func(domain.Item, string, []core.File, func(string)), onOpenURL func(string), exportItem, dispatchItem func(domain.Item), dispatchLabel func() string, toaster *ui.Toaster, close func(), justify core.Justify) core.Node {
	children := []core.Node{
		core.Dynamic(func(cx *core.Scope) core.Node { return actions.bar(cx, item, detail) }),
		startFlowButton(cx, item, actions),
		// 只读模式下不给备注入口：运行时也会拒掉，这里直接不显示。
		core.Show{When: func() bool { return !actions.readOnly() }, Then: func(*core.Scope) core.Node {
			return ui.Button{Text: "备注", TestID: "add-item-comment", Variant: ui.ButtonOutline,
				Disabled: func() bool { return addComment == nil },
				OnPress:  func() { commentOpen.Set(true) }}
		}},
	}
	if editor != nil {
		children = append(children, editor.button(actions, detail))
	}
	if close != nil {
		children = append(children, ui.Button{Text: "关闭", TestID: "close-item-detail", Variant: ui.ButtonOutline, OnPress: close})
	}
	return core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6, JustifyContent: justify, Width: core.Pct(100)}, Children: append(children,
		detailLinks(cx, item, onOpenURL, exportItem, dispatchItem, dispatchLabel, toaster),
	)}
}

// detailMetaLine 是详情栏头部的字段行：项目、状态、更新时间并排，放不下时
// 换行。详情栏高度有限，不照搬弹窗里逐行加分隔线的排法，给正文多留高度。
func detailMetaLine(cx *core.Scope, item func() domain.Item) core.Node {
	colors := ui.ColorsOf(cx)
	stat := func(label string, value func() string, testID string) core.Node {
		return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 5, MinWidth: core.Pt(0)}, Children: []core.Node{
			core.Text{Content: label, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
			core.Text{ContentFunc: value, TestID: testID, Selectable: core.SelectableOn, MaxLines: 1,
				Style: ui.TypeCaption.Merge(core.Style{FlexShrink: 1, MinWidth: core.Pt(0)}), StyleFunc: ui.Colored(colors.Text)},
		}}
	}
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Wrap: core.Wrap, RowGap: 4, ColumnGap: 14}, Children: []core.Node{
		stat("项目", func() string { return item().Project }, "detail-project"),
		stat("状态", func() string { return item().Status }, "detail-status"),
		stat("更新", func() string { return formatUpdatedAt(item().UpdatedAt) }, "detail-updated"),
	}}
}

// detailEmptyState 是详情栏没选中事项时的占位：插画加一句引导。
func detailEmptyState(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	hint := func(content string) core.Node {
		return core.Text{Content: content, Style: ui.TypeCaption.Merge(core.Style{TextAlign: core.TextAlignCenter}), StyleFunc: ui.Colored(colors.Muted)}
	}
	return core.View{
		TestID: "detail-empty",
		Style:  core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 12, Padding: core.All(24)},
		Children: []core.Node{
			illustration("detail-empty-art", popupLens, 80, 92),
			core.View{Style: core.Style{AlignItems: core.AlignCenter, Gap: 3}, Children: []core.Node{
				core.Text{Content: "未选择事项", Style: ui.TypeTitle},
				// 引导语按语义分两行，避免在词中间折行。
				hint("在左侧选择一条记录"),
				hint("详情、禅道操作与备注会显示在这里"),
			}},
		},
	}
}

func newDetailState(cx *core.Scope, item func() domain.Item, loadDetail func(domain.Item, func(domain.ItemDetail, string)), reload *core.Signal[int]) (func() domain.ItemDetail, func() bool, func() string) {
	detail := core.NewSignal(cx, &domain.ItemDetail{})
	loading := core.NewSignal(cx, false)
	errMessage := core.NewSignal(cx, "")
	lastKey := ""
	lastVersion := 0
	var requestID int
	cx.Effect(func() {
		current := item()
		key := current.Key()
		version := 0
		if reload != nil {
			version = reload.Get()
		}
		if key == lastKey && version == lastVersion {
			return
		}
		lastKey, lastVersion = key, version
		requestID++
		request := requestID
		detail.Set(&domain.ItemDetail{})
		errMessage.Set("")
		loading.Set(false)
		if current.ID == "" || current.Type == "" {
			return
		}
		if loadDetail == nil {
			errMessage.Set("当前版本暂不支持读取禅道详情。")
			return
		}
		loading.Set(true)
		loadDetail(current, func(value domain.ItemDetail, message string) {
			if cx.Disposed() || request != requestID || item().Key() != key {
				return
			}
			loading.Set(false)
			if message != "" {
				errMessage.Set(message)
				return
			}
			detail.Set(&value)
		})
	})
	view := func() domain.ItemDetail {
		value := detail.Get()
		if value == nil {
			return domain.ItemDetail{}
		}
		return *value
	}
	return view, loading.Get, errMessage.Get
}

func detailTitle(item func() domain.Item) core.Node {
	return core.Text{ContentFunc: func() string { return item().Title }, TestID: "detail-title", Role: core.RoleHeader, Style: ui.TypeHeading, Selectable: core.SelectableOn}
}

func detailIdentity(cx *core.Scope, item func() domain.Item) core.Node {
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
		core.Dynamic(func(cx *core.Scope) core.Node { return typePill(cx, item().Type) }),
		core.Text{TestID: "detail-id", ContentFunc: func() string { return "#" + item().ID }, Style: ui.TypeCaption.Merge(core.Style{FontFamily: Mono}), StyleFunc: ui.Colored(ui.ColorsOf(cx).Muted)},
	}}
}

// itemDetailBody 按列表组排布字段，字段之间用 hairline 分隔。
func itemDetailBody(cx *core.Scope, item func() domain.Item) core.Node {
	colors := ui.ColorsOf(cx)
	fields := []core.Node{
		detailField(cx, "项目", func() string { return item().Project }, "detail-project"),
		detailField(cx, "状态", func() string { return item().Status }, "detail-status"),
		detailField(cx, "更新时间", func() string { return formatUpdatedAt(item().UpdatedAt) }, "detail-updated"),
	}
	children := make([]core.Node, 0, len(fields)*2-1)
	for index, field := range fields {
		if index > 0 {
			children = append(children, core.View{Style: core.Style{Height: core.Pt(1)}, StyleFunc: func() core.Style {
				return core.Style{Background: colors.Border()}
			}})
		}
		children = append(children, field)
	}
	return core.View{Style: core.Style{Gap: 10}, Children: children}
}

func detailField(cx *core.Scope, label string, value func() string, testID string) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: 12}, Children: []core.Node{
		core.Text{Content: label, Style: ui.TypeCaption.Merge(core.Style{Width: core.Pt(56), FlexShrink: 0}), StyleFunc: ui.Colored(colors.Muted)},
		core.Text{
			ContentFunc: value, TestID: testID, Selectable: core.SelectableOn,
			Style:     ui.TypeBody.Merge(core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}),
			StyleFunc: ui.Colored(colors.Text),
		},
	}}
}

// zentaoDetailSections 是详情的正文，自上而下：图片、详细描述、分好组的字段
// 与相关记录（没有分组时是侧栏的整段文字）、附件、历史记录。
func zentaoDetailSections(cx *core.Scope, detail func() domain.ItemDetail, loading func() bool, errorMessage func() string, loadImage func(string, func([]byte, string)), open detailOpeners) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{TestID: "item-detail-content", Style: core.Style{Gap: 10}, Children: []core.Node{
		core.Show{When: loading, Then: func(*core.Scope) core.Node {
			return core.Text{Content: "正在读取禅道详情…", TestID: "item-detail-loading", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)}
		}},
		core.Show{When: func() bool { return errorMessage() != "" }, Then: func(cx *core.Scope) core.Node {
			return settingsError(cx, errorMessage, "item-detail-error")
		}},
		core.Dynamic(func(cx *core.Scope) core.Node {
			images := detail().Images
			if len(images) == 0 {
				return core.View{}
			}
			children := []core.Node{core.Text{Content: "图片 · 点击查看大图", Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Muted)}}
			for index, url := range images {
				children = append(children, detailImage(cx, index, url, loadImage))
			}
			return core.View{Style: core.Style{Gap: 8}, Children: children}
		}),
		core.Show{When: func() bool { return detail().Main != "" }, Then: func(*core.Scope) core.Node {
			return core.View{Style: core.Style{Gap: 6}, Children: []core.Node{
				core.Text{Content: "详细描述", Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Muted)},
				core.Text{ContentFunc: func() string { return detail().Main }, Selectable: core.SelectableOn,
					TestID: "detail-main", Style: core.Style{FontSize: 13, LineHeight: 20}, StyleFunc: ui.Colored(colors.Text)},
			}}
		}},
		// 22.7 的详情页有分组（基本信息、工时信息、相关记录……）就按组显示；
		// 旧版页面没有，退回侧栏的整段文字。
		core.Dynamic(func(cx *core.Scope) core.Node {
			current := detail()
			if grouped := detailStructured(cx, current, open); grouped != nil {
				return grouped
			}
			if current.Side == "" {
				return core.View{}
			}
			return core.View{Style: core.Style{Gap: 6, Padding: core.All(10)}, StyleFunc: func() core.Style {
				return core.Style{Background: colors.Inset(), CornerRadius: 8}
			}, Children: []core.Node{
				core.Text{Content: "基本信息", Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Muted)},
				core.Text{Content: current.Side, Selectable: core.SelectableOn,
					TestID: "detail-side", Style: core.Style{FontSize: 12, LineHeight: 18}, StyleFunc: ui.Colored(colors.Text)},
			}}
		}),
		core.Dynamic(func(cx *core.Scope) core.Node {
			if attachments := detail().Attachments; len(attachments) > 0 {
				return detailAttachmentGroup(cx, attachments, open, loadImage)
			}
			return core.View{}
		}),
		core.Dynamic(func(cx *core.Scope) core.Node {
			if history := detail().History; len(history) > 0 {
				return detailHistoryGroup(cx, history)
			}
			return core.View{}
		}),
	}}
}

func detailImage(cx *core.Scope, index int, url string, loadImage func(string, func([]byte, string))) core.Node {
	colors := ui.ColorsOf(cx)
	source := core.NewSignal(cx, &core.ImageSource{})
	loading := core.NewSignal(cx, true)
	errMessage := core.NewSignal(cx, "")
	if loadImage != nil {
		loadImage(url, func(data []byte, message string) {
			loading.Set(false)
			if message != "" {
				errMessage.Set(message)
				return
			}
			source.Set(&core.ImageSource{Data: data})
		})
	} else {
		loading.Set(false)
		errMessage.Set("当前版本暂不支持图片加载。")
	}
	openPreview := func() {
		if current := source.Get(); current != nil && len(current.Data) > 0 {
			openImagePreview(cx, *current, url)
		}
	}
	return core.View{TestID: fmt.Sprintf("detail-image-%d", index), Style: core.Style{Gap: 4}, Children: []core.Node{
		core.Dynamic(func(*core.Scope) core.Node {
			if loading.Get() {
				return core.Text{Content: "图片加载中…", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)}
			}
			if errMessage.Get() != "" {
				return core.Text{Content: "图片加载失败：" + errMessage.Get(), Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Danger)}
			}
			img := source.Get()
			if img == nil || len(img.Data) == 0 {
				return core.View{}
			}
			return core.Image{Source: *img, ResizeMode: core.Contain, Label: "详情图片",
				OnPress: func(core.PressEvent) { openPreview() },
				Style: core.Style{Width: core.Pct(100), Height: core.Pt(240), CornerRadius: 8, Background: colors.Inset(),
					BorderWidth: 1, BorderColor: colors.Border(), Cursor: core.CursorPointer}}
		}),
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
			core.Text{Content: url, Selectable: core.SelectableOn,
				Style: ui.TypeCaption.Merge(core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}), StyleFunc: ui.Colored(colors.Muted)},
			ui.Button{Text: "查看大图", TestID: fmt.Sprintf("detail-image-open-%d", index), Variant: ui.ButtonGhost, Icon: lucide.ZoomIn,
				Disabled: func() bool {
					img := source.Get()
					return img == nil || len(img.Data) == 0
				},
				OnPress: openPreview,
			},
		}},
	}}
}

// startFlowButton 是详情里的「生成修复方案 / 生成实现方案」：从事项发起处理
// 流程。只读的禅道、已完结的事项、读不到项目名的事项不给；运行时没接上
// 处理流程时也不给。
func startFlowButton(cx *core.Scope, item func() domain.Item, actions *itemActionController) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		current := item()
		if actions.props.Flow.Start == nil || actions.readOnly() || !flowStartable(current) {
			return core.View{}
		}
		key := current.Key()
		return ui.Button{
			Text: agentflow.StartLabel(current.Type), TestID: "start-flow", Variant: ui.ButtonPrimary, Icon: lucide.Bot,
			Busy:      func() bool { return actions.flowStarting.Get() == key },
			BusyLabel: "发起中…",
			Disabled:  func() bool { return actions.flowStarting.Get() != "" },
			OnPress: func() {
				actions.flowStarting.Set(key)
				actions.props.Flow.Start(current, func(errorMessage string) {
					actions.flowStarting.Set("")
					if errorMessage != "" {
						showFeedback(actions.toaster, ui.ToastError, "没能发起处理流程", errorMessage)
						return
					}
					showFeedback(actions.toaster, ui.ToastSuccess, "已开始梳理", "CLI 正在只读梳理，报告出来后等你确认方案")
					if actions.showFlows != nil {
						actions.showFlows()
					}
				})
			},
		}
	})
}

// flowStartable 报告这条事项能不能发起处理流程：未完结的 Bug、任务、需求，
// 并且读得到项目名（按编号打开的事项读不到，定位不到代码目录）。
func flowStartable(item domain.Item) bool {
	switch item.Type {
	case domain.ItemBug, domain.ItemTask, domain.ItemStory:
	default:
		return false
	}
	return !domain.Finished(item.Status) && strings.TrimSpace(item.Project) != ""
}

func detailLinks(cx *core.Scope, item func() domain.Item, onOpenURL func(string), exportItem, dispatchItem func(domain.Item), dispatchLabel func() string, toaster *ui.Toaster) core.Node {
	return core.View{Style: core.Style{Direction: core.Row, Gap: 6, Wrap: core.Wrap, FlexShrink: 1, MinWidth: core.Pt(0)}, Children: []core.Node{
		ui.Button{Text: "导出", TestID: "export-item", Variant: ui.ButtonOutline, Icon: lucide.Download,
			Disabled: func() bool { return exportItem == nil }, OnPress: func() {
				if exportItem != nil {
					exportItem(item())
				}
			},
		},
		ui.Button{Text: "复制链接", TestID: "copy-item-link", Variant: ui.ButtonGhost, Icon: lucide.Copy,
			Disabled: func() bool { return item().URL == "" }, OnPress: func() {
				if link := item().URL; link != "" {
					cx.SetClipboard(singleViewLink(link))
					showFeedback(toaster, ui.ToastSuccess, "复制成功", "事项链接已复制到剪贴板")
				}
			},
		},
		core.Dynamic(func(*core.Scope) core.Node {
			label := "交给桌面智能体"
			if dispatchLabel != nil && dispatchLabel() == "自动解决" {
				label = "自动解决"
			}
			return ui.Button{Text: label, TestID: "dispatch-agent", Variant: ui.ButtonOutline, Icon: lucide.Bot,
				Disabled: func() bool { return dispatchItem == nil }, OnPress: func() {
					if dispatchItem != nil {
						dispatchItem(item())
					}
				},
			}
		}),
		openZentaoButton(item, onOpenURL),
	}}
}

func openZentaoButton(item func() domain.Item, onOpenURL func(string)) core.Node {
	return ui.Button{
		Text: "在禅道打开", TestID: "open-zentao", Variant: ui.ButtonOutline,
		Icon:     lucide.ExternalLink,
		Disabled: func() bool { return item().URL == "" || onOpenURL == nil },
		OnPress: func() {
			if onOpenURL != nil && item().URL != "" {
				onOpenURL(item().URL)
			}
		},
	}
}
