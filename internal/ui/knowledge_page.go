package ui

import (
	"fmt"
	"strings"

	"chandao/zentaotray/internal/infrastructure/agentflow"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// knowledgePage exposes the project knowledge database as an ordinary workbench
// page: entries can be browsed, edited, added and moved through review states.
type knowledgePage struct {
	props   WorkbenchProps
	toaster *ui.Toaster
}

func (p knowledgePage) Render(cx *core.Scope) core.Node {
	useWorkbenchTheme(cx)
	colors := ui.ColorsOf(cx)
	entries := core.NewSignal(cx, &[]agentflow.KnowledgeEntry{})
	selected := core.NewSignal(cx, "")
	loading := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")
	title := core.NewSignal(cx, "")
	project := core.NewSignal(cx, "")
	kind := core.NewSignal(cx, "business_rule")
	status := core.NewSignal(cx, agentflow.KnowledgeDraft)
	content := core.NewSignal(cx, "")
	tags := core.NewSignal(cx, "")
	evidence := core.NewSignal(cx, "0")
	confidence := core.NewSignal(cx, "0")
	query := core.NewSignal(cx, "")

	load := func() {
		if p.props.Flow.LoadKnowledge == nil {
			return
		}
		loading.Set(true)
		errText.Set("")
		p.props.Flow.LoadKnowledge(func(list []agentflow.KnowledgeEntry, err string) {
			if cx.Disposed() {
				return
			}
			loading.Set(false)
			if err != "" {
				errText.Set(err)
				return
			}
			entries.Set(&list)
		})
	}
	selectEntry := func(entry agentflow.KnowledgeEntry) {
		selected.Set(entry.ID)
		title.Set(entry.Title)
		project.Set(entry.Project)
		kind.Set(entry.Kind)
		status.Set(entry.Status)
		content.Set(entry.Content)
		tags.Set(strings.Join(entry.Tags, "、"))
		evidence.Set(fmt.Sprint(entry.Evidence))
		confidence.Set(fmt.Sprint(entry.Confidence))
	}
	newEntry := func() {
		selected.Set("")
		title.Set("")
		project.Set("")
		kind.Set("business_rule")
		status.Set(agentflow.KnowledgeDraft)
		content.Set("")
		tags.Set("")
		evidence.Set("0")
		confidence.Set("0")
	}
	filtered := func() []agentflow.KnowledgeEntry {
		needle := strings.ToLower(strings.TrimSpace(query.Get()))
		if needle == "" {
			return *entries.Get()
		}
		out := make([]agentflow.KnowledgeEntry, 0)
		for _, e := range *entries.Get() {
			if strings.Contains(strings.ToLower(e.Title+" "+e.Project+" "+e.Content), needle) {
				out = append(out, e)
			}
		}
		return out
	}
	save := func() {
		if p.props.Flow.SaveKnowledgeEntry == nil {
			return
		}
		e := agentflow.KnowledgeEntry{ID: selected.Get(), Title: title.Get(), Project: project.Get(), Kind: kind.Get(), Status: status.Get(), Content: content.Get(), Tags: splitKnowledge(tags.Get()), Evidence: parseKnowledgeInt(evidence.Get()), Confidence: parseKnowledgeInt(confidence.Get())}
		if e.ID != "" {
			// Any edit to an approved entry must pass human review again.
			e.Status = agentflow.KnowledgeDraft
		}
		p.props.Flow.SaveKnowledgeEntry(e, func(err string) {
			if err != "" {
				errText.Set(err)
				return
			}
			load()
			if p.toaster != nil {
				showFeedback(p.toaster, ui.ToastSuccess, "业务知识已保存", "")
			}
		})
	}
	setStatus := func(next string) {
		if selected.Get() == "" || p.props.Flow.SetKnowledgeStatus == nil {
			return
		}
		p.props.Flow.SetKnowledgeStatus(selected.Get(), next, func(err string) {
			if err != "" {
				errText.Set(err)
				return
			}
			status.Set(next)
			load()
		})
	}
	load()
	return core.View{TestID: "knowledge-page", Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0), Gap: 12}, Children: []core.Node{
		pageHeader(cx, "业务知识", func() string {
			return fmt.Sprintf("%d 条知识 · 草稿可编辑，批准后才参与召回", len(*entries.Get()))
		},
			ui.Button{Text: "新增知识", TestID: "knowledge-new", Variant: ui.ButtonTinted, Icon: lucide.Plus, OnPress: newEntry},
			ui.Button{Text: "刷新", TestID: "knowledge-refresh", Variant: ui.ButtonOutline, Icon: lucide.RefreshCw, OnPress: load}),
		core.View{Style: core.Style{Direction: core.Row, FlexGrow: 1, FlexShrink: 1, MinHeight: core.Pt(0), Gap: 12}, Children: []core.Node{
			core.View{TestID: "knowledge-list", Style: core.Style{Width: core.Pt(330), FlexShrink: 0, MinHeight: core.Pt(0), Gap: 8}, Children: []core.Node{
				ui.Input{TestID: "knowledge-query", Placeholder: "搜索标题、项目或内容", Value: query.Get, OnChange: query.Set},
				ui.ScrollView{Style: ui.FillRest, ContentStyle: core.Style{Gap: 6}, Children: []core.Node{core.Dynamic(func(*core.Scope) core.Node {
					rows := make([]core.Node, 0)
					for _, e := range filtered() {
						e := e
						rows = append(rows, knowledgeRow(cx, e, selected.Get, func() { selectEntry(e) }))
					}
					return core.Group(rows)
				})}},
			}},
			core.View{TestID: "knowledge-editor", Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0), Gap: 8, Padding: core.All(14), CornerRadius: 10}, StyleFunc: func() core.Style {
				return core.Style{Background: colors.Surface(), BorderWidth: 1, BorderColor: colors.Border()}
			}, Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, Gap: 8}, Children: []core.Node{ui.Input{TestID: "knowledge-title", Placeholder: "标题", Value: title.Get, OnChange: title.Set, Style: core.Style{FlexGrow: 1}}, ui.Input{TestID: "knowledge-project", Placeholder: "项目", Value: project.Get, OnChange: project.Set, Style: core.Style{Width: core.Pt(180)}}}},
				core.View{Style: core.Style{Direction: core.Row, Gap: 8}, Children: []core.Node{ui.Input{TestID: "knowledge-kind", Placeholder: "类型", Value: kind.Get, OnChange: kind.Set, Style: core.Style{Width: core.Pt(180)}}, ui.Input{TestID: "knowledge-tags", Placeholder: "标签，用逗号或顿号分隔", Value: tags.Get, OnChange: tags.Set, Style: core.Style{FlexGrow: 1}}}},
				ui.Input{TestID: "knowledge-content", Placeholder: "业务规则、验收标准或决策依据", Multiline: true, Value: content.Get, OnChange: content.Set, Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(220)}},
				core.View{Style: core.Style{Direction: core.Row, Gap: 8}, Children: []core.Node{ui.Input{TestID: "knowledge-evidence", Placeholder: "证据等级", Value: evidence.Get, OnChange: evidence.Set, Style: core.Style{Width: core.Pt(120)}}, ui.Input{TestID: "knowledge-confidence", Placeholder: "置信度 0-100", Value: confidence.Get, OnChange: confidence.Set, Style: core.Style{Width: core.Pt(140)}}, core.Text{ContentFunc: func() string { return "状态：" + status.Get() }, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)}}},
				core.View{Style: core.Style{Direction: core.Row, Gap: 8, Wrap: core.Wrap}, Children: []core.Node{ui.Button{Text: "保存", TestID: "knowledge-save", Variant: ui.ButtonTinted, OnPress: save, Disabled: func() bool { return strings.TrimSpace(content.Get()) == "" || strings.TrimSpace(project.Get()) == "" }}, ui.Button{Text: "批准", TestID: "knowledge-approve", Variant: ui.ButtonOutline, OnPress: func() { setStatus(agentflow.KnowledgeApproved) }, Disabled: func() bool { return selected.Get() == "" }}, ui.Button{Text: "退回", TestID: "knowledge-reject", Variant: ui.ButtonGhost, OnPress: func() { setStatus(agentflow.KnowledgeRejected) }, Disabled: func() bool { return selected.Get() == "" }}}},
				core.Show{When: func() bool { return errText.Get() != "" }, Then: func(*core.Scope) core.Node { return settingsError(cx, errText.Get, "knowledge-error") }},
			}},
		}},
	},
	}
}

func knowledgeRow(cx *core.Scope, e agentflow.KnowledgeEntry, selected func() string, onPress func()) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{TestID: "knowledge-row-" + e.ID, Role: core.RoleButton, OnPress: func(core.PressEvent) { onPress() }, StyleFunc: func() core.Style {
		s := core.Style{Gap: 3, Padding: core.Symmetric(9, 10), CornerRadius: 8, BorderWidth: 1, BorderColor: colors.Border(), Background: colors.Inset()}
		if selected() == e.ID {
			s.BorderColor = colors.Accent()
			s.Background = colors.Surface()
		}
		return s
	}, Children: []core.Node{core.Text{Content: e.Title, MaxLines: 2, Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Text)}, core.Text{Content: e.Project + " · " + e.Status, MaxLines: 1, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)}}}
}

func splitKnowledge(raw string) []string {
	return strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == '，' || r == '、' || r == '\n' })
}
func parseKnowledgeInt(raw string) int { var n int; fmt.Sscan(strings.TrimSpace(raw), &n); return n }
