package ui

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// agentRunsDialog 智能体任务记录：最近的调度运行、状态与完成程度，
// 支持从剪贴板导入回报收尾（模型只在聊天回复、没写 result.md 时用）。
func agentRunsDialog(cx *core.Scope, runs func() []AgentRunView, open *core.Signal[bool], onImport func(done func(message string)), toaster *ui.Toaster) core.Node {
	colors := ui.ColorsOf(cx)
	close := func() { open.Set(false) }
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
	row := func(view AgentRunView) core.Node {
		colors := ui.ColorsOf(cx)
		ink := ui.Colored(colors.Text)
		if view.Status == "timeout" || view.Status == "abandoned" || view.Status == "degraded" {
			ink = ui.Colored(colors.Warn)
		}
		head := fmt.Sprintf("%s · %s", statusLabel(view), view.ItemKey)
		if view.Completion != "" && view.Completion != "未知" {
			head += " · " + view.Completion
		}
		when := view.StartedAt.Local().Format("01-02 15:04")
		message := strings.TrimSpace(view.Message)
		return core.View{
			TestID: "agent-run-" + view.StartedAt.Local().Format("0102150405"),
			Style:  core.Style{Gap: 4, Padding: core.Symmetric(8, 10), CornerRadius: ui.RadiusControl, MinWidth: core.Pt(0)},
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Inset(), BorderWidth: 1, BorderColor: colors.Border()}
			},
			Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, MinWidth: core.Pt(0)}, Children: []core.Node{
					core.Text{Content: head, MaxLines: 1, Style: ui.TypeLabel.Merge(core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}), StyleFunc: ink},
					core.Text{Content: when, Style: ui.TypeCaption.Merge(core.Style{FontFamily: Mono}), StyleFunc: ui.Colored(colors.Muted)},
				}},
				core.Text{Content: message, MaxLines: 3, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
			},
		}
	}

	return ui.Dialog{
		TestID: "agent-runs", Title: "智能体任务",
		Description: "最近的桌面智能体调度记录（本地 runs 目录，至多 20 条）。",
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
							core.Icon{SVG: lucide.Bot(), Label: "", Style: core.Style{FontSize: 24}, StyleFunc: ui.Colored(colors.Faint)},
							core.Text{Content: "还没有智能体调度记录；在事项详情里点「交给桌面智能体」开始", Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)},
						}}
					}
					rows := make([]core.Node, 0, len(list))
					for _, view := range list {
						rows = append(rows, row(view))
					}
					return core.View{Style: core.Style{Gap: 8}, Children: rows}
				})},
			},
		},
		Footer: []core.Node{
			ui.Button{
				Text: "从剪贴板导入结果", TestID: "import-agent-result", Variant: ui.ButtonPrimary, Icon: lucide.ClipboardPaste,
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
