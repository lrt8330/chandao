package ui

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// cliFlowDetailState 是「命令与输出」面板的状态。
type cliFlowDetailState struct {
	key     string
	loading bool
	view    CLIFlowDetailView
	errText string
}

// cliFlowsPage 是「CLI 流程」页：CLI 自动处理的记录。内边距与背景由右侧
// 内容区提供。
type cliFlowsPage struct{ props WorkbenchProps }

func (p cliFlowsPage) Render(cx *core.Scope) core.Node {
	return cliFlowsBody(cx, func() []CLIFlowView { return p.props.data().CLIFlows }, func() bool { return p.props.data().ReadOnly },
		p.props.OnApproveCLIFlow, p.props.OnRejectCLIFlow, p.props.OnRetryCLIFlow, p.props.OnCLIFlowDetail)
}

// cliFlowsBody 展示 CLI 自动处理的记录：分诊结论、待审方案、执行结果与
// 审核意见，待审方案可以在这里直接批准或驳回；失败记录可以重试，任意记录
// 都能展开查看每步的真实命令与输出。批准与重试会接着跑流程并写回禅道，
// 只读模式（readOnly）下不给这两个入口。
func cliFlowsBody(cx *core.Scope, flows func() []CLIFlowView, readOnly func() bool, onApprove, onReject, onRetry func(string), onDetail func(string, func(CLIFlowDetailView, string))) core.Node {
	useWorkbenchTheme(cx)
	colors := ui.ColorsOf(cx)
	selected := core.NewSignal(cx, "")
	detail := core.NewSignalFunc(cx, cliFlowDetailState{}, nil)
	loadDetail := func(key string) {
		if onDetail == nil {
			return
		}
		detail.Set(cliFlowDetailState{key: key, loading: true})
		onDetail(key, func(view CLIFlowDetailView, errText string) {
			// 离开这一页之后才读到的结果不再写回来。
			if cx.Disposed() {
				return
			}
			current := detail.Get()
			if current.key != key {
				return
			}
			if errText != "" {
				detail.Set(cliFlowDetailState{key: key, errText: errText})
				return
			}
			detail.Set(cliFlowDetailState{key: key, view: view})
		})
	}
	toggleDetail := func(key string) {
		if selected.Get() == key {
			selected.Set("")
			detail.Set(cliFlowDetailState{})
			return
		}
		selected.Set(key)
		loadDetail(key)
	}
	summary := func() string {
		list := flows()
		pending := 0
		for _, flow := range list {
			if flow.AwaitingApproval() {
				pending++
			}
		}
		if readOnly() {
			return fmt.Sprintf("共 %d 条记录；禅道是只读模式，不批准、不重试", len(list))
		}
		if pending > 0 {
			return fmt.Sprintf("共 %d 条记录，%d 条方案待批准", len(list), pending)
		}
		return fmt.Sprintf("共 %d 条记录", len(list))
	}
	return core.View{
		TestID: "cli-flows",
		Style:  core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0), Gap: 14},
		Children: []core.Node{
			pageHeader(cx, "CLI 自动处理", func() string { return "自动处理的记录；" + summary() }),
			// 这个 Dynamic 只认记录。展开的那一条与它的详情各在自己的作用域里。
			core.Dynamic(func(cx *core.Scope) core.Node {
				list := flows()
				if len(list) == 0 {
					return core.View{TestID: "cli-flows-empty", Style: ui.FillRest.Merge(core.Style{Padding: core.All(24), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}), Children: []core.Node{
						core.Text{Content: "还没有自动处理记录。在设置里启用 CLI 自动处理后，分诊结果与方案会出现在这里。",
							Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)},
					}}
				}
				rows := make([]core.Node, 0, len(list))
				for _, flow := range list {
					rows = append(rows, cliFlowRow(cx, flow, readOnly, onApprove, onReject, onRetry, toggleDetail))
					if selected.Get() == flow.ItemKey {
						rows = append(rows, cliFlowDetailPanel(cx, detail))
					}
				}
				return ui.ScrollView{Style: ui.FillRest, ContentStyle: core.Style{Gap: 10, Padding: core.Edges{Right: 4}}, Children: []core.Node{
					core.View{Style: core.Style{Gap: 10}, Children: rows},
				}}
			}),
		},
	}
}

