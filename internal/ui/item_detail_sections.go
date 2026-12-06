package ui

import (
	"fmt"
	"strings"

	"chandao/zentaotray/internal/domain"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// detailOpeners 是详情里的链接怎么打开：指向别的任务、需求、Bug 的在这边直接
// 打开（换一条事项看详情），其余的交给浏览器。
type detailOpeners struct {
	item    func(domain.ItemType, string, func(domain.Item, string))
	url     func(string)
	toaster *ui.Toaster
}

// recentHistoryLines 是不展开历史也一直看得见的最近记录条数。
const recentHistoryLines = 4

// opensInApp 判断一种对象能不能在这边按编号打开：应用认识的事项类型都行
// （任务、需求、Bug，以及禅道待办、用例、测试单）。
func opensInApp(kind string) bool {
	return domain.ItemType(kind).Known()
}

// openURL 在浏览器里打开一个地址；没配回调时什么也不做。
func (o detailOpeners) openURL(url string) {
	if o.url != nil && url != "" {
		o.url(url)
	}
}

// openLink 打开详情里的一条链接。
func (o detailOpeners) openLink(link domain.DetailLink) {
	switch {
	case link.Kind != "" && link.ID != "" && opensInApp(link.Kind) && o.item != nil:
		o.item(domain.ItemType(link.Kind), link.ID, func(item domain.Item, message string) {
			if message != "" {
				showFeedback(o.toaster, ui.ToastError, "打不开这条记录", message)
				return
			}
			showFeedback(o.toaster, ui.ToastSuccess, "已打开", fmt.Sprintf("%s #%s", itemTypeLabel(item.Type), item.ID))
		})
	case link.URL != "" && o.url != nil:
		o.url(link.URL)
	}
}

// detailStructured 是详情里分好组的内容（22.7 的详情页才有，见 ItemDetail 的
// Sections）：侧栏各页签的字段（基本信息展开，任务的一生、工时信息这些折叠）、
// 指向别的记录的链接（父任务、相关需求、子任务、相关 Bug……），最后是没有
// 记录的相关项。没有分组时返回 nil，界面退回显示 Side 的整段文字。
func detailStructured(cx *core.Scope, current domain.ItemDetail, open detailOpeners) core.Node {
	colors := ui.ColorsOf(cx)
	var fieldGroups, linkGroups []domain.DetailSection
	var empties []string
	for _, section := range current.Sections {
		switch {
		case len(filledFields(section.Fields)) > 0:
			fieldGroups = append(fieldGroups, section)
		case len(section.Links) > 0:
			linkGroups = append(linkGroups, section)
		case section.Counted:
			empties = append(empties, fmt.Sprintf("%s %d", section.Title, section.Count))
		}
	}
	if len(fieldGroups) == 0 && len(linkGroups) == 0 {
		return nil
	}
	var children []core.Node
	for index, section := range fieldGroups {
		children = append(children, detailFieldGroup(cx, section, index, index == 0, open))
	}
	if len(current.Workhours) > 0 {
		children = append(children, detailWorkhourGroup(cx, current.Workhours))
	}
	for index, section := range linkGroups {
		children = append(children, detailLinkGroup(cx, section, index, open))
	}
	if len(empties) > 0 {
		children = append(children, core.Text{Content: "暂无记录：" + strings.Join(empties, " · "), TestID: "detail-empty-groups",
			MaxLines: 3, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Faint)})
	}
	return core.View{TestID: "detail-sections", Style: core.Style{Gap: 8}, Children: children}
}

// filledFields 去掉没填的字段：禅道把空字段也列出来（抄送给、关键词……），
// 一行行「—」没有信息量。
func filledFields(fields []domain.DetailField) []domain.DetailField {
	var filled []domain.DetailField
	for _, field := range fields {
		if strings.TrimSpace(field.Value) != "" {
			filled = append(filled, field)
		}
	}
	return filled
}

