package ui

import (
	"fmt"
	"strings"
	"time"

	"chandao/zentaotray/internal/infrastructure/agentflow"
	"github.com/nsgo-dev/nsgo/base"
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
	editing := core.NewSignal(cx, false)
	title := core.NewSignal(cx, "")
	project := core.NewSignal(cx, "")
	kind := core.NewSignal(cx, "business_rule")
	status := core.NewSignal(cx, agentflow.KnowledgeDraft)
	content := core.NewSignal(cx, "")
	tags := core.NewSignal(cx, "")
	evidence := core.NewSignal(cx, "0")
	confidence := core.NewSignal(cx, "0")
	query := core.NewSignal(cx, "")
	statusFilter := core.NewSignal(cx, "")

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
		editing.Set(false)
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
		editing.Set(true)
	}
	filtered := func() []agentflow.KnowledgeEntry {
		needle := strings.ToLower(strings.TrimSpace(query.Get()))
		out := make([]agentflow.KnowledgeEntry, 0)
		for _, e := range *entries.Get() {
			if statusFilter.Get() != "" && e.Status != statusFilter.Get() {
				continue
			}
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
		evidenceValue, evidenceOK := parseKnowledgeIntRange(evidence.Get(), 0, 3)
		confidenceValue, confidenceOK := parseKnowledgeIntRange(confidence.Get(), 0, 100)
		if !evidenceOK || !confidenceOK {
			errText.Set("证据等级必须是 0-3 的整数，置信度必须是 0-100 的整数")
			return
		}
		e := agentflow.KnowledgeEntry{ID: selected.Get(), Title: title.Get(), Project: project.Get(), Kind: kind.Get(), Status: status.Get(), Content: content.Get(), Tags: splitKnowledge(tags.Get()), Evidence: evidenceValue, Confidence: confidenceValue}
		if e.ID != "" {
			// Any edit to an approved entry must pass human review again.
			e.Status = agentflow.KnowledgeDraft
		}
		p.props.Flow.SaveKnowledgeEntry(e, func(err string) {
			if err != "" {
				errText.Set(err)
				return
			}
			status.Set(agentflow.KnowledgeDraft)
			editing.Set(false)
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
			editing.Set(false)
		})
	}
	load()
	return core.View{TestID: "knowledge-page", Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0), Gap: 12}, Children: []core.Node{
		pageHeader(cx, "业务知识", func() string {
			return fmt.Sprintf("%d 条知识 · 草稿可编辑，批准后才参与召回", len(*entries.Get()))
		},
			ui.Button{Text: "新增知识", TestID: "knowledge-new", Variant: ui.ButtonTinted, Icon: lucide.Plus, OnPress: newEntry},
			ui.Button{Text: "刷新", TestID: "knowledge-refresh", Variant: ui.ButtonOutline, Icon: lucide.RefreshCw, OnPress: load}),
		knowledgeStats(cx, *entries.Get()),
		knowledgeEditorDialog(cx, editing, title, project, kind, content, tags, evidence, confidence, status, errText, save, func() { editing.Set(false) }, p.props.Flow.KnowledgeProjects),
		core.View{Style: core.Style{Direction: core.Row, FlexGrow: 1, FlexShrink: 1, MinHeight: core.Pt(0), Gap: 12}, Children: []core.Node{
			core.View{TestID: "knowledge-list", Style: core.Style{Width: core.Pt(330), FlexShrink: 0, MinHeight: core.Pt(0), Gap: 8}, Children: []core.Node{
				ui.Input{TestID: "knowledge-query", Placeholder: "搜索标题、项目或内容", Value: query.Get, OnChange: query.Set},
				knowledgeFilters(cx, statusFilter),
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
				core.Show{When: func() bool { return selected.Get() != "" }, Then: func(cx *core.Scope) core.Node {
					return knowledgeReadPanel(cx, *entries.Get(), selected.Get(), func() { editing.Set(true) }, func() { setStatus(agentflow.KnowledgeApproved) }, func() { setStatus(agentflow.KnowledgeRejected) })
				}},
				core.Show{When: func() bool { return selected.Get() == "" }, Then: func(cx *core.Scope) core.Node {
					return core.View{TestID: "knowledge-empty-editor", Style: ui.FillRest.Merge(core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}), Children: []core.Node{core.Text{Content: "选择一条知识开始审核，或点击「新增知识」创建草稿。", Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)}}}
				}},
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
	}, Children: []core.Node{core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{core.Text{Content: e.Title, MaxLines: 2, Style: ui.TypeLabel.Merge(core.Style{FlexGrow: 1, MinWidth: core.Pt(0)}), StyleFunc: ui.Colored(colors.Text)}, knowledgeBadge(cx, e.Status)}}, core.Text{Content: e.Project + " · " + knowledgeKindLabel(e.Kind), MaxLines: 1, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)}, core.Text{Content: fmt.Sprintf("置信度 %d · 证据 %d · %s", e.Confidence, e.Evidence, knowledgeTime(e.UpdatedAt)), MaxLines: 1, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)}}}
}

