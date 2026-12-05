package ui

import (
	"fmt"

	"chandao/zentaotray/internal/domain"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/datatable"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// myDashboardPageSize 是「我的」里一类列表每页的行数。
const myDashboardPageSize = 20

type myDashboardTab string

const (
	myTabTask     myDashboardTab = "task"
	myTabStory    myDashboardTab = "story"
	myTabBug      myDashboardTab = "bug"
	myTabProjects myDashboardTab = "projects"
	// myTabCreatedBug 不是「我的」里的一个类别：它读禅道地盘「贡献 → Bug」，
	// 列表与基线都单独走。
	myTabCreatedBug myDashboardTab = "created-bug"
)

// myCreatedBugs 是「我创建的 Bug」页签的能力。LoadItems 读取禅道地盘「贡献 →
// Bug」那份列表（我创建的 Bug，含已解决、已关闭的），为空时不出这一页签；其余
// 三项是详情里的禅道操作与备注，与「待我评审」页一样走主工作台的回调，为空时
// 这一页签的详情只读。
type myCreatedBugs struct {
	LoadItems      func(done func([]domain.Item, string))
	LoadActionForm func(domain.Item, string, string, func(domain.ActionForm, string))
	RunAction      func(domain.Item, string, map[string][]string, string, func(string))
	AddComment     func(domain.Item, string, []core.File, func(string))
}

// myDashboardBody 是「我的」页：概览卡与我的任务、研发需求、Bug、我创建的 Bug、
// 项目。内边距与背景由右侧内容区提供，每次进入这一页时重新读概览与列表。
// 「我创建的 Bug」页签的详情带禅道操作与备注，其余页签的详情只读。
func myDashboardBody(cx *core.Scope, loadSummary func(func(domain.MyDashboard, string)), loadItems func(domain.ItemType, func([]domain.Item, string)), loadDetail func(domain.Item, func(domain.ItemDetail, string)), loadImage func(string, func([]byte, string)), exportItem func(domain.Item, func(domain.ItemDetail, string)), dispatch func(domain.Item, func(string)), openURL func(string), createdBugs myCreatedBugs) core.Node {
	useWorkbenchTheme(cx)
	colors := ui.ColorsOf(cx)
	toaster := ui.NewToaster(cx)
	dashboard := core.NewSignal(cx, &domain.MyDashboard{})
	summaryLoading := core.NewSignal(cx, true)
	summaryError := core.NewSignal(cx, "")
	active := core.NewSignal(cx, myTabStory)
	rows := core.NewSignal[*[]domain.Item](cx, nil)
	tableLoading := core.NewSignal(cx, false)
	tableError := core.NewSignal(cx, "")
	page := core.NewSignal(cx, 1)
	selected := core.NewSignal[*domain.Item](cx, nil)
	detailOpen := core.NewSignal(cx, false)
	// detailCreated 记着打开的详情是不是从「我创建的 Bug」页签点开的：只有
	// 那一页签的详情带禅道操作。
	detailCreated := core.NewSignal(cx, false)
	selectedView := func() domain.Item {
		value := selected.Get()
		if value == nil {
			return domain.Item{}
		}
		return *value
	}
	// 两份详情各认各的事项：只读详情与带操作的详情不会同时打开，关掉后两份
	// 都不再指向选中项。
	plainView := func() domain.Item {
		if !detailOpen.Get() || detailCreated.Get() {
			return domain.Item{}
		}
		return selectedView()
	}
	createdView := func() domain.Item {
		if !detailOpen.Get() || !detailCreated.Get() {
			return domain.Item{}
		}
		return selectedView()
	}
	rowsView := func() []domain.Item {
		value := rows.Get()
		if value == nil {
			return nil
		}
		return *value
	}
	// 操作复核以「我创建的 Bug」列表为基线：选中的 Bug 还在列表里、状态没变
	// 才发得出操作。
	actionProps := WorkbenchProps{
		OnLoadItemActionForm: createdBugs.LoadActionForm,
		OnRunItemAction:      createdBugs.RunAction,
	}
	actionProps.DataFunc = func() WorkbenchData {
		if active.Get() != myTabCreatedBug {
			return WorkbenchData{Connected: true}
		}
		return WorkbenchData{Connected: true, Items: rowsView()}
	}
	// reload 在操作或备注成功后自增：带操作的详情由它自己重新拉取。
	reload := core.NewSignal(cx, 0)
	createdActions := newItemActionController(cx, actionProps, createdView, toaster, reload)
	detailData, detailLoading, detailError := newDetailState(cx, plainView, loadDetail, nil)

	data := func() domain.MyDashboard {
		value := dashboard.Get()
		if value == nil {
			return domain.MyDashboard{}
		}
		return *value
	}
	var listRequest int
	// applyList 是列表读回来后的统一处理：只认最后一次请求的结果。
	applyList := func(request int, items []domain.Item, errMessage string) {
		if cx.Disposed() || request != listRequest {
			return
		}
		tableLoading.Set(false)
		tableError.Set(errMessage)
		if errMessage == "" {
			rows.Set(&items)
		}
	}
	loadKind := func(kind myDashboardTab) {
		// 页签只在配了读取回调时出现；保险起见，没有回调时不进这一页签。
		if kind == myTabCreatedBug && createdBugs.LoadItems == nil {
			return
		}
		listRequest++
		request := listRequest
		active.Set(kind)
		page.Set(1)
		rows.Set(nil)
		tableError.Set("")
		tableLoading.Set(kind != myTabProjects)
		if kind == myTabProjects {
			return
		}
		if kind == myTabCreatedBug {
			createdBugs.LoadItems(func(items []domain.Item, errMessage string) { applyList(request, items, errMessage) })
			return
		}
		loadItems(domain.ItemType(kind), func(items []domain.Item, errMessage string) { applyList(request, items, errMessage) })
	}
	// rereadCreated 在操作或备注成功后重读「我创建的 Bug」：不清空当前列表、不翻
	// 回第一页，读回来后原位替换，选中的那条换成列表里的最新状态——详情里的操作
	// 按钮按它的新状态给，解决之后接着关闭不用关掉详情重开。重读失败时保留旧
	// 列表并给出错误，重试走 loadKind。
	rereadCreated := func() {
		listRequest++
		request := listRequest
		createdBugs.LoadItems(func(items []domain.Item, errMessage string) {
			if cx.Disposed() || request != listRequest || active.Get() != myTabCreatedBug {
				return
			}
			// 详情不会像「待我评审」那样收起：重读结束后把「正在刷新…」收掉。
			createdActions.clearFeedback()
			if errMessage != "" {
				tableError.Set(errMessage)
				return
			}
			rows.Set(&items)
			tableError.Set("")
			// 记录变少时页码跟着退回最后一页。
			if pages, _, _ := pageBounds(len(items), page.Get(), myDashboardPageSize); page.Get() > pages {
				page.Set(pages)
			}
			if value := selected.Get(); value != nil {
				for _, item := range items {
					if item.Key() == value.Key() {
						fresh := item
						selected.Set(&fresh)
						break
					}
				}
			}
		})
	}
	// 只认 reload 自增那一下；切回这一页签时 loadKind 已经重读过了，不再多读。
	handledReload := 0
	cx.Effect(func() {
		version := reload.Get()
		if version == handledReload {
			return
		}
		handledReload = version
		if active.Get() == myTabCreatedBug {
			// rereadCreated 里会读选中项，那些读取不能变成这个副作用的依赖。
			core.Untracked(cx, func() bool { rereadCreated(); return true })
		}
	})
	refreshSummary := func() {
		summaryLoading.Set(true)
		summaryError.Set("")
		loadSummary(func(value domain.MyDashboard, errMessage string) {
			if cx.Disposed() {
				return
			}
			summaryLoading.Set(false)
			summaryError.Set(errMessage)
			if errMessage != "" {
				// 概览读不到不该让整页只剩一条错误：还没读过列表时先按任务
				// 页签读出来，重试成功后概览回来，页签不动。
				if listRequest == 0 {
					loadKind(myTabTask)
				}
				return
			}
			dashboard.Set(&value)
			// Only the initial, untouched view follows the summary's default tab.
			if listRequest != 0 {
				return
			}
			switch {
			case value.TaskCount > 0:
				loadKind(myTabTask)
			case value.StoryCount == 0 && value.BugCount > 0:
				loadKind(myTabBug)
			default:
				loadKind(myTabStory)
			}
		})
	}
	refreshSummary()

	var dispatchItem func(domain.Item)
	if dispatch != nil {
		dispatchItem = func(item domain.Item) {
			dispatch(item, func(message string) {
				if message == "" {
					showFeedback(toaster, ui.ToastSuccess, "已交给桌面智能体", "任务已注入客户端窗口")
					return
				}
				showFeedback(toaster, ui.ToastInfo, "桌面智能体", message)
			})
		}
	}
	var exportCreated func(domain.Item)
	if exportItem != nil {
		exportCreated = func(item domain.Item) {
			exportItem(item, func(domain.ItemDetail, string) {
				showFeedback(toaster, ui.ToastSuccess, "导出已打开", "可复制完整详情内容")
			})
		}
	}
	closeDetail := func() { detailOpen.Set(false) }
	tabOptions := []ui.Option[myDashboardTab]{
		{Value: myTabTask, Label: "我的任务", TestID: "my-tab-task"},
		{Value: myTabStory, Label: "我的研发需求", TestID: "my-tab-story"},
		{Value: myTabBug, Label: "我的 Bug", TestID: "my-tab-bug"},
	}
	if createdBugs.LoadItems != nil {
		tabOptions = append(tabOptions, ui.Option[myDashboardTab]{Value: myTabCreatedBug, Label: "我创建的 Bug", TestID: "my-tab-created-bug"})
	}
	tabOptions = append(tabOptions, ui.Option[myDashboardTab]{Value: myTabProjects, Label: "项目", TestID: "my-tab-projects"})
	return core.View{
		TestID: "my-dashboard",
		Style:  core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0), Gap: 16},
		Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 12}, Children: []core.Node{
				core.Show{When: func() bool { return cx.Env().Window().Width >= 720 && cx.Env().Window().Height >= 600 }, Then: func(*core.Scope) core.Node { return illustration("dashboard-planner", dayPlanner, 117, 57) }},
				core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), Gap: 4}, Children: []core.Node{
					core.Text{Content: "我的概览", Role: core.RoleHeader, Style: ui.TypeHeading},
					core.Text{Content: "今日待办与项目进展", Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)},
				}},
			}},
			core.Dynamic(func(cx *core.Scope) core.Node {
				return myDashboardWindowSummary(cx, data, summaryLoading.Get(), summaryError.Get(), loadKind, refreshSummary)
			}),
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, Wrap: core.Wrap}, Children: []core.Node{
				ui.Tabs[myDashboardTab]{
					Label: "我的分类", Value: active.Get, OnChange: loadKind,
					Options: tabOptions,
				},
			}},
			core.Dynamic(func(cx *core.Scope) core.Node {
				projects := active.Get() == myTabProjects
				if projects && (summaryLoading.Get() || summaryError.Get() != "") {
					return nil
				}
				if !projects && tableLoading.Get() {
					return core.Text{Content: "正在读取列表…", TestID: "my-table-loading", Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)}
				}
				if !projects && tableError.Get() != "" {
					return core.View{Style: core.Style{Gap: 8, AlignItems: core.AlignStart}, Children: []core.Node{
						settingsError(cx, tableError.Get, "my-table-error"),
						ui.Button{Text: "重试列表", TestID: "my-table-retry", Variant: ui.ButtonOutline, OnPress: func() { loadKind(active.Get()) }},
					}}
				}
				if !projects && rows.Get() == nil {
					return nil
				}
				items := rowsView()
				pages, start, end := pageBounds(len(items), page.Get(), myDashboardPageSize)
				rangeText := fmt.Sprintf("共 %d 条记录", len(items))
				if projects {
					rangeText = fmt.Sprintf("%d 个项目", len(data().Projects))
				} else if pages > 1 {
					rangeText = fmt.Sprintf("第 %d–%d 条 / 共 %d 条", start+1, end, len(items))
				}
				return core.View{Style: ui.FillRest.Merge(core.Style{Gap: 8}), Children: []core.Node{
					myDashboardTable(cx, active.Get(), data, items[start:end], openURL, func(item domain.Item) {
						selected.Set(&item)
						detailCreated.Set(active.Get() == myTabCreatedBug)
						detailOpen.Set(true)
					}),
					core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8, Wrap: core.Wrap}, Children: []core.Node{
						core.Text{Content: rangeText, TestID: "my-page-range", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
						core.Show{When: func() bool { return !projects && pages > 1 }, Then: func(*core.Scope) core.Node {
							return ui.Pagination{TestID: "my-pagination", Label: "我的事项分页", PreviousLabel: "上一页", NextLabel: "下一页",
								Page: page.Get, TotalPages: func() int { return pages }, VisiblePages: 3, OnChange: page.Set}
						}},
					}},
				}}
			}),
			myDashboardDetailDialog(cx, plainView, func() bool { return detailOpen.Get() && !detailCreated.Get() }, closeDetail, detailData, detailLoading, detailError, exportItem, dispatchItem, openURL, toaster, loadImage),
			// 「我创建的 Bug」的操作确认框与表单：随带操作的详情一起挂在页面上。
			createdActions.confirmDialog(cx),
			createdActions.formDialog(cx),
			itemDetailDialog(cx, createdView, openURL, closeDetail, createdActions, exportCreated, dispatchItem,
				func() string { return "交给桌面智能体" }, toaster, loadDetail, loadImage, createdBugs.AddComment, reload),
			TopToasts(toaster, "my-dashboard-toasts"),
		},
	}
}

