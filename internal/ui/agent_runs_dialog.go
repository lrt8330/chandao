package ui

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// agentRunsDialog 智能体任务记录：最近的调度运行、状态与完成程度；
// 点行查看事件时间线与回报全文；支持剪贴板导入与写回禅道备注。
func agentRunsDialog(cx *core.Scope, runs func() []AgentRunView, open *core.Signal[bool],
	onImport func(done func(message string)), onWriteBack func(done func(message string)),
	onDetail func(dir string, done func(detail AgentRunDetailView, errMessage string)),
	onFocusItem func(itemKey string), toaster *ui.Toaster) core.Node {
	colors := ui.ColorsOf(cx)
	close := func() { open.Set(false) }
	type detailState struct {
		dir     string
		loading bool
		view    AgentRunDetailView
		errText string
	}
	selected := core.NewSignal(cx, -1)
	detail := core.NewSignalFunc(cx, detailState{}, nil)

	loadDetail := func(view AgentRunView) {
		if onDetail == nil || view.Dir == "" {
			return
		}
		dir := view.Dir
		detail.Set(detailState{dir: dir, loading: true})
		onDetail(dir, func(d AgentRunDetailView, errMessage string) {
			current := detail.Get()
			if current.dir != dir {
				return
			}
			if errMessage != "" {
				detail.Set(detailState{dir: dir, errText: errMessage})
				return
			}
			detail.Set(detailState{dir: dir, view: d})
		})
	}

	statusLabel := func(view AgentRunView) string {
		label := map[string]string{
			"launched": "已调起", "injected": "已注入", "degraded": "手动粘贴",
			"done": "已完成", "timeout": "超时", "abandoned": "已放弃",
		}[view.Status]
		if label == "" {
			label = view.Status
		}
		return label
	}
	row := func(index int, view AgentRunView) core.Node {
		ink := ui.Colored(colors.Text)
		if view.Status == "timeout" || view.Status == "abandoned" || view.Status == "degraded" {
			ink = ui.Colored(colors.Warn)
		}
		head := fmt.Sprintf("%s · %s", statusLabel(view), view.ItemKey)
		if view.Completion != "" && view.Completion != "未知" {
			head += " · " + view.Completion
		}
		when := view.StartedAt.Local().Format("01-02 15:04")
		return core.View{
			TestID: "agent-run-" + view.StartedAt.Local().Format("0102150405"),
			Role:   core.RoleButton,
			Style:  core.Style{Gap: 4, Padding: core.Symmetric(8, 10), CornerRadius: ui.RadiusControl, MinWidth: core.Pt(0), Cursor: core.CursorPointer, Hover: &core.Style{BorderColor: ui.ColorsOf(cx).Accent()}},
			StyleFunc: func() core.Style {
				style := core.Style{Background: colors.Inset(), BorderWidth: 1, BorderColor: colors.Border()}
				if selected.Get() == index {
					style.BorderColor = colors.Accent()
				}
				return style
			},
			OnPress: func(core.PressEvent) {
				selected.Set(index)
				loadDetail(view)
			},
			Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, MinWidth: core.Pt(0)}, Children: []core.Node{
					core.Text{Content: head, MaxLines: 1, Style: ui.TypeLabel.Merge(core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}), StyleFunc: ink},
					core.Text{Content: when, Style: ui.TypeCaption.Merge(core.Style{FontFamily: Mono}), StyleFunc: ui.Colored(colors.Muted)},
				}},
				core.Text{Content: strings.TrimSpace(view.Message), MaxLines: 3, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
			},
		}
	}

	detailBody := func() core.Node {
		state := detail.Get()
		if state.loading {
			return core.Text{Content: "读取中…", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)}
		}
		if state.errText != "" {
			return core.Text{Content: state.errText, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Danger)}
		}
		view := state.view
		children := []core.Node{}
		if view.Suggest != "" {
			children = append(children, core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Wrap: core.Wrap}, Children: []core.Node{
				core.Text{Content: "建议的禅道操作：" + view.Suggest, MaxLines: 2, Style: ui.TypeLabel.Merge(core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}), StyleFunc: ui.Colored(colors.Text)},
				ui.Button{
					Text: "打开事项确认执行", TestID: "focus-agent-item", Variant: ui.ButtonOutline,
					Disabled: func() bool { return onFocusItem == nil || view.ItemType == "" || view.ItemID == "" },
					OnPress: func() {
						if onFocusItem != nil && view.ItemType != "" && view.ItemID != "" {
							onFocusItem(view.ItemType + ":" + view.ItemID)
							close()
						}
					},
				},
			}})
		}
		if len(view.Events) > 0 {
			eventLines := make([]string, 0, len(view.Events))
			for _, event := range view.Events {
				eventLines = append(eventLines, fmt.Sprintf("%s %s · %s", event.Time.Local().Format("15:04:05"), event.Type, strings.TrimSpace(event.Message)))
			}
			children = append(children, core.Text{
				Content: "时间线\n" + strings.Join(eventLines, "\n"),
				Style:   ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted),
			})
		}
		if view.Result != "" {
			children = append(children, core.Text{
				Content: "回报全文\n" + view.Result,
				Style:   ui.TypeCaption, StyleFunc: ui.Colored(colors.Text),
			})
		}
		if len(children) == 0 {
			return core.Text{Content: "该记录还没有回报内容。", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)}
		}
		return core.View{Style: core.Style{Gap: 10}, Children: children}
	}

	return ui.Dialog{
		TestID: "agent-runs", Title: "智能体任务",
		Description: "最近的桌面智能体调度记录；点行查看时间线与回报全文。",
		Open:        open.Get,
		OnOpenChange: func(shown bool, _ base.Reason) {
			if !shown {
				close()
			}
		},
		Style: dialogChrome(cx),
		Children: []core.Node{
			ui.ScrollView{
				Style:        ui.FillRest,
				ContentStyle: core.Style{Gap: 8, Padding: core.Edges{Right: 4}},
				Children: []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
					list := runs()
					if len(list) == 0 {
						return core.View{TestID: "agent-runs-empty", Style: core.Style{Padding: core.All(24), Gap: 10, AlignItems: core.AlignCenter}, Children: []core.Node{
							illustration("agent-empty-art", agentConsole, 144, 84),
							core.Text{Content: "还没有智能体调度记录；在事项详情里点「交给桌面智能体」开始", Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)},
						}}
					}
					rows := make([]core.Node, 0, len(list))
					for index, view := range list {
						rows = append(rows, row(index, view))
					}
					rows = append(rows, core.Dynamic(func(cx *core.Scope) core.Node {
						if selected.Get() < 0 {
							return core.Text{Content: "点任意一条查看时间线与回报全文。", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)}
						}
						return core.View{TestID: "agent-run-detail", Style: core.Style{Gap: 10, Padding: core.All(10), CornerRadius: ui.RadiusControl},
							StyleFunc: func() core.Style {
								return core.Style{Background: colors.Surface(), BorderWidth: 1, BorderColor: colors.Border()}
							},
							Children: []core.Node{detailBody()}}
					}))
					return core.View{Style: core.Style{Gap: 8}, Children: rows}
				})},
			},
		},
		Footer: []core.Node{
			ui.Button{
				Text: "写回禅道备注", TestID: "writeback-agent-comment", Variant: ui.ButtonPrimary, Icon: lucide.MessageSquarePlus,
				Disabled: func() bool { return onWriteBack == nil },
				OnPress: func() {
					if onWriteBack == nil {
						return
					}
					onWriteBack(func(message string) {
						if message == "" {
							showFeedback(toaster, ui.ToastSuccess, "写回成功", "回报已作为评论写入禅道事项")
							return
						}
						showFeedback(toaster, ui.ToastInfo, "写回禅道", message)
					})
				},
			},
			ui.Button{
				Text: "从剪贴板导入结果", TestID: "import-agent-result", Variant: ui.ButtonOutline, Icon: lucide.ClipboardPaste,
				Disabled: func() bool { return onImport == nil },
				OnPress: func() {
					if onImport == nil {
						return
					}
					onImport(func(message string) {
						if message == "" {
							showFeedback(toaster, ui.ToastSuccess, "导入成功", "回报已记入运行结果")
							return
						}
						showFeedback(toaster, ui.ToastInfo, "导入剪贴板", message)
					})
				},
			},
			ui.Button{Text: "关闭", TestID: "close-agent-runs", Variant: ui.ButtonSecondary, OnPress: close},
		},
	}
}