func cliFlowRow(cx *core.Scope, flow CLIFlowView, readOnly func() bool, onApprove, onReject, onRetry, onDetail func(string)) core.Node {
	colors := ui.ColorsOf(cx)
	details := []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Wrap: core.Wrap}, Children: []core.Node{
			core.Text{Content: flow.Title, MaxLines: 1, Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Text)},
			core.Text{Content: flow.StageLabel, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Accent)},
		}},
		core.Text{Content: flow.Project + " · " + flow.ItemKey, MaxLines: 1, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
	}
	if flow.Complexity != "" {
		details = append(details, core.Text{Content: "分诊：" + flow.Complexity, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)})
	}
	if plan := strings.TrimSpace(flow.Plan); plan != "" {
		details = append(details, core.Text{TestID: "cli-plan-" + flow.ItemKey, Content: "方案：" + plan, MaxLines: 6,
			Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Text)})
	}
	if review := strings.TrimSpace(flow.Review); review != "" {
		details = append(details, core.Text{Content: "审核：" + review, MaxLines: 3, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)})
	}
	if message := strings.TrimSpace(flow.Error); message != "" {
		details = append(details, core.Text{Content: message, MaxLines: 3, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Warn)})
	}
	actions := make([]core.Node, 0, 3)
	key := flow.ItemKey
	// 批准与重试都会接着跑流程并写回禅道：只读模式下不给入口。驳回只改本地
	// 记录，照常可用。
	if flow.AwaitingApproval() && onApprove != nil && onReject != nil {
		if !readOnly() {
			actions = append(actions,
				ui.Button{Text: "批准并执行", TestID: "approve-" + key, Variant: ui.ButtonOutline, OnPress: func() { onApprove(key) }},
			)
		}
		actions = append(actions,
			ui.Button{Text: "驳回", TestID: "reject-" + key, Variant: ui.ButtonGhost, OnPress: func() { onReject(key) }},
		)
	}
	if flow.Stage == "failed" && onRetry != nil && !readOnly() {
		actions = append(actions,
			ui.Button{Text: "重试", TestID: "retry-" + key, Variant: ui.ButtonOutline, OnPress: func() { onRetry(key) }},
		)
	}
	if onDetail != nil {
		actions = append(actions,
			ui.Button{Text: "命令与输出", TestID: "detail-" + key, Variant: ui.ButtonGhost, OnPress: func() { onDetail(key) }},
		)
	}
	if len(actions) > 0 {
		details = append(details, core.View{Style: core.Style{Direction: core.Row, Gap: 8, Wrap: core.Wrap}, Children: actions})
	}
	return core.View{
		Style: core.Style{Gap: 6, Padding: core.All(12), CornerRadius: 12, Background: colors.Surface(),
			BorderWidth: 1, BorderColor: core.RGB(borderLine)},
		Children: details,
	}
}

// cliFlowDetailPanel 展开在记录下方，显示最近一次运行的命令与输出。
func cliFlowDetailPanel(cx *core.Scope, detail *core.Signal[cliFlowDetailState]) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Dynamic(func(cx *core.Scope) core.Node {
		state := detail.Get()
		body := []core.Node{}
		switch {
		case state.loading:
			body = append(body, core.Text{Content: "读取运行目录…", TestID: "cli-flow-detail-loading",
				Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)})
		case state.errText != "":
			body = append(body, core.Text{Content: state.errText, TestID: "cli-flow-detail-error",
				Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Danger)})
		case len(state.view.Steps) == 0:
			body = append(body, core.Text{Content: "这次运行还没有落盘的命令与输出。", TestID: "cli-flow-detail-empty",
				Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)})
		default:
			body = append(body, core.Text{Content: "运行 " + state.view.RunID + " · " + state.view.Dir,
				Style: ui.TypeCaption.Merge(core.Style{FontFamily: Mono}), Selectable: core.SelectableOn,
				StyleFunc: ui.Colored(colors.Muted)})
			for index, step := range state.view.Steps {
				body = append(body, cliFlowStep(cx, index, step))
			}
		}
		return core.View{TestID: "cli-flow-detail", Style: core.Style{Gap: 10, Padding: core.All(12), CornerRadius: 10},
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Inset(), BorderWidth: 1, BorderColor: colors.Border()}
			}, Children: body}
	})
}

func cliFlowStep(cx *core.Scope, index int, step CLIStepView) core.Node {
	colors := ui.ColorsOf(cx)
	children := []core.Node{
		core.Text{Content: fmt.Sprintf("%d. %s", index+1, step.Label), Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Text)},
	}
	if step.Command != "" {
		children = append(children, core.Text{Content: "命令\n" + step.Command, Selectable: core.SelectableOn,
			TestID: fmt.Sprintf("cli-step-%d-command", index),
			Style:  ui.TypeCaption.Merge(core.Style{FontFamily: Mono, LineHeight: 17}), StyleFunc: ui.Colored(colors.Muted)})
	}
	if step.Output != "" {
		children = append(children, core.Text{Content: "输出\n" + step.Output, Selectable: core.SelectableOn,
			TestID: fmt.Sprintf("cli-step-%d-output", index),
			Style:  ui.TypeCaption.Merge(core.Style{FontFamily: Mono, LineHeight: 17}), StyleFunc: ui.Colored(colors.Text)})
	}
	if step.Truncated {
		children = append(children, core.Text{Content: "输出过长，已截断；完整内容见上方运行目录。",
			Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Warn)})
	}
	if len(children) == 1 {
		children = append(children, core.Text{Content: "这一步没有留下命令或输出。", Style: ui.TypeCaption,
			StyleFunc: ui.Colored(colors.Muted)})
	}
	return core.View{TestID: fmt.Sprintf("cli-step-%d", index), Style: core.Style{Gap: 4},
		Children: []core.Node{core.View{Style: core.Style{Gap: 4}, Children: children}}}
}
