package ui

import (
	"fmt"
	"strings"

	"chandao/zentaotray/internal/infrastructure/agentflow"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// 假设在方案里的处理状态：没标、确认、不成立。
const (
	assumptionConfirmed = agentflow.AssumptionConfirmed
	assumptionRejected  = agentflow.AssumptionRejected
)

// flowPlanPanel 是「方案待确认」的面板：上半部分是只读的梳理报告与工具的
// 校验结果，下半部分可以改方案与验收标准、确认假设、回答问题。批准后才会
// 动代码。批准、重查、驳回在固定于面板底部的操作栏里。
type flowPlanPanel struct{ flowPanel }

func (p flowPlanPanel) Render(cx *core.Scope) (body, actions core.Node) {
	colors := ui.ColorsOf(cx)
	record := p.current()
	report := record.Report

	planText := core.NewSignal(cx, strings.TrimSpace(report.Section("方案")))
	acceptance := core.NewSignal(cx, strings.Join(flowList(report, "验收标准"), "\n"))
	constraints := core.NewSignal(cx, "")
	protected := core.NewSignal(cx, "")
	feedback := core.NewSignal(cx, "")
	reason := core.NewSignal(cx, "")
	message := core.NewSignal(cx, "")

	assumptions := flowList(report, "假设")
	assumptionStates := make([]*core.Signal[string], len(assumptions))
	assumptionNotes := make([]*core.Signal[string], len(assumptions))
	for index := range assumptions {
		assumptionStates[index] = core.NewSignal(cx, "")
		assumptionNotes[index] = core.NewSignal(cx, "")
	}
	questions := flowList(report, "需要你确认")
	answers := make([]*core.Signal[string], len(questions))
	questionStatuses := make([]*core.Signal[string], len(questions))
	for index := range questions {
		answers[index] = core.NewSignal(cx, "")
		questionStatuses[index] = core.NewSignal(cx, agentflow.QAUnresolved)
	}

	// plan 把面板上改过的内容拼成要批准的方案：确认过的假设写进约束，对
	// 问题的回答随后进入每一步的提示词。
	plan := func() agentflow.Plan {
		var confirmed []string
		for index, assumption := range assumptions {
			if assumptionStates[index].Get() == assumptionConfirmed {
				confirmed = append(confirmed, assumption)
			}
		}
		constraintText := strings.TrimSpace(constraints.Get())
		if len(confirmed) > 0 {
			constraintText = strings.TrimSpace(constraintText + "\n\n已确认的假设：\n- " + strings.Join(confirmed, "\n- "))
		}
		result := agentflow.Plan{
			Text:           planText.Get(),
			Acceptance:     flowLines(acceptance.Get()),
			Constraints:    constraintText,
			ProtectedPaths: flowPaths(protected.Get()),
		}
		for index, question := range questions {
			result.Answers = append(result.Answers, agentflow.QA{
				Question: question,
				Answer:   strings.TrimSpace(answers[index].Get()),
				Status:   questionStatuses[index].Get(),
			})
		}
		for index, assumption := range assumptions {
			result.Assumptions = append(result.Assumptions, agentflow.AssumptionDecision{
				Assumption: assumption,
				Status:     assumptionStates[index].Get(),
				Note:       strings.TrimSpace(assumptionNotes[index].Get()),
			})
		}
		return result
	}
	key := record.Key()
	planBlockers := func() []string {
		candidate := plan().Normalized()
		if err := candidate.ValidateAgainst(record.Report, record.Evidence, record.Checks); err != nil {
			return []string{err.Error()}
		}
		return nil
	}

	// 上半部分：梳理报告里只读的四节，和工具核对过的证据。
	readonly := make([]core.Node, 0, 12)
	for _, title := range []string{"问题", "现状", "影响面", "验证思路"} {
		body := strings.TrimSpace(report.Section(title))
		if body == "" {
			body = "（报告里没有这一节）"
		}
		readonly = append(readonly,
			core.Text{Content: title, Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Text)},
			ui.TextView{Markdown: body, Selectable: true})
	}
	if len(record.Evidence) > 0 {
		rows := make([]core.Node, 0, len(record.Evidence))
		for _, evidence := range record.Evidence {
			mark, text, ink := "✓", evidence.Ref, ui.Colored(colors.Up)
			if !evidence.OK {
				mark, text, ink = "✗", evidence.Ref+"　"+evidence.Note, ui.Colored(colors.Danger)
			}
			rows = append(rows, core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: 8}, Children: []core.Node{
				core.Text{Content: mark, MaxLines: 1, Style: monoStyle(), StyleFunc: ink},
				core.Text{Content: text, Selectable: core.SelectableOn, MaxLines: 2, Style: monoStyle(), StyleFunc: ink},
			}})
		}
		readonly = append(readonly,
			core.Text{Content: "工具核对过的证据（「文件:行」指不指得到）", Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Text)},
			core.View{TestID: "flow-evidence", Style: core.Style{Gap: 2}, Children: rows})
	}

	// 下半部分：可以改的方案与验收标准。
	editable := []core.Node{
		flowLabel(cx, "方案（可以改）"),
		ui.Input{TestID: "flow-plan-text", Multiline: true, Placeholder: "方案正文与分步清单；可以只留你要的那个候选",
			Value: planText.Get, OnChange: planText.Set, Style: core.Style{MinHeight: core.Pt(160)}},
		flowLabel(cx, "验收标准（每行一条，至少留一条才能批准）"),
		ui.Input{TestID: "flow-plan-acceptance", Multiline: true, Placeholder: "每行一条，写成能逐条检验的样子",
			Value: acceptance.Get, OnChange: acceptance.Set, Style: core.Style{MinHeight: core.Pt(72)}},
	}
	if len(assumptions) > 0 {
		rows := []core.Node{flowHint(cx, "CLI 填的假设：逐条标「确认」或「不成立」。确认过的写进方案的约束；「不成立」必须带意见重查，不能直接批准。")}
		for index, assumption := range assumptions {
			state, note := assumptionStates[index], assumptionNotes[index]
			rows = append(rows, core.View{TestID: fmt.Sprintf("flow-assumption-%d", index), Style: core.Style{Gap: 4}, Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: 8}, Children: []core.Node{
					core.Text{Content: assumption, Selectable: core.SelectableOn, MaxLines: 4,
						Style: ui.TypeCaption.Merge(core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}), StyleFunc: ui.Colored(colors.Text)},
					flowChoice("确认", assumptionConfirmed, state, fmt.Sprintf("flow-assumption-%d-confirm", index)),
					flowChoice("不成立", assumptionRejected, state, fmt.Sprintf("flow-assumption-%d-reject", index)),
				}},
				ui.Input{TestID: fmt.Sprintf("flow-assumption-%d-note", index), Placeholder: "处置说明（不成立时必填）", Value: note.Get, OnChange: note.Set},
			}})
		}
		editable = append(editable, flowLabel(cx, "假设"), core.View{TestID: "flow-assumptions", Style: core.Style{Gap: 6}, Children: rows})
	}
	if len(questions) > 0 {
		rows := []core.Node{flowHint(cx, "每个问题都必须回答，或明确标记为「不适用」；留空不能批准。回答会进入后面每一步的提示词。")}
		for index, question := range questions {
			status := questionStatuses[index]
			rows = append(rows, core.View{TestID: fmt.Sprintf("flow-question-%d", index), Style: core.Style{Gap: 4}, Children: []core.Node{
				core.Text{Content: question, Selectable: core.SelectableOn, MaxLines: 4, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Text)},
				core.View{Style: core.Style{Direction: core.Row, Gap: 6, AlignItems: core.AlignCenter}, Children: []core.Node{
					ui.Input{TestID: fmt.Sprintf("flow-answer-%d", index), Placeholder: "你的回答", Value: answers[index].Get, OnChange: func(value string) {
						answers[index].Set(value)
						if strings.TrimSpace(value) != "" {
							status.Set(agentflow.QAAnswered)
						} else if status.Get() == agentflow.QAAnswered {
							status.Set(agentflow.QAUnresolved)
						}
					}},
					flowChoice("不适用", agentflow.QANotApplicable, status, fmt.Sprintf("flow-question-%d-na", index)),
				}},
			}})
		}
		editable = append(editable, flowLabel(cx, "需要你确认"), core.View{TestID: "flow-questions", Style: core.Style{Gap: 8}, Children: rows})
	}
	editable = append(editable,
		flowLabel(cx, "追加约束（可留空）"),
		ui.Input{TestID: "flow-plan-constraints", Multiline: true, Placeholder: "必须做和不能做的事，比如：不要改数据库结构；新增的接口要有单元测试",
			Value: constraints.Get, OnChange: constraints.Set, Style: core.Style{MinHeight: core.Pt(64)}},
		ui.Input{TestID: "flow-plan-protected", Placeholder: "不许改动的路径，逗号或换行分隔，相对仓库根，如 migrations/、config/prod.yml",
			Value: protected.Get, OnChange: protected.Set},
		flowLabel(cx, "重查或驳回时要说的话（可留空）"),
		flowHint(cx, "写在这里，再点底部的「带意见重查」或「驳回方案」；留空也可以直接点。"),
		ui.Input{TestID: "flow-reinvestigate-feedback", Placeholder: "重查的意见：比如影响面漏了哪里、要换哪个方案", Value: feedback.Get, OnChange: feedback.Set},
		ui.Input{TestID: "flow-reject-reason", Placeholder: "驳回理由（可留空）", Value: reason.Get, OnChange: reason.Set},
	)

	// 操作栏固定在面板底部：报告再长，「批准」也始终点得到。
	actions = p.actionBar(cx, message, "flow-plan-actions", []core.Node{
		ui.Button{Text: "带意见重查", TestID: "flow-reinvestigate", Variant: ui.ButtonOutline, Style: core.Style{FlexShrink: 0},
			Disabled: func() bool { return p.props.Flow.Reinvestigate == nil },
			OnPress: func() {
				if p.props.Flow.Reinvestigate == nil {
					return
				}
				p.act(cx, message, "已重新梳理", func(done func(string)) {
					p.props.Flow.Reinvestigate(key, strings.TrimSpace(feedback.Get()), done)
				})
			}},
		ui.Button{Text: "驳回方案", TestID: "flow-reject", Variant: ui.ButtonGhost, Style: core.Style{FlexShrink: 0},
			Disabled: func() bool { return p.props.Flow.Reject == nil },
			OnPress: func() {
				if p.props.Flow.Reject == nil {
					return
				}
				text := strings.TrimSpace(reason.Get())
				if text == "" {
					text = "人工驳回"
				}
				p.act(cx, message, "已驳回方案", func(done func(string)) { p.props.Flow.Reject(key, text, done) })
			}},
	}, ui.Button{Text: "批准并执行", TestID: "flow-approve", Variant: ui.ButtonPrimary, Size: ui.SizeLarge, Style: core.Style{FlexShrink: 0},
		Disabled: func() bool { return p.props.Flow.Approve == nil || len(planBlockers()) > 0 },
		OnPress: func() {
			if p.props.Flow.Approve == nil || len(planBlockers()) > 0 {
				return
			}
			p.act(cx, message, "方案已批准", func(done func(string)) { p.props.Flow.Approve(key, plan(), done) })
		}},
		"批准后：先在你的工作目录里跑一遍验证命令（基线），再让 CLI 按上面的方案改代码，最后再跑一遍验证，结果回来等你确认。这期间请不要在同一个目录里手工改代码。")

	children := []core.Node{
		p.head(cx),
		flowDecisionCard(cx, record),
		flowHint(cx, "梳理报告由 CLI 只读生成；工具核对了小节是否齐全、证据指不指得到、梳理期间有没有改文件。方案和验收标准由你定。"),
	}
	if blockers := planBlockers(); len(blockers) > 0 {
		children = append(children, flowNotice(cx, "暂不能批准："+strings.Join(blockers, "；"), ui.ColorsOf(cx).Danger, "flow-plan-blockers"))
	}
	children = append(children, readonly...)
	children = append(children, flowLabel(cx, "工具的校验"))
	children = append(children, flowChecks(cx, record.Checks)...)
	children = append(children, editable...)
	return core.View{TestID: "flow-plan", Style: core.Style{Gap: 10}, Children: children}, actions
}

