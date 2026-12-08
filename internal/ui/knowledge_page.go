package ui

import (
	"fmt"
	"strings"
	"time"

	"chandao/zentaotray/internal/infrastructure/agentflow"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/textview"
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

// knowledgeIndexedEntry keeps the expensive searchable projection out of the
// render path. Search can run on every keystroke without joining, truncating,
// and lowercasing the full knowledge corpus again.
type knowledgeIndexedEntry struct {
	entry      agentflow.KnowledgeEntry
	searchable string
}

func (p knowledgePage) Render(cx *core.Scope) core.Node {
	useWorkbenchTheme(cx)
	colors := ui.ColorsOf(cx)
	entries := core.NewSignal(cx, &[]agentflow.KnowledgeEntry{})
	indexedEntries := core.NewSignalFunc(cx, []knowledgeIndexedEntry{}, nil)
	selected := core.NewSignal(cx, "")
	loading := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")
	editing := core.NewSignal(cx, false)
	title := core.NewSignal(cx, "")
	project := core.NewSignal(cx, "")
	domain := core.NewSignal(cx, "")
	version := core.NewSignal(cx, "")
	kind := core.NewSignal(cx, "business_rule")
	status := core.NewSignal(cx, agentflow.KnowledgeDraft)
	content := core.NewSignal(cx, "")
	tags := core.NewSignal(cx, "")
	evidence := core.NewSignal(cx, "0")
	confidence := core.NewSignal(cx, "0")
	query := core.NewSignal(cx, "")
	statusFilter := core.NewSignal(cx, "")
	kindFilter := core.NewSignal(cx, "")
	detailOpen := core.NewSignal(cx, false)
	visibleLimit := core.NewSignal(cx, 60)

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
			indexed := make([]knowledgeIndexedEntry, 0, len(list))
			for _, entry := range list {
				searchable := entry.Title + " " + entry.Project + " " + entry.Kind + " " + strings.Join(entry.Tags, " ") + " " + strings.Join(entry.SourceKeys, " ") + " " + truncateKnowledge(entry.Content, 800)
				indexed = append(indexed, knowledgeIndexedEntry{entry: entry, searchable: strings.ToLower(searchable)})
			}
			indexedEntries.Set(indexed)
			entries.Set(&list)
		})
	}
	selectEntry := func(entry agentflow.KnowledgeEntry) {
		selected.Set(entry.ID)
		title.Set(entry.Title)
		project.Set(entry.Project)
		domain.Set(entry.Domain)
		version.Set(entry.VersionScope)
		kind.Set(entry.Kind)
		status.Set(entry.Status)
		content.Set(entry.Content)
		tags.Set(strings.Join(entry.Tags, "、"))
		evidence.Set(fmt.Sprint(entry.Evidence))
		confidence.Set(fmt.Sprint(entry.Confidence))
		editing.Set(false)
		detailOpen.Set(true)
	}
	newEntry := func() {
		selected.Set("")
		detailOpen.Set(false)
		title.Set("")
		project.Set("")
		domain.Set("")
		version.Set("")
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
		for _, indexed := range indexedEntries.Get() {
			e := indexed.entry
			if statusFilter.Get() != "" && e.Status != statusFilter.Get() {
				continue
			}
			if kindFilter.Get() != "" && e.Kind != kindFilter.Get() {
				continue
			}
			if strings.Contains(indexed.searchable, needle) {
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
			// The editor currently exposes the human-facing fields only. Preserve
			// structured domain, evidence links and lifecycle metadata when a
			// curated rule card is edited.
			for _, existing := range *entries.Get() {
				if existing.ID == e.ID {
					e.Authority, e.Priority = existing.Authority, existing.Priority
					e.CanonicalKey, e.Domain, e.Scenario = existing.CanonicalKey, existing.Domain, existing.Scenario
					e.Actors, e.Trigger, e.Preconditions = existing.Actors, existing.Trigger, existing.Preconditions
					e.Invariants, e.Actions, e.Exceptions = existing.Invariants, existing.Actions, existing.Exceptions
					if existing.Invariants == existing.Content {
						e.Invariants = e.Content
					}
					e.StateFrom, e.StateTo, e.AppliesTo = existing.StateFrom, existing.StateTo, existing.AppliesTo
					e.VersionScope, e.Lifecycle, e.ConflictGroup = existing.VersionScope, existing.Lifecycle, existing.ConflictGroup
					e.SourceKeys, e.ReuseCount, e.SuccessCount, e.ConflictCount = existing.SourceKeys, existing.ReuseCount, existing.SuccessCount, existing.ConflictCount
					break
				}
			}
		}
		e.Domain, e.VersionScope = strings.TrimSpace(domain.Get()), strings.TrimSpace(version.Get())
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
			detailOpen.Set(false)
		})
	}
	load()
	return core.View{TestID: "knowledge-page", Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0), Gap: 12}, Children: []core.Node{
		pageHeader(cx, "业务知识", func() string {
			return fmt.Sprintf("%d 条知识 · 点击列表项查看详情，草稿可编辑，批准后才参与召回", len(*entries.Get()))
		},
			ui.Button{Text: "新增知识", TestID: "knowledge-new", Variant: ui.ButtonTinted, Icon: lucide.Plus, OnPress: newEntry},
			ui.Button{Text: "刷新", TestID: "knowledge-refresh", Variant: ui.ButtonOutline, Icon: lucide.RefreshCw, OnPress: load}),
		core.Dynamic(func(cx *core.Scope) core.Node { return knowledgeStats(cx, *entries.Get()) }),
		knowledgeEditorDialog(cx, editing, title, project, domain, version, kind, content, tags, evidence, confidence, status, errText, save, func() { editing.Set(false) }, p.props.Flow.KnowledgeProjects),
		core.View{TestID: "knowledge-list", Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0), Gap: 10, Padding: core.All(12), CornerRadius: 12}, StyleFunc: func() core.Style {
			return core.Style{Background: colors.Surface(), BorderWidth: 1, BorderColor: colors.Border()}
		}, Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10}, Children: []core.Node{
				ui.Input{TestID: "knowledge-query", Placeholder: "搜索标题、项目、类型、标签或来源", Value: query.Get, OnChange: func(value string) { query.Set(value); visibleLimit.Set(60) }, Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(180)}},
				knowledgeFilters(cx, statusFilter, func() { visibleLimit.Set(60) }),
			}},
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Wrap: core.Wrap}, Children: []core.Node{
				core.Text{Content: "类型", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
				knowledgeKindFilters(kindFilter, func() { visibleLimit.Set(60) }),
			}},
			core.Dynamic(func(cx *core.Scope) core.Node {
				list := filtered()
				limit := visibleLimit.Get()
				if limit > len(list) {
					limit = len(list)
				}
				rows := make([]core.Node, 0, limit)
				for _, e := range list[:limit] {
					e := e
					rows = append(rows, knowledgeRow(cx, e, selected.Get, func() { selectEntry(e) }))
				}
				if len(rows) == 0 {
					rows = append(rows, core.View{TestID: "knowledge-empty-list", Style: core.Style{Padding: core.All(28), AlignItems: core.AlignCenter}, Children: []core.Node{core.Text{Content: "没有匹配的知识条目", Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)}}})
				}
				children := []core.Node{ui.ScrollView{TestID: "knowledge-scroll", Style: ui.FillRest, ContentStyle: core.Style{Gap: 6, Padding: core.Edges{Right: 4}}, Children: []core.Node{core.Group(rows)}}}
				footer := []core.Node{core.Text{Content: fmt.Sprintf("已显示 %d / 共 %d 条", limit, len(list)), Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)}}
				if limit < len(list) {
					footer = append(footer, ui.Button{Text: "加载更多", TestID: "knowledge-load-more", Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: func() { visibleLimit.Set(limit + 60) }})
				}
				return core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinHeight: core.Pt(0), Gap: 8}, Children: append(children, core.View{Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, AlignItems: core.AlignCenter}, Children: footer})}
			}),
			core.Show{When: func() bool { return errText.Get() != "" }, Then: func(*core.Scope) core.Node { return settingsError(cx, errText.Get, "knowledge-error") }},
		}},
		knowledgeDetailDialog(cx, detailOpen, entries, selected, func() { editing.Set(true); detailOpen.Set(false) }, func() { setStatus(agentflow.KnowledgeApproved) }, func() { setStatus(agentflow.KnowledgeRejected) }, func() { detailOpen.Set(false) }),
	},
	}
}

