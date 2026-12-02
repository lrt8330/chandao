package ui

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// cliFlowsDialog 展示 CLI 自动处理的记录：分诊结论、待审方案、执行结果与
// 审核意见，待审方案可以在这里直接批准或驳回；失败记录可以重试。
func cliFlowsDialog(cx *core.Scope, flows func() []CLIFlowView, open *core.Signal[bool], onApprove, onReject, onRetry func(string), toaster *ui.Toaster) core.Node {
	useWorkbenchTheme(cx)
	colors := ui.ColorsOf(cx)
	return ui.Dialog{
		TestID: "cli-flows",
		Title:  "CLI 自动处理",
		Open:   open.Get,
		OnOpenChange: func(value bool, _ base.Reason) {
			open.Set(value)
		},
		StyleFunc: func() core.Style { return dialogChrome(cx) },
		DescriptionFunc: func() string {
			list := flows()
			pending := 0
			for _, flow := range list {
				if flow.AwaitingApproval() {
					pending++
				}
			}
			if pending > 0 {
				return fmt.Sprintf("共 %d 条记录，%d 条方案待批准", len(list), pending)
			}
			return fmt.Sprintf("共 %d 条记录", len(list))
		},
		Children: []core.Node{
			core.Show{
				When: func() bool { return len(flows()) == 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.Text{Content: "还没有自动处理记录。在设置里启用 CLI 自动处理后，分诊结果与方案会出现在这里。",
						Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)}
				},
			},
			ui.ScrollView{Style: ui.FillRest, ContentStyle: core.Style{Gap: 10}, Children: []core.Node{
				core.Dynamic(func(cx *core.Scope) core.Node {
					list := flows()
					rows := make([]core.Node, 0, len(list))
					for _, flow := range list {
						rows = append(rows, cliFlowRow(cx, flow, onApprove, onReject, onRetry))
					}
					return core.View{Style: core.Style{Gap: 10}, Children: rows}
				}),
			}},
		},
		Footer: []core.Node{
			ui.Button{Text: "关闭", TestID: "close-cli-flows", Variant: ui.ButtonOutline, OnPress: func() { open.Set(false) }},
		},
	}
}

func cliFlowRow(cx *core.Scope, flow CLIFlowView, onApprove, onReject, onRetry func(string)) core.Node {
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
	actions := make([]core.Node, 0, 2)
	key := flow.ItemKey
	if flow.AwaitingApproval() && onApprove != nil && onReject != nil {
		actions = append(actions,
			ui.Button{Text: "批准并执行", TestID: "approve-" + key, Variant: ui.ButtonOutline, OnPress: func() { onApprove(key) }},
			ui.Button{Text: "驳回", TestID: "reject-" + key, Variant: ui.ButtonGhost, OnPress: func() { onReject(key) }},
		)
	}
	if flow.Stage == "failed" && onRetry != nil {
		actions = append(actions,
			ui.Button{Text: "重试", TestID: "retry-" + key, Variant: ui.ButtonOutline, OnPress: func() { onRetry(key) }},
		)
	}
	if len(actions) > 0 {
		details = append(details, core.View{Style: core.Style{Direction: core.Row, Gap: 8}, Children: actions})
	}
	return core.View{
		Style: core.Style{Gap: 6, Padding: core.All(12), CornerRadius: 12, Background: colors.Surface(),
			BorderWidth: 1, BorderColor: core.RGB(cloudLine)},
		Children: details,
	}
}