// myDashboardDetailDialog 是「我的」里只读的详情弹窗：我的任务、研发需求、Bug
// 与这里没有禅道操作，只有导出、复制链接、交给桌面智能体与在禅道打开。
func myDashboardDetailDialog(cx *core.Scope, item func() domain.Item, open func() bool, close func(), detail func() domain.ItemDetail, loading func() bool, errorMessage func() string, exportItem func(domain.Item, func(domain.ItemDetail, string)), dispatchItem func(domain.Item), openURL func(string), toaster *ui.Toaster, loadImage func(string, func([]byte, string))) core.Node {
	return ui.Dialog{
		TestID: "my-item-detail", Title: "事项详情",
		Open: open,
		OnOpenChange: func(shown bool, _ base.Reason) {
			if !shown {
				close()
			}
		},
		StyleFunc: func() core.Style { return detailDialogChrome(cx) },
		Children: []core.Node{
			detailIdentity(cx, item),
			detailTitle(item),
			itemDetailBody(cx, item),
			ui.ScrollView{Style: ui.FillRest, ContentStyle: core.Style{Gap: 12}, Children: []core.Node{
				zentaoDetailSections(cx, detail, loading, errorMessage, loadImage),
			}},
		},
		Footer: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6, JustifyContent: core.JustifyEnd, Width: core.Pct(100)}, Children: []core.Node{
				ui.Button{Text: "导出", TestID: "my-item-export", Variant: ui.ButtonOutline, Disabled: func() bool { return exportItem == nil }, OnPress: func() {
					if exportItem != nil {
						exportItem(item(), func(domain.ItemDetail, string) {
							showFeedback(toaster, ui.ToastSuccess, "导出已打开", "可复制完整详情内容")
						})
					}
				}},
				ui.Button{Text: "复制链接", TestID: "my-item-copy", Variant: ui.ButtonGhost, Disabled: func() bool { return item().URL == "" }, OnPress: func() {
					cx.SetClipboard(singleViewLink(item().URL))
					showFeedback(toaster, ui.ToastSuccess, "复制成功", "事项链接已复制到剪贴板")
				}},
				ui.Button{Text: "交给桌面智能体", TestID: "my-item-dispatch", Variant: ui.ButtonOutline, Disabled: func() bool { return dispatchItem == nil }, OnPress: func() {
					if dispatchItem != nil {
						dispatchItem(item())
					}
				}},
				ui.Button{Text: "关闭", TestID: "close-my-item-detail", Variant: ui.ButtonOutline, OnPress: close},
				ui.Button{Text: "在禅道打开", TestID: "open-my-item-zentao", Variant: ui.ButtonOutline, OnPress: func() {
					if openURL != nil && item().URL != "" {
						openURL(item().URL)
					}
				}},
			}},
		},
	}
}

