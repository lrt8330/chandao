package ui

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"time"

	"chandao/zentaotray/internal/domain"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// pickCommentFiles 打开系统的文件选择框。测试里换成直接回文件的版本。
var pickCommentFiles = func(cx *core.Scope, done func([]core.File, error)) {
	cx.PickFiles(core.PickFilesOptions{Multiple: true, Limit: domain.MaxCommentAttachments, Title: "选择备注附件"}, done)
}

// itemCommentDialog 在详情里直接给事项写一条备注，不必再打开禅道页面。
// 备注可以带附件：文字按 HTML 写入禅道（见 zentao.commentHTML），附件在
// 同一个表单里上传；只有附件没有文字也能提交。
func itemCommentDialog(cx *core.Scope, item func() domain.Item, open *core.Signal[bool],
	submit func(domain.Item, string, []core.File, func(errorMessage string)), toaster *ui.Toaster, onSaved func()) core.Node {
	text := core.NewSignal(cx, "")
	attachments := core.NewSignal(cx, &[]core.File{})
	errText := core.NewSignal(cx, "")
	sending := core.NewSignal(cx, false)
	lastKey := ""
	cx.Effect(func() {
		key := item().Key()
		if open.Get() && key != lastKey {
			lastKey = key
			text.Set("")
			attachments.Set(&[]core.File{})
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
	isEmpty := func() bool {
		return strings.TrimSpace(text.Get()) == "" && len(*attachments.Get()) == 0
	}
	send := func() {
		if isEmpty() {
			errText.Set("请先填写备注内容或选择附件。")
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
		submit(item(), strings.TrimSpace(text.Get()), *attachments.Get(), func(message string) {
			sending.Set(false)
			if message != "" {
				errText.Set(message)
				showFeedback(toaster, ui.ToastError, "备注写入失败", message)
				return
			}
			text.Set("")
			attachments.Set(&[]core.File{})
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
				Placeholder: "写一条备注，提交后追加到禅道事项的历史记录。支持 **粗体**、`代码`、- 列表和链接，也可以只传附件；截图直接 Ctrl+V 粘贴进来",
				Value:       text.Get, OnChange: text.Set,
				// 粘贴的文字照常进输入框；剪贴板里的截图、复制的文件接成附件。
				OnPaste: func(paste core.PasteEvent) { attachPasted(attachments, errText.Set, paste) },
				Style:   core.Style{MinHeight: core.Pt(96)},
			},
			commentAttachmentRow(cx, attachments, errText.Set),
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
				Disabled: func() bool { return sending.Get() || isEmpty() },
				OnPress:  send,
			},
		},
	}
}

// commentAttachmentRow 是备注里的附件区：已选的文件（可单独移除）加「添加
// 附件」按钮。数量或大小超限的原因写进 errMessage。
func commentAttachmentRow(cx *core.Scope, attachments *core.Signal[*[]core.File], errMessage func(string)) core.Node {
	colors := ui.ColorsOf(cx)
	add := func() {
		errMessage("")
		pickCommentFiles(cx, func(picked []core.File, err error) {
			if err != nil {
				errMessage("没能打开文件选择框，请再试一次。")
				return
			}
			next, limit := addCommentAttachments(*attachments.Get(), picked)
			if limit != "" {
				errMessage(limit)
				return
			}
			if len(next) != len(*attachments.Get()) {
				attachments.Set(&next)
			}
		})
	}
	return core.View{
		TestID: "comment-attachments",
		Style:  core.Style{Gap: 6},
		Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				files := *attachments.Get()
				if len(files) == 0 {
					return core.View{}
				}
				children := make([]core.Node, 0, len(files))
				for index, file := range files {
					file, index := file, index
					remove := func() {
						next := append([]core.File(nil), files[:index]...)
						next = append(next, files[index+1:]...)
						attachments.Set(&next)
					}
					children = append(children, core.View{
						TestID: fmt.Sprintf("comment-attachment-%d", index),
						Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(4, 8), CornerRadius: 6, BorderWidth: 1},
						StyleFunc: func() core.Style {
							return core.Style{Background: colors.Surface(), BorderColor: colors.Border()}
						},
						Children: []core.Node{
							ui.Icon(lucide.Paperclip, 14, colors.Muted),
							core.Text{Content: file.Name, MaxLines: 1, Style: ui.TypeCaption.Merge(core.Style{MaxWidth: core.Pt(280)}), StyleFunc: ui.Colored(colors.Text)},
							core.Text{Content: attachmentSize(file.Size), Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
							ui.IconButton{TestID: fmt.Sprintf("remove-comment-attachment-%d", index), Icon: lucide.X, Label: "移除附件", Size: 22, IconSize: 12, OnPress: remove},
						},
					})
				}
				return core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6}, Children: children}
			}),
			ui.Button{Text: "添加附件", TestID: "add-comment-attachment", Variant: ui.ButtonGhost, Icon: lucide.Paperclip, OnPress: add},
		},
	}
}

