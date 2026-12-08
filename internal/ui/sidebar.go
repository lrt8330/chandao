package ui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"chandao/zentaotray/internal/application"
	"chandao/zentaotray/internal/domain"
)

// sidebarWidth 是左侧导航栏的宽度，与参考应用一致。
const sidebarWidth core.Points = 196

// sidebarWindowWidth 是窗口窄于这个宽度时收起导航栏的阈值：收起后内容区
// 占满窗口，由搜索行里的按钮临时展开。
const sidebarWindowWidth core.Points = 720

// sidebarRow 是导航栏里的一行：图标、文字、可选的计数与按下动作。
type sidebarRow struct {
	icon     func() *core.SVG
	label    string
	testID   string
	count    func() int
	selected func() bool
	onPress  func()
}

// sidebarModel 汇集导航栏要读的状态与要触发的动作，由工作台装配。
type sidebarModel struct {
	props       WorkbenchProps
	kpis        func() kpiCounts
	browse      *localBrowse
	changesOnly *core.Signal[bool]
	// othersOnly 是「其它」范围；others 是它的记录（计数用）。按页模式下才有。
	othersOnly   *core.Signal[bool]
	others       func() []domain.Item
	settingsOpen *core.Signal[bool]
	pickerOpen   *core.Signal[bool]
	// panel 是右侧内容区当前显示的那一页：导航行改它，选中态也按它判断。
	panel *core.Signal[workbenchPanel]
	// afterPress 在任意一行按下后调用，窄窗口用它收起临时展开的导航栏。
	afterPress func()
}

// allProjects 是当前拿得到的全部项目，按首次出现的顺序排（与列表分组、
// 「项目概览」一致）：按页模式已拿到全量集就用全量集，否则只用已加载的。
func allProjects(data WorkbenchData) []projectSummary {
	items := data.Items
	if data.AllLoaded {
		items = data.AllItems
	}
	return summarizeProjects(items)
}

// sidebarProjectRows 是导航栏「项目」分组里列出的项目：只有用户在「选择
// 显示的项目」里标识过的，顺序沿用「项目概览」的顺序，不另外排序；标识了
// 但当前数据里没有的项目排在最后。
func sidebarProjectRows(settings application.SidebarSettings, projects []projectSummary) []projectSummary {
	rows := make([]projectSummary, 0, len(settings.Projects))
	for _, project := range projects {
		if settings.Marked(project.name) {
			rows = append(rows, project)
		}
	}
	for _, name := range settings.Projects {
		// 手改过的状态文件里可能混进空白项，这里不给它画成空行。
		name = strings.TrimSpace(name)
		if name == "" || slices.ContainsFunc(projects, func(p projectSummary) bool { return p.name == name }) {
			continue
		}
		rows = append(rows, projectSummary{name: name})
	}
	return rows
}

func (m sidebarModel) row(icon func() *core.SVG, label, testID string, count func() int, selected func() bool, onPress func()) sidebarRow {
	return sidebarRow{icon: icon, label: label, testID: testID, count: count, selected: selected, onPress: func() {
		onPress()
		if m.afterPress != nil {
			m.afterPress()
		}
	}}
}