func myDashboardWindowSummary(cx *core.Scope, data func() domain.MyDashboard, loading bool, errorMessage string, selectTab func(myDashboardTab), retry func()) core.Node {
	colors := ui.ColorsOf(cx)
	if loading {
		return settingsGroup(cx, []core.Node{core.Text{Content: "正在读取我的概览…", TestID: "my-summary-loading", Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)}})
	}
	if errorMessage != "" {
		return settingsGroup(cx, []core.Node{
			settingsError(cx, func() string { return errorMessage }, "my-summary-error"),
			ui.Button{Text: "重试概览", TestID: "my-summary-retry", Variant: ui.ButtonOutline, OnPress: retry},
		})
	}
	return settingsGroup(cx, []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 12, Wrap: core.Wrap}, Children: []core.Node{
			core.Text{ContentFunc: func() string { return data().Greeting }, Role: core.RoleHeader, Style: ui.TypeHeading},
			core.Text{ContentFunc: func() string { return data().Date }, Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)},
		}},
		core.View{Style: core.Style{Display: core.DisplayGrid, Gap: 8}, StyleFunc: func() core.Style {
			columns := "repeat(4, minmax(0, 1fr))"
			if cx.Env().Window().Width < 560 {
				columns = "repeat(2, minmax(0, 1fr))"
			}
			return core.Style{GridTemplateColumns: core.GridTracks(columns)}
		}, Children: []core.Node{
			myDashboardTile("我的任务", func() string { return fmt.Sprint(data().TaskCount) }, "my-task-count", itemTone(domain.ItemTask), func() { selectTab(myTabTask) }),
			myDashboardTile("我的研发需求", func() string { return fmt.Sprint(data().StoryCount) }, "my-story-count", itemTone(domain.ItemStory), func() { selectTab(myTabStory) }),
			myDashboardTile("我的 Bug", func() string { return fmt.Sprint(data().BugCount) }, "my-bug-count", itemTone(domain.ItemBug), func() { selectTab(myTabBug) }),
			myDashboardTile("已延期", func() string {
				if data().Overdue == "" {
					return "0"
				}
				return data().Overdue
			}, "my-overdue", chipTone{0xFCF1DA, 0xDBC497, warningInk}, func() { selectTab(myTabTask) }),
		}},
	})
}