func knowledgeRow(cx *core.Scope, e agentflow.KnowledgeEntry, selected func() string, onPress func()) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID:  "knowledge-row-" + e.ID,
		Role:    core.RoleButton,
		OnPress: func(core.PressEvent) { onPress() },
		StyleFunc: func() core.Style {
			s := core.Style{Gap: 4, Padding: core.Symmetric(11, 14), CornerRadius: 9, BorderWidth: 1, BorderColor: colors.Border(), Background: colors.Inset()}
			if selected() == e.ID {
				s.BorderColor = colors.Accent()
				s.Background = colors.Surface()
			}
			return s
		},
		Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
				core.Text{Content: e.Title, MaxLines: 1, Style: ui.TypeLabel.Merge(core.Style{FlexGrow: 1, MinWidth: core.Pt(0)}), StyleFunc: ui.Colored(colors.Text)},
				knowledgeBadge(cx, e.Status),
			}},
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, Wrap: core.Wrap}, Children: []core.Node{
				core.Text{Content: e.Project, MaxLines: 1, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
				knowledgeKindBadge(cx, e.Kind),
				core.Text{Content: fmt.Sprintf("置信度 %d · 证据 %d", e.Confidence, e.Evidence), Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
				core.Show{When: func() bool {
					return e.ConflictCount > 0 || (e.Status == agentflow.KnowledgeDraft && (e.Confidence < 60 || e.Evidence < 2))
				}, Then: func(*core.Scope) core.Node { return knowledgeRiskBadge(cx, e) }},
				core.Text{Content: knowledgeTime(e.UpdatedAt), Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
			}},
		},
	}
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

