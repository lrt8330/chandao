package ui

import (
	"fmt"
	"math"
	"strings"
	"time"

	"chandao/zentaotray/internal/domain"
	"chandao/zentaotray/internal/infrastructure/agentflow"
	"chandao/zentaotray/internal/infrastructure/gitrepo"
	"github.com/nsgo-dev/nsgo/core"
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
	flows := func() []agentflow.Record { return props.data().Flows }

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

	// current 是选中的那条流程；记录变了它也跟着变。
	current := core.NewMemoFunc(cx, func() []agentflow.Record {
		key := selected.Get()
		for _, record := range flows() {
			if record.Key() == key {
				return []agentflow.Record{record}
			}
		}
		return nil
	}, sameFlow)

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

	// 列表栏约占内容区的四成，夹在 250 到 420 之间；其余宽度留给详情。
	listWidth := func() core.Points {
		window := cx.Env().Window().Width
		avail := window - sidebarWidth - 40
		if window < sidebarWindowWidth {
			avail = window - 24
		}
		return core.Points(math.Round(min(max(250, float64(avail)*0.42), 420)))
	}
	paneChrome := func() core.Style {
		return core.Style{Background: colors.Surface(), BorderWidth: 1, BorderColor: colors.Border(), CornerRadius: 12}
	}

	// 右栏的面板按「流程 + 阶段 + 梳理次数」各占一个作用域，作用域跟着这条
	// 键走：同一阶段里记录再变（多了步骤、改了耗时），面板只换内容，不重建，
	// 滚动位置留得住。
	panelKeys := func() []string {
		records := current.Get()
		if len(records) == 0 {
			return nil
		}
		return []string{flowPanelKey(records[0])}
	}
	panelRecord := func() agentflow.Record {
		if records := current.Get(); len(records) > 0 {
			return records[0]
		}
		return agentflow.Record{}
	}

	emptyState := func(*core.Scope) core.Node {
		return core.View{TestID: "flows-empty", Style: ui.FillRest.Merge(core.Style{Gap: 10, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}), Children: []core.Node{
			core.Text{Content: "还没有处理流程。在事项详情里点「生成修复方案」（Bug）或「生成实现方案」（任务、需求）：CLI 先只读梳理、给出方案，等你批准后才动代码；结果由你确认，写不写回禅道也由你决定。", MaxLines: 5,
				Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)},
		}}
	}

	// 正文分成左右两栏，各在自己的作用域里跟着记录更新。外层用 Show 而不是
	// Dynamic 盯着流程列表：Show 只在「有没有流程」翻转时重建，轮询（每
	// 60 秒一次）推来的数据不会把正文拆掉重来——否则右栏的滚动位置每次都
	// 会跳回顶部。
	split := func(cx *core.Scope) core.Node {
		return core.View{
			TestID: "flows-split",
			Style:  core.Style{Direction: core.Row, FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0), Gap: 12},
			Children: []core.Node{
				core.View{
					TestID: "flow-list",
					Style:  core.Style{FlexShrink: 0, MinHeight: core.Pt(0)},
					StyleFunc: func() core.Style {
						return core.Style{Width: core.Pt(listWidth())}
					},
					// 卡片跟着记录变；滚动区本身不重建，左栏的滚动位置也留得住。
					Children: []core.Node{ui.ScrollView{Style: ui.FillRest, ContentStyle: core.Style{Gap: 8, Padding: core.Edges{Right: 4}},
						Children: []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
							list := flows()
							rows := make([]core.Node, 0, len(list))
							for _, record := range list {
								rows = append(rows, flowCard(cx, record, selected))
							}
							return core.Group(rows)
						})},
					}},
				},
				// 右栏：没选时是提示，选了是那条流程的面板。正文在滚动区里，
				// 操作栏固定在面板底部：正文再长，按钮都点得到。
				core.Show{
					When: func() bool { return len(current.Get()) == 0 },
					Then: func(*core.Scope) core.Node {
						return core.View{TestID: "flow-detail-empty", Style: ui.FillRest.Merge(core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}), StyleFunc: paneChrome, Children: []core.Node{
							core.Text{Content: "点左侧任意一条流程，查看它的方案、执行记录或结果。", Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)},
						}}
					},
					Else: func(cx *core.Scope) core.Node {
						return core.View{
							TestID: "flow-detail", Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0)},
							Children: []core.Node{core.Each(panelKeys, func(key string) string { return key }, func(rowCx *core.Scope, _ func() string, _ func() int) core.Node {
								body, actions := flowPanelFor(rowCx, props, toaster, panelRecord)
								return core.View{
									Style:     core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0), Padding: core.All(14)},
									StyleFunc: paneChrome,
									Children: []core.Node{
										ui.ScrollView{TestID: "flow-detail-scroll", Style: ui.FillRest, ContentStyle: core.Style{Gap: 14, Padding: core.Edges{Right: 4, Bottom: 6}}, Children: []core.Node{body}},
										core.Show{When: func() bool { return actions != nil }, Then: func(*core.Scope) core.Node { return actions }},
									},
								}
							})},
						}
					},
				},
			},
		}
	}

	return core.View{
		TestID: "flows",
		Style:  core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0), Gap: 14},
		Children: []core.Node{
			pageHeader(cx, "处理流程", summary),
			core.Show{When: func() bool { return len(flows()) == 0 }, Then: emptyState, Else: split},
		},
	}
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
func flowCard(cx *core.Scope, record agentflow.Record, selected *core.Signal[string]) core.Node {
	colors := ui.ColorsOf(cx)
	stageInk := ui.Colored(colors.Accent)
	switch {
	case record.Stage == agentflow.StageExecFailed || record.Stage == agentflow.StageBaselineFailed:
		stageInk = ui.Colored(colors.Danger)
	case record.Stage.Finished():
		stageInk = ui.Colored(colors.Muted)
	case record.Stage.Waiting():
		stageInk = ui.Colored(colors.Warn)
	}
	title := record.Title
	if strings.TrimSpace(title) == "" {
		title = flowItemLabel(record)
	}
	return core.View{
		TestID: "flow-card-" + record.Key(),
		Role:   core.RoleButton,
		Style:  core.Style{Gap: 4, Padding: core.Symmetric(8, 10), CornerRadius: ui.RadiusControl, MinWidth: core.Pt(0), Cursor: core.CursorPointer, Hover: &core.Style{BorderColor: colors.Accent()}},
		StyleFunc: func() core.Style {
			style := core.Style{Background: colors.Inset(), BorderWidth: 1, BorderColor: colors.Border()}
			if selected.Get() == record.Key() {
				style.BorderColor = colors.Accent()
			}
			return style
		},
		OnPress: func(core.PressEvent) { selected.Set(record.Key()) },
		Children: []core.Node{
			core.Text{Content: title, MaxLines: 2, Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Text)},
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, MinWidth: core.Pt(0)}, Children: []core.Node{
				core.Text{Content: record.Stage.Label(), MaxLines: 1, Style: ui.TypeCaption.Merge(core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}), StyleFunc: stageInk},
				core.Text{Content: record.UpdatedAt.Local().Format("01-02 15:04"), Style: ui.TypeCaption.Merge(core.Style{FontFamily: Mono, FlexShrink: 0}), StyleFunc: ui.Colored(colors.Muted)},
			}},
			core.Text{Content: flowItemLabel(record) + " · " + projectName(record.Project), MaxLines: 1, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
		},
	}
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
		children = append(children, p.openDirButton(), flowStepsSection(cx, files, record))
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
	rows := make([]core.Node, 0, len(steps))
	for _, step := range steps {
		rows = append(rows, flowStepRow(cx, step, files))
	}
	return core.View{TestID: "flow-steps", Style: core.Style{Gap: 8}, Children: append([]core.Node{
		core.Text{Content: "执行记录", Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Text)},
		core.Text{Content: "每一步实际发出去的提示词、命令、输出和差异都存在记录目录里，可以离线复盘。", MaxLines: 2, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
	}, rows...)}
}