func knowledgeStats(cx *core.Scope, entries []agentflow.KnowledgeEntry) core.Node {
	draft, approved, rejected, total := 0, 0, 0, 0
	for _, e := range entries {
		switch e.Status {
		case agentflow.KnowledgeDraft:
			draft++
		case agentflow.KnowledgeApproved:
			approved++
		case agentflow.KnowledgeRejected:
			rejected++
		}
		total += e.Confidence
	}
	avg := 0
	if len(entries) > 0 {
		avg = total / len(entries)
	}
	return core.View{TestID: "knowledge-stats", Style: core.Style{Direction: core.Row, Gap: 8, Wrap: core.Wrap}, Children: []core.Node{knowledgeStat(cx, "待审核", draft, ui.ColorsOf(cx).Warn), knowledgeStat(cx, "已批准", approved, ui.ColorsOf(cx).Accent), knowledgeStat(cx, "已退回", rejected, ui.ColorsOf(cx).Danger), knowledgeStat(cx, "平均置信度", avg, ui.ColorsOf(cx).Text)}}
}
func knowledgeStat(cx *core.Scope, label string, value int, color func() core.Color) core.Node {
	c := ui.ColorsOf(cx)
	return core.View{Style: core.Style{Direction: core.Row, Gap: 6, Padding: core.Symmetric(6, 10), CornerRadius: 8}, StyleFunc: func() core.Style {
		return core.Style{Background: ui.Alpha(color(), .08), BorderWidth: 1, BorderColor: ui.Alpha(color(), .2)}
	}, Children: []core.Node{core.Text{Content: label, Style: ui.TypeCaption, StyleFunc: ui.Colored(c.Muted)}, core.Text{Content: fmt.Sprint(value), Style: ui.TypeLabel, StyleFunc: ui.Colored(color)}}}
}

