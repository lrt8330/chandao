package ui

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"chandao/zentaotray/internal/domain"
	"chandao/zentaotray/internal/infrastructure/agentflow"
	"chandao/zentaotray/internal/infrastructure/gitrepo"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// maxDiffLines 是界面里最多画多少行差异；再长的只画前面这部分，完整差异在
// 记录目录里。
const maxDiffLines = 600

// monoStyle 是命令、输出、差异这些等宽文字的样式。
func monoStyle() core.Style {
	return ui.TypeCaption.Merge(core.Style{FontFamily: Mono, LineHeight: 17})
}

// flowsPage 是「处理流程」页：左边是流程卡片，右边按阶段显示对应面板（方案
// 确认、执行、结果确认、写回）。内边距与背景由右侧内容区提供。
type flowsPage struct {
	props   WorkbenchProps
	toaster *ui.Toaster
}

func (p flowsPage) Render(cx *core.Scope) core.Node {
	return flowsBody(cx, p.props, p.toaster)
}

// flowsBody 是「处理流程」页的正文。选中的流程是页内状态；记录来自工作台
// 数据，流程每保存一次都跟着变。
func flowsBody(cx *core.Scope, props WorkbenchProps, toaster *ui.Toaster) core.Node {
	useWorkbenchTheme(cx)
	colors := ui.ColorsOf(cx)
	selected := core.NewSignal(cx, "")
	selectedForAnalysis := core.NewSignalFunc(cx, []string{}, slices.Equal)
	analysisResult := core.NewSignal(cx, "")
	analysisError := core.NewSignal(cx, "")
	analysisBusy := core.NewSignal(cx, false)
	flows := func() []agentflow.Record { return props.data().Flows }
	projectFilter := core.NewSignal(cx, "")
	stageFilter := core.NewSignal(cx, "")
	typeFilter := core.NewSignal(cx, "")
	queryFilter := core.NewSignal(cx, "")
	queueFocus := core.NewSignal(cx, "")
	filteredFlows := func() []agentflow.Record {
		list := filterFlows(flows(), projectFilter.Get(), stageFilter.Get(), typeFilter.Get(), queryFilter.Get())
		return filterFlowFocus(list, queueFocus.Get())
	}

	// 没选、或者选的那条已经不在列表里时，自动选第一条等人处理的；没有就选
	// 最新的那条。打开页面就能直接接着处理。
	cx.Effect(func() {
		list := flows()
		key := selected.Get()
		for _, record := range list {
			if record.Key() == key {
				return
			}
		}
		next := ""
		for _, record := range list {
			if record.Stage.Waiting() {
				next = record.Key()
				break
			}
		}
		if next == "" && len(list) > 0 {
			next = list[0].Key()
		}
		final := next
		core.Untracked(cx, func() bool { selected.Set(final); return true })
	})

	summary := func() string {
		list := flows()
		waiting := 0
		for _, record := range list {
			if record.Stage.Waiting() {
				waiting++
			}
		}
		switch {
		case len(list) == 0:
			return "还没有处理流程；在事项详情里点「生成修复方案」或「生成实现方案」开始"
		case waiting > 0:
			return fmt.Sprintf("共 %d 条流程，%d 条等你处理", len(list), waiting)
		}
		return fmt.Sprintf("共 %d 条流程，没有等你处理的", len(list))
	}

	emptyState := func(*core.Scope) core.Node {
		return core.View{TestID: "flows-empty", Style: ui.FillRest.Merge(core.Style{Gap: 10, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}), Children: []core.Node{
			core.Text{Content: "还没有处理流程。在事项详情里点「生成修复方案」（Bug）或「生成实现方案」（任务、需求）：CLI 先只读梳理、给出方案，等你批准后才动代码；结果由你确认，写不写回禅道也由你决定。", MaxLines: 5,
				Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)},
		}}
	}

	listView := func(cx *core.Scope) core.Node {
		return core.View{TestID: "flow-list", Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0), Gap: 8}, Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				return flowListHeader(cx, filteredFlows, colors, selectedForAnalysis, props.Flow.Analyze, props.Flow.SaveKnowledge, analysisResult, analysisError, analysisBusy, projectFilter, stageFilter, typeFilter, queryFilter, queueFocus)
			}),
			ui.ScrollView{Style: ui.FillRest, ContentStyle: core.Style{Gap: 8, Padding: core.Edges{Right: 4}}, Children: []core.Node{
				core.Dynamic(func(cx *core.Scope) core.Node {
					list := flowQueue(filteredFlows())
					rows := make([]core.Node, 0, len(list))
					for _, record := range list {
						rows = append(rows, flowCard(cx, record, selected, func(key string) { openFlowDetailWindow(cx, props, toaster, key) }, selectedForAnalysis))
					}
					return core.Group(rows)
				}),
			}},
		}}
	}

	return core.View{
		TestID: "flows",
		Style:  core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0), Gap: 14},
		Children: []core.Node{
			pageHeader(cx, "处理流程", summary),
			core.Show{When: func() bool { return len(flows()) > 0 }, Then: func(cx *core.Scope) core.Node {
				return flowOverview(cx, flows, queueFocus)
			}},
			core.Show{When: func() bool { return len(flows()) == 0 }, Then: emptyState, Else: listView},
		},
	}
}

// flowOverview 把“现在该看什么”放在页面首屏。原来的页面只有一行描述，用户
// 进入后还要先扫左栏才能判断是否有待处理事项；这里用四个低密度指标建立视觉
// 锚点，并把待处理数量与人工决策语义明确分开。
func flowOverview(cx *core.Scope, flows func() []agentflow.Record, focus *core.Signal[string]) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Dynamic(func(cx *core.Scope) core.Node {
		list := flows()
		waiting, active, finished, risky := 0, 0, 0, 0
		for _, record := range list {
			switch {
			case record.Stage.Waiting():
				waiting++
			case record.Stage.Finished():
				finished++
			default:
				active++
			}
			if flowRiskCount(record) > 0 {
				risky++
			}
		}
		cards := []core.Node{
			flowMetric(cx, "待我处理", fmt.Sprint(waiting), "人工决策关口", lucide.UserRoundCheck(), colors.Warn, "flow-metric-total", focus, "waiting"),
			flowMetric(cx, "有风险", fmt.Sprint(risky), "需要重点复核", lucide.TriangleAlert(), colors.Danger, "flow-metric-waiting", focus, "risk"),
			flowMetric(cx, "正在推进", fmt.Sprint(active), "CLI / 验证中", lucide.LoaderCircle(), colors.Accent, "flow-metric-active", focus, "active"),
			flowMetric(cx, "已归档", fmt.Sprint(finished), "可随时复盘", lucide.CircleCheck(), colors.Accent, "flow-metric-finished", focus, "archived"),
		}
		return core.View{TestID: "flow-overview", Style: core.Style{Gap: 8, MinWidth: core.Pt(0)}, Children: []core.Node{
			flowHero(cx),
			core.View{Style: core.Style{Direction: core.Row, Gap: 8, MinWidth: core.Pt(0), Wrap: core.Wrap}, Children: cards},
		}}
	})
}

