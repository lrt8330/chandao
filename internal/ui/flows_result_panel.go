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
// 改动清单与执行记录，由人决定接受、重做还是放弃；三个按钮在固定于面板底部
// 的操作栏里。
type flowResultPanel struct{ flowPanel }

func (p flowResultPanel) Render(cx *core.Scope) (body, actions core.Node) {
	message := core.NewSignal(cx, "")
	feedback := core.NewSignal(cx, "")
	record := p.current()
	files := newFlowFiles(cx, p.props, record.Key())
	key := record.Key()
	criteria := append([]string(nil), record.Plan.Acceptance...)
	statuses := make([]*core.Signal[string], len(criteria))
	evidence := make([]*core.Signal[string], len(criteria))
	for index, criterion := range criteria {
		status, proof := agentflow.AcceptanceUnresolved, ""
		for _, result := range record.AcceptanceResults {
			if strings.TrimSpace(result.Criterion) == strings.TrimSpace(criterion) {
				status, proof = result.Status, result.Evidence
				break
			}
		}
		statuses[index] = core.NewSignal(cx, status)
		evidence[index] = core.NewSignal(cx, proof)
	}
	acceptanceResults := func() []agentflow.AcceptanceResult {
		results := make([]agentflow.AcceptanceResult, 0, len(criteria))
		for index, criterion := range criteria {
			results = append(results, agentflow.AcceptanceResult{Criterion: criterion, Status: statuses[index].Get(), Evidence: strings.TrimSpace(evidence[index].Get())})
		}
		return results
	}
	acceptBlockers := func() []string {
		return agentflow.AcceptBlockersWithResults(p.current(), acceptanceResults())
	}

	body = core.Dynamic(func(cx *core.Scope) core.Node {
		record := p.current()
		children := []core.Node{p.head(cx)}
		children = append(children, flowResultSummary(cx, record)...)
		children = append(children, flowResultWarnings(cx, record)...)
		if blockers := acceptBlockers(); len(blockers) > 0 {
			children = append(children, flowNotice(cx, "接受已阻断："+strings.Join(blockers, "；"), ui.ColorsOf(cx).Danger, "flow-result-blocked"))
		}
		if record.AutoRepairReason != "" {
			children = append(children, flowNotice(cx, "自动修复："+record.AutoRepairReason, ui.ColorsOf(cx).Accent, "flow-auto-repair-status"))
		}
		children = append(children, flowResultDecisionCard(cx, record))
		children = append(children, flowOutcome(cx, record)...)
		children = append(children, flowResultChanges(cx, files, record)...)
		children = append(children, flowAcceptancePanel(cx, criteria, statuses, evidence)...)
		children = append(children,
			flowLabel(cx, "重做时要说的话（可留空）"),
			flowHint(cx, "要带着意见重做，写在这里，再点底部的「带意见重做」。"),
			ui.Input{TestID: "flow-redo-feedback", Placeholder: "哪里没做对、还差什么", Value: feedback.Get, OnChange: feedback.Set},
			flowLabel(cx, "验证输出"),
			files.node(cx, "verify/baseline.txt", "改动之前的验证（基线）"),
			files.node(cx, finalVerifyFile(record), "改动之后的验证"),
			flowStepsSection(cx, files, record),
		)
		return core.View{TestID: "flow-result", Style: core.Style{Gap: 12}, Children: children}
	})
	acceptAvailable := p.props.Flow.AcceptWithResults != nil || p.props.Flow.Accept != nil
	actions = p.actionBar(cx, message, "flow-result-actions", []core.Node{
		ui.Button{Text: "自动修复失败", TestID: "flow-auto-repair", Variant: ui.ButtonOutline, Style: core.Style{FlexShrink: 0},
			Disabled: func() bool {
				record := p.current()
				return p.props.Flow.AutoRepair == nil || record.FinalVerify == nil || record.FinalVerify.OK || record.AutoRepairState == agentflow.AutoRepairStateBlocked || record.AutoRepairState == agentflow.AutoRepairStateExhausted || record.AutoRepairState == agentflow.AutoRepairStateRepairing
			},
			OnPress: func() {
				if p.props.Flow.AutoRepair != nil {
					p.act(cx, message, "已开始自动修复", func(done func(string)) { p.props.Flow.AutoRepair(key, done) })
				}
			}},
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
		ui.Button{Text: "放弃这条流程", TestID: "flow-abandon", Variant: ui.ButtonGhost, Style: core.Style{FlexShrink: 0},
			OnPress: func() { p.abandon(cx, message, func() string { return "" }) }},
	}, ui.Button{Text: "接受结果", TestID: "flow-accept", Variant: ui.ButtonPrimary, Size: ui.SizeLarge, Style: core.Style{FlexShrink: 0},
		Disabled: func() bool { return !acceptAvailable || len(acceptBlockers()) > 0 },
		OnPress: func() {
			if !acceptAvailable || len(acceptBlockers()) > 0 {
				return
			}
			p.act(cx, message, "已接受结果", func(done func(string)) {
				if p.props.Flow.AcceptWithResults != nil {
					p.props.Flow.AcceptWithResults(key, acceptanceResults(), done)
					return
				}
				p.props.Flow.Accept(key, done)
			})
		}},
		"逐条确认验收标准并填写证据后，接受结果才会进入写回待定。改动已经在你的工作目录里，没有提交。")
	return body, actions
}