// detailFieldGroup 是一页签「标签 → 值」的字段。第一组（基本信息）默认展开，
// 其余折叠，标题旁写出填了几项。
func detailFieldGroup(cx *core.Scope, section domain.DetailSection, index int, expanded bool, open detailOpeners) core.Node {
	colors := ui.ColorsOf(cx)
	fields := filledFields(section.Fields)
	unfold := core.NewSignal(cx, expanded)
	rows := make([]core.Node, 0, len(fields))
	for offset, field := range fields {
		ink := colors.Text
		testID := fmt.Sprintf("detail-field-%d-%d", index, offset)
		var value core.Node = core.Text{Content: field.Value, TestID: testID, Selectable: core.SelectableOn, MaxLines: 3,
			Style: ui.TypeCaption.Merge(core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), FontSize: 12.5, LineHeight: 18}), StyleFunc: ui.Colored(ink)}
		if field.URL != "" {
			// 值本身是链接（所属执行、相关需求）：点了在浏览器里打开。
			ink = colors.Accent
			url := field.URL
			value = core.View{
				TestID: testID, Role: core.RoleButton, Label: "在禅道打开：" + field.Label,
				OnPress: func(core.PressEvent) { open.openURL(url) },
				Style:   core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), FocusVisible: ui.FocusRing(cx, 1)},
				Children: []core.Node{core.Text{Content: field.Value, Selectable: core.SelectableOn, MaxLines: 3,
					Style: ui.TypeCaption.Merge(core.Style{FontSize: 12.5, LineHeight: 18}), StyleFunc: ui.Colored(ink)}},
			}
		}
		rows = append(rows, core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: 8}, Children: []core.Node{
			core.Text{Content: field.Label, MaxLines: 2, Style: ui.TypeCaption.Merge(core.Style{Width: core.Pt(64), FlexShrink: 0}), StyleFunc: ui.Colored(colors.Muted)},
			value,
		}})
	}
	return core.View{
		TestID: fmt.Sprintf("detail-fields-%d", index),
		Style:  core.Style{Padding: core.All(10)},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Inset(), CornerRadius: 8}
		},
		Children: []core.Node{detailFold(cx, fmt.Sprintf("detail-fields-toggle-%d", index), section.Title, fmt.Sprintf("%d 项", len(fields)), unfold,
			core.View{Style: core.Style{Gap: 6}, Children: rows})},
	}
}

// detailFold 是一块可折叠的内容：标题行（箭头、标题、条数）按下展开或收起。
func detailFold(cx *core.Scope, testID, title, note string, open *core.Signal[bool], content core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	header := []core.Node{ui.IconOf(func() *core.SVG {
		if open.Get() {
			return lucide.ChevronDown()
		}
		return lucide.ChevronRight()
	}, 12, colors.Muted), core.Text{Content: title, Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Muted)}}
	if note != "" {
		header = append(header, core.Text{Content: note, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Faint)})
	}
	return core.View{TestID: testID + "-group", Style: core.Style{Gap: 6}, Children: []core.Node{
		core.View{
			TestID: testID, Role: core.RoleButton, Label: title, Selected: open.Get,
			OnPress: func(core.PressEvent) { open.Set(!open.Get()) },
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, AlignSelf: core.AlignStart, Gap: 4,
				Padding: core.Edges{Top: 4, Right: 8, Bottom: 4, Left: 2}, CornerRadius: ui.RadiusControl, FocusVisible: ui.FocusRing(cx, 2)},
			Children: header,
		},
		core.Show{When: open.Get, Then: func(*core.Scope) core.Node { return content }},
	}}
}

// detailWorkhourGroup 是工时明细：每条登记的时间、登记人、耗时与工作内容，
// 新的在上。禅道页面只带最近的操作记录，条数可能不全。
func detailWorkhourGroup(cx *core.Scope, entries []domain.WorkhourEntry) core.Node {
	colors := ui.ColorsOf(cx)
	rows := make([]core.Node, 0, len(entries))
	for index := len(entries) - 1; index >= 0; index-- {
		entry := entries[index]
		row := []core.Node{core.Text{Content: entry.Date, MaxLines: 1, TestID: fmt.Sprintf("detail-workhour-%d", len(entries)-1-index),
			Style: ui.TypeCaption.Merge(core.Style{FontFamily: Mono, FlexShrink: 0}), StyleFunc: ui.Colored(colors.Muted)}}
		if entry.Account != "" {
			row = append(row, core.Text{Content: entry.Account, MaxLines: 1, Style: ui.TypeCaption.Merge(core.Style{FlexShrink: 0}), StyleFunc: ui.Colored(colors.Text)})
		}
		if entry.Hours != "" {
			row = append(row, core.Text{Content: entry.Hours + " h", MaxLines: 1, Style: ui.TypeCaption.Merge(core.Style{FontFamily: Mono, FlexShrink: 0}), StyleFunc: ui.Colored(colors.Accent)})
		}
		if entry.Work != "" {
			row = append(row, core.Text{Content: entry.Work, MaxLines: 2, Selectable: core.SelectableOn,
				Style: ui.TypeCaption.Merge(core.Style{FlexShrink: 1, MinWidth: core.Pt(0)}), StyleFunc: ui.Colored(colors.Text)})
		}
		rows = append(rows, core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, Wrap: core.Wrap, ColumnGap: 8, RowGap: 2}, Children: row})
	}
	return detailFold(cx, "detail-workhours", "工时明细", fmt.Sprintf("%d 条", len(entries)), core.NewSignal(cx, false),
		core.View{Style: core.Style{Gap: 6}, Children: rows})
}