func flowListHeader(cx *core.Scope, flows func() []agentflow.Record, colors ui.Colors, selected *core.Signal[[]string], analyze func([]string, func(string, string)), saveKnowledge func(string, string, string, []string, func(string)), result, errorText *core.Signal[string], busy *core.Signal[bool], project, stage, kind, query, focus *core.Signal[string]) core.Node {
	waiting := 0
	for _, record := range flows() {
		if record.Stage.Waiting() {
			waiting++
		}
	}
	label := "全部流程"
	if waiting > 0 {
		label = fmt.Sprintf("待你处理 · %d", waiting)
	}
	children := []core.Node{
		core.View{Style: core.Style{Direction: core.Row, Gap: 6, Wrap: core.Wrap, FlexGrow: 1}, Children: []core.Node{
			ui.Input{TestID: "flow-filter-query", Placeholder: "搜索标题 / 编号 / 项目", Value: query.Get, OnChange: query.Set, Style: core.Style{Width: core.Pt(190)}},
			ui.Select[string]{TestID: "flow-filter-project", Label: "项目", Value: project.Get, OnChange: project.Set, Options: flowFilterOptions(flows(), func(r agentflow.Record) string { return r.Project }, "全部项目")},
			ui.Select[string]{TestID: "flow-filter-stage", Label: "阶段", Value: stage.Get, OnChange: stage.Set, Options: flowFilterOptions(flows(), func(r agentflow.Record) string { return r.Stage.Label() }, "全部阶段")},
			ui.Select[string]{TestID: "flow-filter-type", Label: "类型", Value: kind.Get, OnChange: kind.Set, Options: flowFilterOptions(flows(), func(r agentflow.Record) string { return r.ItemType }, "全部类型")},
		}},
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
			core.Icon{SVG: lucide.ListChecks(), Label: "流程队列", Style: core.Style{FontSize: 15}, StyleFunc: ui.Colored(colors.Accent)},
			core.Text{Content: label, Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Text)},
		}},
		core.Text{Content: fmt.Sprintf("已选 %d 条 · 点击任务查看详情", len(selected.Get())), Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
	}
	if len(selected.Get()) > 0 {
		children = append(children, ui.Button{Text: "分析选中流程", TestID: "flow-analyze-selected", Variant: ui.ButtonTinted, Icon: lucide.Sparkles, Busy: busy.Get, BusyLabel: "分析中…", Disabled: func() bool { return analyze == nil || busy.Get() }, OnPress: func() {
			keys := append([]string(nil), selected.Get()...)
			if analyze == nil {
				return
			}
			busy.Set(true)
			errorText.Set("")
			result.Set("")
			analyze(keys, func(text, errText string) {
				busy.Set(false)
				result.Set(text)
				errorText.Set(errText)
				openFlowAnalysisWindow(cx, text, errText, saveKnowledge, keys, flows())
			})
		}})
	}
	if focus.Get() != "" {
		label := map[string]string{"waiting": "待我处理", "risk": "有风险", "active": "正在推进", "archived": "已归档"}[focus.Get()]
		children = append(children, ui.Button{Text: "筛选：" + label + " ×", TestID: "flow-focus-clear", Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { focus.Set("") }})
	}
	return core.View{TestID: "flow-list-head", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8, Wrap: core.Wrap, Padding: core.Edges{Left: 2, Right: 4}}, Children: children}
}

func filterFlowFocus(records []agentflow.Record, focus string) []agentflow.Record {
	if focus == "" {
		return records
	}
	out := make([]agentflow.Record, 0, len(records))
	for _, record := range records {
		match := false
		switch focus {
		case "waiting":
			match = record.Stage.Waiting()
		case "risk":
			match = flowRiskCount(record) > 0
		case "active":
			match = record.Stage.Busy()
		case "archived":
			match = record.Stage == agentflow.StageArchived
		}
		if match {
			out = append(out, record)
		}
	}
	return out
}

func filterFlows(records []agentflow.Record, project, stage, kind, query string) []agentflow.Record {
	query = strings.ToLower(strings.TrimSpace(query))
	out := make([]agentflow.Record, 0, len(records))
	for _, record := range records {
		if project != "" && record.Project != project || stage != "" && record.Stage.Label() != stage || kind != "" && record.ItemType != kind {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(record.Title+" "+record.ItemID+" "+record.Project), query) {
			continue
		}
		out = append(out, record)
	}
	return out
}

func flowFilterOptions(records []agentflow.Record, value func(agentflow.Record) string, all string) []ui.Option[string] {
	seen := map[string]bool{"": true}
	options := []ui.Option[string]{{Value: "", Label: all}}
	for _, record := range records {
		v := value(record)
		if v != "" && !seen[v] {
			seen[v] = true
			options = append(options, ui.Option[string]{Value: v, Label: v})
		}
	}
	return options
}

// flowHero 只保留流程插图，让阶段节点、图标和流动光点承担主视觉。
func flowHero(cx *core.Scope) core.Node {
	return core.View{TestID: "flow-hero", Style: core.Style{Width: core.Pct(100), MinWidth: core.Pt(0), Padding: core.Symmetric(10, 14), CornerRadius: 12, Overflow: core.Hidden}, StyleFunc: func() core.Style {
		return core.Style{Background: core.RGB(pine), BorderWidth: 1, BorderColor: core.RGB(accentDeep)}
	}, Children: []core.Node{flowMotionArt(cx)}}
}

// flowMotionArt 是原生矢量流程插图。连线承载阶段关系，环形节点标出关键关口，
// 三颗光点沿折线缓慢移动；系统启用减弱动效时保留静态路径和节点。
func flowMotionArt(cx *core.Scope) core.Node {
	const height = 94.0
	windowWidth := float64(cx.Env().Window().Width)
	width := min(max(322.0, windowWidth-float64(sidebarWidth)-80), 1100.0)
	if cx.Env().Window().Width < sidebarWindowWidth {
		width = min(max(322.0, windowWidth-48), 1100.0)
	}
	gap := (width - 36) / 4
	points := [][2]float64{{18, 43}, {18 + gap, 20}, {18 + 2*gap, 58}, {18 + 3*gap, 20}, {width - 18, 43}}
	var path strings.Builder
	fmt.Fprintf(&path, "M %.1f %.1f", points[0][0], points[0][1])
	for index := 1; index < len(points); index++ {
		previous, current := points[index-1], points[index]
		mid := (previous[0] + current[0]) / 2
		fmt.Fprintf(&path, " C %.1f %.1f %.1f %.1f %.1f %.1f", mid, previous[1], mid, current[1], current[0], current[1])
	}
	var drawing strings.Builder
	fmt.Fprintf(&drawing, `<svg xmlns="http://www.w3.org/2000/svg" width="%.1f" height="%.1f" viewBox="0 0 %.1f %.1f">`, width, height, width, height)
	fmt.Fprintf(&drawing, `<path d="%s" fill="none" stroke="#DCC49A" stroke-opacity=".2" stroke-width="8" stroke-linecap="round"/><path d="%s" fill="none" stroke="#C6DCD2" stroke-opacity=".72" stroke-width="1.5" stroke-linecap="round"/><path d="%s" fill="none" stroke="#DCC49A" stroke-opacity=".7" stroke-width="1" stroke-dasharray="2 8" stroke-linecap="round"/>`, path.String(), path.String(), path.String())
	drawing.WriteString(`<g fill="#173E38" stroke="#DCC49A" stroke-width="1.5">`)
	for _, point := range points {
		fmt.Fprintf(&drawing, `<circle cx="%.1f" cy="%.1f" r="10"/>`, point[0], point[1])
	}
	drawing.WriteString(`</g><g fill="#FAF8ED">`)
	for _, point := range points {
		fmt.Fprintf(&drawing, `<circle cx="%.1f" cy="%.1f" r="2.8"/>`, point[0], point[1])
	}
	drawing.WriteString(`</g><g fill="#C6DCD2" font-family="Segoe UI, sans-serif" font-size="10" text-anchor="middle">`)
	for index, label := range []string{"梳理", "方案", "执行", "复核", "写回"} {
		fmt.Fprintf(&drawing, `<text x="%.1f" y="%.1f">%s</text>`, points[index][0], points[index][1]+23, label)
	}
	drawing.WriteString(`</g></svg>`)
	line := core.MustParseSVG([]byte(drawing.String()))
	children := []core.Node{core.SVGView{SVG: line, Style: core.Style{Width: core.Pt(core.Points(width)), Height: core.Pt(height)}}}
	reduced := ui.ReduceMotion(cx)
	for index := 0; index < 3; index++ {
		x := core.NewAnimatedValue(cx, points[0][0]-5)
		y := core.NewAnimatedValue(cx, points[0][1]-5)
		if reduced {
			at := float64(index) / 3 * 4
			x.Set(points[int(at)][0] - 5)
			y.Set(points[int(at)][1] - 5)
		} else {
			xStops, yStops := make([]core.KeyframeStop, 0, len(points)), make([]core.KeyframeStop, 0, len(points))
			for point, xy := range points {
				offset := float64(point) / float64(len(points)-1)
				xStops = append(xStops, core.StopAt(offset, xy[0]-5))
				yStops = append(yStops, core.StopAt(offset, xy[1]-5))
			}
			// X/Y 与进度使用同一套关键帧时长和错峰，形成沿线流动效果。
			cx.StartAnimation(core.AtFrameRate(core.ValueKeyframes(x, core.KeyframeTiming{Duration: 4200 * time.Millisecond, Delay: time.Duration(index) * 700 * time.Millisecond, Iterations: core.Forever, Easing: core.BezierEasing(core.Linear)}, xStops...), 24), nil)
			cx.StartAnimation(core.AtFrameRate(core.ValueKeyframes(y, core.KeyframeTiming{Duration: 4200 * time.Millisecond, Delay: time.Duration(index) * 700 * time.Millisecond, Iterations: core.Forever, Easing: core.BezierEasing(core.Linear)}, yStops...), 24), nil)
		}
		children = append(children, core.View{TestID: fmt.Sprintf("flow-motion-dot-%d", index), Style: core.Style{Position: core.Absolute, Left: core.Pt(0), Top: core.Pt(0), Width: core.Pt(10), Height: core.Pt(10), CornerRadius: 5, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Background: core.RGBA(champagneLine, 0.2), Animated: &core.AnimatedStyle{TranslateX: x, TranslateY: y}}, Children: []core.Node{
			core.View{Style: core.Style{Width: core.Pt(4), Height: core.Pt(4), CornerRadius: 2, Background: core.RGB(champagneLine)}},
		}})
	}
	return core.View{TestID: "flow-motion-art", PointerEvents: core.PointerEventsNone, AccessibilityElementsHidden: func() bool { return true }, Style: core.Style{Position: core.Relative, Width: core.Pt(core.Points(width)), Height: core.Pt(height), FlexShrink: 0}, Children: children}
}

