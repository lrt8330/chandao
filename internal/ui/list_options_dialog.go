package ui

import (
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// listOptionsDialog 是列表工具栏上「筛选」的对话框：已延期、优先级、截止日期
// 三个条件，加上排序。对话框里改的是一份草稿，点「完成」才生效；直接关掉
// 就放弃。
func listOptionsDialog(cx *core.Scope, browse *localBrowse) core.Node {
	colors := ui.ColorsOf(cx)
	draft := core.NewSignal(cx, listOptions{})
	// 每次打开都按当前生效的条件重置草稿：上次关掉前改过的不再留着。
	cx.Effect(func() {
		if browse.optionsOpen.Get() {
			draft.Set(browse.options.Get())
		}
	})
	return ui.Dialog{
		TestID: "list-options", Title: "筛选与排序",
		Description: "条件对整份指派记录生效：按页取数时，会先把全部未完成记录读齐再筛。",
		Open:        browse.optionsOpen.Get,
		OnOpenChange: func(shown bool, _ base.Reason) {
			if !shown {
				browse.optionsOpen.Set(false)
			}
		},
		Style: dialogChrome(cx),
		Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				current := draft.Get()
				set := func(change func(*listOptions)) func() {
					return func() {
						draft.Update(func(next listOptions) listOptions {
							change(&next)
							return next
						})
					}
				}
				row := func(label string, options ...core.Node) core.Node {
					return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, ColumnGap: 6, RowGap: 6}, Children: append([]core.Node{
						core.Text{Content: label, Style: ui.TypeLabel.Merge(core.Style{Width: core.Pt(56), FlexShrink: 0}), StyleFunc: ui.Colored(colors.Muted)},
					}, options...)}
				}
				priorities := []core.Node{
					core.Text{Content: "优先级", Style: ui.TypeLabel.Merge(core.Style{Width: core.Pt(56), FlexShrink: 0}), StyleFunc: ui.Colored(colors.Muted)},
				}
				for pri := 1; pri <= 4; pri++ {
					value := pri
					priorities = append(priorities, choiceChip(cx, "option-pri-"+strconv.Itoa(value), "P"+strconv.Itoa(value),
						func() bool { return current.hasPriority(value) }, set(func(next *listOptions) { *next = next.togglePriority(value) })))
				}
				return core.View{TestID: "list-options-body", Style: core.Style{Gap: 12}, Children: []core.Node{
					settingsGroup(cx, []core.Node{
						row("已延期", choiceChip(cx, "option-overdue", "只看已延期", func() bool { return current.overdue },
							set(func(next *listOptions) { next.overdue = !next.overdue }))),
						core.Text{Content: "与禅道地盘「已延期」同一口径：截止日期已过、还没做完的任务和 Bug。", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
					}),
					settingsGroup(cx, []core.Node{
						core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, ColumnGap: 6, RowGap: 6}, Children: priorities},
						core.Text{Content: "可以多选；不选就是全部优先级。", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
					}),
					settingsGroup(cx, []core.Node{
						row("截止日期",
							choiceChip(cx, "option-deadline-any", "不限", func() bool { return current.deadline == deadlineAny },
								set(func(next *listOptions) { next.deadline = deadlineAny })),
							choiceChip(cx, "option-deadline-week", "一周内到期", func() bool { return current.deadline == deadlineWeek },
								set(func(next *listOptions) { next.deadline = deadlineWeek })),
							choiceChip(cx, "option-deadline-set", "有截止日期", func() bool { return current.deadline == deadlineSet },
								set(func(next *listOptions) { next.deadline = deadlineSet })),
							choiceChip(cx, "option-deadline-unset", "没填截止日期", func() bool { return current.deadline == deadlineUnset },
								set(func(next *listOptions) { next.deadline = deadlineUnset })),
						),
					}),
					settingsGroup(cx, []core.Node{
						row("排序",
							choiceChip(cx, "option-sort-default", "默认", func() bool { return current.sort == sortDefault },
								set(func(next *listOptions) { next.sort = sortDefault })),
							choiceChip(cx, "option-sort-priority", "优先级", func() bool { return current.sort == sortPriority },
								set(func(next *listOptions) { next.sort = sortPriority })),
							choiceChip(cx, "option-sort-deadline", "截止日期", func() bool { return current.sort == sortDeadline },
								set(func(next *listOptions) { next.sort = sortDeadline })),
							choiceChip(cx, "option-sort-updated", "更新时间", func() bool { return current.sort == sortUpdated },
								set(func(next *listOptions) { next.sort = sortUpdated })),
						),
						core.Text{Content: "默认顺序与禅道一致（Bug、需求、任务，各自按编号倒序）；其余把三类放在一起排，最要紧的在前。", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
					}),
				}}
			}),
		},
		Footer: []core.Node{
			ui.Button{Text: "恢复默认", TestID: "reset-list-options", Variant: ui.ButtonGhost, OnPress: func() { draft.Set(listOptions{}) }},
			ui.Button{Text: "完成", TestID: "apply-list-options", Variant: ui.ButtonPrimary, OnPress: func() {
				browse.options.Set(draft.Get())
				browse.optionsOpen.Set(false)
			}},
		},
	}
}

// listOptionsChip 是工具栏上的「筛选」胶囊：有筛选条件时铺满强调色并写出
// 条数；排序不是默认时在后面带一句排序。按下打开筛选与排序的对话框。
func listOptionsChip(cx *core.Scope, m *workbenchModel) core.Node {
	colors := ui.ColorsOf(cx)
	current := m.browse.options.Get()
	style := chipStyle(cx)
	text := colors.Text
	label := "筛选"
	if current.filtered() {
		label = "筛选 · " + strconv.Itoa(current.filterCount())
		style.Background, style.BorderColor, style.Hover = colors.AccentFill(), colors.AccentFill(), &core.Style{Background: cx.Palette().AccentHover}
		text = colors.OnAccent
	}
	children := []core.Node{ui.Icon(lucide.ListFilter, 13, text), core.Text{Content: label, MaxLines: 1, Style: core.Style{FontSize: 12}, StyleFunc: ui.Colored(text)}}
	if by := current.sort; by != sortDefault {
		children = append(children, core.Text{Content: by.Label(), TestID: "list-sort-label", MaxLines: 1, Style: core.Style{FontSize: 12}, StyleFunc: ui.Colored(text)})
	}
	return core.View{
		TestID: "list-filters", Role: core.RoleButton,
		Label:    "筛选与排序" + optionsSummary(current),
		Selected: func() bool { return current.filtered() },
		OnPress:  func(core.PressEvent) { m.browse.optionsOpen.Set(true) },
		Style:    style,
		Children: children,
	}
}

func optionsSummary(options listOptions) string {
	if parts := options.describe(); len(parts) > 0 {
		return "：" + strings.Join(parts, "、")
	}
	return "（未设置条件）"
}