// flowDecisionCard 把方案确认前真正需要人判断的内容提到报告之前，减少
// 用户在长篇梳理正文里寻找风险和下一步的成本。
func flowDecisionCard(cx *core.Scope, record agentflow.Record) core.Node {
	colors := ui.ColorsOf(cx)
	questions := len(flowList(record.Report, "需要你确认"))
	acceptance := len(flowList(record.Report, "验收标准"))
	risk := flowRiskCount(record)
	decision := "方案待确认：检查验收标准和人工问题后再批准"
	if questions == 0 {
		decision = "方案待确认：检查验收标准后再批准"
	}
	items := []core.Node{
		core.Text{Content: decision, Style: ui.TypeLabel.Merge(core.Style{FontWeight: ui.Semibold}), StyleFunc: ui.Colored(colors.Text)},
		core.Text{Content: fmt.Sprintf("验收标准 %d 条 · 需要回答 %d 个问题", acceptance, questions), Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
	}
	if risk > 0 {
		items = append(items, core.Text{Content: "风险摘要：" + flowRiskSummary(record), Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Danger)})
	} else {
		items = append(items, core.Text{Content: "风险摘要：暂未发现需要额外处理的风险", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Up)})
	}
	return core.View{TestID: "flow-decision-card", Style: core.Style{Gap: 4, Padding: core.Symmetric(9, 11), CornerRadius: 9}, StyleFunc: func() core.Style {
		return core.Style{Background: ui.Alpha(colors.Accent(), 0.06), BorderWidth: 1, BorderColor: ui.Alpha(colors.Accent(), 0.22)}
	}, Children: items}
}