func flowMetric(cx *core.Scope, label, value, note string, icon *core.SVG, ink func() core.Color, testID string, focus *core.Signal[string], focusValue string) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{TestID: testID, Role: core.RoleButton, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, Padding: core.Edges{Top: 9, Bottom: 9, Left: 12, Right: 14}, CornerRadius: 10, FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(132), Cursor: core.CursorPointer}, StyleFunc: func() core.Style {
		style := core.Style{Background: colors.Surface(), BorderWidth: 1, BorderColor: colors.Border()}
		if focus.Get() == focusValue {
			style.BorderColor = ink()
		}
		return style
	}, OnPress: func(core.PressEvent) {
		if focus.Get() == focusValue {
			focus.Set("")
		} else {
			focus.Set(focusValue)
		}
	}, Children: []core.Node{
		core.View{Style: core.Style{Width: core.Pt(30), Height: core.Pt(30), CornerRadius: 8, FlexShrink: 0, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, StyleFunc: func() core.Style { return core.Style{Background: ui.Alpha(ink(), 0.10)} }, Children: []core.Node{
			core.Icon{SVG: icon, Label: "", Style: core.Style{FontSize: 16}, StyleFunc: ui.Colored(ink)},
		}},
		core.View{Style: core.Style{Gap: 1, FlexGrow: 1, MinWidth: core.Pt(0)}, Children: []core.Node{
			core.Text{Content: value, Style: ui.TypeHeading.Merge(core.Style{FontSize: 21, LineHeight: 24, FontWeight: ui.Semibold}), StyleFunc: ui.Colored(colors.Text)},
			core.Text{Content: label, MaxLines: 1, Style: ui.TypeCaption.Merge(core.Style{FontWeight: ui.Medium}), StyleFunc: ui.Colored(colors.Text)},
			core.Text{Content: note, MaxLines: 1, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
		}},
	}}
}

// flowQueue 把待人工决策的流程稳定地置顶，避免“需要你处理”的事项被运行中或
// 已归档记录淹没；同一优先级内仍按最近更新时间倒序，轮询刷新时不会随机跳动。
func flowQueue(list []agentflow.Record) []agentflow.Record {
	ordered := append([]agentflow.Record(nil), list...)
	sort.SliceStable(ordered, func(i, j int) bool {
		wi, wj := ordered[i].Stage.Waiting(), ordered[j].Stage.Waiting()
		if wi != wj {
			return wi
		}
		return ordered[i].UpdatedAt.After(ordered[j].UpdatedAt)
	})
	return ordered
}

func sameFlow(a, b []agentflow.Record) bool {
	if len(a) != len(b) {
		return false
	}
	if len(a) == 0 {
		return true
	}
	x, y := a[0], b[0]
	return x.UpdatedAt.Equal(y.UpdatedAt) && x.Stage == y.Stage && len(x.Steps) == len(y.Steps) && len(x.Writeback) == len(y.Writeback) && len(x.Checks) == len(y.Checks)
}

// flowPanelKey 决定右栏面板什么时候重建：换了一条流程、换了阶段，或者重新
// 梳理过（方案草稿要换成新的）。
func flowPanelKey(record agentflow.Record) string {
	return record.Key() + "@" + string(record.Stage) + "@" + fmt.Sprint(record.Investigations)
}

// flowPanelFor 按阶段给出右栏的两部分：随内容滚动的正文，和固定在面板底部、
// 不随内容滚动的操作栏。cx 是这条流程在这个阶段里的作用域，输入框里的草稿
// 存在这里。已经结束的流程没有操作栏。
func flowPanelFor(cx *core.Scope, props WorkbenchProps, toaster *ui.Toaster, record func() agentflow.Record) (body, actions core.Node) {
	panel := flowPanel{props: props, toaster: toaster, current: record}
	switch record().Stage {
	case agentflow.StagePlanReview:
		return flowPlanPanel{flowPanel: panel}.Render(cx)
	case agentflow.StageResultReview:
		return flowResultPanel{flowPanel: panel}.Render(cx)
	case agentflow.StageWriteback:
		return flowWritebackPanel{flowPanel: panel}.Render(cx)
	case agentflow.StageBaselineFailed:
		return panel.baselineFailed(cx)
	case agentflow.StageExecFailed:
		return panel.failed(cx)
	case agentflow.StageInvestigating, agentflow.StageBaseline, agentflow.StageExecuting, agentflow.StageVerifying:
		return panel.busy(cx)
	}
	return panel.closed(cx)
}

// flowPanel 是右栏面板共有的东西。
type flowPanel struct {
	props   WorkbenchProps
	toaster *ui.Toaster
	current func() agentflow.Record
}

// act 对这条流程做一个动作，把结果交回界面：没成的原因显示在面板里，成了
// 弹一条提示。
func (p flowPanel) act(cx *core.Scope, message *core.Signal[string], name string, call func(done func(string))) {
	message.Set("")
	call(func(errorMessage string) {
		if cx.Disposed() {
			return
		}
		if errorMessage == "" {
			showFeedback(p.toaster, ui.ToastSuccess, name, "已记录，流程继续往下走")
			return
		}
		message.Set(errorMessage)
	})
}

// abandon 放弃这条流程；reason 可以为空。
func (p flowPanel) abandon(cx *core.Scope, message *core.Signal[string], reason func() string) {
	if p.props.Flow.Abandon == nil {
		return
	}
	p.act(cx, message, "已放弃这条流程", func(done func(string)) {
		p.props.Flow.Abandon(p.current().Key(), strings.TrimSpace(reason()), done)
	})
}

// messageBox 是操作栏里那条「没成的原因」；没有要说的就不占地方。
func (p flowPanel) messageBox(cx *core.Scope, message *core.Signal[string]) core.Node {
	return core.Show{When: func() bool { return strings.TrimSpace(message.Get()) != "" }, Then: func(cx *core.Scope) core.Node {
		return settingsError(cx, message.Get, "flow-message")
	}}
}