// detailLinkGroup 是一组指向别的记录的链接（父任务、相关研发需求、子任务、
// 相关 Bug……）：每行「#编号 标题 状态」，任务、需求、Bug 点了在这边打开。
func detailLinkGroup(cx *core.Scope, section domain.DetailSection, index int, open detailOpeners) core.Node {
	colors := ui.ColorsOf(cx)
	title := section.Title
	if section.Counted && section.Count != len(section.Links) {
		title = fmt.Sprintf("%s · %d 条", title, section.Count)
	}
	rows := make([]core.Node, 0, len(section.Links)+1)
	rows = append(rows, core.Text{Content: title, Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Muted)})
	for offset, link := range section.Links {
		link := link
		row := []core.Node{ui.Icon(lucide.ArrowUpRight, 12, colors.Accent)}
		if link.ID != "" {
			row = append(row, core.Text{Content: "#" + link.ID, MaxLines: 1, Style: ui.TypeCaption.Merge(core.Style{FontFamily: Mono, FlexShrink: 0}), StyleFunc: ui.Colored(colors.Muted)})
		}
		row = append(row, core.Text{Content: link.Label, MaxLines: 1, Style: ui.TypeBody.Merge(core.Style{FontSize: 12.5, FlexShrink: 1, MinWidth: core.Pt(0)}), StyleFunc: ui.Colored(colors.Accent)})
		if link.Meta != "" {
			row = append(row, core.Text{Content: link.Meta, MaxLines: 1, Style: ui.TypeCaption.Merge(core.Style{FlexShrink: 0}), StyleFunc: ui.Colored(colors.Muted)})
		}
		rows = append(rows, core.View{
			TestID: fmt.Sprintf("detail-link-%d-%d", index, offset), Role: core.RoleButton, Label: "打开：" + link.Label,
			OnPress: func(core.PressEvent) { open.openLink(link) },
			Style:   core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, MinWidth: core.Pt(0), Padding: core.Edges{Top: 3, Bottom: 3, Left: 6, Right: 6}, CornerRadius: 6, FocusVisible: ui.FocusRing(cx, 1)},
			StyleFunc: func() core.Style {
				return core.Style{Hover: &core.Style{Background: colors.Hover()}}
			},
			Children: row,
		})
	}
	return core.View{TestID: fmt.Sprintf("detail-links-%d", index), Style: core.Style{Gap: 2}, Children: rows}
}