func knowledgeEditorDialog(cx *core.Scope, open *core.Signal[bool], title, project, domain, version, kind, content, tags, evidence, confidence, status, errText *core.Signal[string], save func(), close func(), projects func() []string) core.Node {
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
		ui.Input{TestID: "knowledge-domain", Placeholder: "业务域", Value: domain.Get, OnChange: domain.Set},
		ui.Input{TestID: "knowledge-version", Placeholder: "适用版本", Value: version.Get, OnChange: version.Set},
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
func knowledgeFilters(cx *core.Scope, status *core.Signal[string], reset ...func()) core.Node {
	return core.View{TestID: "knowledge-filters", Style: core.Style{Direction: core.Row, Gap: 5, Wrap: core.Wrap}, Children: []core.Node{knowledgeFilterButton("全部", "", status, reset...), knowledgeFilterButton("待审核", agentflow.KnowledgeDraft, status, reset...), knowledgeFilterButton("已批准", agentflow.KnowledgeApproved, status, reset...), knowledgeFilterButton("已退回", agentflow.KnowledgeRejected, status, reset...)}}
}
func knowledgeFilterButton(label, value string, state *core.Signal[string], reset ...func()) core.Node {
	variant := ui.ButtonOutline
	if state.Get() == value {
		variant = ui.ButtonTinted
	}
	return ui.Button{Text: label, Variant: variant, Size: ui.SizeSmall, OnPress: func() {
		state.Set(value)
		if len(reset) > 0 && reset[0] != nil {
			reset[0]()
		}
	}}
}

func knowledgeKindFilters(state *core.Signal[string], reset ...func()) core.Node {
	return core.View{TestID: "knowledge-kind-filters", Style: core.Style{Direction: core.Row, Gap: 5, Wrap: core.Wrap}, Children: []core.Node{
		knowledgeFilterButton("全部", "", state, reset...),
		knowledgeFilterButton("业务规则", "business_rule", state, reset...),
		knowledgeFilterButton("流程项", "process", state, reset...),
		knowledgeFilterButton("接口约束", "interface", state, reset...),
	}}
}

func knowledgeKindBadge(cx *core.Scope, kind string) core.Node {
	return core.View{Style: core.Style{Padding: core.Symmetric(2, 7), CornerRadius: 10}, StyleFunc: func() core.Style {
		return core.Style{Background: ui.Alpha(ui.ColorsOf(cx).Accent(), .08)}
	}, Children: []core.Node{core.Text{Content: knowledgeKindLabel(kind), Style: ui.TypeCaption, StyleFunc: ui.Colored(ui.ColorsOf(cx).Accent)}}}
}

func knowledgeRiskBadge(cx *core.Scope, entry agentflow.KnowledgeEntry) core.Node {
	label := "低置信度"
	if entry.ConflictCount > 0 {
		label = fmt.Sprintf("%d 个冲突", entry.ConflictCount)
	}
	return core.View{Style: core.Style{Padding: core.Symmetric(2, 7), CornerRadius: 10}, StyleFunc: func() core.Style {
		return core.Style{Background: ui.Alpha(ui.ColorsOf(cx).Warn(), .1)}
	}, Children: []core.Node{core.Text{Content: label, Style: ui.TypeCaption, StyleFunc: ui.Colored(ui.ColorsOf(cx).Warn)}}}
}

func truncateKnowledge(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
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

func knowledgeReadPanel(cx *core.Scope, entries []agentflow.KnowledgeEntry, id string, edit func()) core.Node {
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
		knowledgeStructuredSummary(cx, entry),
		knowledgeRisk(cx, entry),
		core.View{TestID: "knowledge-quality", Style: core.Style{Direction: core.Row, Gap: 8, Wrap: core.Wrap}, Children: []core.Node{
			knowledgeMetric(cx, "置信度", fmt.Sprintf("%d / 100", entry.Confidence)),
			knowledgeMetric(cx, "证据等级", fmt.Sprintf("%d / 3", entry.Evidence)),
			knowledgeMetric(cx, "复用次数", fmt.Sprint(entry.ReuseCount)),
			knowledgeMetric(cx, "更新时间", knowledgeTime(entry.UpdatedAt)),
		}},
		knowledgeTags(cx, entry.Tags),
		flowLabel(cx, "知识正文"),
		core.View{TestID: "knowledge-body-wrap", Style: core.Style{MinWidth: core.Pt(0), MaxWidth: core.Pct(100), FlexShrink: 1}, Children: []core.Node{knowledgeBody(entry.Content)}},
		knowledgeSources(cx, entry.SourceKeys),
	}}
}