// attachPasted 把粘贴进来的截图与文件接到附件后面，与选文件同一套上限；
// 超限的原因写进 errMessage。粘贴的文字不经过这里，照常进输入框。
func attachPasted(attachments *core.Signal[*[]core.File], errMessage func(string), paste core.PasteEvent) {
	files := pastedFiles(paste)
	if len(files) == 0 {
		return
	}
	next, limit := addCommentAttachments(*attachments.Get(), files)
	if limit != "" {
		errMessage(limit)
		return
	}
	attachments.Set(&next)
}

// pastedFiles 把粘贴事件里的图片与文件读成附件：别的程序里复制的截图带着
// 字节，文件管理器里复制的文件是本地路径。读不出来的跳过。
func pastedFiles(paste core.PasteEvent) []core.File {
	var files []core.File
	for _, pasted := range paste.Files {
		if len(pasted.Data) == 0 {
			continue
		}
		data := pasted.Data
		files = append(files, core.File{
			Name: pastedFileName(pasted.Name, pasted.MIME), MIME: pasted.MIME, Size: int64(len(data)),
			Opener: func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(data)), nil },
		})
	}
	for _, uri := range paste.URIs {
		if file, err := core.FileFromURL(uri); err == nil {
			files = append(files, file)
		}
	}
	return files
}

// pastedImageCount 给每次粘贴的图片编号，同一秒里粘两张名字也不重复。
var pastedImageCount atomic.Int64

// pastedFileName 给没名字的粘贴内容起名：剪贴板里的截图只有图片数据，按
// MIME 补扩展名，名字带上时间。
func pastedFileName(name, mime string) string {
	if name = strings.TrimSpace(name); name != "" {
		return name
	}
	mime = strings.ToLower(strings.TrimSpace(mime))
	extension := ".png"
	switch {
	case strings.Contains(mime, "jpeg"), strings.Contains(mime, "jpg"):
		extension = ".jpg"
	case strings.Contains(mime, "gif"):
		extension = ".gif"
	case strings.Contains(mime, "webp"):
		extension = ".webp"
	case strings.HasPrefix(mime, "image/"):
		extension = "." + strings.TrimPrefix(mime, "image/")
	}
	return fmt.Sprintf("粘贴图片-%s-%d%s", time.Now().Format("0102-150405"), pastedImageCount.Add(1), extension)
}

// addCommentAttachments 把新选的文件接到已有附件后面，同时按数量、单个
// 大小与合计大小检查。超限时返回已有的附件和原因，一个都不加。
func addCommentAttachments(current, picked []core.File) ([]core.File, string) {
	next := append([]core.File(nil), current...)
	var total int64
	for _, file := range next {
		total += file.Size
	}
	for _, file := range picked {
		if len(next) >= domain.MaxCommentAttachments {
			return current, fmt.Sprintf("一条备注最多带 %d 个附件。", domain.MaxCommentAttachments)
		}
		if file.Size > domain.MaxCommentAttachmentBytes {
			return current, fmt.Sprintf("「%s」超过单个附件 %s 的上限。", file.Name, attachmentSize(domain.MaxCommentAttachmentBytes))
		}
		total += file.Size
		if total > domain.MaxCommentUploadBytes {
			return current, fmt.Sprintf("附件合计不能超过 %s。", attachmentSize(domain.MaxCommentUploadBytes))
		}
		next = append(next, file)
	}
	return next, ""
}

// attachmentSize 把字节数写成简短的大小：812 B、356 KB、1.2 MB。
func attachmentSize(size int64) string {
	switch {
	case size >= 1<<20:
		return trimmedFraction(float64(size)/(1<<20)) + " MB"
	case size >= 1<<10:
		return trimmedFraction(float64(size)/(1<<10)) + " KB"
	default:
		return fmt.Sprintf("%d B", size)
	}
}

func trimmedFraction(value float64) string {
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.1f", value), "0"), ".")
}