func myDashboardTile(label string, value func() string, testID string, tone chipTone, onPress func()) core.Node {
	return core.View{
		TestID: testID, OnPress: func(core.PressEvent) { onPress() },
		Style: core.Style{
			Padding: core.All(12), Gap: 4, CornerRadius: 10,
			Background: core.RGB(tone.fill), BorderWidth: 1, BorderColor: core.RGB(tone.line),
			Gradients: []core.Gradient{core.LinearGradient(120, core.RGBA(surfaceWhite, 0.7), core.RGBA(surfaceWhite, 0))},
			Shadows:   []core.BoxShadow{cardShadow()},
			Cursor:    core.CursorPointer,
			Hover:     &core.Style{BorderColor: core.RGB(accent), Shadows: []core.BoxShadow{ui.Shadow(0, 6, 18, -4, core.RGBA(accent, 0.28))}},
			Pressed:   &core.Style{BorderColor: core.RGB(accentDeep)},
		},
		Children: []core.Node{
			core.Text{Content: label, Style: ui.TypeCaption.Merge(core.Style{Color: core.RGB(tone.ink)})},
			core.Text{ContentFunc: value, TestID: testID + "-value", Style: ui.TypeHeading.Merge(core.Style{FontSize: 26, LineHeight: 30, Color: core.RGB(tone.ink)})},
		},
	}
}