func knowledgeStructuredSummary(cx *core.Scope, entry agentflow.KnowledgeEntry) core.Node {
	rows := make([]core.Node, 0, 8)
	add := func(label, value string) {
		if strings.TrimSpace(value) == "" {
			return
		}
		rows = append(rows, core.View{Style: core.Style{Direction: core.Row, Gap: 8, AlignItems: core.AlignStart}, Children: []core.Node{
			core.Text{Content: label, Style: ui.TypeCaption, StyleFunc: ui.Colored(ui.ColorsOf(cx).Muted)},
			core.Text{Content: value, Style: ui.TypeCaption, StyleFunc: ui.Colored(ui.ColorsOf(cx).Text)},
		}})
	}
	add("规范化键", entry.CanonicalKey)
	add("业务域", entry.Domain)
	add("场景", entry.Scenario)
	add("触发", entry.Trigger)
	add("前置条件", entry.Preconditions)
	add("状态", strings.Trim(strings.Join([]string{entry.StateFrom, entry.StateTo}, " → "), " →"))
	add("适用范围", entry.AppliesTo)
	add("版本/生命周期", strings.Trim(strings.Join([]string{entry.VersionScope, entry.Lifecycle}, " · "), " ·"))
	if len(rows) == 0 {
		return core.View{}
	}
	return core.View{TestID: "knowledge-structured-summary", Style: core.Style{Gap: 5, Padding: core.All(10), CornerRadius: 8}, StyleFunc: func() core.Style { return core.Style{Background: ui.ColorsOf(cx).Inset()} }, Children: rows}
}

// knowledgeBody 把正文压回弹窗宽度，超宽表格在表格自己的横向滚动区里滚，
// 而不是把整块正文撑出可视区、右边几列被裁掉。表格的 MinWidth 是内容总宽，
// 不压住最小宽度，min-width:auto 会把这个下限一路传上去。
func knowledgeBody(content string) core.Node {
	return ui.TextView{Markdown: strings.TrimSpace(content), Selectable: true, TestID: "knowledge-body",
		StyleOf: func(part textview.Part) core.Style {
			switch part {
			case textview.PartRoot, textview.PartTable, textview.PartTableScroll:
				return core.Style{MinWidth: core.Pt(0), MaxWidth: core.Pct(100)}
			}
			return core.Style{}
		}}
}

func knowledgeDetailDialog(cx *core.Scope, open *core.Signal[bool], entries *core.Signal[*[]agentflow.KnowledgeEntry], selected *core.Signal[string], edit, approve, reject, close func()) core.Node {
	entry := func() agentflow.KnowledgeEntry {
		if entries.Get() == nil {
			return agentflow.KnowledgeEntry{}
		}
		for _, candidate := range *entries.Get() {
			if candidate.ID == selected.Get() {
				return candidate
			}
		}
		return agentflow.KnowledgeEntry{}
	}
	return ui.Dialog{TestID: "knowledge-detail-dialog", Open: open.Get, OnOpenChange: func(shown bool, _ base.Reason) {
		if !shown {
			close()
		}
	}, Title: "知识详情", StyleFunc: func() core.Style { return detailDialogChrome(cx) }, Children: []core.Node{
		ui.ScrollView{TestID: "knowledge-detail-scroll", Style: ui.FillRest, ContentStyle: core.Style{Gap: 12, Padding: core.Edges{Right: 4}}, Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				current := entry()
				return knowledgeReadPanel(cx, []agentflow.KnowledgeEntry{current}, current.ID, edit)
			}),
		}},
	}, Footer: []core.Node{
		// 审核动作与关闭并排钉在页脚，正文再长也不用滚到底部才能点。
		ui.Button{Text: "批准", TestID: "knowledge-approve", Variant: ui.ButtonPrimary, Disabled: func() bool {
			return entry().ID == "" || entry().Status == agentflow.KnowledgeApproved
		}, OnPress: approve},
		ui.Button{Text: "退回", TestID: "knowledge-reject", Variant: ui.ButtonGhost, Disabled: func() bool {
			return entry().ID == "" || entry().Status == agentflow.KnowledgeRejected
		}, OnPress: reject},
		ui.Button{Text: "关闭", TestID: "knowledge-detail-close", Variant: ui.ButtonOutline, OnPress: close},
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