// actionBar 是固定在面板底部的操作栏：次要的在左，主要的在右，下面跟一句
// 说明，没成的原因也显示在这里。它不在滚动区里，正文再长按钮都点得到。
// secondary 可以为空，primary 可以为空。
func (p flowPanel) actionBar(cx *core.Scope, message *core.Signal[string], testID string, secondary []core.Node, primary core.Node, note string) core.Node {
	colors := ui.ColorsOf(cx)
	row := core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Wrap: core.Wrap, FlexGrow: 1, MinWidth: core.Pt(0)}, Children: secondary}
	children := []core.Node{row}
	if primary != nil {
		children = append(children, primary)
	}
	bar := []core.Node{p.messageBox(cx, message), core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: children}}
	if note = strings.TrimSpace(note); note != "" {
		bar = append(bar, flowHint(cx, note))
	}
	return core.View{TestID: testID, Style: core.Style{Gap: 8, Padding: core.Edges{Top: 10}, FlexShrink: 0}, StyleFunc: func() core.Style {
		return core.Style{BorderColor: colors.Line(), Borders: core.Edges{Top: 1}}
	}, Children: bar}
}

// flowCard 是左侧的一张流程卡片。
func flowCard(cx *core.Scope, record agentflow.Record, selected *core.Signal[string], openDetail func(string), analysis *core.Signal[[]string]) core.Node {
	colors := ui.ColorsOf(cx)
	stageColor := colors.Accent
	switch {
	case record.Stage == agentflow.StageExecFailed || record.Stage == agentflow.StageBaselineFailed:
		stageColor = colors.Danger
	case record.Stage.Finished():
		stageColor = colors.Muted
	case record.Stage.Waiting():
		stageColor = colors.Warn
	}
	title := record.Title
	if strings.TrimSpace(title) == "" {
		title = flowItemLabel(record)
	}
	waiting := record.Stage.Waiting()
	nextAction := flowNextAction(record)
	riskSummary := flowRiskSummary(record)
	riskCount := flowRiskCount(record)
	return core.View{
		TestID: "flow-card-" + record.Key(),
		Role:   core.RoleButton,
		Style:  core.Style{Direction: core.Row, Gap: 8, Padding: core.Symmetric(9, 10), CornerRadius: ui.RadiusControl, MinWidth: core.Pt(0), Cursor: core.CursorPointer, Hover: &core.Style{BorderColor: colors.Accent()}},
		StyleFunc: func() core.Style {
			style := core.Style{Background: colors.Inset(), BorderWidth: 1, BorderColor: colors.Border()}
			if selected.Get() == record.Key() {
				style.BorderColor = colors.Accent()
			}
			return style
		},
		OnPress: func(core.PressEvent) {
			selected.Set(record.Key())
			if openDetail != nil {
				openDetail(record.Key())
			}
		},
		Children: []core.Node{
			ui.Checkbox{TestID: "flow-select-" + record.Key(), Label: "选择用于流程分析", Checked: func() bool { return slices.Contains(analysis.Get(), record.Key()) }, OnChange: func(checked bool) {
				keys := slices.DeleteFunc(slices.Clone(analysis.Get()), func(key string) bool { return key == record.Key() })
				if checked {
					keys = append(keys, record.Key())
				}
				analysis.Set(keys)
			}},
			core.View{Style: core.Style{Width: core.Pt(4), CornerRadius: 2, FlexShrink: 0}, StyleFunc: func() core.Style {
				return core.Style{Background: stageColor()}
			}},
			core.View{Style: core.Style{Gap: 4, FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}, Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, MinWidth: core.Pt(0)}, Children: []core.Node{
					core.Text{Content: title, MaxLines: 2, Style: ui.TypeLabel.Merge(core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}), StyleFunc: ui.Colored(colors.Text)},
					core.Show{When: func() bool { return waiting }, Then: func(*core.Scope) core.Node {
						return core.Text{Content: "待处理", Style: ui.TypeCaption.Merge(core.Style{FontWeight: ui.Semibold}), StyleFunc: ui.Colored(colors.Warn)}
					}},
				}},
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, MinWidth: core.Pt(0)}, Children: []core.Node{
					core.Text{Content: record.Stage.Label(), MaxLines: 1, Style: ui.TypeCaption.Merge(core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}), StyleFunc: ui.Colored(stageColor)},
					core.Text{Content: record.UpdatedAt.Local().Format("01-02 15:04"), Style: ui.TypeCaption.Merge(core.Style{FontFamily: Mono, FlexShrink: 0}), StyleFunc: ui.Colored(colors.Muted)},
				}},
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, MinWidth: core.Pt(0)}, Children: []core.Node{
					core.Text{Content: "下一步：" + nextAction, MaxLines: 1, Style: ui.TypeCaption.Merge(core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}), StyleFunc: ui.Colored(colors.Text)},
					core.Show{When: func() bool { return riskCount > 0 }, Then: func(*core.Scope) core.Node {
						return core.View{TestID: "flow-risk-" + record.Key(), Style: core.Style{Padding: core.Symmetric(2, 6), CornerRadius: 8, FlexShrink: 0}, StyleFunc: func() core.Style {
							return core.Style{Background: ui.Alpha(colors.Danger(), 0.10), BorderWidth: 1, BorderColor: ui.Alpha(colors.Danger(), 0.25)}
						}, Children: []core.Node{core.Text{Content: riskSummary, MaxLines: 1, Style: ui.TypeCaption.Merge(core.Style{FontWeight: ui.Medium}), StyleFunc: ui.Colored(colors.Danger)}}}
					}},
				}},
				core.Text{Content: flowItemLabel(record) + " · " + projectName(record.Project), MaxLines: 1, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
			}},
		},
	}
}

// flowNextAction 是队列卡片和详情头部共用的下一步文案。它只描述人工
// 可理解的动作，不暴露内部状态名。
func flowNextAction(record agentflow.Record) string {
	switch record.Stage {
	case agentflow.StagePlanReview:
		return "确认方案并批准执行"
	case agentflow.StageBaselineFailed:
		return "选择继续或放弃"
	case agentflow.StageExecFailed:
		if record.FailedAt == agentflow.FailedAtVerify {
			return "重新验证结果"
		}
		return "检查原因后重试"
	case agentflow.StageResultReview:
		return "确认结果并决定写回"
	case agentflow.StageWriteback:
		return "选择写回动作并归档"
	case agentflow.StageArchived:
		return "查看归档记录"
	case agentflow.StageRejected:
		return "查看驳回理由"
	case agentflow.StageAbandoned:
		return "查看放弃原因"
	case agentflow.StageInvestigating, agentflow.StageBaseline, agentflow.StageExecuting, agentflow.StageVerifying:
		return "等待工具完成"
	default:
		return "查看流程详情"
	}
}

// flowRiskCount 汇总流程里需要人重点复核的信号。
func flowRiskCount(record agentflow.Record) int {
	count := 0
	failed := record.Stage == agentflow.StageExecFailed || record.Stage == agentflow.StageBaselineFailed
	if failed || record.Error != "" && record.FinalVerify == nil && record.BaselineVerify == nil {
		count++
	}
	if record.FinalVerify != nil && !record.FinalVerify.OK {
		count++
	}
	if record.BaselineVerify != nil && !record.BaselineVerify.OK && !failed {
		count++
	}
	for _, step := range record.Steps {
		if len(step.Protected) > 0 {
			count++
		}
		if len(step.Violations) > 0 {
			count++
		}
		outcome := step.Outcome
		if outcome.HasDeviations() {
			count++
		}
		if outcome.HasDecisions() {
			count++
		}
	}
	for _, check := range record.Checks {
		if strings.TrimSpace(check.Text) != "" {
			count++
		}
	}
	if record.AutoRecoveryState == agentflow.AutoRecoveryStateExhausted || record.AutoRecoveryState == agentflow.AutoRecoveryStateFailed {
		count++
	}
	return count
}

func flowRiskSummary(record agentflow.Record) string {
	count := flowRiskCount(record)
	if count == 0 {
		return ""
	}
	if record.FinalVerify != nil && !record.FinalVerify.OK {
		return "验证未通过"
	}
	if len(record.Steps) > 0 {
		for _, step := range record.Steps {
			if len(step.Protected) > 0 || len(step.Violations) > 0 {
				return "约束有风险"
			}
		}
	}
	if record.AutoRecoveryState == agentflow.AutoRecoveryStateExhausted {
		return "自动恢复已用完"
	}
	if count == 1 {
		return "需要复核"
	}
	return fmt.Sprintf("%d 项风险", count)
}

