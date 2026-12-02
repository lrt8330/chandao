package ui

import (
	"strings"

	"chandao/zentaotray/internal/domain"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// itemCommentDialog 在详情里直接给事项写一条备注，不必再打开禅道页面。
func itemCommentDialog(cx *core.Scope, item func() domain.Item, open *core.Signal[bool],
	submit func(domain.Item, string, func(errorMessage string)), toaster *ui.Toaster, onSaved func()) core.Node {
	text := core.NewSignal(cx, "")
	errText := core.NewSignal(cx, "")
	sending := core.NewSignal(cx, false)
	lastKey := ""
	cx.Effect(func() {
		key := item().Key()
		if open.Get() && key != lastKey {
			lastKey = key
			text.Set("")
			errText.Set("")
		}
		if !open.Get() {
			lastKey = ""
		}
	})
	close := func() {
		if sending.Get() {
			return
		}
		open.Set(false)
	}
	send := func() {
		value := strings.TrimSpace(text.Get())
		if value == "" {
			errText.Set("请先填写备注内容。")
			return
		}
		if submit == nil {
			errText.Set("当前版本不支持写备注。")
			return
		}
		if sending.Get() {
			return
		}
		sending.Set(true)
		errText.Set("")
		submit(item(), value, func(message string) {
			sending.Set(false)
			if message != "" {
				errText.Set(message)
				showFeedback(toaster, ui.ToastError, "备注写入失败", message)
				return
			}
			text.Set("")
			open.Set(false)
			if onSaved != nil {
				onSaved()
			}
			showFeedback(toaster, ui.ToastSuccess, "备注已写入", "已追加到禅道事项的备注里")
		})
	}
	return ui.Dialog{
		TestID: "item-comment",
		Open:   open.Get,
		OnOpenChange: func(shown bool, _ base.Reason) {
			if !shown {
				close()
			}
		},
		TitleFunc: func() string {
			return "添加备注 · " + itemTypeLabel(item().Type) + " #" + item().ID
		},
		DescriptionFunc: func() string {
			return item().Title
		},
		StyleFunc: func() core.Style { return dialogChrome(cx) },
		Children: []core.Node{
			ui.Input{
				TestID: "item-comment-text", Multiline: true,
				Placeholder: "写一条备注，提交后追加到禅道事项的历史记录",
				Value:       text.Get, OnChange: text.Set,
				Style: core.Style{MinHeight: core.Pt(96)},
			},
			core.Dynamic(func(cx *core.Scope) core.Node {
				if message := errText.Get(); message != "" {
					return settingsError(cx, func() string { return message }, "item-comment-error")
				}
				return core.View{}
			}),
		},
		Footer: []core.Node{
			ui.Button{Text: "取消", TestID: "cancel-item-comment", Variant: ui.ButtonGhost, OnPress: close},
			ui.Button{
				Text: "提交", TestID: "submit-item-comment", Variant: ui.ButtonPrimary,
				Busy: sending.Get, BusyLabel: "提交中…",
				Disabled: func() bool { return sending.Get() || strings.TrimSpace(text.Get()) == "" },
				OnPress:  send,
			},
		},
	}
}