func flowLabel(cx *core.Scope, text string) core.Node {
	return core.Text{Content: text, Style: ui.TypeLabel, StyleFunc: ui.Colored(ui.ColorsOf(cx).Text)}
}

// flowHint 是面板里的一句说明。
func flowHint(cx *core.Scope, text string) core.Node {
	return core.Text{Content: text, MaxLines: 4, Style: ui.TypeCaption, StyleFunc: ui.Colored(ui.ColorsOf(cx).Muted)}
}

// flowList 取报告某一小节里的条目；「无」这种算没有。
func flowList(report agentflow.Report, title string) []string {
	if !agentflow.HasContent(report.Section(title)) {
		return nil
	}
	return report.List(title)
}

// flowLines 把多行输入拆成非空的行，行首的列表符号不算内容。
func flowLines(text string) []string {
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "-*")); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

// flowPaths 把「逗号或换行分隔」的路径拆开。
func flowPaths(text string) []string {
	var paths []string
	for _, part := range strings.FieldsFunc(text, func(r rune) bool {
		return r == ',' || r == '，' || r == ';' || r == '；' || r == '\n' || r == '\r'
	}) {
		if part = strings.TrimSpace(part); part != "" {
			paths = append(paths, part)
		}
	}
	return paths
}

// flowChoice 是一个二选一的小按钮：value 是当前选中的那个时画成主按钮，再点
// 一次取消。
func flowChoice(text, value string, state *core.Signal[string], testID string) core.Node {
	variant := ui.ButtonOutline
	if state.Get() == value {
		variant = ui.ButtonPrimary
	}
	return ui.Button{Text: text, TestID: testID, Variant: variant, Size: ui.SizeSmall, Style: core.Style{FlexShrink: 0}, OnPress: func() {
		if state.Get() == value {
			state.Set("")
			return
		}
		state.Set(value)
	}}
}