func openFlowDetailWindow(cx *core.Scope, props WorkbenchProps, toaster *ui.Toaster, key string) {
	desktop.OpenWindow(cx, desktop.WindowOptions{Key: "flow-detail:" + key, Title: "流程详情", Width: 900, Height: 780}, func(windowCx *core.Scope) core.Node {
		current := func() agentflow.Record {
			for _, record := range props.data().Flows {
				if record.Key() == key {
					return record
				}
			}
			return agentflow.Record{}
		}
		body, actions := flowPanelFor(windowCx, props, toaster, current)
		return WindowChrome(windowCx, "流程详情", core.View{TestID: "flow-detail-window", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Padding: core.All(18)}, Children: []core.Node{
			ui.ScrollView{TestID: "flow-detail-scroll", Style: ui.FillRest, ContentStyle: core.Style{Gap: 14, Padding: core.Edges{Right: 6}}, Children: []core.Node{body}},
			core.Show{When: func() bool { return actions != nil }, Then: func(*core.Scope) core.Node { return actions }},
		}})
	})
}

// openFlowAnalysisWindow 把多流程分析结果放在独立窗口中，避免压缩主列表；
// 后续知识库存储接入时，这里会增加“保存为业务知识”动作。
func openFlowAnalysisWindow(cx *core.Scope, result, errorText string, saveKnowledge func(string, string, string, []string, func(string)), sourceKeys []string, records []agentflow.Record) {
	desktop.OpenWindow(cx, desktop.WindowOptions{Key: "flow-analysis", Title: "流程分析", Width: 860, Height: 720}, func(windowCx *core.Scope) core.Node {
		useWorkbenchTheme(windowCx)
		colors := ui.ColorsOf(windowCx)
		content := strings.TrimSpace(result)
		if strings.TrimSpace(errorText) != "" {
			content = "分析失败：\n\n" + errorText
		}
		if content == "" {
			content = "分析已完成，但没有返回可展示的内容。"
		}
		title := core.NewSignal(windowCx, "")
		saved := core.NewSignal(windowCx, "")
		closeWindow := func() {
			if window := desktop.CurrentWindow(windowCx); window != nil {
				window.Close()
			}
		}
		return WindowChrome(windowCx, "流程分析", core.View{TestID: "flow-analysis-window", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Padding: core.All(20), Gap: 12}, Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween}, Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
					core.Icon{SVG: lucide.Sparkles(), Label: "流程分析", Style: core.Style{FontSize: 18}, StyleFunc: ui.Colored(colors.Accent)},
					core.Text{Content: "跨流程业务分析", Role: core.RoleHeader, Style: ui.TypeHeading},
				}},
				ui.Button{Text: "关闭", TestID: "close-flow-analysis", Variant: ui.ButtonGhost, OnPress: closeWindow},
			}},
			core.View{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Padding: core.All(14), CornerRadius: 10, Gap: 10}, StyleFunc: func() core.Style {
				return core.Style{Background: colors.Surface(), BorderWidth: 1, BorderColor: colors.Border()}
			}, Children: []core.Node{
				ui.Input{TestID: "flow-knowledge-title", Placeholder: "知识条目标题（可留空）", Value: title.Get, OnChange: title.Set},
				core.View{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{ui.TextView{Markdown: content, Selectable: true}}},
				core.Show{When: func() bool { return strings.TrimSpace(saved.Get()) != "" }, Then: func(*core.Scope) core.Node {
					return core.Text{Content: saved.Get(), Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Accent)}
				}},
				ui.Button{Text: "保存为业务知识草稿", TestID: "save-flow-knowledge", Variant: ui.ButtonTinted, Disabled: func() bool { return saveKnowledge == nil || strings.TrimSpace(content) == "" }, OnPress: func() {
					project := ""
					if len(records) > 0 {
						project = records[0].Project
					}
					saveKnowledge(project, title.Get(), content, sourceKeys, func(message string) {
						if message == "" {
							saved.Set("已保存为业务知识草稿，等待后续人工确认")
						} else {
							saved.Set(message)
						}
					})
				}},
			}},
		}})
	})
}

func flowItemLabel(record agentflow.Record) string {
	return ItemTypeLabel(domain.ItemType(record.ItemType)) + " #" + record.ItemID
}

// head 是右栏顶上的身份行：事项、项目、代码目录。
func (p flowPanel) head(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Dynamic(func(cx *core.Scope) core.Node {
		record := p.current()
		children := []core.Node{
			core.Text{Content: record.Title, MaxLines: 2, Role: core.RoleHeader, Style: ui.TypeHeading},
			core.Text{Content: flowItemLabel(record) + " · " + projectName(record.Project) + " · " + record.Stage.Label(), MaxLines: 1,
				Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Accent)},
		}
		if repo := strings.TrimSpace(record.Repo); repo != "" {
			children = append(children, core.Text{Content: "代码目录 " + repo + branchNote(record), MaxLines: 2, Selectable: core.SelectableOn,
				Style: monoStyle(), StyleFunc: ui.Colored(colors.Muted)})
		}
		children = append(children, flowStageRail(cx, record))
		children = append(children, core.View{TestID: "flow-decision-summary", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Wrap: core.Wrap}, Children: []core.Node{
			core.Text{Content: "下一步：" + flowNextAction(record), Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Text)},
			core.Show{When: func() bool { return flowRiskCount(record) > 0 }, Then: func(*core.Scope) core.Node {
				return core.Text{Content: "· " + flowRiskSummary(record), Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Danger)}
			}},
		}})
		if status := flowRecoveryStatus(record); status != "" {
			children = append(children, flowNotice(cx, status, colors.Accent, "flow-auto-recovery"))
		}
		return core.View{TestID: "flow-head", Style: core.Style{Gap: 4}, Children: children}
	})
}

// flowStageRail 把长流程压缩成一条可扫读的阶段带：当前阶段高亮、已完成阶段
// 变暗，失败阶段用危险色。用户不需要读完整记录就能判断下一步在哪里。
func flowStageRail(cx *core.Scope, record agentflow.Record) core.Node {
	colors := ui.ColorsOf(cx)
	labels := []string{"梳理", "方案", "基线", "执行", "结果", "写回"}
	current := flowStageIndex(record.Stage)
	failure := record.Stage == agentflow.StageBaselineFailed || record.Stage == agentflow.StageExecFailed
	children := make([]core.Node, 0, len(labels)*2-1)
	for index, label := range labels {
		if index > 0 {
			children = append(children, core.Text{Content: "›", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Line)})
		}
		ink := ui.Colored(colors.Muted)
		if index < current {
			ink = ui.Colored(colors.Text)
		}
		if index == current {
			ink = ui.Colored(colors.Accent)
			if failure {
				ink = ui.Colored(colors.Danger)
			}
		}
		children = append(children, core.Text{TestID: fmt.Sprintf("flow-stage-%d", index), Content: label, MaxLines: 1,
			Style: ui.TypeCaption.Merge(core.Style{FontWeight: ui.Medium}), StyleFunc: ink})
	}
	return core.View{TestID: "flow-stage-rail", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, MinWidth: core.Pt(0)}, Children: children}
}

func flowStageIndex(stage agentflow.Stage) int {
	switch stage {
	case agentflow.StageInvestigating:
		return 0
	case agentflow.StagePlanReview, agentflow.StageRejected:
		return 1
	case agentflow.StageBaseline, agentflow.StageBaselineFailed:
		return 2
	case agentflow.StageExecuting, agentflow.StageVerifying, agentflow.StageExecFailed:
		return 3
	case agentflow.StageResultReview:
		return 4
	case agentflow.StageWriteback, agentflow.StageArchived, agentflow.StageAbandoned:
		return 5
	default:
		return 0
	}
}

func branchNote(record agentflow.Record) string {
	if record.Branch == "" {
		return ""
	}
	return "（分支 " + record.Branch + "）"
}