// workbenchSidebar 是与「工作助手」同款的左侧导航栏：白底、右侧一条细线，
// 分组标题下是「图标 + 文字 + 计数」的导航行，选中行铺一层强调色并在左侧
// 压一条竖线；「设置」固定在底部。分组依次是 工作台 → 项目 → 处理 → 系统，
// 除「选择显示的项目」「项目概览」「设置」开面板外，每一行都是右侧内容区
// 的一页。调用方放在 Dynamic 里，数据变化时重建。
func workbenchSidebar(cx *core.Scope, m sidebarModel) core.Node {
	colors := ui.ColorsOf(cx)
	// 导航栏里的滚动条只在滚动时出现，不像详情那样常显。
	bars := ui.ScrollbarTheme(cx)
	bars.Mode = base.ScrollbarScrolling
	base.SetScrollbarTheme(cx, bars)

	data := m.props.data()
	onList := func() bool { return m.panel.Get() == panelList }
	allScope := func() bool {
		return onList() && !m.changesOnly.Get() && !m.othersOnly.Get() && m.browse.project.Get() == ""
	}
	// add 把一行导航项追加进滚动区。
	rows := []core.Node{sidebarSection(cx, "工作台", 0)}
	add := func(row sidebarRow) { rows = append(rows, sidebarNavRow(cx, row)) }
	add(m.row(lucide.ListTodo, "全部指派", "nav-assigned", func() int { return m.kpis().total }, allScope, func() {
		m.panel.Set(panelList)
		m.changesOnly.Set(false)
		m.othersOnly.Set(false)
		m.browse.project.Set("")
	}))
	add(m.row(lucide.Clock, "本轮变化", "nav-changes", func() int { return len(m.props.data().Changes) }, func() bool { return onList() && m.changesOnly.Get() }, func() {
		// 在别的页上按它：回到列表看本轮变化；已在列表上：切换只看变化。
		toggle := onList() && m.changesOnly.Get()
		m.panel.Set(panelList)
		m.othersOnly.Set(false)
		m.changesOnly.Set(!toggle)
	}))
	// 「其它」是本机留存、已不在当前指派里的记录，只有按页模式才分得出来
	// （要靠全量集判断哪些还在指派里）。计数要等全量集到位，到位前只显示名称。
	if m.props.OnLoadPage != nil && m.props.OnLoadAll != nil {
		var count func() int
		if data.AllLoaded {
			count = func() int { return len(m.others()) }
		}
		add(m.row(lucide.Archive, "其它", "nav-others", count, func() bool { return onList() && m.othersOnly.Get() }, func() {
			m.panel.Set(panelList)
			m.changesOnly.Set(false)
			m.browse.project.Set("")
			m.othersOnly.Set(true)
		}))
	}
	// 下面三页在右侧内容区里切换，数据在进入页面时读取。
	if !data.NeedsLogin && m.props.OnLoadReviewItems != nil {
		add(m.row(lucide.BookOpenCheck, "待我评审", "nav-review", nil, func() bool { return m.panel.Get() == panelReview }, func() {
			m.panel.Set(panelReview)
		}))
	}
	if !data.NeedsLogin && m.props.OnLoadMyDashboard != nil && m.props.OnLoadMyListView != nil {
		add(m.row(lucide.LayoutDashboard, "我的", "nav-my", nil, func() bool { return m.panel.Get() == panelMine }, func() {
			m.panel.Set(panelMine)
		}))
	}
	if m.props.NotifyHistory != nil {
		add(m.row(lucide.ChartLine, "报表", "nav-report", nil, func() bool { return m.panel.Get() == panelReport }, func() {
			m.panel.Set(panelReport)
		}))
	}

	// 「项目」只列用户标识过的，由用户决定导航栏里出现哪几个；没标识过时
	// 这一组只有两个入口。项目行的计数要覆盖全部未完成指派：全量快照模式
	// 直接数已加载的事项；按页模式拿到全量集之前不显示，免得把不在当前页
	// 的项目数成 0。
	rows = append(rows, sidebarSection(cx, "项目", 16))
	countable := m.props.OnLoadPage == nil || data.AllLoaded
	for _, project := range sidebarProjectRows(data.Sidebar, allProjects(data)) {
		project := project
		var count func() int
		if countable {
			total := project.tasks + project.stories + project.bugs
			count = func() int { return total }
		}
		add(m.row(lucide.Tag, project.name, "nav-project-"+project.name, count,
			func() bool { return onList() && m.browse.project.Get() == project.name }, func() {
				m.panel.Set(panelList)
				m.browse.project.Set(project.name)
			}))
	}
	add(m.row(lucide.ListChecks, "选择显示的项目", "open-project-picker", nil, m.pickerOpen.Get, func() { m.pickerOpen.Set(true) }))
	add(m.row(lucide.FolderSearch, "项目概览", "open-projects", nil, m.browse.projectsOpen.Get, func() { m.browse.projectsOpen.Set(true) }))

	// 「处理」「系统」两组的每一行也是右侧内容区的一页；「处理流程」带着等人
	// 处理的流程数（方案待确认、基线未过、执行失败、结果待确认、写回待定）。
	rows = append(rows, sidebarSection(cx, "处理", 16))
	add(m.row(lucide.Bot, "智能体", "nav-agents", nil, func() bool { return m.panel.Get() == panelAgents }, func() {
		m.panel.Set(panelAgents)
	}))
	if m.props.Flow.Start != nil {
		add(m.row(lucide.Activity, "处理流程", "nav-flows", func() int {
			waiting := 0
			for _, record := range m.props.data().Flows {
				if record.Stage.Waiting() {
					waiting++
				}
			}
			return waiting
		}, func() bool { return m.panel.Get() == panelFlows }, func() {
			m.panel.Set(panelFlows)
		}))
	}
	if m.props.Flow.LoadKnowledge != nil {
		add(m.row(lucide.BookOpen, "业务知识", "nav-knowledge", nil, func() bool { return m.panel.Get() == panelKnowledge }, func() {
			m.panel.Set(panelKnowledge)
		}))
	}

	if m.props.NotifyHistory != nil || m.props.OnLoadLogs != nil {
		rows = append(rows, sidebarSection(cx, "系统", 16))
		if m.props.NotifyHistory != nil {
			add(m.row(lucide.Bell, "通知", "nav-notify", nil, func() bool { return m.panel.Get() == panelNotify }, func() {
				m.panel.Set(panelNotify)
			}))
		}
		if m.props.OnLoadLogs != nil {
			add(m.row(lucide.ScrollText, "日志", "nav-logs", nil, func() bool { return m.panel.Get() == panelLogs }, func() {
				m.panel.Set(panelLogs)
			}))
		}
	}

	return core.View{
		TestID: "workbench-sidebar",
		Style: core.Style{
			Width: core.Pt(sidebarWidth), FlexShrink: 0, Direction: core.Column, Gap: 8,
			Padding:    core.Edges{Top: 18, Bottom: 12, Left: 12, Right: 12},
			Background: colors.Surface(), BorderColor: colors.Line(), Borders: core.Edges{Right: 1},
		},
		Children: []core.Node{
			ui.ScrollView{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinHeight: core.Pt(0)}, ContentStyle: core.Style{Gap: 3}, Children: rows},
			core.View{Style: core.Style{Height: core.Pt(1), Background: colors.Line()}},
			sidebarNavRow(cx, m.row(lucide.Settings, "设置", "open-settings", nil, m.settingsOpen.Get, func() { m.settingsOpen.Set(true) })),
		},
	}
}