func knowledgeEditorDialog(cx *core.Scope, open *core.Signal[bool], title, project, kind, content, tags, evidence, confidence, status, errText *core.Signal[string], save func(), close func(), projects func() []string) core.Node {
	options := []ui.Option[string]{}
	if projects != nil {
		for _, name := range projects() {
			options = append(options, ui.Option[string]{Value: name, Label: name})
		}
	}
	projectField := core.Node(ui.Input{TestID: "knowledge-project", Placeholder: "项目名称", Value: project.Get, OnChange: project.Set})
	if len(options) > 0 {
		projectField = ui.Select[string]{TestID: "knowledge-project", Placeholder: "选择项目", Searchable: true, SearchPlaceholder: "搜索项目", Value: project.Get, OnChange: project.Set, Options: options}
	}
	return ui.Dialog{TestID: "knowledge-editor-dialog", Open: open.Get, OnOpenChange: func(shown bool, _ base.Reason) {
		if !shown {
			close()
		}
	}, TitleFunc: func() string {
		if status.Get() == agentflow.KnowledgeDraft && title.Get() == "" {
			return "新增知识草稿"
		}
		return "编辑知识草稿"
	}, StyleFunc: func() core.Style { return dialogChrome(cx) }, Children: []core.Node{
		ui.Input{TestID: "knowledge-title", Placeholder: "知识标题", Value: title.Get, OnChange: title.Set},
		projectField,
		ui.Input{TestID: "knowledge-kind", Placeholder: "知识类型", Value: kind.Get, OnChange: kind.Set},
		ui.Input{TestID: "knowledge-tags", Placeholder: "标签，用逗号或顿号分隔", Value: tags.Get, OnChange: tags.Set},
		ui.Input{TestID: "knowledge-content", Placeholder: "业务规则、验收标准或决策依据", Multiline: true, Value: content.Get, OnChange: content.Set, Style: core.Style{MinHeight: core.Pt(180)}},
		core.View{Style: core.Style{Direction: core.Row, Gap: 8}, Children: []core.Node{ui.Input{TestID: "knowledge-evidence", Placeholder: "证据等级 0-3", Value: evidence.Get, OnChange: evidence.Set}, ui.Input{TestID: "knowledge-confidence", Placeholder: "置信度 0-100", Value: confidence.Get, OnChange: confidence.Set}}},
		core.Show{When: func() bool { return len(options) == 0 }, Then: func(*core.Scope) core.Node {
			return flowHint(cx, "项目列表暂不可用，可先输入项目名称；保存时会再次校验项目目录。")
		}},
		core.Show{When: func() bool { return errText.Get() != "" }, Then: func(*core.Scope) core.Node { return settingsError(cx, errText.Get, "knowledge-error") }},
	}, Footer: []core.Node{ui.Button{Text: "取消", TestID: "knowledge-edit-cancel", Variant: ui.ButtonGhost, OnPress: close}, ui.Button{Text: "保存草稿", TestID: "knowledge-save", Variant: ui.ButtonTinted, Disabled: func() bool {
		return strings.TrimSpace(content.Get()) == "" || strings.TrimSpace(project.Get()) == ""
	}, OnPress: save}}}
}
func knowledgeFilters(cx *core.Scope, status *core.Signal[string]) core.Node {
	return core.View{TestID: "knowledge-filters", Style: core.Style{Direction: core.Row, Gap: 5, Wrap: core.Wrap}, Children: []core.Node{knowledgeFilterButton("全部", "", status), knowledgeFilterButton("待审核", agentflow.KnowledgeDraft, status), knowledgeFilterButton("已批准", agentflow.KnowledgeApproved, status), knowledgeFilterButton("已退回", agentflow.KnowledgeRejected, status)}}
}
func knowledgeFilterButton(label, value string, state *core.Signal[string]) core.Node {
	variant := ui.ButtonOutline
	if state.Get() == value {
		variant = ui.ButtonTinted
	}
	return ui.Button{Text: label, Variant: variant, Size: ui.SizeSmall, OnPress: func() { state.Set(value) }}
}
func knowledgeKindLabel(kind string) string {
	if kind == "business_rule" {
		return "业务规则"
	}
	return kind
}
func knowledgeTime(value time.Time) string {
	if value.IsZero() {
		return "—"
	}
	return value.Local().Format("01-02 15:04")
}
func knowledgeBadge(cx *core.Scope, value string) core.Node {
	c := ui.ColorsOf(cx)
	ink := c.Muted
	switch value {
	case agentflow.KnowledgeDraft:
		ink = c.Warn
	case agentflow.KnowledgeApproved:
		ink = c.Accent
	case agentflow.KnowledgeRejected:
		ink = c.Danger
	}
	return core.View{Style: core.Style{Padding: core.Symmetric(2, 8), CornerRadius: 12, BorderWidth: 1}, StyleFunc: func() core.Style {
		return core.Style{Background: ui.Alpha(ink(), .1), BorderColor: ui.Alpha(ink(), .25)}
	}, Children: []core.Node{core.Text{Content: knowledgeStatusLabel(value), Style: ui.TypeCaption, StyleFunc: ui.Colored(ink)}}}
}
func knowledgeStatusLabel(value string) string {
	switch value {
	case agentflow.KnowledgeDraft:
		return "待审核"
	case agentflow.KnowledgeApproved:
		return "已批准"
	case agentflow.KnowledgeRejected:
		return "已退回"
	}
	return value
}