func flowStepRow(cx *core.Scope, step agentflow.Step, files *flowFiles) core.Node {
	colors := ui.ColorsOf(cx)
	running := step.FinishedAt.IsZero() && step.Err == ""
	status, ink := "完成", ui.Colored(colors.Muted)
	switch {
	case running:
		status = "进行中"
	case step.Err != "":
		status, ink = "没跑完", ui.Colored(colors.Danger)
	case step.ExitCode != 0:
		status, ink = fmt.Sprintf("退出码 %d", step.ExitCode), ui.Colored(colors.Warn)
	}
	detail := fmt.Sprintf("%s · %s", step.StartedAt.Local().Format("15:04:05"), status)
	if !running && !step.FinishedAt.Before(step.StartedAt) {
		detail += " · 用时 " + flowDuration(step.FinishedAt.Sub(step.StartedAt))
	}
	if len(step.Changes) > 0 {
		added, deleted := 0, 0
		for _, change := range step.Changes {
			added, deleted = added+change.Added, deleted+change.Deleted
		}
		detail += fmt.Sprintf(" · 改了 %d 个文件", len(step.Changes))
		if added >= 0 && deleted >= 0 {
			detail += fmt.Sprintf("（+%d −%d）", added, deleted)
		}
	}
	children := []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Wrap: core.Wrap}, Children: []core.Node{
			core.Text{Content: fmt.Sprintf("%d. %s", step.Seq, step.Label), Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Text)},
			core.Text{Content: detail, MaxLines: 2, Style: ui.TypeCaption, StyleFunc: ink},
		}},
	}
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
	return core.View{TestID: fmt.Sprintf("flow-step-%d", step.Seq), Style: core.Style{Gap: 6, Padding: core.Symmetric(6, 8), CornerRadius: 8},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Inset(), BorderWidth: 1, BorderColor: colors.Border()}
		},
		Children: children}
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
	return core.View{TestID: fmt.Sprintf("flow-step-%d-files", step.Seq), Style: core.Style{Gap: 4}, Children: children}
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