// sidebarProjectPicker 是「选择显示的项目」面板：列出当前拿得到的全部项目，
// 勾选的显示在导航栏「项目」分组里。项目可能有上百个，顶部可以搜索；勾选
// 即时生效并通过 save 保存。
func sidebarProjectPicker(cx *core.Scope, props WorkbenchProps, open *core.Signal[bool], save func(projects []string)) core.Node {
	paged := props.OnLoadPage != nil
	return core.Show{When: open.Get, Then: func(cx *core.Scope) core.Node {
		colors := ui.ColorsOf(cx)
		data := props.data
		// 面板要列的是全部项目：打开就按需拉全量；失败不自动重试，在面板里
		// 给出重试入口。
		cx.Effect(func() {
			if !paged || !open.Get() || props.OnLoadAll == nil {
				return
			}
			d := data()
			if d.NeedsLogin || d.AllLoaded || d.AllLoading || d.AllError != "" {
				return
			}
			core.Untracked(cx, func() bool { props.OnLoadAll(); return true })
		})
		// draft 是面板里的勾选集：勾一下就生效，不等保存往返；保存以它为准。
		draft := core.NewSignalFunc(cx, data().Sidebar, func(a, b application.SidebarSettings) bool {
			return slices.Equal(a.Projects, b.Projects)
		})
		query := core.NewSignal(cx, "")
		toggle := func(project string, marked bool) {
			next := draft.Get().Toggle(project, marked)
			draft.Set(next)
			if save != nil {
				save(next.Projects)
			}
		}
		projects := core.NewMemoFunc(cx, func() []projectSummary { return allProjects(data()) }, slices.Equal)
		matches := core.NewMemoFunc(cx, func() []projectSummary {
			needle := strings.ToLower(strings.TrimSpace(query.Get()))
			if needle == "" {
				return projects.Get()
			}
			out := make([]projectSummary, 0, len(projects.Get()))
			for _, project := range projects.Get() {
				if strings.Contains(strings.ToLower(project.name), needle) {
					out = append(out, project)
				}
			}
			return out
		}, slices.Equal)
		// scope 说明面板列的是哪一份项目：全量快照模式本来就是全部；按页模式
		// 打开后按需拉全量，没到位、失败时如实说明只覆盖当前页。
		scope := func() string {
			d := data()
			if !paged {
				return fmt.Sprintf("共 %d 个项目", len(projects.Get()))
			}
			if props.OnLoadAll == nil {
				return "暂按当前页统计"
			}
			switch {
			case d.AllLoading:
				return "正在加载全部项目…"
			case d.AllLoaded:
				return fmt.Sprintf("覆盖全部未完成指派（共 %d 条）", len(d.AllItems))
			case d.AllError != "":
				return "全部记录加载失败，暂按当前页统计"
			}
			return "暂按当前页统计，正在加载全部…"
		}

		return ui.Dialog{
			TestID: "project-picker", Title: "导航栏显示的项目",
			DescriptionFunc: func() string {
				return "勾选的项目显示在左侧导航栏的「项目」分组里 · " + scope()
			},
			Open: open.Get, OnOpenChange: func(shown bool, _ base.Reason) { open.Set(shown) },
			StyleFunc: func() core.Style { return pickerChrome(cx, len(projects.Get())) },
			Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
					ui.Icon(lucide.Search, 15, colors.Muted),
					ui.Input{TestID: "project-picker-query", Placeholder: "搜索项目", Value: query.Get, OnChange: query.Set,
						ReturnKeyType: core.ReturnKeySearch, Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}},
				}},
				core.Show{When: func() bool { return data().AllError != "" && !data().AllLoading }, Then: func(*core.Scope) core.Node {
					return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10}, Children: []core.Node{
						core.Text{Content: "全部记录加载失败，这里只列出已加载的项目。", MaxLines: 2,
							Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), FontSize: 12}, StyleFunc: ui.Colored(colors.Danger)},
						ui.Button{Text: "重试", TestID: "retry-project-picker", Variant: ui.ButtonOutline, OnPress: func() {
							if props.OnLoadAll != nil {
								props.OnLoadAll()
							}
						}},
					}}
				}},
				ui.ScrollView{Style: ui.FillRest, ContentStyle: core.Style{Gap: 2}, Children: []core.Node{
					core.Show{When: func() bool { return len(matches.Get()) == 0 }, Then: func(*core.Scope) core.Node {
						return core.Text{TestID: "project-picker-empty", Content: "没有匹配的项目", Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)}
					}},
					core.Each(matches.Get, func(p projectSummary) string { return p.name }, func(rowCx *core.Scope, project func() projectSummary, _ func() int) core.Node {
						return sidebarProjectPickerRow(rowCx, project, draft.Get, toggle)
					}),
				}},
			},
			Footer: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Width: core.Pct(100)}, Children: []core.Node{
					core.Text{TestID: "project-picker-count", ContentFunc: func() string {
						return fmt.Sprintf("已选 %d 个", len(draft.Get().Projects))
					}, MaxLines: 1, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
					core.Show{When: func() bool { return len(draft.Get().Projects) > 0 }, Then: func(*core.Scope) core.Node {
						return ui.Button{Text: "全部清除", TestID: "clear-sidebar-projects", Variant: ui.ButtonGhost, OnPress: func() {
							draft.Set(application.SidebarSettings{})
							if save != nil {
								save(nil)
							}
						}}
					}},
					core.View{Style: core.Style{FlexGrow: 1}},
					ui.Button{Text: "关闭", TestID: "close-project-picker", Variant: ui.ButtonOutline, OnPress: func() { open.Set(false) }},
				}},
			},
		}
	}}
}