// openDirButton 在资源管理器里打开记录目录。
func (p flowPanel) openDirButton() core.Node {
	return ui.Button{Text: "打开记录目录", TestID: "flow-open-dir", Variant: ui.ButtonGhost, Icon: lucide.FolderOpen,
		Disabled: func() bool { return p.props.Flow.OpenDir == nil },
		OnPress: func() {
			if p.props.Flow.OpenDir != nil {
				p.props.Flow.OpenDir(p.current().Key())
			}
		}}
}

// busy 是工具正在推进时的面板：说明在做什么，可以停止。
func (p flowPanel) busy(cx *core.Scope) (body, actions core.Node) {
	colors := ui.ColorsOf(cx)
	files := newFlowFiles(cx, p.props, p.current().Key())
	describe := map[agentflow.Stage]string{
		agentflow.StageInvestigating: "CLI 正在只读地梳理：读代码、查提交记录、写梳理报告。这一步不改任何文件。",
		agentflow.StageBaseline:      "正在改动之前跑一遍验证命令，记下哪些本来就没通过。",
		agentflow.StageExecuting:     "CLI 正按已批准的方案在你的工作目录里改代码。这期间请不要在同一个目录里手工改代码，否则会算进这一步的改动。",
		agentflow.StageVerifying:     "正在跑整体验证命令。",
	}
	body = core.Dynamic(func(cx *core.Scope) core.Node {
		record := p.current()
		return core.View{TestID: "flow-busy", Style: core.Style{Gap: 12}, Children: []core.Node{
			p.head(cx),
			core.Text{Content: describe[record.Stage], Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Text)},
			core.Text{Content: "从 " + flowStartedAt(record).Local().Format("15:04:05") + " 开始", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
			p.openDirButton(),
			flowStepsSection(cx, files, record),
		}}
	})
	actions = p.actionBar(cx, core.NewSignal(cx, ""), "flow-busy-actions", []core.Node{
		ui.Button{Text: "停止", TestID: "flow-stop", Variant: ui.ButtonOutline, Style: core.Style{FlexShrink: 0},
			Disabled: func() bool { return p.props.Flow.Stop == nil },
			OnPress: func() {
				if p.props.Flow.Stop != nil {
					p.props.Flow.Stop(p.current().Key())
				}
			}},
	}, nil, "停止后这一步记为失败；已经写进工作目录的改动不会自动撤销。")
	return body, actions
}

func flowRecoveryStatus(record agentflow.Record) string {
	if record.AutoRecoveryCount == 0 && record.AutoRecoveryState == "" {
		return ""
	}
	switch record.AutoRecoveryState {
	case agentflow.AutoRecoveryStateRecovering:
		return fmt.Sprintf("检测到上次进程中断，正在自动恢复（第 %d 次）", record.AutoRecoveryCount)
	case agentflow.AutoRecoveryStateRecovered:
		return fmt.Sprintf("已自动恢复 %d 次；如果再次中断，将停下来等你处理", record.AutoRecoveryCount)
	case agentflow.AutoRecoveryStateExhausted:
		return "自动恢复次数已用完，请检查工作目录和执行记录后手动重试"
	case agentflow.AutoRecoveryStateFailed:
		return "基线验证曾中断，已停下等待人工确认，工具不会替你跳过基线"
	}
	return ""
}

// flowStartedAt 是当前这一步开始的时间：正在进行的那个，或者最近一步。
func flowStartedAt(record agentflow.Record) time.Time {
	if record.Pending != nil {
		return record.Pending.StartedAt
	}
	if step, ok := record.LastStep(); ok {
		return step.StartedAt
	}
	return record.CreatedAt
}

// failed 是「执行失败」的面板：说明原因，由人重试或放弃。
func (p flowPanel) failed(cx *core.Scope) (body, actions core.Node) {
	colors := ui.ColorsOf(cx)
	message := core.NewSignal(cx, "")
	feedback := core.NewSignal(cx, "")
	files := newFlowFiles(cx, p.props, p.current().Key())
	body = core.Dynamic(func(cx *core.Scope) core.Node {
		record := p.current()
		return core.View{TestID: "flow-failed", Style: core.Style{Gap: 12}, Children: []core.Node{
			p.head(cx),
			flowNotice(cx, record.Error, colors.Danger, "flow-failed-reason"),
			core.Show{When: func() bool { return record.FailedAt != agentflow.FailedAtVerify }, Then: func(*core.Scope) core.Node {
				return ui.Input{TestID: "flow-retry-feedback", Multiline: true, Placeholder: "意见（可留空）：比如哪里没改对、要补什么",
					Value: feedback.Get, OnChange: feedback.Set, Style: core.Style{MinHeight: core.Pt(64)}}
			}},
			flowStepsSection(cx, files, record),
		}}
	})
	actions = core.Dynamic(func(cx *core.Scope) core.Node {
		record := p.current()
		retry, retryLabel, note := p.props.Flow.Execute, "重试这一步", "重试会从当前的工作目录接着做，可以附一句意见。"
		switch record.FailedAt {
		case agentflow.FailedAtInvestigate:
			retry = p.props.Flow.Reinvestigate
			retryLabel, note = "带意见重新梳理", "带着意见回到梳理，报告换一份新的。"
		case agentflow.FailedAtVerify:
			retryLabel, note = "重新验证", "上次的整体验证没有跑完，这次只补验证，不再执行一遍。"
		}
		return p.actionBar(cx, message, "flow-failed-actions", []core.Node{
			ui.Button{Text: "放弃这条流程", TestID: "flow-abandon", Variant: ui.ButtonGhost, Style: core.Style{FlexShrink: 0},
				OnPress: func() { p.abandon(cx, message, func() string { return "" }) }},
		}, ui.Button{Text: retryLabel, TestID: "flow-retry", Variant: ui.ButtonPrimary, Size: ui.SizeLarge, Style: core.Style{FlexShrink: 0},
			Disabled: func() bool { return retry == nil },
			OnPress: func() {
				if retry != nil {
					p.act(cx, message, retryLabel, func(done func(string)) { retry(record.Key(), strings.TrimSpace(feedback.Get()), done) })
				}
			}},
			note+" 改动留在工作目录里，没有提交。")
	})
	return body, actions
}

// baselineFailed 是基线验证没通过的面板：人选择带着已知失败继续，或者放弃。
func (p flowPanel) baselineFailed(cx *core.Scope) (body, actions core.Node) {
	colors := ui.ColorsOf(cx)
	message := core.NewSignal(cx, "")
	body = core.Dynamic(func(cx *core.Scope) core.Node {
		record := p.current()
		return core.View{TestID: "flow-baseline-failed", Style: core.Style{Gap: 12}, Children: []core.Node{
			p.head(cx),
			flowNotice(cx, "验证命令在改动之前就没有通过：这些失败不是这条流程造成的。继续的话，它们会记为已知失败，和这次改坏的分开看。", colors.Warn, "flow-baseline-note"),
			core.Text{Content: "基线验证：" + verifySummary(record.BaselineVerify), Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Text)},
			core.Show{When: func() bool {
				return record.BaselineVerify != nil && strings.TrimSpace(record.BaselineVerify.Output) != ""
			}, Then: func(cx *core.Scope) core.Node {
				return core.Text{Content: record.BaselineVerify.Output, Selectable: core.SelectableOn, MaxLines: 30, Style: monoStyle(), StyleFunc: ui.Colored(colors.Text)}
			}},
		}}
	})
	actions = core.Dynamic(func(cx *core.Scope) core.Node {
		return p.actionBar(cx, message, "flow-baseline-actions", []core.Node{
			ui.Button{Text: "放弃这条流程", TestID: "flow-abandon", Variant: ui.ButtonGhost, Style: core.Style{FlexShrink: 0},
				OnPress: func() { p.abandon(cx, message, func() string { return "" }) }},
		}, ui.Button{Text: "继续，记为已知失败", TestID: "flow-baseline-continue", Variant: ui.ButtonPrimary, Size: ui.SizeLarge, Style: core.Style{FlexShrink: 0},
			Disabled: func() bool { return p.props.Flow.Continue == nil },
			OnPress: func() {
				if p.props.Flow.Continue != nil {
					p.act(cx, message, "已继续", func(done func(string)) { p.props.Flow.Continue(p.current().Key(), done) })
				}
			}},
			"还没动代码。继续后 CLI 才开始按已批准的方案修改。")
	})
	return body, actions
}

