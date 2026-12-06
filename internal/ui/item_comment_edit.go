package ui

import (
	"strings"

	"chandao/zentaotray/internal/domain"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// commentEditor 是详情里的「修改备注」。禅道只允许改事项最后一条操作记录上、
// 当前账号写的备注（纯备注，或完成、解决这类操作随手写的），详情页的
// EditableComment 指出是哪一条；禅道不支持删除备注。没有可修改的备注、运行
// 时没配修改回调、或禅道只读时，不给入口。
type commentEditor struct {
	open    *core.Signal[bool]
	text    *core.Signal[string]
	errText *core.Signal[string]
	sending *core.Signal[bool]
}

func newCommentEditor(cx *core.Scope) *commentEditor {
	return &commentEditor{
		open:    core.NewSignal(cx, false),
		text:    core.NewSignal(cx, ""),
		errText: core.NewSignal(cx, ""),
		sending: core.NewSignal(cx, false),
	}
}

// available 表示当前这条事项有没有可以修改的备注，并且改得了。
func (e *commentEditor) available(actions *itemActionController, detail func() domain.ItemDetail) bool {
	return actions.props.OnEditItemComment != nil && !actions.readOnly() && detail().EditableComment != nil
}

// button 是详情操作区里的「修改备注」。
func (e *commentEditor) button(actions *itemActionController, detail func() domain.ItemDetail) core.Node {
	return core.Show{
		When: func() bool { return e.available(actions, detail) },
		Then: func(*core.Scope) core.Node {
			return ui.Button{
				Text: "修改备注", TestID: "edit-item-comment", Variant: ui.ButtonOutline, Icon: lucide.Pencil,
				Disabled: func() bool { return e.sending.Get() },
				OnPress: func() {
					current := detail().EditableComment
					if current == nil {
						return
					}
					e.text.Set(current.Comment)
					e.errText.Set("")
					e.open.Set(true)
				},
			}
		},
	}
}

// dialog 是修改备注的对话框：预填当前文字，提交后由运行时写回禅道。
func (e *commentEditor) dialog(cx *core.Scope, item func() domain.Item, detail func() domain.ItemDetail,
	submit func(domain.Item, string, string, func(string)), toaster *ui.Toaster, onSaved func()) core.Node {
	colors := ui.ColorsOf(cx)
	close := func() {
		if e.sending.Get() {
			return
		}
		e.open.Set(false)
	}
	send := func() {
		current := detail().EditableComment
		comment := strings.TrimSpace(e.text.Get())
		switch {
		case current == nil || submit == nil:
			e.errText.Set(commentNotEditableText)
			return
		case comment == "":
			e.errText.Set("请先填写备注内容。")
			return
		case e.sending.Get():
			return
		}
		e.sending.Set(true)
		e.errText.Set("")
		submit(item(), current.ActionID, comment, func(message string) {
			e.sending.Set(false)
			if message != "" {
				e.errText.Set(message)
				showFeedback(toaster, ui.ToastError, "备注修改失败", message)
				return
			}
			e.open.Set(false)
			if onSaved != nil {
				onSaved()
			}
			showFeedback(toaster, ui.ToastSuccess, "备注已修改", "禅道事项的历史记录里已是新的内容")
		})
	}
	return ui.Dialog{
		TestID: "item-comment-edit",
		Open:   e.open.Get,
		OnOpenChange: func(shown bool, _ base.Reason) {
			if !shown {
				close()
			}
		},
		TitleFunc: func() string {
			return "修改备注 · " + itemTypeLabel(item().Type) + " #" + item().ID
		},
		DescriptionFunc: func() string { return item().Title },
		StyleFunc:       func() core.Style { return dialogChrome(cx) },
		Children: []core.Node{
			core.Text{
				Content: "禅道只允许修改事项最后一条记录上、自己写的备注，也不支持删除备注。",
				Style:   ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted),
			},
			ui.Input{
				TestID: "item-comment-edit-text", Multiline: true,
				Placeholder: "修改后的备注，写法与添加备注相同",
				Value:       e.text.Get, OnChange: e.text.Set,
				Style: core.Style{MinHeight: core.Pt(96)},
			},
			core.Dynamic(func(cx *core.Scope) core.Node {
				if message := e.errText.Get(); message != "" {
					return settingsError(cx, func() string { return message }, "item-comment-edit-error")
				}
				return core.View{}
			}),
		},
		Footer: []core.Node{
			ui.Button{Text: "取消", TestID: "cancel-item-comment-edit", Variant: ui.ButtonGhost, Disabled: e.sending.Get, OnPress: close},
			ui.Button{
				Text: "保存修改", TestID: "submit-item-comment-edit", Variant: ui.ButtonPrimary,
				Busy: e.sending.Get, BusyLabel: "保存中…",
				Disabled: func() bool {
					return e.sending.Get() || strings.TrimSpace(e.text.Get()) == ""
				},
				OnPress: send,
			},
		},
	}
}

// commentNotEditableText 是打开着修改框时备注已经不能改的说明。
const commentNotEditableText = "这条备注已经不能修改：禅道只允许改事项最后一条记录上、自己写的备注。"
