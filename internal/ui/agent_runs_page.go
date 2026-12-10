package ui

import (
	"fmt"
	"math"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// agentRunsPage 是「智能体」页：最近的桌面智能体调度记录。左边是运行列表，
// 点一行，右边显示事件时间线、回报全文与建议的禅道操作；回报可以从剪贴板
// 导入，也能写回禅道备注。内边距与背景由右侧内容区提供。
type agentRunsPage struct {
	props       WorkbenchProps
	toaster     *ui.Toaster
	onFocusItem func(itemKey string)
}

func (p agentRunsPage) Render(cx *core.Scope) core.Node {
	return agentRunsBody(cx, func() []AgentRunView { return p.props.data().AgentRuns }, func() bool { return p.props.data().ReadOnly },
		p.props.OnImportAgentResult, p.props.OnWriteBackComment, p.props.OnAgentRunDetail, p.onFocusItem, p.toaster)
}

// agentRunsBody 是「智能体」页的正文。runs 来自工作台数据，轮询更新时跟着
// 变；选中的那一行与它的详情是页内状态。写回禅道备注是写操作，只读模式
// （readOnly）下不可用。
func agentRunsBody(cx *core.Scope, runs func() []AgentRunView, readOnly func() bool,
	onImport func(done func(message string)), onWriteBack func(done func(message string)),
	onDetail func(dir string, done func(detail AgentRunDetailView, errMessage string)),
	onFocusItem func(itemKey string), toaster *ui.Toaster) core.Node {
	useWorkbenchTheme(cx)
	colors := ui.ColorsOf(cx)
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
			// 离开这一页之后才读到的结果不再写回来。
			if cx.Disposed() {
				return
			}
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
			"done": "已收到回报（待验证）", "timeout": "超时", "abandoned": "已放弃",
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
							// 回到指派列表去看这个事项，由工作台切页。
							onFocusItem(view.ItemType + ":" + view.ItemID)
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

	// 列表栏约占内容区的四成，夹在 250 到 420 之间；其余宽度留给详情。
	listWidth := func() core.Points {
		window := cx.Env().Window().Width
		avail := window - sidebarWidth - 40
		if window < sidebarWindowWidth {
			avail = window - 24
		}
		return core.Points(math.Round(min(max(250, float64(avail)*0.42), 420)))
	}
	// 右栏无论是提示还是详情都铺同一张卡，选中前后版式不跳。
	paneChrome := func() core.Style {
		return core.Style{Background: colors.Surface(), BorderWidth: 1, BorderColor: colors.Border(), CornerRadius: 12}
	}

	return core.View{
		TestID: "agent-runs",
		Style:  core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0), Gap: 14},
		Children: []core.Node{
			pageHeader(cx, "智能体任务", func() string {
				return fmt.Sprintf("最近的桌面智能体调度记录，共 %d 条；点一条查看时间线与回报全文", len(runs()))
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
				ui.Button{
					Text: "写回禅道备注", TestID: "writeback-agent-comment", Variant: ui.ButtonPrimary, Icon: lucide.MessageSquarePlus,
					Disabled: func() bool { return onWriteBack == nil || readOnly() },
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
			),
			// 这个 Dynamic 只认运行记录。选中行与详情各在自己的作用域里。
			core.Dynamic(func(cx *core.Scope) core.Node {
				list := runs()
				if len(list) == 0 {
					return core.View{TestID: "agent-runs-empty", Style: ui.FillRest.Merge(core.Style{Gap: 10, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}), Children: []core.Node{
						illustration("agent-empty-art", agentConsole, 144, 84),
						core.Text{Content: "还没有智能体调度记录；在事项详情里点「交给桌面智能体」开始", Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)},
					}}
				}
				rows := make([]core.Node, 0, len(list))
				for index, view := range list {
					rows = append(rows, row(index, view))
				}
				return core.View{
					TestID: "agent-runs-split",
					Style:  core.Style{Direction: core.Row, FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0), Gap: 12},
					Children: []core.Node{
						core.View{
							TestID: "agent-run-list",
							Style:  core.Style{FlexShrink: 0, MinHeight: core.Pt(0)},
							StyleFunc: func() core.Style {
								return core.Style{Width: core.Pt(listWidth())}
							},
							Children: []core.Node{ui.ScrollView{Style: ui.FillRest, ContentStyle: core.Style{Gap: 8, Padding: core.Edges{Right: 4}}, Children: rows}},
						},
						core.Dynamic(func(cx *core.Scope) core.Node {
							if selected.Get() < 0 {
								return core.View{TestID: "agent-run-detail-empty", Style: ui.FillRest.Merge(core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}), StyleFunc: paneChrome, Children: []core.Node{
									core.Text{Content: "点左侧任意一条，查看时间线与回报全文。", Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)},
								}}
							}
							return core.View{
								TestID: "agent-run-detail", Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), Padding: core.All(14)}, StyleFunc: paneChrome,
								Children: []core.Node{ui.ScrollView{Style: ui.FillRest, Children: []core.Node{detailBody()}}},
							}
						}),
					},
				}
			}),
		},
	}
}
