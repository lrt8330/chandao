package ui

import (
	"fmt"

	"chandao/zentaotray/internal/domain"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/datatable"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/ui"
)

const (
	myDashboardWidth  = 1200
	myDashboardHeight = 900
)

// MyDashboardWindow hosts the native /my overview in its own desktop window.
type MyDashboardWindow struct {
	cx          *core.Scope
	window      *desktop.Window
	loadSummary func(done func(domain.MyDashboard, string))
	loadPage    func(kind domain.ItemType, page, pageSize int, done func([]domain.Item, int, string))
	loadDetail  func(domain.Item, func(domain.ItemDetail, string))
	loadImage   func(string, func([]byte, string))
	exportItem  func(domain.Item, func(domain.ItemDetail, string))
	dispatch    func(domain.Item, func(string))
	openURL     func(string)
}

func NewMyDashboardWindow(cx *core.Scope, loadSummary func(func(domain.MyDashboard, string)), loadPage func(domain.ItemType, int, int, func([]domain.Item, int, string)), loadDetail func(domain.Item, func(domain.ItemDetail, string)), loadImage func(string, func([]byte, string)), exportItem func(domain.Item, func(domain.ItemDetail, string)), dispatch func(domain.Item, func(string)), openURL func(string)) *MyDashboardWindow {
	return &MyDashboardWindow{cx: cx, loadSummary: loadSummary, loadPage: loadPage, loadDetail: loadDetail, loadImage: loadImage, exportItem: exportItem, dispatch: dispatch, openURL: openURL}
}

func (w *MyDashboardWindow) Close() {
	if w == nil {
		return
	}
	if w.window != nil && !w.window.Closed() {
		w.window.Close()
	}
	w.window = nil
}

func (w *MyDashboardWindow) Open() {
	if w == nil {
		return
	}
	if w.window != nil && !w.window.Closed() {
		w.window.Show()
		w.window.Focus()
		return
	}
	w.window = desktop.OpenWindow(w.cx, desktop.WindowOptions{
		Key: "my-dashboard", Title: "我的 · 禅道助手", Width: myDashboardWidth, Height: myDashboardHeight,
	}, func(cx *core.Scope) core.Node {
		return WindowChrome(cx, "我的 · 禅道助手", myDashboardWindowBody(cx, w.loadSummary, w.loadPage, w.loadDetail, w.loadImage, w.exportItem, w.dispatch, w.openURL))
	})
}

type myDashboardTab string

const (
	myTabTask     myDashboardTab = "task"
	myTabStory    myDashboardTab = "story"
	myTabBug      myDashboardTab = "bug"
	myTabProjects myDashboardTab = "projects"
)

func myDashboardWindowBody(cx *core.Scope, loadSummary func(func(domain.MyDashboard, string)), loadPage func(domain.ItemType, int, int, func([]domain.Item, int, string)), loadDetail func(domain.Item, func(domain.ItemDetail, string)), loadImage func(string, func([]byte, string)), exportItem func(domain.Item, func(domain.ItemDetail, string)), dispatch func(domain.Item, func(string)), openURL func(string)) core.Node {
	useWorkbenchTheme(cx)
	colors := ui.ColorsOf(cx)
	toaster := ui.NewToaster(cx)
	dashboard := core.NewSignal(cx, &domain.MyDashboard{})
	summaryLoading := core.NewSignal(cx, true)
	summaryError := core.NewSignal(cx, "")
	active := core.NewSignal(cx, myTabStory)
	rows := core.NewSignal(cx, &[]domain.Item{})
	tableLoading := core.NewSignal(cx, false)
	tableError := core.NewSignal(cx, "")
	total := core.NewSignal(cx, 0)
	selected := core.NewSignal[*domain.Item](cx, nil)
	detailOpen := core.NewSignal(cx, false)
	selectedView := func() domain.Item {
		value := selected.Get()
		if value == nil {
			return domain.Item{}
		}
		return *value
	}
	detailData, detailLoading, detailError := newDetailState(cx, selectedView, loadDetail, nil)
	rowsView := func() []domain.Item {
		value := rows.Get()
		if value == nil {
			return nil
		}
		return *value
	}

	data := func() domain.MyDashboard {
		value := dashboard.Get()
		if value == nil {
			return domain.MyDashboard{}
		}
		return *value
	}
	loadKind := func(kind myDashboardTab) {
		active.Set(kind)
		tableError.Set("")
		if kind == myTabProjects {
			return
		}
		tableLoading.Set(true)
		loadPage(domain.ItemType(kind), 1, 100, func(items []domain.Item, count int, errMessage string) {
			tableLoading.Set(false)
			if errMessage != "" {
				tableError.Set(errMessage)
				return
			}
			rows.Set(&items)
			total.Set(count)
		})
	}
	loadSummary(func(value domain.MyDashboard, errMessage string) {
		summaryLoading.Set(false)
		if errMessage != "" {
			summaryError.Set(errMessage)
			return
		}
		dashboard.Set(&value)
		switch {
		case value.TaskCount > 0:
			loadKind(myTabTask)
		case value.StoryCount > 0:
			loadKind(myTabStory)
		case value.BugCount > 0:
			loadKind(myTabBug)
		default:
			loadKind(myTabStory)
		}
	})
	return core.View{
		TestID: "my-dashboard-window",
		Style:  core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0), Padding: core.All(24), Gap: 16},
		StyleFunc: func() core.Style {
			return core.Style{
				Background: colors.Background(),
				Gradients: []core.Gradient{core.LinearGradient(180,
					core.RGBA(cobalt, 0.05),
					core.RGBA(cloudSurface, 0),
					core.RGBA(cloudSurface, 0),
				)},
			}
		},
		Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 12}, Children: []core.Node{
				core.Show{When: func() bool { return cx.Env().Window().Width >= 720 && cx.Env().Window().Height >= 600 }, Then: func(*core.Scope) core.Node { return illustration("dashboard-planner", dayPlanner, 117, 57) }},
				core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), Gap: 4}, Children: []core.Node{
					core.Text{Content: "我的概览", Role: core.RoleHeader, Style: ui.TypeHeading},
					core.Text{Content: "今日待办与项目进展", Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)},
				}},
			}},
			core.Dynamic(func(cx *core.Scope) core.Node {
				return myDashboardWindowSummary(cx, data, summaryLoading.Get(), summaryError.Get(), loadKind)
			}),
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, Wrap: core.Wrap}, Children: []core.Node{
				ui.Tabs[myDashboardTab]{
					Label: "我的分类", Value: active.Get, OnChange: loadKind,
					Options: []ui.Option[myDashboardTab]{
						{Value: myTabTask, Label: "我的任务", TestID: "my-tab-task"},
						{Value: myTabStory, Label: "我的研发需求", TestID: "my-tab-story"},
						{Value: myTabBug, Label: "我的 Bug", TestID: "my-tab-bug"},
						{Value: myTabProjects, Label: "项目", TestID: "my-tab-projects"},
					},
				},
				core.Text{ContentFunc: func() string {
					if active.Get() == myTabProjects {
						return fmt.Sprintf("%d 个项目", len(data().Projects))
					}
					return fmt.Sprintf("%d 条记录", total.Get())
				}, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
			}},
			core.Show{When: tableLoading.Get, Then: func(*core.Scope) core.Node {
				return core.Text{Content: "正在读取列表…", TestID: "my-table-loading", Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)}
			}},
			core.Show{When: func() bool { return tableError.Get() != "" }, Then: func(cx *core.Scope) core.Node {
				return settingsError(cx, tableError.Get, "my-table-error")
			}},
			core.Dynamic(func(cx *core.Scope) core.Node {
				return myDashboardTable(cx, active.Get(), data, rowsView(), openURL, func(item domain.Item) {
					itemCopy := item
					selected.Set(&itemCopy)
					detailOpen.Set(true)
				})
			}),
			myDashboardDetailDialog(cx, selectedView, detailOpen, detailData, detailLoading, detailError, exportItem, dispatch, openURL, toaster, loadImage),
			TopToasts(toaster, "my-dashboard-toasts"),
		},
	}
}