// closed 是已经结束的流程（归档、驳回、放弃）：留下记录，不能再操作。
func (p flowPanel) closed(cx *core.Scope) (body, actions core.Node) {
	colors := ui.ColorsOf(cx)
	files := newFlowFiles(cx, p.props, p.current().Key())
	return core.Dynamic(func(cx *core.Scope) core.Node {
		record := p.current()
		reason := strings.TrimSpace(record.Error)
		switch record.Stage {
		case agentflow.StageRejected:
			reason = "驳回理由：" + reason
		case agentflow.StageAbandoned:
			reason = "放弃理由：" + reason
		}
		children := []core.Node{p.head(cx)}
		if reason != "" {
			children = append(children, flowNotice(cx, reason, colors.Muted, "flow-closed-reason"))
		}
		if record.Stage == agentflow.StageArchived {
			children = append(children, flowResultSummary(cx, record)...)
			children = append(children, flowWritebackLedger(cx, record))
		}
		children = append(children,
			core.View{TestID: "flow-record-tools", Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd}, Children: []core.Node{p.openDirButton()}},
			flowStepsSection(cx, files, record),
		)
		return core.View{TestID: "flow-closed", Style: core.Style{Gap: 12}, Children: children}
	}), nil
}

// flowNotice 是面板里的一条提示：说明、警告或错误。
func flowNotice(cx *core.Scope, text string, ink func() core.Color, testID string) core.Node {
	return core.Show{When: func() bool { return strings.TrimSpace(text) != "" }, Then: func(*core.Scope) core.Node {
		return core.View{TestID: testID, Style: core.Style{Gap: 4, Padding: core.Symmetric(8, 10), CornerRadius: 8}, StyleFunc: func() core.Style {
			return core.Style{Background: ui.Alpha(ink(), 0.08), BorderWidth: 1, BorderColor: ui.Alpha(ink(), 0.25)}
		}, Children: []core.Node{
			core.Text{Content: strings.TrimSpace(text), Selectable: core.SelectableOn, Style: ui.TypeCaption, StyleFunc: ui.Colored(ink)},
		}}
	}}
}

func verifySummary(result *agentflow.RunResult) string {
	if result == nil {
		return "没有跑"
	}
	label := "通过"
	if !result.OK {
		label = "未通过"
		if result.Err != "" {
			label += "（" + result.Err + "）"
		} else if result.ExitCode != 0 {
			label += fmt.Sprintf("（退出码 %d）", result.ExitCode)
		}
	}
	return fmt.Sprintf("%s，用时 %s", label, flowDuration(time.Duration(result.DurationSeconds)*time.Second))
}

func flowDuration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%d 秒", int(d.Round(time.Second)/time.Second))
	}
	return fmt.Sprintf("%d 分 %d 秒", int(d.Minutes()), int(d.Seconds())%60)
}

// flowStepsSection 是「执行记录」：每一步的时间、耗时、结果，和它留下的
// 提示词、命令、输出、差异。
func flowStepsSection(cx *core.Scope, files *flowFiles, record agentflow.Record) core.Node {
	colors := ui.ColorsOf(cx)
	steps := record.Steps
	if record.Pending != nil {
		steps = append(append([]agentflow.Step{}, steps...), *record.Pending)
	}
	if len(steps) == 0 {
		return core.View{}
	}
	return core.View{TestID: "flow-steps", Style: core.Style{Gap: 8}, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7}, Children: []core.Node{
			core.Icon{SVG: lucide.ListChecks(), Label: "任务列表", Style: core.Style{FontSize: 16}, StyleFunc: ui.Colored(colors.Accent)},
			core.Text{Content: "任务列表", Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Text)},
			core.Text{Content: fmt.Sprintf("%d 步", len(steps)), Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
		}},
		core.Each(func() []agentflow.Step { return steps }, func(step agentflow.Step) int { return step.Seq }, func(rowCx *core.Scope, step func() agentflow.Step, _ func() int) core.Node {
			return flowStepRow(rowCx, step, files)
		}),
	}}
}

func flowStepRow(cx *core.Scope, current func() agentflow.Step, files *flowFiles) core.Node {
	open := core.NewSignal(cx, false)
	id := fmt.Sprintf("flow-step-%d", current().Seq)
	return core.View{Style: core.Style{MinWidth: core.Pt(0)}, Children: []core.Node{
		core.Dynamic(func(cx *core.Scope) core.Node { return flowStepListItem(cx, current(), open) }),
		ui.Dialog{
			TestID: id + "-dialog",
			Open:   open.Get,
			OnOpenChange: func(shown bool, _ base.Reason) {
				if !shown {
					open.Set(false)
				}
			},
			TitleFunc: func() string { return fmt.Sprintf("第 %d 步 · %s", current().Seq, current().Label) },
			DescriptionFunc: func() string {
				step := current()
				return fmt.Sprintf("%s · %s", step.StartedAt.Local().Format("2006-01-02 15:04:05"), flowStepStatus(step))
			},
			Style: core.Style{Width: core.Pt(720)},
			Children: []core.Node{ui.ScrollView{TestID: id + "-dialog-scroll", Style: core.Style{MaxHeight: core.Pt(560)}, ContentStyle: core.Style{Gap: 12, Padding: core.Edges{Right: 4}}, Children: []core.Node{
				core.Dynamic(func(cx *core.Scope) core.Node { return flowStepDetails(cx, current(), files) }),
			}}},
			Footer: []core.Node{
				ui.Button{Text: "关闭", TestID: id + "-dialog-close", Variant: ui.ButtonGhost, OnPress: func() { open.Set(false) }},
			},
		},
	}}
}

func flowStepStatus(step agentflow.Step) string {
	if step.FinishedAt.IsZero() && step.Err == "" {
		return "进行中"
	}
	if step.Err != "" {
		return "执行异常"
	}
	if step.ExitCode != 0 {
		return fmt.Sprintf("退出码 %d", step.ExitCode)
	}
	return "已完成"
}

func flowStepListItem(cx *core.Scope, step agentflow.Step, open *core.Signal[bool]) core.Node {
	colors := ui.ColorsOf(cx)
	running := step.FinishedAt.IsZero() && step.Err == ""
	status, statusColor := flowStepStatus(step), colors.Accent
	switch {
	case step.Err != "":
		statusColor = colors.Danger
	case step.ExitCode != 0:
		statusColor = colors.Warn
	case running:
		statusColor = colors.Accent
	}
	ink := ui.Colored(statusColor)
	detail := step.StartedAt.Local().Format("15:04:05")
	if !running && !step.FinishedAt.Before(step.StartedAt) {
		detail += " · 用时 " + flowDuration(step.FinishedAt.Sub(step.StartedAt))
	}
	changeSummary := "无文件改动"
	if len(step.Changes) > 0 {
		changeSummary = fmt.Sprintf("%d 个文件", len(step.Changes))
		added, deleted := 0, 0
		for _, change := range step.Changes {
			added, deleted = added+change.Added, deleted+change.Deleted
		}
		if added >= 0 && deleted >= 0 {
			changeSummary += fmt.Sprintf(" · +%d −%d", added, deleted)
		}
	}
	return core.View{TestID: fmt.Sprintf("flow-step-%d", step.Seq), Role: core.RoleButton, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, Padding: core.Symmetric(10, 12), CornerRadius: 9, MinWidth: core.Pt(0), Cursor: core.CursorPointer, Hover: &core.Style{BorderColor: colors.Accent()}}, StyleFunc: func() core.Style {
		return core.Style{Background: colors.Inset(), BorderWidth: 1, BorderColor: colors.Border()}
	}, OnPress: func(core.PressEvent) { open.Set(true) }, Children: []core.Node{
		core.View{Style: core.Style{Width: core.Pt(28), Height: core.Pt(28), CornerRadius: 14, FlexShrink: 0, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, StyleFunc: func() core.Style {
			return core.Style{Background: ui.Alpha(statusColor(), 0.12)}
		}, Children: []core.Node{core.Text{Content: fmt.Sprint(step.Seq), Style: ui.TypeCaption.Merge(core.Style{FontWeight: ui.Semibold}), StyleFunc: ink}}},
		core.View{Style: core.Style{Gap: 3, FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}, Children: []core.Node{
			core.Text{Content: step.Label, MaxLines: 1, Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Text)},
			core.Text{Content: detail + " · " + changeSummary, MaxLines: 1, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
		}},
		core.View{Style: core.Style{Padding: core.Symmetric(3, 7), CornerRadius: 10, FlexShrink: 0}, StyleFunc: func() core.Style {
			return core.Style{Background: ui.Alpha(statusColor(), 0.10)}
		}, Children: []core.Node{core.Text{Content: status, Style: ui.TypeCaption.Merge(core.Style{FontWeight: ui.Medium}), StyleFunc: ink}}},
		core.Icon{SVG: lucide.ChevronRight(), Label: "查看步骤详情", Style: core.Style{FontSize: 16, FlexShrink: 0}, StyleFunc: ui.Colored(colors.Muted)},
	}}
}