func knowledgeReadPanel(cx *core.Scope, entries []agentflow.KnowledgeEntry, id string, edit, approve, reject func()) core.Node {
	colors := ui.ColorsOf(cx)
	var entry agentflow.KnowledgeEntry
	for _, candidate := range entries {
		if candidate.ID == id {
			entry = candidate
			break
		}
	}
	return core.View{TestID: "knowledge-read-view", Style: core.Style{Gap: 10}, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
			core.Text{Content: entry.Title, Role: core.RoleHeader, Style: ui.TypeHeading.Merge(core.Style{FlexGrow: 1, MinWidth: core.Pt(0)})},
			knowledgeBadge(cx, entry.Status),
			ui.Button{Text: "编辑", TestID: "knowledge-edit", Variant: ui.ButtonOutline, Icon: lucide.Pencil, OnPress: edit},
		}},
		core.Text{Content: entry.Project + " · " + knowledgeKindLabel(entry.Kind), Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
		knowledgeRisk(cx, entry),
		core.View{TestID: "knowledge-quality", Style: core.Style{Direction: core.Row, Gap: 8, Wrap: core.Wrap}, Children: []core.Node{
			knowledgeMetric(cx, "置信度", fmt.Sprintf("%d / 100", entry.Confidence)),
			knowledgeMetric(cx, "证据等级", fmt.Sprintf("%d / 3", entry.Evidence)),
			knowledgeMetric(cx, "复用次数", fmt.Sprint(entry.ReuseCount)),
			knowledgeMetric(cx, "更新时间", knowledgeTime(entry.UpdatedAt)),
		}},
		knowledgeTags(cx, entry.Tags),
		flowLabel(cx, "知识正文"),
		ui.TextView{Markdown: strings.TrimSpace(entry.Content), Selectable: true},
		knowledgeSources(cx, entry.SourceKeys),
		core.View{TestID: "knowledge-review-actions", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Edges{Top: 10}}, StyleFunc: func() core.Style { return core.Style{BorderColor: colors.Line(), Borders: core.Edges{Top: 1}} }, Children: []core.Node{
			ui.Button{Text: "批准", TestID: "knowledge-approve", Variant: ui.ButtonPrimary, Disabled: func() bool { return entry.Status == agentflow.KnowledgeApproved }, OnPress: approve},
			ui.Button{Text: "退回", TestID: "knowledge-reject", Variant: ui.ButtonGhost, Disabled: func() bool { return entry.Status == agentflow.KnowledgeRejected }, OnPress: reject},
		}},
	}}
}

func knowledgeRisk(cx *core.Scope, entry agentflow.KnowledgeEntry) core.Node {
	if entry.ConflictCount > 0 {
		return flowNotice(cx, fmt.Sprintf("该条知识存在 %d 次冲突记录，建议先处理冲突再批准。", entry.ConflictCount), ui.ColorsOf(cx).Danger, "knowledge-risk")
	}
	if entry.Status == agentflow.KnowledgeDraft && (entry.Confidence < 60 || entry.Evidence < 2) {
		return flowNotice(cx, "证据或置信度偏低，批准前建议回看来源流程。", ui.ColorsOf(cx).Warn, "knowledge-risk")
	}
	return core.View{}
}

func knowledgeMetric(cx *core.Scope, label, value string) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{Style: core.Style{Gap: 2, Padding: core.Symmetric(7, 10), CornerRadius: 8}, StyleFunc: func() core.Style { return core.Style{Background: colors.Inset()} }, Children: []core.Node{
		core.Text{Content: label, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
		core.Text{Content: value, Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Text)},
	}}
}

func knowledgeTags(cx *core.Scope, tags []string) core.Node {
	colors := ui.ColorsOf(cx)
	children := []core.Node{core.Text{Content: "标签", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)}}
	if len(tags) == 0 {
		children = append(children, flowHint(cx, "未设置"))
	} else {
		for _, tag := range tags {
			children = append(children, knowledgeBadge(cx, tag))
		}
	}
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Wrap: core.Wrap}, Children: children}
}

func knowledgeSources(cx *core.Scope, sources []string) core.Node {
	if len(sources) == 0 {
		return flowHint(cx, "暂无来源流程记录")
	}
	return core.Text{TestID: "knowledge-sources", Content: "来源流程：" + strings.Join(sources, "、"), MaxLines: 3, Selectable: core.SelectableOn, Style: ui.TypeCaption, StyleFunc: ui.Colored(ui.ColorsOf(cx).Muted)}
}

func splitKnowledge(raw string) []string {
	return strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == '，' || r == '、' || r == '\n' })
}
func parseKnowledgeInt(raw string) int {
	n, _ := parseKnowledgeIntRange(raw, -1<<31, 1<<31-1)
	return n
}

func parseKnowledgeIntRange(raw string, min, max int) (int, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, false
	}
	var n int
	if _, err := fmt.Sscan(raw, &n); err != nil || n < min || n > max {
		return 0, false
	}
	return n, true
}