// flowChecks 把工具的校验清单一行行画出来；没有可说的就说明没问题。
func flowChecks(cx *core.Scope, checks []agentflow.Check) []core.Node {
	colors := ui.ColorsOf(cx)
	if len(checks) == 0 {
		return []core.Node{core.Text{TestID: "flow-checks", Content: "没有发现问题：小节齐全，证据都指得到，梳理期间没有改文件。", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)}}
	}
	rows := []core.Node{}
	for index, check := range checks {
		ink := ui.Colored(colors.Warn)
		if check.Kind == "missing" || check.Kind == "evidence" || check.Kind == "readonly" {
			ink = ui.Colored(colors.Danger)
		}
		rows = append(rows, core.Text{TestID: fmt.Sprintf("flow-check-%d", index), Content: "• " + check.Text, MaxLines: 3, Selectable: core.SelectableOn,
			Style: ui.TypeCaption, StyleFunc: ink})
	}
	return []core.Node{core.View{TestID: "flow-checks", Style: core.Style{Gap: 4, Padding: core.Symmetric(8, 10), CornerRadius: 8}, StyleFunc: func() core.Style {
		return core.Style{Background: ui.Alpha(colors.Warn(), 0.08), BorderWidth: 1, BorderColor: ui.Alpha(colors.Warn(), 0.25)}
	}, Children: rows}}
}