// detailAttachmentGroup 是事项的附件：文件名与大小，图片带缩略图；点了在
// 浏览器里下载。
func detailAttachmentGroup(cx *core.Scope, attachments []domain.DetailAttachment, open detailOpeners, loadImage func(string, func([]byte, string))) core.Node {
	colors := ui.ColorsOf(cx)
	rows := make([]core.Node, 0, len(attachments)+1)
	rows = append(rows, core.Text{Content: fmt.Sprintf("附件 · %d 个", len(attachments)), Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Muted)})
	for index, attachment := range attachments {
		attachment := attachment
		leading := []core.Node{ui.Icon(lucide.FileText, 13, colors.Muted)}
		if isImageName(attachment.Name) && loadImage != nil {
			leading = []core.Node{detailAttachmentThumb(cx, attachment.URL, loadImage)}
		}
		name := core.Text{Content: attachment.Name, MaxLines: 2, Selectable: core.SelectableOn,
			Style: ui.TypeBody.Merge(core.Style{FontSize: 12.5, FlexShrink: 1, MinWidth: core.Pt(0)}), StyleFunc: ui.Colored(colors.Text)}
		row := core.View{
			TestID: fmt.Sprintf("detail-attachment-%d", index), Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, MinWidth: core.Pt(0)},
			Children: []core.Node{
				core.View{Style: core.Style{Width: core.Pt(16), FlexShrink: 0, AlignItems: core.AlignCenter}, Children: leading},
				name,
				core.Text{Content: attachment.Size, MaxLines: 1, Style: ui.TypeCaption.Merge(core.Style{FlexShrink: 0}), StyleFunc: ui.Colored(colors.Faint)},
			},
		}
		if attachment.URL != "" && open.url != nil {
			url := attachment.URL
			row.OnPress = func(core.PressEvent) { open.openURL(url) }
			row.Role = core.RoleButton
			row.Label = "下载附件：" + attachment.Name
			row.Style.Cursor = core.CursorPointer
		}
		rows = append(rows, row)
	}
	return core.View{TestID: "detail-attachments", Style: core.Style{Gap: 3}, Children: rows}
}

// detailAttachmentThumb 是图片附件的缩略图：用应用的会话取图，取不到时显示
// 文件图标。
func detailAttachmentThumb(cx *core.Scope, url string, loadImage func(string, func([]byte, string))) core.Node {
	colors := ui.ColorsOf(cx)
	source := core.NewSignal(cx, &core.ImageSource{})
	loadImage(url, func(data []byte, message string) {
		if message == "" {
			source.Set(&core.ImageSource{Data: data})
		}
	})
	return core.Dynamic(func(*core.Scope) core.Node {
		current := source.Get()
		if current == nil || len(current.Data) == 0 {
			return ui.Icon(lucide.FileText, 13, colors.Muted)
		}
		return core.Image{Source: *current, ResizeMode: core.Cover, Label: "图片附件",
			Style: core.Style{Width: core.Pt(32), Height: core.Pt(32), CornerRadius: 6, BorderWidth: 1, BorderColor: colors.Border()}}
	})
}

// isImageName 按扩展名判断是不是图片文件。
func isImageName(name string) bool {
	switch strings.ToLower(fileExt(name)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp":
		return true
	}
	return false
}

// fileExt 是文件名的扩展名（带点）；没有时为空。
func fileExt(name string) string {
	if dot := strings.LastIndexByte(name, '.'); dot >= 0 {
		return name[dot:]
	}
	return ""
}

// detailHistoryGroup 是历史记录：最近几条一直看得见（写完备注马上能对上），
// 更早的折叠起来。禅道页面只带最近的记录，所以不说是全部。
func detailHistoryGroup(cx *core.Scope, history []string) core.Node {
	colors := ui.ColorsOf(cx)
	// 页面给的顺序是从旧到新，这边新的在上。index 是按新到旧数出来的序号，
	// 测试按它找某一条。
	recentStart := max(0, len(history)-recentHistoryLines)
	var children []core.Node
	for index := len(history) - 1; index >= recentStart; index-- {
		children = append(children, historyLine(len(history)-1-index, history[index], colors.Text))
	}
	if recentStart > 0 {
		older := make([]core.Node, 0, recentStart)
		for index := recentStart - 1; index >= 0; index-- {
			older = append(older, historyLine(len(history)-1-index, history[index], colors.Muted))
		}
		children = append(children, detailFold(cx, "detail-history", "更早的记录", fmt.Sprintf("%d 条", recentStart),
			core.NewSignal(cx, false), core.View{Style: core.Style{Gap: 8}, Children: older}))
	}
	return core.View{TestID: "detail-history-group", Style: core.Style{Gap: 6}, Children: append([]core.Node{
		core.Text{Content: fmt.Sprintf("历史记录 · 最近 %d 条", len(history)), Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Muted)},
	}, children...)}
}

func historyLine(index int, text string, ink func() core.Color) core.Node {
	return core.Text{Content: text, TestID: fmt.Sprintf("detail-history-%d", index), Selectable: core.SelectableOn,
		Style: ui.TypeCaption.Merge(core.Style{FontSize: 12, LineHeight: 18}), StyleFunc: ui.Colored(ink)}
}
