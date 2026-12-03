package ui

import (
	"fmt"
	"strings"

	"chandao/zentaotray/internal/domain"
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

func itemDetailDialog(cx *core.Scope, item func() domain.Item, onOpenURL func(string), close func(), actions *itemActionController, exportItem, dispatchItem func(domain.Item), dispatchLabel func() string, toaster *ui.Toaster, loadDetail func(domain.Item, func(domain.ItemDetail, string)), loadImage func(string, func([]byte, string)), addComment func(domain.Item, string, func(string)), reload *core.Signal[int]) core.Node {
	detail, loading, errMessage := newDetailState(cx, item, loadDetail, reload)
	commentOpen := core.NewSignal(cx, false)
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
			ui.ScrollView{Style: ui.FillRest, ContentStyle: core.Style{Gap: 12}, Children: []core.Node{
				zentaoDetailSections(cx, detail, loading, errMessage, loadImage),
			}},
			itemCommentDialog(cx, item, commentOpen, addComment, toaster, actions.bumpReload),
		},
		Footer: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6, JustifyContent: core.JustifyEnd, Width: core.Pct(100)}, Children: []core.Node{
				core.Dynamic(func(cx *core.Scope) core.Node { return actions.bar(cx, item) }),
				ui.Button{Text: "备注", TestID: "add-item-comment", Variant: ui.ButtonOutline,
					Disabled: func() bool { return addComment == nil },
					OnPress:  func() { commentOpen.Set(true) }},
				ui.Button{Text: "关闭", TestID: "close-item-detail", Variant: ui.ButtonOutline, OnPress: close},
				detailLinks(cx, item, onOpenURL, exportItem, dispatchItem, dispatchLabel, toaster),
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

func zentaoDetailSections(cx *core.Scope, detail func() domain.ItemDetail, loading func() bool, errorMessage func() string, loadImage func(string, func([]byte, string))) core.Node {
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
		core.Show{When: func() bool { return detail().Side != "" }, Then: func(*core.Scope) core.Node {
			return core.View{Style: core.Style{Gap: 6, Padding: core.All(10)}, StyleFunc: func() core.Style {
				return core.Style{Background: colors.Inset(), CornerRadius: 8}
			}, Children: []core.Node{
				core.Text{Content: "基本信息", Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Muted)},
				core.Text{ContentFunc: func() string { return detail().Side }, Selectable: core.SelectableOn,
					TestID: "detail-side", Style: core.Style{FontSize: 12, LineHeight: 18}, StyleFunc: ui.Colored(colors.Text)},
			}}
		}},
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