func flowStepDetails(cx *core.Scope, step agentflow.Step, files *flowFiles) core.Node {
	colors := ui.ColorsOf(cx)
	running := step.FinishedAt.IsZero() && step.Err == ""
	children := []core.Node{}
	if step.Err != "" {
		children = append(children, core.Text{Content: step.Err, Selectable: core.SelectableOn, MaxLines: 4, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Danger)})
	}
	warnings := append(append([]string{}, step.Protected...), step.Violations...)
	for _, warning := range warnings {
		children = append(children, core.Text{Content: "⚠ " + warning, MaxLines: 3, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Warn)})
	}
	if len(step.Changes) > 0 {
		children = append(children, core.Text{Content: "改动：" + flowChangeList(step.Changes), Selectable: core.SelectableOn, MaxLines: 6, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Text)})
	}
	if !running {
		children = append(children, flowStepFiles(cx, files, step))
	}
	return core.View{TestID: fmt.Sprintf("flow-step-%d-details", step.Seq), Style: core.Style{Gap: 10}, Children: children}
}

// flowChangeList 把改动清单写成一行：状态 + 路径。
func flowChangeList(changes []gitrepo.Change) string {
	parts := make([]string, 0, len(changes))
	for _, change := range changes {
		parts = append(parts, changeStatus(change)+" "+change.Path)
	}
	return strings.Join(parts, "；")
}

func changeStatus(change gitrepo.Change) string {
	switch change.Status {
	case "A":
		return "新增"
	case "D":
		return "删除"
	}
	return "修改"
}

// stepFile 是这一步某个文件的记录目录相对路径；suffix 是 .prompt.md、
// .cmd.txt、.output.txt 或 .diff.patch。
func stepFile(step agentflow.Step, suffix string) string {
	return fmt.Sprintf("steps/%02d-%s%s", step.Seq, step.Name, suffix)
}

// flowStepFiles 是一步下面那排「看提示词 / 命令 / 输出 / 差异」。
func flowStepFiles(cx *core.Scope, files *flowFiles, step agentflow.Step) core.Node {
	children := []core.Node{
		files.node(cx, stepFile(step, ".output.txt"), "输出"),
		files.node(cx, stepFile(step, ".prompt.md"), "提示词"),
	}
	if step.Command != "" {
		children = append(children, files.node(cx, stepFile(step, ".cmd.txt"), "命令"))
	}
	if step.PatchFile != "" {
		children = append(children, files.node(cx, step.PatchFile, "差异"))
	}
	return core.View{TestID: fmt.Sprintf("flow-step-%d-files", step.Seq), Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, Wrap: core.Wrap}, Children: children}
}

// flowFiles 是面板里「看某个记录文件」的状态：哪些展开着、内容是什么。地图
// 在界面线程上改，改完拨动 changed 让界面重画。
type flowFiles struct {
	props   WorkbenchProps
	key     string
	open    map[string]bool
	loading map[string]bool
	content map[string]string
	failure map[string]string
	changed *core.Signal[int]
}

func newFlowFiles(cx *core.Scope, props WorkbenchProps, key string) *flowFiles {
	return &flowFiles{
		props: props, key: key,
		open: map[string]bool{}, loading: map[string]bool{}, content: map[string]string{}, failure: map[string]string{},
		changed: core.NewSignal(cx, 0),
	}
}

// toggle 展开或收起一个文件；第一次展开时读它。
func (f *flowFiles) toggle(rel string) {
	f.open[rel] = !f.open[rel]
	if f.open[rel] && !f.loading[rel] && f.content[rel] == "" && f.failure[rel] == "" && f.props.Flow.File != nil {
		f.loading[rel] = true
		f.props.Flow.File(f.key, rel, func(content, errorMessage string) {
			if !f.loading[rel] {
				return
			}
			f.loading[rel] = false
			f.content[rel], f.failure[rel] = content, errorMessage
			f.changed.Set(f.changed.Get() + 1)
		})
	}
	f.changed.Set(f.changed.Get() + 1)
}

// node 是「一个按钮 + 展开后的内容」。patch 结尾的按差异画，其余按等宽文字画。
func (f *flowFiles) node(cx *core.Scope, rel, label string) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		f.changed.Get()
		colors := ui.ColorsOf(cx)
		mark := "▸"
		if f.open[rel] {
			mark = "▾"
		}
		button := ui.Button{Text: label + " " + mark, TestID: "flow-file-" + fileTestSuffix(rel), Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { f.toggle(rel) }}
		if !f.open[rel] {
			return button
		}
		var body core.Node
		switch {
		case f.loading[rel]:
			body = core.Text{Content: "读取中…", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)}
		case f.failure[rel] != "":
			body = core.Text{Content: f.failure[rel], MaxLines: 3, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Danger)}
		case strings.TrimSpace(f.content[rel]) == "":
			body = core.Text{Content: "（空）", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)}
		case strings.HasSuffix(rel, ".patch"):
			body = flowDiff(cx, f.content[rel])
		default:
			body = core.Text{Content: f.content[rel], Selectable: core.SelectableOn, Style: monoStyle(), StyleFunc: ui.Colored(colors.Text)}
		}
		return core.View{TestID: "flow-file-body-" + fileTestSuffix(rel), Style: core.Style{Gap: 4}, Children: []core.Node{button, body}}
	})
}

func fileTestSuffix(rel string) string {
	return strings.NewReplacer("/", "-", ".", "-").Replace(rel)
}

// flowDiff 把统一差异按行画出来：加的绿、删的红、块头用强调色。
func flowDiff(cx *core.Scope, patch string) core.Node {
	colors := ui.ColorsOf(cx)
	lines := strings.Split(strings.TrimRight(patch, "\r\n"), "\n")
	truncated := ""
	if len(lines) > maxDiffLines {
		truncated = fmt.Sprintf("… 差异太长，界面只画了前 %d 行，完整内容在记录目录里", maxDiffLines)
		lines = lines[:maxDiffLines]
	}
	children := make([]core.Node, 0, len(lines)+1)
	for _, line := range lines {
		ink := ui.Colored(colors.Text)
		switch {
		case strings.HasPrefix(line, "+"):
			ink = ui.Colored(colors.Up)
		case strings.HasPrefix(line, "-"):
			ink = ui.Colored(colors.Danger)
		case strings.HasPrefix(line, "@@"), strings.HasPrefix(line, "diff "):
			ink = ui.Colored(colors.Accent)
		}
		if line == "" {
			line = " "
		}
		children = append(children, core.Text{Content: line, MaxLines: 1, Style: monoStyle(), StyleFunc: ink})
	}
	if truncated != "" {
		children = append(children, core.Text{Content: truncated, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Warn)})
	}
	return core.View{TestID: "flow-diff", Style: core.Style{Gap: 0, Padding: core.Symmetric(6, 8), CornerRadius: 6},
		StyleFunc: func() core.Style { return core.Style{Background: colors.Inset()} }, Children: children}
}