func myDashboardTable(cx *core.Scope, tab myDashboardTab, data func() domain.MyDashboard, items []domain.Item, openURL func(string), onSelect func(domain.Item)) core.Node {
	colors := ui.ColorsOf(cx)
	projects := tab == myTabProjects
	columns := func() []datatable.Column {
		if projects {
			return []datatable.Column{
				{Key: "name", Title: "项目", Width: 260, Fixed: true},
				{Key: "owner", Title: "负责人", Width: 120},
				{Key: "status", Title: "状态", Width: 100},
				{Key: "people", Title: "人数", Width: 80, Align: datatable.AlignEndColumn},
				{Key: "consumed", Title: "消耗", Width: 100, Align: datatable.AlignEndColumn},
				{Key: "story", Title: "剩余需求", Width: 100, Align: datatable.AlignEndColumn},
				{Key: "task", Title: "剩余任务", Width: 100, Align: datatable.AlignEndColumn},
				{Key: "bug", Title: "剩余 Bug", Width: 100, Align: datatable.AlignEndColumn},
			}
		}
		return []datatable.Column{
			{Key: "id", Title: "编号", Width: 90, Fixed: true},
			{Key: "title", Title: "标题", Width: 520, MinWidth: 240},
			{Key: "project", Title: "项目", Width: 220},
			{Key: "status", Title: "状态", Width: 110},
			{Key: "updated", Title: "更新时间", Width: 140},
		}
	}
	rowCount := func() int {
		if projects {
			return len(data().Projects)
		}
		return len(items)
	}
	return datatable.DataTable{
		TestID: "my-dashboard-table", Label: "我的事项表格",
		Columns: columns, RowCount: rowCount, RowHeight: 34, FontSize: 13, NoRowHeader: true,
		Text: func(row, column int) string {
			if projects {
				if row < 0 || row >= len(data().Projects) {
					return ""
				}
				project := data().Projects[row]
				switch column {
				case 0:
					return project.Name
				case 1:
					return project.Owner
				case 2:
					return project.Status
				case 3:
					return project.People
				case 4:
					return project.Consumed
				case 5:
					return fmt.Sprint(project.RemainingStory)
				case 6:
					return fmt.Sprint(project.RemainingTask)
				case 7:
					return fmt.Sprint(project.RemainingBug)
				}
				return ""
			}
			if row < 0 || row >= len(items) {
				return ""
			}
			item := items[row]
			switch column {
			case 0:
				return "#" + item.ID
			case 1:
				return item.Title
			case 2:
				return item.Project
			case 3:
				return item.Status
			case 4:
				return item.UpdatedAt
			}
			return ""
		},
		Styles: myDashboardTableStyles(colors),
		Style:  core.Style{FlexGrow: 1, FlexShrink: 1, MinHeight: core.Pt(0), BorderWidth: 1, BorderColor: colors.Border(), CornerRadius: 10},
		Empty:  core.Text{Content: "暂无记录", Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)},
		OnRowPress: func(press datatable.Press) {
			if projects || onSelect == nil || press.Row < 0 || press.Row >= len(items) {
				return
			}
			onSelect(items[press.Row])
		},
		OnDoublePress: func(row, column int) {
			if projects || openURL == nil || row < 0 || row >= len(items) {
				return
			}
			openURL(items[row].URL)
		},
	}
}

func myDashboardTableStyles(colors ui.Colors) datatable.Styles {
	p := colors.Now()
	cell := core.Style{Padding: core.Symmetric(7, 10), FontSize: 13}
	return datatable.Styles{
		Header: core.Style{Background: p.Inset,
			Gradients:   []core.Gradient{core.LinearGradient(180, core.RGBA(accent, 0.06), core.RGBA(surfaceWhite, 0))},
			BorderColor: p.Border, Borders: core.Edges{Bottom: 1}},
		HeaderCell: cell.Merge(core.Style{FontWeight: ui.Medium}), HeaderContent: cell,
		Row:         core.Style{BorderColor: p.Border, Borders: core.Edges{Bottom: 1}},
		RowOdd:      core.Style{Background: p.Inset},
		RowHover:    core.Style{Background: p.Hover},
		RowSelected: core.Style{Background: p.Selection},
		Cell:        cell, CellSelected: core.Style{Background: p.Selection},
		Empty: core.Style{Padding: core.All(24)},
	}
}