// sidebarProjectPickerRow 是面板里的一行：勾选框 + 项目名，右侧是条数说明。
func sidebarProjectPickerRow(cx *core.Scope, project func() projectSummary, marked func() application.SidebarSettings, toggle func(string, bool)) core.Node {
	colors := ui.ColorsOf(cx)
	name := project().name
	return core.View{
		TestID: "sidebar-project-" + name,
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, Padding: core.Symmetric(3, 4), CornerRadius: 6,
			Hover: &core.Style{Background: colors.Hover()}},
		Children: []core.Node{
			ui.Checkbox{
				Text: name, TestID: "sidebar-project-toggle-" + name,
				Checked:  func() bool { return marked().Marked(name) },
				OnChange: func(checked bool) { toggle(name, checked) },
			},
			core.View{Style: core.Style{FlexGrow: 1}},
			core.Text{ContentFunc: func() string {
				p := project()
				return fmt.Sprintf("任务 %d · 需求 %d · Bug %d", p.tasks, p.stories, p.bugs)
			}, MaxLines: 1, Style: core.Style{FontSize: 11}, StyleFunc: ui.Colored(colors.Faint)},
		},
	}
}

// pickerChrome 是「选择显示的项目」面板的尺寸：高度随项目数伸缩，长列表在
// 封顶的高度内滚动，窄窗口自动让位给弹窗边距。
func pickerChrome(cx *core.Scope, rows int) core.Style {
	window := cx.Env().Window()
	width := min(core.Points(560), max(core.Points(320), window.Width-80))
	// 标题、搜索行、页脚与内边距约占 190，每行约 31。
	want := core.Points(190) + core.Points(rows)*31
	height := min(max(core.Points(300), want), max(core.Points(300), window.Height-120))
	return dialogChrome(cx).Merge(core.Style{Width: core.Pt(width), Height: core.Pt(height)})
}

