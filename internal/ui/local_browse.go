package ui

import (
	"fmt"
	"slices"
	"strings"

	"chandao/zentaotray/internal/domain"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// 本地浏览不持有刷新、登录或服务端接口。输入草稿也不作为列表的依赖。
type localBrowse struct {
	draft, query, project *core.Signal[string]
	projectsOpen          *core.Signal[bool]
	toaster               *ui.Toaster
	// options 是列表的筛选与排序（已延期、优先级、截止日期、排序）；optionsOpen
	// 是它的对话框开着没有。
	options     *core.Signal[listOptions]
	optionsOpen *core.Signal[bool]
}

func newLocalBrowse(cx *core.Scope, toaster *ui.Toaster) *localBrowse {
	return &localBrowse{
		draft: core.NewSignal(cx, ""), query: core.NewSignal(cx, ""), project: core.NewSignal(cx, ""),
		projectsOpen: core.NewSignal(cx, false), toaster: toaster,
		options: core.NewSignal(cx, listOptions{}), optionsOpen: core.NewSignal(cx, false),
	}
}

func projectName(name string) string {
	if name = strings.TrimSpace(name); name != "" {
		return name
	}
	return "未分组"
}

func matchesLocalQuery(item domain.Item, query string) bool {
	if query == "" {
		return true
	}
	if id, ok := strings.CutPrefix(query, "#"); ok {
		return item.ID == id
	}
	if kind, _, ok := strings.Cut(query, ":"); ok && (kind == "task" || kind == "bug" || kind == "story") {
		return item.Key() == query
	}
	return strings.Contains(strings.ToLower(item.Title), query) || strings.Contains(strings.ToLower(projectName(item.Project)), query) || strings.Contains(item.ID, query)
}

// searchBox 是内容区的搜索框（对齐参考应用的圆角搜索框）：输入即筛选，有
// 内容时右端出现清空按钮。按页模式下，输入条件会按需拉取全部未完成指派。
func (b *localBrowse) searchBox(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	focused := core.NewSignal(cx, false)
	set := func(text string) {
		b.draft.Set(text)
		b.query.Set(strings.ToLower(strings.TrimSpace(text)))
	}
	return core.View{
		TestID: "search-box",
		Style: core.Style{
			Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8,
			FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0),
			Height: core.Pt(42), Padding: core.Edges{Left: 12, Right: 10},
			CornerRadius: 8, BorderWidth: 1,
			Background: colors.Field(), BorderColor: colors.FieldBorder(),
		},
		StyleFunc: func() core.Style {
			if focused.Get() {
				return core.Style{BorderColor: colors.Accent(), OutlineWidth: 1, OutlineColor: colors.Accent()}
			}
			return core.Style{BorderColor: colors.FieldBorder()}
		},
		Children: []core.Node{
			ui.Icon(lucide.Search, 17, colors.Accent),
			ui.Input{
				TestID: "local-query", Placeholder: "搜索标题、项目或 #编号",
				Value: b.draft.Get, OnChange: set, ReturnKeyType: core.ReturnKeySearch,
				OnFocus: func() { focused.Set(true) }, OnBlur: func() { focused.Set(false) },
				Style: core.Style{
					FlexGrow: 1, FlexShrink: 1, Height: core.Pt(30),
					Background: core.Transparent, BorderWidth: core.Zero,
					Padding: core.All(core.Zero), FontSize: 14,
					PlaceholderColor: colors.Faint(),
				},
			},
			core.Dynamic(func(cx *core.Scope) core.Node {
				if b.draft.Get() == "" && b.query.Get() == "" {
					return core.View{}
				}
				return ui.IconButton{TestID: "clear-local-query", Icon: lucide.X, Label: "清空搜索", Size: 26, IconSize: 14, OnPress: func() {
					set("")
					showFeedback(b.toaster, ui.ToastSuccess, "已清除搜索", "列表回到分页视图")
				}}
			}),
		},
	}
}

type projectSummary struct {
	name                 string
	tasks, stories, bugs int
}

func summarizeProjects(items []domain.Item) []projectSummary {
	var projects []projectSummary
	index := make(map[string]int)
	for _, item := range items {
		name := projectName(item.Project)
		i, ok := index[name]
		if !ok {
			i = len(projects)
			index[name] = i
			projects = append(projects, projectSummary{name: name})
		}
		switch item.Type {
		case domain.ItemTask:
			projects[i].tasks++
		case domain.ItemStory:
			projects[i].stories++
		case domain.ItemBug:
			projects[i].bugs++
		}
	}
	return projects
}

