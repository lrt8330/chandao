package ui

import (
	"fmt"
	"strings"

	"chandao/zentaotray/internal/domain"
	"chandao/zentaotray/internal/infrastructure/agentflow"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// flowResultPanel 是「结果待确认」的面板：一屏看完验证结果、CLI 的结论、
// 改动清单与执行记录，由人决定接受、重做还是放弃。
type flowResultPanel struct{ flowPanel }

func (p flowResultPanel) Render(cx *core.Scope) core.Node {
	record := p.current()
	message := core.NewSignal(cx, "")
	feedback := core.NewSignal(cx, "")
	files := newFlowFiles(cx, p.props, record.Key())
	key := record.Key()

	return core.Dynamic(func(cx *core.Scope) core.Node {
		record := p.current()
		children := []core.Node{p.head(cx)}
		children = append(children, flowResultSummary(cx, record)...)
		children = append(children, flowResultWarnings(cx, record)...)
		children = append(children, flowOutcome(cx, record)...)
		children = append(children, flowResultChanges(cx, files, record)...)
		children = append(children,
			flowLabel(cx, "验证输出"),
			files.node(cx, "verify/baseline.txt", "改动之前的验证（基线）"),
			files.node(cx, "verify/final.txt", "改动之后的验证"),
			flowStepsSection(cx, files, record),
			core.View{TestID: "flow-result-actions", Style: core.Style{Gap: 8}, Children: []core.Node{
				flowHint(cx, "改动已经在你的工作目录里，没有提交。接受后进入写回：写不写回禅道、提交不提交代码都由你决定。"),
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
					ui.Input{TestID: "flow-redo-feedback", Placeholder: "重做的意见：哪里没做对、还差什么", Value: feedback.Get, OnChange: feedback.Set,
						Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}},
					ui.Button{Text: "带意见重做", TestID: "flow-redo", Variant: ui.ButtonOutline, Style: core.Style{FlexShrink: 0},
						Disabled: func() bool { return p.props.Flow.Execute == nil },
						OnPress: func() {
							if p.props.Flow.Execute == nil {
								return
							}
							p.act(cx, message, "已开始重做", func(done func(string)) {
								p.props.Flow.Execute(key, strings.TrimSpace(feedback.Get()), done)
							})
						}},
				}},
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Wrap: core.Wrap}, Children: []core.Node{
					ui.Button{Text: "接受结果", TestID: "flow-accept", Variant: ui.ButtonPrimary, Size: ui.SizeLarge,
						Disabled: func() bool { return p.props.Flow.Accept == nil },
						OnPress: func() {
							if p.props.Flow.Accept == nil {
								return
							}
							p.act(cx, message, "已接受结果", func(done func(string)) { p.props.Flow.Accept(key, done) })
						}},
					ui.Button{Text: "放弃这条流程", TestID: "flow-abandon", Variant: ui.ButtonGhost,
						OnPress: func() { p.abandon(cx, message, func() string { return "" }) }},
				}},
				flowHint(cx, "放弃不会撤销已经写进工作目录的改动；要撤回请自己用上面的差异反向打补丁。"),
				p.messageBox(cx, message),
			}},
		)
		return core.View{TestID: "flow-result", Style: core.Style{Gap: 12}, Children: children}
	})
}

// flowResultSummary 是结论卡：验证结果、改动规模、执行了几次。
func flowResultSummary(cx *core.Scope, record agentflow.Record) []core.Node {
	colors := ui.ColorsOf(cx)
	files, added, deleted := flowChangeStats(record)
	rows := []core.Node{
		flowSummaryRow(cx, "整体验证", verifySummary(record.FinalVerify), record.FinalVerify != nil && record.FinalVerify.OK),
		flowSummaryRow(cx, "基线验证", verifySummary(record.BaselineVerify), record.BaselineVerify != nil && record.BaselineVerify.OK),
	}
	text := fmt.Sprintf("%d 个文件", files)
	if added > 0 || deleted > 0 {
		text += fmt.Sprintf("（+%d −%d）", added, deleted)
	}
	rows = append(rows, flowSummaryRow(cx, "相对起点的改动", text, true))
	if record.Attempts > 1 {
		rows = append(rows, flowSummaryRow(cx, "执行", fmt.Sprintf("%d 次（重试 %d，重做 %d）", record.Attempts, record.Retries, record.Redos), true))
	}
	return []core.Node{core.View{TestID: "flow-summary", Style: core.Style{Gap: 6, Padding: core.Symmetric(8, 10), CornerRadius: 8}, StyleFunc: func() core.Style {
		return core.Style{Background: colors.Inset(), BorderWidth: 1, BorderColor: colors.Border()}
	}, Children: rows}}
}