// sidebarNavRow 是一行导航项：图标 + 文字 + 计数，选中时铺一层强调色并在
// 左侧压一条竖线。
func sidebarNavRow(cx *core.Scope, row sidebarRow) core.Node {
	colors := ui.ColorsOf(cx)
	isSelected := func() bool { return row.selected != nil && row.selected() }
	text, tint := colors.Text, colors.Muted
	if isSelected() {
		text, tint = colors.Accent, colors.Accent
	}
	nodes := []core.Node{
		ui.Icon(row.icon, 16, tint),
		core.Text{
			Content: row.label, MaxLines: 1,
			Style:     core.Style{FlexGrow: 1, FlexShrink: 1, FontSize: 12.5, FontWeight: ui.Medium},
			StyleFunc: ui.Colored(text),
		},
	}
	if row.count != nil {
		nodes = append(nodes, core.Text{
			ContentFunc: func() string { return fmt.Sprintf("%d", row.count()) }, MaxLines: 1,
			Style:     core.Style{FontSize: 11},
			StyleFunc: ui.Colored(colors.Faint),
		})
	}
	style := core.Style{
		Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10,
		Height: core.Pt(38), Padding: core.Edges{Left: 12, Right: 12}, CornerRadius: 7, FocusVisible: ui.FocusRing(cx, -2),
		Hover: &core.Style{Background: colors.Hover()},
	}
	if isSelected() {
		style.Background = colors.Inset()
		style.Borders = core.Edges{Left: 3}
		style.BorderColor = colors.Accent()
		style.Padding.Left = 9
		style.Hover = &core.Style{Background: colors.Pressed()}
	}
	return core.View{
		// 名字太长会被截断，悬停时给全名。
		TestID: row.testID, Role: core.RoleButton, Label: row.label,
		Tooltip:  core.Text{Content: row.label, Style: ui.TypeCaption},
		Selected: isSelected,
		OnPress:  func(core.PressEvent) { row.onPress() },
		Style:    style, Children: nodes,
	}
}

// sidebarSection 是分组标题。
func sidebarSection(cx *core.Scope, text string, top core.Points) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{TestID: "sidebar-section-" + text, Style: core.Style{Padding: core.Edges{Left: 10, Top: top, Bottom: 4}}, Children: []core.Node{core.Text{
		Content: text, MaxLines: 1,
		Style:     core.Style{FontSize: 11, FontWeight: ui.Semibold, LetterSpacingEm: 0.04},
		StyleFunc: ui.Colored(colors.Faint),
	}}}
}