func myDashboardDetailDialog(cx *core.Scope, item func() domain.Item, open *core.Signal[bool], detail func() domain.ItemDetail, loading func() bool, errorMessage func() string, exportItem func(domain.Item, func(domain.ItemDetail, string)), dispatch func(domain.Item, func(string)), openURL func(string), toaster *ui.Toaster, loadImage func(string, func([]byte, string))) core.Node {
	close := func() { open.Set(false) }
	return ui.Dialog{
		TestID: "my-item-detail", Title: "事项详情",
		Open: open.Get,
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
				ui.Button{Text: "交给桌面智能体", TestID: "my-item-dispatch", Variant: ui.ButtonOutline, Disabled: func() bool { return dispatch == nil }, OnPress: func() {
					if dispatch != nil {
						dispatch(item(), func(message string) {
							if message == "" {
								showFeedback(toaster, ui.ToastSuccess, "已交给桌面智能体", "任务已注入客户端窗口")
							} else {
								showFeedback(toaster, ui.ToastInfo, "桌面智能体", message)
							}
						})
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

func myDashboardWindowSummary(cx *core.Scope, data func() domain.MyDashboard, loading bool, errorMessage string, selectTab func(myDashboardTab)) core.Node {
	colors := ui.ColorsOf(cx)
	return settingsGroup(cx, []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 12, Wrap: core.Wrap}, Children: []core.Node{
			core.Text{ContentFunc: func() string { return data().Greeting }, Role: core.RoleHeader, Style: ui.TypeHeading},
			core.Text{ContentFunc: func() string { return data().Date }, Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)},
		}},
		core.Show{When: func() bool { return loading }, Then: func(*core.Scope) core.Node {
			return core.Text{Content: "正在读取我的概览…", TestID: "my-summary-loading", Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)}
		}},
		core.Show{When: func() bool { return errorMessage != "" }, Then: func(cx *core.Scope) core.Node {
			return settingsError(cx, func() string { return errorMessage }, "my-summary-error")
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
			}, "my-overdue", chipTone{0xFCF1DA, 0xDBC497, cloudWarning}, func() { selectTab(myTabTask) }),
		}},
	})
}

func myDashboardTile(label string, value func() string, testID string, tone chipTone, onPress func()) core.Node {
	return core.View{
		TestID: testID, OnPress: func(core.PressEvent) { onPress() },
		Style: core.Style{
			Padding: core.All(12), Gap: 4, CornerRadius: 10,
			Background: core.RGB(tone.fill), BorderWidth: 1, BorderColor: core.RGB(tone.line),
			Gradients: []core.Gradient{core.LinearGradient(120, core.RGBA(cloudSurface, 0.7), core.RGBA(cloudSurface, 0))},
			Shadows:   []core.BoxShadow{cardShadow()},
			Cursor:    core.CursorPointer,
			Hover:     &core.Style{BorderColor: core.RGB(cobalt), Shadows: []core.BoxShadow{ui.Shadow(0, 6, 18, -4, core.RGBA(cobalt, 0.28))}},
			Pressed:   &core.Style{BorderColor: core.RGB(cobaltDark)},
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
			Gradients:   []core.Gradient{core.LinearGradient(180, core.RGBA(cobalt, 0.06), core.RGBA(cloudSurface, 0))},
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