func flowSummaryRow(cx *core.Scope, label, value string, good bool) core.Node {
	colors := ui.ColorsOf(cx)
	ink := ui.Colored(colors.Text)
	if !good {
		ink = ui.Colored(colors.Danger)
	}
	return core.View{TestID: "flow-summary-" + label, Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: 12}, Children: []core.Node{
		core.Text{Content: label, MaxLines: 1, Style: ui.TypeCaption.Merge(core.Style{Width: core.Pt(110), FlexShrink: 0}), StyleFunc: ui.Colored(colors.Muted)},
		core.Text{Content: value, Selectable: core.SelectableOn, MaxLines: 3, Style: ui.TypeCaption.Merge(core.Style{FlexGrow: 1, MinWidth: core.Pt(0)}), StyleFunc: ink},
	}}
}

// flowChangeStats 汇总整条流程的改动：文件按路径去重，增删行数是各步累加。
func flowChangeStats(record agentflow.Record) (files, added, deleted int) {
	seen := map[string]bool{}
	for _, step := range record.Steps {
		for _, change := range step.Changes {
			seen[change.Path] = true
			if change.Added > 0 {
				added += change.Added
			}
			if change.Deleted > 0 {
				deleted += change.Deleted
			}
		}
	}
	return len(seen), added, deleted
}

// flowResultWarnings 是一定要让人看到的事：验证没过、碰到不许改的路径、
// 提交或分支被动过、偏离方案、需要人决定。
func flowResultWarnings(cx *core.Scope, record agentflow.Record) []core.Node {
	colors := ui.ColorsOf(cx)
	var notices []core.Node
	if record.FinalVerify != nil && !record.FinalVerify.OK {
		notices = append(notices, flowNotice(cx, "整体验证没有通过：改动之后验证命令是失败的。和基线的输出对比着看，分清是这次改坏的还是原来就失败的。", colors.Danger, "flow-result-verify-failed"))
	}
	for _, step := range record.Steps {
		if len(step.Protected) > 0 {
			notices = append(notices, flowNotice(cx, "第 "+fmt.Sprint(step.Seq)+" 步碰到了不许改动的路径："+strings.Join(step.Protected, "、"), colors.Danger, "flow-result-protected"))
		}
		for _, violation := range step.Violations {
			notices = append(notices, flowNotice(cx, "第 "+fmt.Sprint(step.Seq)+" 步违反了约束："+violation, colors.Danger, "flow-result-violation"))
		}
	}
	outcome := record.LastOutcome()
	if outcome.HasDeviations() {
		notices = append(notices, flowNotice(cx, "CLI 报告了偏离方案的地方：\n"+strings.TrimSpace(outcome.Deviations), colors.Warn, "flow-result-deviation"))
	}
	if outcome.HasDecisions() {
		notices = append(notices, flowNotice(cx, "CLI 有需要你决定的事：\n"+strings.TrimSpace(outcome.Decisions), colors.Warn, "flow-result-decision"))
	}
	return notices
}

// flowOutcome 是 CLI 结尾的结构化结论，原样给人看。
func flowOutcome(cx *core.Scope, record agentflow.Record) []core.Node {
	outcome := record.LastOutcome()
	if outcome.Done == "" && outcome.Verified == "" {
		return nil
	}
	return []core.Node{
		flowLabel(cx, "CLI 的结论"),
		ui.TextView{Markdown: strings.TrimSpace("## 已完成\n\n" + outcome.Done + "\n\n## 验证结果\n\n" + outcome.Verified), Selectable: true},
	}
}

// flowResultChanges 是每一步的改动清单，点开看差异。
func flowResultChanges(cx *core.Scope, files *flowFiles, record agentflow.Record) []core.Node {
	children := []core.Node{flowLabel(cx, "改动清单（相对起点，不含你原有的未提交改动）")}
	any := false
	for _, step := range record.Steps {
		if len(step.Changes) == 0 {
			continue
		}
		any = true
		added, deleted := 0, 0
		for _, change := range step.Changes {
			added, deleted = added+change.Added, deleted+change.Deleted
		}
		title := fmt.Sprintf("第 %d 步（%s）：%d 个文件", step.Seq, step.Label, len(step.Changes))
		if added > 0 || deleted > 0 {
			title += fmt.Sprintf("（+%d −%d）", added, deleted)
		}
		row := []core.Node{
			core.Text{Content: title, Style: ui.TypeCaption, StyleFunc: ui.Colored(ui.ColorsOf(cx).Text)},
			core.Text{Content: flowChangeList(step.Changes), Selectable: core.SelectableOn, MaxLines: 12, Style: ui.TypeCaption, StyleFunc: ui.Colored(ui.ColorsOf(cx).Text)},
		}
		if step.PatchFile != "" {
			row = append(row, files.node(cx, step.PatchFile, "看这一步的差异"))
		}
		children = append(children, core.View{TestID: fmt.Sprintf("flow-result-changes-%d", step.Seq), Style: core.Style{Gap: 4, Padding: core.Symmetric(6, 8), CornerRadius: 8},
			StyleFunc: func() core.Style { return core.Style{Background: ui.ColorsOf(cx).Inset()} }, Children: row})
	}
	if !any {
		children = append(children, flowHint(cx, "这条流程没有改动任何文件。"))
	}
	return children
}