func snapshotScope(data WorkbenchData) string {
	if !data.Connected && !data.LastSuccess.IsZero() {
		return "离线 · 本机快照 " + data.LastSuccess.Local().Format("01-02 15:04")
	}
	if len(data.Items) == 0 && data.LastSuccess.IsZero() {
		return "暂无本机快照"
	}
	return "本机快照 · 仅指派给我"
}

// overview 渲染项目概览。requestAll 只在按页模式下传入：那时本地只有当前
// 页，统计与筛选都要按需拉全量；全量快照模式（requestAll == nil）直接用
// 已加载的全部事项。
func (b *localBrowse) overview(cx *core.Scope, data func() WorkbenchData, requestAll func()) core.Node {
	paged := requestAll != nil
	return core.Show{When: b.projectsOpen.Get, Then: func(cx *core.Scope) core.Node {
		// 打开概览就按需拉全量：统计要覆盖全部未完成指派，而不是只覆盖
		// 当前已加载页，否则选完项目会少掉大半记录。
		cx.Effect(func() {
			if !paged || !b.projectsOpen.Get() {
				return
			}
			d := data()
			if d.NeedsLogin || d.AllLoaded || d.AllLoading || d.AllError != "" {
				return
			}
			core.Untracked(cx, func() bool { requestAll(); return true })
		})
		// 全量集就绪前先按已加载页统计，界面用描述行说明口径。
		projects := core.NewMemoFunc(cx, func() []projectSummary {
			if d := data(); paged && d.AllLoaded {
				return summarizeProjects(d.AllItems)
			}
			return summarizeProjects(data().Items)
		}, slices.Equal)
		selection := ui.NewSelection(cx, false)
		pick := func(name string) { b.project.Set(name); b.projectsOpen.Set(false) }
		return ui.Dialog{TestID: "project-overview", Title: "项目概览", DescriptionFunc: func() string {
			d := data()
			if !paged {
				return snapshotScope(d) + " · 选择项目查看待办"
			}
			return snapshotScope(d) + " · " + projectOverviewScope(d)
		}, Open: b.projectsOpen.Get, OnOpenChange: func(v bool, _ base.Reason) { b.projectsOpen.Set(v) }, Style: dialogChrome(cx), Children: []core.Node{
			ui.List{Label: "本地项目", TestID: "local-projects", Count: func() int { return len(projects.Get()) }, Key: func(i int) any { return projects.Get()[i].name }, RowLabel: func(i int) string { return projects.Get()[i].name }, Selection: selection, OnSelectionChange: func(s *ui.Selection) {
				for _, k := range s.Keys() {
					if name, ok := k.(string); ok {
						pick(name)
						return
					}
				}
			}, Style: core.Style{Height: core.Pt(240), FlexShrink: 1}, EstimatedSize: 50,
				Empty: core.Text{Content: "没有可汇总的项目", Style: ui.TypeBody}, Row: func(rowCx *core.Scope, row core.ListRow) core.Node {
					return core.Dynamic(func(cx *core.Scope) core.Node {
						list, i := projects.Get(), row.Index()
						if i < 0 || i >= len(list) {
							return core.View{}
						}
						p := list[i]
						return core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), Gap: 4}, Children: []core.Node{core.Text{Content: p.name, MaxLines: 1, Style: ui.TypeLabel}, core.Text{Content: fmt.Sprintf("任务 %d · 需求 %d · Bug %d", p.tasks, p.stories, p.bugs), Style: ui.TypeCaption, StyleFunc: ui.Colored(ui.ColorsOf(cx).Muted)}}}
					})
				}},
		}, Footer: []core.Node{
			core.Show{When: func() bool { return paged && data().AllError != "" && !data().AllLoading }, Then: func(*core.Scope) core.Node {
				return ui.Button{Text: "重试完整统计", TestID: "retry-project-overview", Variant: ui.ButtonOutline, OnPress: requestAll}
			}},
			ui.Button{Text: "关闭", Variant: ui.ButtonOutline, OnPress: func() { b.projectsOpen.Set(false) }},
		}}
	}}
}

// projectOverviewScope 说明概览统计用的是哪一份数据。
func projectOverviewScope(data WorkbenchData) string {
	switch {
	case data.AllLoaded:
		return fmt.Sprintf("全部未完成指派 %d 条", len(data.AllItems))
	case data.AllLoading:
		return "正在加载全部未完成指派…"
	case data.AllError != "":
		return "全部记录加载失败，暂按当前页统计"
	}
	return "暂按当前页统计"
}