func finalVerifyFile(record agentflow.Record) string {
	if record.FinalVerify != nil && strings.TrimSpace(record.FinalVerify.File) != "" {
		return record.FinalVerify.File
	}
	return "verify/final.txt"
}

func flowAcceptancePanel(cx *core.Scope, criteria []string, statuses []*core.Signal[string], evidence []*core.Signal[string]) []core.Node {
	children := []core.Node{flowLabel(cx, "验收标准与证据"), flowHint(cx, "每条标准都要明确判定为通过，并写出测试命令、日志、文件或人工核对证据。部分通过或未通过会阻断写回。")}
	for index, criterion := range criteria {
		children = append(children, core.View{TestID: fmt.Sprintf("flow-acceptance-%d", index), Style: core.Style{Gap: 4, Padding: core.Symmetric(7, 9), CornerRadius: 7}, StyleFunc: func() core.Style {
			return core.Style{Background: ui.ColorsOf(cx).Inset()}
		}, Children: []core.Node{
			core.Text{Content: fmt.Sprintf("%d. %s", index+1, criterion), Selectable: core.SelectableOn, MaxLines: 3, Style: ui.TypeCaption, StyleFunc: ui.Colored(ui.ColorsOf(cx).Text)},
			core.View{Style: core.Style{Direction: core.Row, Gap: 6, Wrap: core.Wrap}, Children: []core.Node{
				flowChoice("通过", agentflow.AcceptancePassed, statuses[index], fmt.Sprintf("flow-acceptance-%d-pass", index)),
				flowChoice("部分通过", agentflow.AcceptancePartial, statuses[index], fmt.Sprintf("flow-acceptance-%d-partial", index)),
				flowChoice("未通过", agentflow.AcceptanceFailed, statuses[index], fmt.Sprintf("flow-acceptance-%d-fail", index)),
			}},
			ui.Input{TestID: fmt.Sprintf("flow-acceptance-%d-evidence", index), Placeholder: "证据：命令/输出/文件:行/人工核对", Value: evidence[index].Get, OnChange: evidence[index].Set},
		}})
	}
	return []core.Node{core.View{TestID: "flow-acceptance", Style: core.Style{Gap: 8}, Children: children}}
}

