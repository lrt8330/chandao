package ui

import (
	"bytes"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// openImagePreview 为详情图片打开独立预览窗；同一张图再次点击会聚焦已开的窗。
func openImagePreview(cx *core.Scope, source core.ImageSource, rawURL string) {
	if len(source.Data) == 0 {
		return
	}
	key := "image-preview:" + rawURL
	desktop.OpenWindow(cx, desktop.WindowOptions{
		Key: key, Title: "图片预览", Width: 1100, Height: 820,
	}, func(windowCx *core.Scope) core.Node {
		return WindowChrome(windowCx, "图片预览", imagePreviewWindowBody(windowCx, &source, rawURL))
	})
}

func imagePreviewWindowBody(cx *core.Scope, source *core.ImageSource, rawURL string) core.Node {
	useWorkbenchTheme(cx)
	colors := ui.ColorsOf(cx)
	actual := core.NewSignal(cx, false)
	naturalWidth, naturalHeight, hasSize := imageNaturalSize(source.Data)
	closeWindow := func() {
		if window := desktop.CurrentWindow(cx); window != nil {
			window.Close()
		}
	}
	canvas := core.Dynamic(func(cx *core.Scope) core.Node {
		if !hasSize || !actual.Get() {
			return core.View{TestID: "image-preview-fit", Style: ui.FillRest, Children: []core.Node{
				core.Image{Source: *source, ResizeMode: core.Contain, Label: "详情图片大图",
					Style: core.Style{Width: core.Pct(100), Height: core.Pct(100), CornerRadius: 6}},
			}}
		}
		// 原始大小：横向滚动包在纵向滚动里，图片按像素尺寸铺开。
		return ui.ScrollView{
			TestID: "image-preview-actual", Style: ui.FillRest,
			Children: []core.Node{ui.ScrollView{
				Horizontal: true,
				Style:      core.Style{Width: core.Pct(100), Height: core.Pt(naturalHeight)},
				Children: []core.Node{core.Image{Source: *source, ResizeMode: core.Stretch, Label: "详情图片原始大小",
					Style: core.Style{Width: core.Pt(naturalWidth), Height: core.Pt(naturalHeight)}}},
			}},
		}
	})
	modes := []core.Node{}
	if hasSize {
		modes = append(modes, ui.Tabs[bool]{
			Label: "图片显示方式", Value: actual.Get, OnChange: actual.Set,
			Options: []ui.Option[bool]{
				{Value: false, Label: "适应窗口", TestID: "image-view-fit"},
				{Value: true, Label: "原始大小", TestID: "image-view-actual"},
			},
		})
	}
	return core.View{
		TestID: "image-preview-window",
		Style:  core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0), Padding: core.All(20), Gap: 12},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Background()}
		},
		Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 12, Wrap: core.Wrap}, Children: []core.Node{
				core.View{Style: core.Style{Gap: 2}, Children: []core.Node{
					core.Text{Content: "图片预览", Role: core.RoleHeader, Style: ui.TypeTitle},
					core.Text{Content: "适应窗口看全图，原始大小按像素滚动查看", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
				}},
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: append(modes,
					ui.Button{Text: "关闭", TestID: "close-image-preview", Variant: ui.ButtonOutline, OnPress: closeWindow},
				)},
			}},
			core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinHeight: core.Pt(0), Padding: core.All(8)}, StyleFunc: func() core.Style {
				return paperSurface(cx)
			}, Children: []core.Node{canvas}},
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
				core.Text{Content: rawURL, Selectable: core.SelectableOn, TestID: "image-preview-url",
					Style: ui.TypeCaption.Merge(core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}), StyleFunc: ui.Colored(colors.Muted)},
				ui.Button{Text: "复制链接", TestID: "copy-image-preview-url", Variant: ui.ButtonGhost, Icon: lucide.Copy,
					Disabled: func() bool { return rawURL == "" }, OnPress: func() {
						cx.SetClipboard(rawURL)
					}},
			}},
		},
	}
}

// imageNaturalSize 读取图片像素尺寸；格式不支持时预览退回适应窗口。
func imageNaturalSize(data []byte) (width, height core.Points, ok bool) {
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width <= 0 || config.Height <= 0 {
		return 0, 0, false
	}
	return core.Points(config.Width), core.Points(config.Height), true
}