// flowWritebackPanel 是「写回待定」的面板：备注先预览、可改，改状态回到事项
// 详情用原来的表单；每一项单独执行、单独记录。
type flowWritebackPanel struct{ flowPanel }

func (p flowWritebackPanel) Render(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	record := p.current()
	comment := core.NewSignal(cx, agentflow.DefaultWritebackComment(record))
	message := core.NewSignal(cx, "")
	files := newFlowFiles(cx, p.props, record.Key())
	key := record.Key()
	readOnly := p.props.data().ReadOnly

	return core.Dynamic(func(cx *core.Scope) core.Node {
		record := p.current()
		children := []core.Node{
			p.head(cx),
			flowNotice(cx, "代码的部分已经结束。写不写回禅道由你决定：每一项单独执行、单独记录；代码的提交、合并、推送也都由你自己做，工具不碰。", colors.Accent, "flow-writeback-note"),
		}
		children = append(children, flowResultSummary(cx, record)...)
		// 写备注。
		children = append(children, flowLabel(cx, "写备注"),
			flowHint(cx, "内容由梳理报告和执行结论拼出，可以改；提交前请过一遍。"))
		if readOnly {
			children = append(children, readOnlyBadge(cx))
		}
		children = append(children,
			ui.Input{TestID: "flow-writeback-comment", Multiline: true, Readonly: readOnly, Value: comment.Get, OnChange: comment.Set, Style: core.Style{MinHeight: core.Pt(200)}},
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Wrap: core.Wrap}, Children: []core.Node{
				ui.Button{Text: "写入禅道备注", TestID: "flow-writeback-comment-submit", Variant: ui.ButtonPrimary,
					Disabled: func() bool { return readOnly || p.props.Flow.Comment == nil || strings.TrimSpace(comment.Get()) == "" },
					OnPress: func() {
						if p.props.Flow.Comment == nil {
							return
						}
						p.act(cx, message, "备注已写入禅道", func(done func(string)) { p.props.Flow.Comment(key, comment.Get(), done) })
					}},
			}},
			// 改状态：回到事项详情，用原来的操作表单。
			flowLabel(cx, "改状态"),
			flowHint(cx, "Bug 通常是「解决」，任务通常是「完成」。在事项详情里照禅道原来的表单填，提交前照常复核事项状态没被别人改过；做过什么会记到下面的写回记录里。"),
			ui.Button{Text: "去事项详情改状态", TestID: "flow-writeback-status", Variant: ui.ButtonOutline,
				Disabled: func() bool { return readOnly || p.props.OnOpenItemByID == nil },
				OnPress: func() {
					if p.props.OnOpenItemByID == nil {
						return
					}
					p.props.OnOpenItemByID(domain.ItemType(record.ItemType), record.ItemID, func(_ domain.Item, errorMessage string) {
						if errorMessage != "" {
							showFeedback(p.toaster, ui.ToastError, "打不开事项", errorMessage)
						}
					})
				}},
			flowWritebackLedger(cx, record),
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Wrap: core.Wrap}, Children: []core.Node{
				ui.Button{Text: "完成并归档", TestID: "flow-finish", Variant: ui.ButtonPrimary, Size: ui.SizeLarge,
					Disabled: func() bool { return p.props.Flow.Finish == nil },
					OnPress: func() {
						if p.props.Flow.Finish == nil {
							return
						}
						p.act(cx, message, "已归档", func(done func(string)) { p.props.Flow.Finish(key, done) })
					}},
			}},
			flowHint(cx, "写回几项、写不写都由你决定；归档只是结束这条流程的记录，以后还能在「处理流程」里翻看。"),
			p.messageBox(cx, message),
			flowStepsSection(cx, files, record),
		)
		return core.View{TestID: "flow-writeback", Style: core.Style{Gap: 12}, Children: children}
	})
}

// flowWritebackLedger 是写回记录：每一项做了什么、成没成。
func flowWritebackLedger(cx *core.Scope, record agentflow.Record) core.Node {
	colors := ui.ColorsOf(cx)
	entries := record.Writeback
	children := []core.Node{flowLabel(cx, "写回记录")}
	if len(entries) == 0 {
		children = append(children, flowHint(cx, "还没有写回。"))
	}
	for index, entry := range entries {
		kind := map[string]string{agentflow.WritebackComment: "写备注", agentflow.WritebackStatus: "改状态"}[entry.Kind]
		if kind == "" {
			kind = entry.Kind
		}
		line := fmt.Sprintf("%s · %s · %s", entry.At.Local().Format("15:04:05"), kind, entry.Summary)
		ink := ui.Colored(colors.Text)
		if entry.Err != "" {
			line += "　没成：" + entry.Err
			ink = ui.Colored(colors.Danger)
		}
		children = append(children, core.Text{TestID: fmt.Sprintf("flow-writeback-%d", index), Content: line, Selectable: core.SelectableOn, MaxLines: 3,
			Style: ui.TypeCaption, StyleFunc: ink})
	}
	return core.View{TestID: "flow-writeback-ledger", Style: core.Style{Gap: 4}, Children: children}
}