func flowResultDecisionCard(cx *core.Scope, record agentflow.Record) core.Node {
	colors := ui.ColorsOf(cx)
	risk := flowRiskCount(record)
	decision := "结果待确认：检查验证和改动摘要后决定是否接受"
	if risk > 0 {
		decision = "结果待确认：先处理风险，再决定是否接受"
	}
	return core.View{TestID: "flow-result-decision-card", Style: core.Style{Gap: 4, Padding: core.Symmetric(9, 11), CornerRadius: 9}, StyleFunc: func() core.Style {
		ink := colors.Accent()
		if risk > 0 {
			ink = colors.Danger()
		}
		return core.Style{Background: ui.Alpha(ink, 0.07), BorderWidth: 1, BorderColor: ui.Alpha(ink, 0.25)}
	}, Children: []core.Node{
		core.Text{Content: decision, Style: ui.TypeLabel.Merge(core.Style{FontWeight: ui.Semibold}), StyleFunc: ui.Colored(colors.Text)},
		core.Text{Content: fmt.Sprintf("%d 项风险 · 接受后进入写回待定，改动仍留在当前工作目录", risk), Style: ui.TypeCaption, StyleFunc: ui.Colored(func() core.Color {
			if risk > 0 {
				return colors.Danger()
			}
			return colors.Muted()
		})},
	}}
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
// 详情用原来的表单；每一项单独执行、单独记录。三个按钮在固定于面板底部的
// 操作栏里。
type flowWritebackPanel struct{ flowPanel }

func (p flowWritebackPanel) Render(cx *core.Scope) (body, actions core.Node) {
	colors := ui.ColorsOf(cx)
	record := p.current()
	comment := core.NewSignal(cx, agentflow.DefaultWritebackComment(record))
	message := core.NewSignal(cx, "")
	files := newFlowFiles(cx, p.props, record.Key())
	key := record.Key()
	readOnly := p.props.data().ReadOnly

	body = core.Dynamic(func(cx *core.Scope) core.Node {
		record := p.current()
		children := []core.Node{
			p.head(cx),
			flowNotice(cx, "代码的部分已经结束。写不写回禅道由你决定：每一项单独执行、单独记录；代码的提交、合并、推送也都由你自己做，工具不碰。", colors.Accent, "flow-writeback-note"),
		}
		children = append(children, flowResultSummary(cx, record)...)
		// 写备注。
		children = append(children, flowLabel(cx, "写备注"),
			flowHint(cx, "内容由梳理报告和执行结论拼出，可以改；改完点底部的「写入禅道备注」。"))
		if readOnly {
			children = append(children, readOnlyBadge(cx))
		}
		children = append(children,
			ui.Input{TestID: "flow-writeback-comment", Multiline: true, Readonly: readOnly, Value: comment.Get, OnChange: comment.Set, Style: core.Style{MinHeight: core.Pt(200)}},
			// 改状态：回到事项详情，用原来的操作表单。
			flowLabel(cx, "改状态"),
			flowHint(cx, "Bug 通常是「解决」，任务通常是「完成」。点底部的「去事项详情改状态」，在事项详情里照禅道原来的表单填，提交前照常复核事项状态没被别人改过；做过什么会记到下面的写回记录里。"),
			flowWritebackLedger(cx, record),
			flowStepsSection(cx, files, record),
		)
		return core.View{TestID: "flow-writeback", Style: core.Style{Gap: 12}, Children: children}
	})
	actions = p.actionBar(cx, message, "flow-writeback-actions", []core.Node{
		ui.Button{Text: "写入禅道备注", TestID: "flow-writeback-comment-submit", Variant: ui.ButtonOutline, Style: core.Style{FlexShrink: 0},
			Disabled: func() bool { return readOnly || p.props.Flow.Comment == nil || strings.TrimSpace(comment.Get()) == "" },
			OnPress: func() {
				if p.props.Flow.Comment == nil {
					return
				}
				p.act(cx, message, "备注已写入禅道", func(done func(string)) { p.props.Flow.Comment(key, comment.Get(), done) })
			}},
		ui.Button{Text: "去事项详情改状态", TestID: "flow-writeback-status", Variant: ui.ButtonOutline, Style: core.Style{FlexShrink: 0},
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
	}, ui.Button{Text: "本地归档", TestID: "flow-finish", Variant: ui.ButtonPrimary, Size: ui.SizeLarge, Style: core.Style{FlexShrink: 0},
		Disabled: func() bool { return p.props.Flow.Finish == nil },
		OnPress: func() {
			if p.props.Flow.Finish == nil {
				return
			}
			p.act(cx, message, "已归档", func(done func(string)) { p.props.Flow.Finish(key, done) })
		}},
		"写回几项、写不写都由你决定；归档只是结束这条流程的记录，以后还能在「处理流程」里翻看。")
	return body, actions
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
		kind := map[string]string{agentflow.WritebackComment: "写备注", agentflow.WritebackStatus: "改状态", agentflow.WritebackLocal: "仅本地归档"}[entry.Kind]
		if kind == "" {
			kind = entry.Kind
		}
		state, tone := "已完成", colors.Accent
		ink := ui.Colored(colors.Text)
		if entry.Err != "" {
			state, tone = "失败", colors.Danger
			ink = ui.Colored(colors.Danger)
		}
		children = append(children, core.View{TestID: fmt.Sprintf("flow-writeback-%d", index), Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Wrap: core.Wrap, Padding: core.Symmetric(6, 8), CornerRadius: 7}, StyleFunc: func() core.Style {
			return core.Style{Background: colors.Inset()}
		}, Children: []core.Node{
			core.Text{Content: entry.At.Local().Format("15:04:05"), Style: ui.TypeCaption.Merge(core.Style{FontFamily: Mono, FlexShrink: 0}), StyleFunc: ui.Colored(colors.Muted)},
			core.View{Style: core.Style{Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3, FlexShrink: 0}, StyleFunc: func() core.Style { return core.Style{Background: tone()} }},
			core.Text{Content: kind, Style: ui.TypeCaption.Merge(core.Style{FontWeight: ui.Medium, FlexShrink: 0}), StyleFunc: ui.Colored(colors.Text)},
			core.Text{Content: entry.Summary, Selectable: core.SelectableOn, MaxLines: 2, Style: ui.TypeCaption.Merge(core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}), StyleFunc: ink},
			core.Text{Content: state, Style: ui.TypeCaption, StyleFunc: ui.Colored(tone)},
			core.Show{When: func() bool { return entry.Err != "" }, Then: func(*core.Scope) core.Node {
				return core.Text{Content: entry.Err, MaxLines: 2, Style: ui.TypeCaption.Merge(core.Style{FlexGrow: 1, MinWidth: core.Pt(0)}), StyleFunc: ui.Colored(colors.Danger)}
			}},
		}})
	}
	return core.View{TestID: "flow-writeback-ledger", Style: core.Style{Gap: 4}, Children: children}
}
