package ui

import (
	"fmt"
	"hash/fnv"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"chandao/zentaotray/internal/domain"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// Workbench renders the Zentao dashboard and owns its local filters and dialogs.
func Workbench(cx *core.Scope, props WorkbenchProps) core.Node {
	useWorkbenchTheme(cx)
	filter := core.NewSignal(cx, itemFilterAll)
	changesOnly := core.NewSignal(cx, false)
	settingsOpen := core.NewSignal(cx, false)
	paletteOpen := core.NewSignal(cx, false)
	// Ctrl+K 打开命令面板，Ctrl+R 立即刷新；绑定随工作台存活。
	cx.OnKey("mod+k", func() { paletteOpen.Set(!paletteOpen.Get()) })
	cx.OnKey("mod+r", func() {
		if props.OnRefresh != nil && !props.data().Loading && !props.data().NeedsLogin {
			props.OnRefresh()
		}
	})
	selection := ui.NewSelection(cx, false)
	selectedKey := props.SelectedKey
	if selectedKey == nil {
		selectedKey = core.NewSignal(cx, "")
	}
	// panel 是右侧内容区当前显示的那一页，由左侧导航栏和命令面板切换。
	panel := core.NewSignal(cx, panelList)
	// 消息弹窗点开事项时只改 SelectedKey：内容区跟着回到指派列表，详情才看
	// 得见。只认 SelectedKey 的变化——panel 是这里改的，不能成为依赖，否则
	// 列表里有选中项时就再也切不到别的页。
	cx.Effect(func() {
		if selectedKey.Get() != "" && core.Untracked(cx, panel.Get) != panelList {
			panel.Set(panelList)
		}
	})
	// 智能体运行记录里「定位到事项」可能定位的是当前已选中的那条：
	// SelectedKey 不变，上面的联动不会触发，这里直接回到列表。
	focusAgentRunItem := func(itemKey string) {
		panel.Set(panelList)
		if props.OnFocusAgentRunItem != nil {
			props.OnFocusAgentRunItem(itemKey)
		}
	}
	onSelectionChange := func(selection *ui.Selection) {
		// 分组头不参与选中：只把事项行落到 selectedKey。
		for _, key := range selection.Keys() {
			if s, ok := key.(string); ok && !strings.HasPrefix(s, groupKeyPrefix) {
				selectedKey.Set(s)
				return
			}
		}
		selectedKey.Set("")
	}
	toaster := ui.NewToaster(cx)
	browse := newLocalBrowse(cx, toaster)
	exports := NewItemExportWindow(cx)
	cx.Cleanup(exports.Close)
	exportItem := func(item domain.Item) {
		if props.OnExportItem == nil {
			return
		}
		exports.Open(item)
		props.OnExportItem(item, func(detail domain.ItemDetail, errorMessage string) {
			exports.SetResult(detail, errorMessage)
		})
	}
	dispatchItem := func(item domain.Item) {
		if props.OnDispatchAgent == nil {
			return
		}
		props.OnDispatchAgent(item, func(message string) {
			if message == "" {
				showFeedback(toaster, ui.ToastSuccess, "已交给桌面智能体", "任务已注入客户端窗口")
				return
			}
			showFeedback(toaster, ui.ToastInfo, "桌面智能体", message)
		})
	}
	// 按钮文案跟随调度模式：手动=只注入不发送；自动=注入并发送。
	dispatchLabel := func() string {
		if props.data().Agent.Mode == "auto" {
			return "自动解决"
		}
		return "交给桌面智能体"
	}
	serverPaged := props.OnLoadPage != nil
	// filterActive 表示当前有项目、搜索或「筛选与排序」的条件；useFullSet 表示
	// 这次筛选已经拿到全量集，可以跨页统计与翻页。筛选和排序只对整份列表
	// 有意义，所以它们一出现也按需拉全量。
	filterActive := func() bool {
		return browse.project.Get() != "" || browse.query.Get() != "" || browse.options.Get().Active()
	}
	useFullSet := func() bool { return serverPaged && filterActive() && props.data().AllLoaded }
	// 「其它」是一个独立范围：本机基线里已不在当前指派中的记录，与「全部
	// 指派」「本轮变化」互斥。localPaging 表示列表走本地分页（全量筛选或
	// 「其它」）；否则按页模式下列表就是服务器当前页。
	othersOnly := core.NewSignal(cx, false)
	localPaging := func() bool { return othersOnly.Get() || useFullSet() }
	otherItems := core.NewMemoFunc(cx, func() []domain.Item { return otherRecords(props.data()) }, slices.Equal)
	othersCounts := core.NewMemoFunc(cx, func() othersKpis { return countOthers(otherItems.Get()) }, func(a, b othersKpis) bool { return a == b })
	filteredItems := core.NewMemoFunc(cx, func() []domain.Item {
		data := props.data()
		query, project := browse.query.Get(), browse.project.Get()
		kind, onlyChanged := filter.Get(), changesOnly.Get()
		others := othersOnly.Get()
		options := browse.options.Get()
		today := time.Now()
		// 按页模式下，项目/搜索/筛选必须覆盖全部未完成指派，而不是只看已
		// 加载的那一页；全量集就绪后本地筛选，翻页也走本地。
		useAll := serverPaged && filterActive() && data.AllLoaded
		changedKeys := make(map[string]struct{}, len(data.Changes))
		for _, change := range data.Changes {
			changedKeys[change.Item.Key()] = struct{}{}
		}
		var candidates []domain.Item
		switch {
		case others:
			candidates = otherItems.Get()
		case useAll:
			candidates = data.AllItems
		default:
			candidates = data.Items
		}
		if onlyChanged {
			// 「仅看本轮变化」还要包含已离开待办的终态事项（done/resolved 等），
			// 否则变化计数与列表对不上、通知也定位不到。复制一份再追加，
			// 避免写到 candidates 的底层数组。
			seen := make(map[string]struct{}, len(candidates))
			for _, item := range candidates {
				seen[item.Key()] = struct{}{}
			}
			merged := append([]domain.Item(nil), candidates...)
			for _, change := range data.Changes {
				if _, exists := seen[change.Item.Key()]; exists {
					continue
				}
				merged = append(merged, change.Item)
			}
			candidates = merged
		}
		var visible []domain.Item
		for _, item := range candidates {
			_, changed := changedKeys[item.Key()]
			if onlyChanged && !changed {
				continue
			}
			if project != "" && projectName(item.Project) != project {
				continue
			}
			if !options.matches(item, today) {
				continue
			}
			if (kind == itemFilterAll || string(item.Type) == string(kind)) && matchesLocalQuery(item, query) {
				visible = append(visible, item)
			}
		}
		// 「其它」与全量筛选也排成列表顺序；projectEntries 会把同一项目的
		// 记录收进同一个分组头，所以项目按各自最新记录的先后出现。选了排序
		// 时不论哪种取数方式都按它排。
		if useAll || others || options.sort != sortDefault {
			sortListItems(visible, options.sort)
		}
		return visible
	}, slices.Equal)
	page := core.NewSignal(cx, 1)
	pageSize := core.NewSignal(cx, 10)
	var listRef core.Ref
	loggedIn := core.NewMemoFunc(cx, func() bool { return !props.data().NeedsLogin }, func(a, b bool) bool { return a == b })
	requestPage := func(pageNumber, size int) {
		if !serverPaged {
			return
		}
		kind := domain.ItemType("")
		if filter.Get() != itemFilterAll {
			kind = domain.ItemType(filter.Get())
		}
		props.OnLoadPage(kind, pageNumber, size, func(items []domain.Item, total int, errMessage string) {
			if errMessage != "" {
				return
			}
			// 页结果回来时列表若已切到本地分页（「其它」、全量筛选），页码与
			// 滚动位置归那份列表管，不跟着服务器页走。
			if localPaging() {
				return
			}
			page.Set(pageNumber)
			listRef.ScrollToIndex(0, false)
		})
	}
	totalItems := func() int {
		if !serverPaged || localPaging() {
			return len(filteredItems.Get())
		}
		// 服务器分页的总数以轮询带回的分类总数为准，和筛选胶囊保持一致；
		// 页请求带回的 Total 只作兜底。
		data := props.data()
		if len(data.Totals) > 0 {
			if filter.Get() != itemFilterAll {
				return data.Totals[domain.ItemType(filter.Get())]
			}
			total := 0
			for _, count := range data.Totals {
				total += count
			}
			return total
		}
		return data.Total
	}
	cx.Effect(func() {
		loggedIn.Get()
		filter.Get()
		page.Set(1)
		// 全量筛选已就绪、或列表正走本地分页时不必取服务器分页；这里用
		// Untracked 读取，避免把轮询更新变成新的依赖（否则每次数据更新都会
		// 把页码弹回第一页）。
		allLoaded := core.Untracked(cx, func() bool { return props.data().AllLoaded })
		local := core.Untracked(cx, func() bool { return localPaging() })
		if serverPaged && loggedIn.Get() && !allLoaded && !local {
			core.Untracked(cx, func() bool { requestPage(1, pageSize.Get()); return true })
		}
	})
	// 「其它」与项目筛选说的是两份数据，谁后选谁生效：进「其它」就清掉项目，
	// 选了项目（导航栏或项目概览）就离开「其它」。
	cx.Effect(func() {
		if othersOnly.Get() {
			core.Untracked(cx, func() bool { browse.project.Set(""); return true })
		}
	})
	cx.Effect(func() {
		if browse.project.Get() != "" && othersOnly.Get() {
			core.Untracked(cx, func() bool { othersOnly.Set(false); return true })
		}
	})
	cx.Effect(func() {
		changesOnly.Get()
		othersOnly.Get()
		browse.query.Get()
		browse.project.Get()
		browse.options.Get()
		page.Set(1)
	})
	// 全量集就绪/失效是「切换分页口径」的时刻，只在跳变时处理：
	// 到位后列表从服务器分页切到本地分页，回到第一页；取消项目/搜索后回到
	// 按页模式，页码必须与重新请求的页对齐，否则会出现「页码 1 显示第 3 页
	// 内容」。轮询带来的普通数据更新不该把用户弹回第一页。
	wasLocal, wasOthers := false, false
	cx.Effect(func() {
		others, local := othersOnly.Get(), localPaging()
		if local && !wasLocal {
			page.Set(1)
		}
		if wasLocal && !local && serverPaged && loggedIn.Get() {
			// 离开「其它」回到指派记录：那是另一份数据，从第一页看起。
			if wasOthers {
				page.Set(1)
			}
			core.Untracked(cx, func() bool { requestPage(page.Get(), pageSize.Get()); return true })
		}
		wasLocal, wasOthers = local, others
	})
	// 按页模式下，项目/搜索条件一出现、打开「其它」、或导航栏里标识了要显示
	// 的项目，就按需拉全量：前两者要覆盖全部未完成指派，项目行的计数不能只数
	// 当前页。失败后不自动重试，交给用户手动刷新。
	if serverPaged && props.OnLoadAll != nil {
		cx.Effect(func() {
			wanted := filterActive() || othersOnly.Get() || len(props.data().Sidebar.Projects) > 0
			if !wanted || props.data().NeedsLogin {
				return
			}
			if props.data().AllLoaded || props.data().AllLoading || props.data().AllError != "" {
				return
			}
			core.Untracked(cx, func() bool { props.OnLoadAll(); return true })
		})
	}
	// 手动刷新成功后按页列表重新取当前这一页：刷新结果只更新状态与本轮
	// 变化，列表内容要跟着服务器走。effect 只依赖这个计数，其余条件一律
	// 不跟踪，否则取页本身带来的数据更新又会触发取页。
	pageReloads := core.NewMemoFunc(cx, func() int { return props.data().PageReload }, func(a, b int) bool { return a == b })
	cx.Effect(func() {
		if pageReloads.Get() == 0 || !serverPaged {
			return
		}
		if core.Untracked(cx, func() bool { return localPaging() || !loggedIn.Get() }) {
			return
		}
		core.Untracked(cx, func() bool { requestPage(page.Get(), pageSize.Get()); return true })
	})
	cx.Effect(func() {
		totalPages, _, _ := pageBounds(totalItems(), page.Get(), pageSize.Get())
		page.Set(min(max(page.Get(), 1), totalPages))
	})
	pageItems := core.NewMemoFunc(cx, func() []domain.Item {
		if serverPaged && !localPaging() {
			return filteredItems.Get()
		}
		items, _, _ := paginateItems(filteredItems.Get(), page.Get(), pageSize.Get())
		return items
	}, slices.Equal)
	listEntries := core.NewMemoFunc(cx, func() []listEntry {
		return projectEntries(pageItems.Get())
	}, slices.Equal)
	kpis := core.NewMemo(cx, func() kpiCounts { return workbenchKPIs(props.data()) })
	var loadPage func(int, int)
	if serverPaged {
		loadPage = requestPage
	}

	// 确认框与详情必须读取同一份、未经过列表筛选的最新选中事项。
	selectedItem := core.NewMemo(cx, func() domain.Item {
		if key := selectedKey.Get(); key != "" {
			for _, item := range props.data().Items {
				if item.Key() == key {
					return item
				}
			}
			// 全量筛选集里的事项可能不在当前页：同样要能打开详情。
			for _, item := range props.data().AllItems {
				if item.Key() == key {
					return item
				}
			}
			// 「其它」里的事项只在本机基线里。
			for _, item := range props.data().LocalItems {
				if item.Key() == key {
					return item
				}
			}
			// 消息弹窗点开的事项可能根本不在列表里（别的页、只在 /my
			// 工作台、或重启后补弹的待确认提醒），按弹窗带来的事项兜底。
			if props.FocusItem != nil {
				if item := props.FocusItem(); item.ID != "" && item.Key() == key {
					return item
				}
			}
			// 终态事项已从待办移除，但仍在「本轮变化」里：允许按变化快照定位。
			for _, change := range props.data().Changes {
				if change.Item.Key() == key {
					return change.Item
				}
			}
		}
		return domain.Item{}
	}).Get
	detailReload := core.NewSignal(cx, 0)
	actions := newItemActionController(cx, props, selectedItem, toaster, detailReload)
	// 新建任务、需求、Bug：自己的一个操作表单控制器，不跟着选中事项走。详情里
	// 的转化入口（转需求、建任务、复制）也从它走。
	create := newItemCreateController(cx, props, toaster)
	actions.convert = create.convert
	// 详情里发起处理流程后，内容区切到「处理流程」页。
	actions.showFlows = func() { panel.Set(panelFlows) }
	// 列表的多选与批量操作：勾的是列表里显示的事项（不含分组头）。
	batch := newBatchController(cx, props, toaster, func() []domain.Item {
		var items []domain.Item
		for _, entry := range listEntries.Get() {
			if !entry.header && entry.item.ID != "" {
				items = append(items, entry.item)
			}
		}
		return items
	})
	// 按页模式才需要按需拉全量；全量快照模式直接统计已加载事项。
	var requestAll func()
	if serverPaged && props.OnLoadAll != nil {
		requestAll = props.OnLoadAll
	}
	return core.View{
		TestID: "workbench",
		Style:  core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0)},
		StyleFunc: func() core.Style {
			return core.Style{Background: ui.ColorsOf(cx).Background()}
		},
		Children: []core.Node{
			settingsDialog(cx, props, settingsOpen),
			listOptionsDialog(cx, browse),
			commandDialog(cx, props, panel, settingsOpen, changesOnly, othersOnly, paletteOpen),
			actions.confirmDialog(cx),
			actions.formDialog(cx),
			create.dialog(cx),
			create.form.formDialog(cx),
			batch.dialog(cx),
			browse.overview(cx, props.data, requestAll),
			WindowFrameGlow(cx),
			core.Show{
				When: func() bool { return props.data().NeedsLogin },
				Then: func(cx *core.Scope) core.Node { return loginShell(cx, props, settingsOpen) },
				Else: func(cx *core.Scope) core.Node {
					return workbenchBody(cx, props, kpis.Get, listEntries.Get, totalItems, loadPage, page, pageSize, selection, onSelectionChange, selectedKey, filter, changesOnly, othersOnly, settingsOpen, actions, create, batch, browse, exportItem, dispatchItem, dispatchLabel, focusAgentRunItem, toaster, &listRef, useFullSet, localPaging, otherItems.Get, othersCounts.Get, detailReload, panel)
				},
			},
			TopToasts(toaster, "workbench-toasts"),
		},
	}
}

type itemFilter string

const (
	itemFilterAll   itemFilter = "all"
	itemFilterTask  itemFilter = "task"
	itemFilterStory itemFilter = "story"
	itemFilterBug   itemFilter = "bug"
)

// viewMode 是内容区的两种看法：分栏是左列表、右详情；列表是整宽列表，
// 详情走弹窗。
type viewMode string

const (
	viewSplit viewMode = "split"
	viewList  viewMode = "list"
)

// workbenchPanel 是右侧内容区当前显示的那一页。左侧导航栏是统一的路由：
// 「全部指派 / 本轮变化 / 其它 / 项目」都是指派列表的不同范围，其余各页
// （待我评审、我的、报表、智能体、处理流程、通知、日志）各有自己的内容。
type workbenchPanel string

const (
	panelList      workbenchPanel = "list"
	panelReview    workbenchPanel = "review"
	panelMine      workbenchPanel = "mine"
	panelReport    workbenchPanel = "report"
	panelAgents    workbenchPanel = "agents"
	panelFlows     workbenchPanel = "cli-flows"
	panelKnowledge workbenchPanel = "business-knowledge"
	panelNotify    workbenchPanel = "notify"
	panelLogs      workbenchPanel = "logs"
)

const (
	// splitWindowWidth 是窗口不窄于这个宽度才允许分栏：要放得下「导航栏 +
	// 列表 + 详情」。更窄的窗口即使选了分栏也退回列表。
	splitWindowWidth core.Points = 1100

	// listPaneMinWidth / detailPaneMinWidth 是分栏时两栏各自能拖到的最窄宽度。
	listPaneMinWidth   core.Points = 380
	detailPaneMinWidth core.Points = 320
	// detailPaneShare 是详情栏默认占内容区宽度的比例：正文读得开，列表也放得
	// 下筛选和分页。
	detailPaneShare = 0.4
	// contentChrome 是内容区两侧页边距与列表卡描边之和，不算导航栏。
	contentChrome core.Points = 20*2 + 2
)

// detailPaneWidth 是详情栏没被拖动时的宽度；avail 是内容区里可分的宽度。
func detailPaneWidth(avail core.Points) core.Points {
	// 取整到整点：布局引擎本来就按整点排，默认宽度也给整数值。
	return core.Points(math.Round(float64(avail) * detailPaneShare))
}

// workbenchCanvas 铺灰绿画布，窄窗口收一档页边距；报表等独立窗口与工作台共用。
func workbenchCanvas(cx *core.Scope) func() core.Style {
	return func() core.Style {
		padding := core.Points(20)
		if cx.Env().Window().Width < 720 {
			padding = 12
		}
		return core.Style{Background: ui.ColorsOf(cx).Background(), Padding: core.All(padding)}
	}
}

// loginShell 是未登录时的内容区：没有可导航的侧栏，右上角留一个「设置」
// （首次使用要在这里改禅道服务地址），下面是连接错误横幅与登录卡片。
func loginShell(cx *core.Scope, props WorkbenchProps, settingsOpen *core.Signal[bool]) core.Node {
	return core.View{
		TestID:    "workbench-content",
		Style:     core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0), Gap: 8},
		StyleFunc: contentPadding,
		Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd}, Children: []core.Node{
				ui.IconButton{TestID: "open-settings", Icon: lucide.Settings, Label: "设置", Size: 36, IconSize: 18,
					Tint: ui.ColorsOf(cx).Muted, OnPress: func() { settingsOpen.Set(true) }},
			}},
			core.Show{
				When: func() bool { return strings.TrimSpace(props.data().ErrorMessage) != "" },
				Then: func(cx *core.Scope) core.Node {
					return errorBanner(cx, func() string { return props.data().ErrorMessage })
				},
			},
			loginPanel(cx, props),
		},
	}
}

// contentPadding 是内容区的页边距。
func contentPadding() core.Style {
	return core.Style{Padding: core.Edges{Top: 16, Bottom: 12, Left: 20, Right: 20}}
}

// workbenchModel 汇集内容区与导航栏共用的状态和回调，由 workbenchBody 装配。
type workbenchModel struct {
	props             WorkbenchProps
	kpis              func() kpiCounts
	entries           func() []listEntry
	totalItems        func() int
	loadPage          func(int, int)
	page, pageSize    *core.Signal[int]
	selection         *ui.Selection
	onSelectionChange func(*ui.Selection)
	selectedKey       *core.Signal[string]
	filter            *core.Signal[itemFilter]
	changesOnly       *core.Signal[bool]
	othersOnly        *core.Signal[bool]
	settingsOpen      *core.Signal[bool]
	pickerOpen        *core.Signal[bool]
	actions           *itemActionController
	// create 是列表工具栏上「新建」的两步对话框；batch 是列表的多选与批量操作。
	create        *itemCreateController
	batch         *batchController
	browse        *localBrowse
	exportItem    func(domain.Item)
	dispatchItem  func(domain.Item)
	dispatchLabel func() string
	// focusAgentRunItem 是智能体页「打开事项确认执行」的出口：内容区回到
	// 指派列表并定位到那个事项。
	focusAgentRunItem func(itemKey string)
	toaster           *ui.Toaster
	listRef           *core.Ref
	useFullSet        func() bool
	// localPaging 表示列表走本地分页（全量筛选或「其它」）；others / othersCounts
	// 是「其它」范围的数据与按类型条数。
	localPaging   func() bool
	others        func() []domain.Item
	othersCounts  func() othersKpis
	reload        *core.Signal[int]
	view          *core.Signal[viewMode]
	split         func() bool
	sidebarShown  func() bool
	sidebarPinned *core.Signal[bool]
	detailWidth   func() core.Points
	emptyMessage  func() string
	initialLoad   func() bool
	closeDetail   func()
	panel         *core.Signal[workbenchPanel]
}

func workbenchBody(cx *core.Scope, props WorkbenchProps, kpis func() kpiCounts, entries func() []listEntry, totalItems func() int, loadPage func(int, int), page, pageSize *core.Signal[int], selection *ui.Selection, onSelectionChange func(*ui.Selection), selectedKey *core.Signal[string], filter *core.Signal[itemFilter], changesOnly, othersOnly, settingsOpen *core.Signal[bool], actions *itemActionController, create *itemCreateController, batch *batchController, browse *localBrowse, exportItem, dispatchItem func(domain.Item), dispatchLabel func() string, focusAgentRunItem func(string), toaster *ui.Toaster, listRef *core.Ref, useFullSet, localPaging func() bool, others func() []domain.Item, othersCounts func() othersKpis, reload *core.Signal[int], panel *core.Signal[workbenchPanel]) core.Node {
	selectedItem := actions.selected
	closeDetail := func() {
		selection.Clear()
		selectedKey.Set("")
	}
	cx.Effect(func() {
		current := selectedItem()
		if current.ID == "" && selectedKey.Get() != "" {
			closeDetail()
		}
	})
	emptyMessage := func() string {
		switch {
		case othersOnly.Get():
			return "本机快照里没有其它记录"
		case useFullSet():
			if browse.options.Get().filtered() {
				return "没有符合筛选条件的未完成记录"
			}
			return "没有符合项目/搜索条件的未完成记录"
		}
		if loadPage == nil && len(props.data().Items) == 0 || loadPage != nil && totalItems() == 0 {
			return "暂无指派给我的记录"
		}
		return "当前页没有符合筛选条件的记录"
	}
	initialLoad := func() bool {
		data := props.data()
		// 全量集还在路上时先显示加载态；已就绪但筛不出记录要走空状态。
		if data.AllLoading && len(entries()) == 0 {
			return true
		}
		if localPaging() {
			// 「其它」要等全量集到位，才知道哪些记录已不在当前指派里。
			return othersOnly.Get() && !data.AllLoaded && data.AllError == ""
		}
		return len(entries()) == 0 && (data.PageLoading || data.Loading && data.LastSuccess.IsZero() && len(data.Items) == 0)
	}
	// 视图与导航栏是会话内的临时状态：分栏 / 列表，窄窗口里导航栏是否展开。
	// split、sidebarShown、detailWidth 都随窗口宽度变化，内容区靠 Dynamic
	// 重建，所以这些 memo 放在 Dynamic 外面创建。
	view := core.NewSignal(cx, viewSplit)
	projectPickerOpen := core.NewSignal(cx, false)
	sidebarPinned := core.NewSignal(cx, false)
	split := core.NewMemo(cx, func() bool {
		return view.Get() == viewSplit && cx.Env().Window().Width >= splitWindowWidth
	})
	sidebarShown := core.NewMemo(cx, func() bool {
		return cx.Env().Window().Width >= sidebarWindowWidth || sidebarPinned.Get()
	})
	detailWidth := core.NewMemoFunc(cx, func() core.Points {
		avail := cx.Env().Window().Width - contentChrome
		if sidebarShown.Get() {
			avail -= sidebarWidth
		}
		return detailPaneWidth(avail)
	}, func(a, b core.Points) bool { return a == b })
	model := &workbenchModel{
		props: props, kpis: kpis, entries: entries, totalItems: totalItems, loadPage: loadPage,
		page: page, pageSize: pageSize, selection: selection, onSelectionChange: onSelectionChange, selectedKey: selectedKey,
		filter: filter, changesOnly: changesOnly, othersOnly: othersOnly, settingsOpen: settingsOpen, actions: actions, create: create, batch: batch, browse: browse, pickerOpen: projectPickerOpen,
		exportItem: exportItem, dispatchItem: dispatchItem, dispatchLabel: dispatchLabel, focusAgentRunItem: focusAgentRunItem, toaster: toaster,
		listRef: listRef, useFullSet: useFullSet, localPaging: localPaging, others: others, othersCounts: othersCounts,
		reload: reload, view: view, split: split.Get,
		sidebarShown: sidebarShown.Get, sidebarPinned: sidebarPinned, detailWidth: detailWidth.Get,
		emptyMessage: emptyMessage, initialLoad: initialLoad, closeDetail: closeDetail, panel: panel,
	}
	// 「其它」是本机基线里已不在当前指派中的记录，状态复核不了：进这个范围就
	// 离开多选模式。
	cx.Effect(func() {
		if othersOnly.Get() {
			batch.exit()
		}
	})
	sidebar := sidebarModel{
		props: props, kpis: kpis, browse: browse, changesOnly: changesOnly, othersOnly: othersOnly, settingsOpen: settingsOpen,
		pickerOpen: projectPickerOpen, panel: panel, others: others,
		// 窄窗口里导航栏是临时展开的，选完一行就收回去，把宽度让给内容。
		afterPress: func() {
			if cx.Env().Window().Width < sidebarWindowWidth {
				sidebarPinned.Set(false)
			}
		},
	}
	return core.View{
		TestID: "workbench-body",
		Style:  core.Style{Direction: core.Row, FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0)},
		Children: []core.Node{
			core.Show{When: sidebarShown.Get, Then: func(cx *core.Scope) core.Node {
				return core.Dynamic(func(cx *core.Scope) core.Node { return workbenchSidebar(cx, sidebar) })
			}},
			workbenchContent(cx, model),
		},
	}
}

// workbenchContent 是右侧内容区：顶上是错误横幅，下面按左侧导航选中的那一页
// 显示——指派列表、待我评审、我的、报表、智能体、处理流程、通知或日志；
// 「选择显示的项目」面板盖在上面。
func workbenchContent(cx *core.Scope, m *workbenchModel) core.Node {
	return core.View{
		TestID: "workbench-content",
		Style: core.Style{
			FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0),
			Direction: core.Column, Gap: 12,
		},
		StyleFunc: func() core.Style {
			if cx.Env().Window().Width < sidebarWindowWidth {
				return core.Style{Padding: core.Edges{Top: 12, Bottom: 8, Left: 12, Right: 12}}
			}
			return contentPadding()
		},
		Children: []core.Node{
			core.Show{
				When: func() bool { return strings.TrimSpace(m.props.data().ErrorMessage) != "" },
				Then: func(cx *core.Scope) core.Node {
					return errorBanner(cx, func() string { return m.props.data().ErrorMessage })
				},
			},
			// 这个 Dynamic 只读 panel。各页写成组件：挂载时构建一次，页面里的
			// 状态（选中的页签、请求序号）不随轮询带来的数据变化重建。
			core.Dynamic(func(cx *core.Scope) core.Node {
				switch m.panel.Get() {
				case panelReview:
					return reviewPage{props: m.props}
				case panelMine:
					return myDashboardPage{props: m.props}
				case panelReport:
					return reportPage{props: m.props}
				case panelAgents:
					return agentRunsPage{props: m.props, toaster: m.toaster, onFocusItem: m.focusAgentRunItem}
				case panelFlows:
					return flowsPage{props: m.props, toaster: m.toaster}
				case panelKnowledge:
					return knowledgePage{props: m.props, toaster: m.toaster}
				case panelNotify:
					return notifyHistoryPage{props: m.props}
				case panelLogs:
					return logsPage{props: m.props, toaster: m.toaster}
				}
				return listPage{m: m}
			}),
			sidebarProjectPicker(cx, m.props, m.pickerOpen, m.props.OnSidebarProjects),
		},
	}
}

// listPage 是「指派列表」这一页，自上而下：标题卡、搜索行、筛选胶囊、
// 列表卡、状态栏。
type listPage struct{ m *workbenchModel }

func (p listPage) Render(cx *core.Scope) core.Node { return workbenchListContent(cx, p.m) }

func workbenchListContent(cx *core.Scope, m *workbenchModel) core.Node {
	return core.View{
		TestID: "workbench-list",
		Style:  core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0), Direction: core.Column, Gap: 12},
		Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node { return workbenchHeaderCard(cx, m) }),
			workbenchSearchRow(cx, m),
			core.Dynamic(func(cx *core.Scope) core.Node { return workbenchToolbar(cx, m) }),
			core.Dynamic(func(cx *core.Scope) core.Node { return workbenchListCard(cx, m) }),
			core.Dynamic(func(cx *core.Scope) core.Node { return workbenchFooter(cx, m) }),
		},
	}
}

// reviewPage 是「待我评审」：等我评审的需求，详情里直接评审。禅道操作、
// 备注与主工作台走同一套回调。
type reviewPage struct{ props WorkbenchProps }

func (p reviewPage) Render(cx *core.Scope) core.Node {
	return reviewBody(cx, p.props.OnLoadReviewItems, ReviewCallbacks{
		LoadDetail:         p.props.OnLoadItemDetail,
		LoadImage:          p.props.OnLoadImage,
		LoadActionForm:     p.props.OnLoadItemActionForm,
		RunAction:          p.props.OnRunItemAction,
		RunActionWithFiles: p.props.OnRunItemActionWithFiles,
		AddComment:         p.props.OnAddItemComment,
		EditComment:        p.props.OnEditItemComment,
		DispatchAgent:      p.props.OnDispatchAgent,
		OpenURL:            p.props.OnOpenURL,
		ReadOnly:           func() bool { return p.props.data().ReadOnly },
	})
}

// myDashboardPage 是「我的」：/my 概览与地盘的各张列表（我的任务、研发需求、
// Bug，按范围切换的我创建的、我解决的、我指派的……，以及禅道待办、用例、测试单）。
// 详情里的禅道操作与备注走主工作台同一套回调；配了新建的回调时，能新建的那几类
// 页签上有「新建」，详情里的转化入口（Bug 转需求、转用例）也能用。
type myDashboardPage struct{ props WorkbenchProps }

func (p myDashboardPage) Render(cx *core.Scope) core.Node {
	return myDashboardBody(cx, p.props.OnLoadMyDashboard, myListViews{
		Load:               p.props.OnLoadMyListView,
		LoadActionForm:     p.props.OnLoadItemActionForm,
		RunAction:          p.props.OnRunItemAction,
		RunActionWithFiles: p.props.OnRunItemActionWithFiles,
		AddComment:         p.props.OnAddItemComment,
		EditComment:        p.props.OnEditItemComment,
		ReadOnly:           func() bool { return p.props.data().ReadOnly },
		OnLoadCreateScopes: p.props.OnLoadCreateScopes,
		OnLoadCreateForm:   p.props.OnLoadCreateForm,
		OnCreateItem:       p.props.OnCreateItem,
	}, p.props.OnLoadItemDetail, p.props.OnLoadImage, p.props.OnExportItem, p.props.OnDispatchAgent, p.props.OnOpenURL)
}

// reportPage 是「报表」：待办跟踪与变化趋势。
type reportPage struct{ props WorkbenchProps }

func (p reportPage) Render(cx *core.Scope) core.Node { return reportBody(cx, p.props.NotifyHistory) }

// pageHeader 是右侧内容区各页的标题行：左边是大标题与一行说明，右边是
// 这一页的动作按钮。
func pageHeader(cx *core.Scope, title string, description func() string, actions ...core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 12}, Children: []core.Node{
		core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), Gap: 4}, Children: []core.Node{
			core.Text{Content: title, Role: core.RoleHeader, Style: ui.TypeHeading},
			core.Text{ContentFunc: description, MaxLines: 2, Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)},
		}},
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexShrink: 0}, Children: actions},
	}}
}

// scopeTitle 是标题卡的大标题：当前看的是哪一范围。项目优先，其次是
// 「其它」「本轮变化」，再按类型；都没有条件时就是全部指派记录。
func (m *workbenchModel) scopeTitle() string {
	switch {
	case m.browse.project.Get() != "":
		return m.browse.project.Get()
	case m.othersOnly.Get():
		return "其它"
	case m.changesOnly.Get():
		return "本轮变化"
	}
	switch m.filter.Get() {
	case itemFilterTask:
		return "任务"
	case itemFilterStory:
		return "需求"
	case itemFilterBug:
		return "Bug"
	}
	return "指派记录"
}

// scopeSubtitle 是标题卡的说明行：条数、快照口径、项目 / 搜索与全量集状态、
// 上次刷新，用「·」串成一句。
func (m *workbenchModel) scopeSubtitle() string {
	data := m.props.data()
	parts := []string{fmt.Sprintf("%d 条记录", m.totalItems())}
	if m.othersOnly.Get() {
		parts = append(parts, "本机快照 · 不在当前指派里的记录")
	} else {
		parts = append(parts, snapshotScope(data))
	}
	if project := m.browse.project.Get(); project != "" {
		parts = append(parts, "项目："+project)
	}
	if query := m.browse.query.Get(); query != "" {
		parts = append(parts, "搜索："+query)
	}
	if options := m.browse.options.Get(); options.Active() {
		parts = append(parts, "筛选："+strings.Join(options.describe(), "、"))
	}
	if m.loadPage != nil {
		switch {
		case m.othersOnly.Get():
			switch {
			case data.AllLoading:
				parts = append(parts, "正在加载全部未完成指派…")
			case data.AllLoaded:
				parts = append(parts, fmt.Sprintf("已排除当前指派的 %d 条", len(data.AllItems)))
			case data.AllError != "":
				parts = append(parts, "全部记录加载失败，暂时列出本机全部记录")
			default:
				parts = append(parts, "正在加载全部未完成指派…")
			}
		case data.AllLoading:
			parts = append(parts, "正在加载全部未完成记录…")
		case m.useFullSet():
			parts = append(parts, fmt.Sprintf("项目/搜索覆盖全部未完成记录（共 %d 条）", len(data.AllItems)))
		case data.AllError != "":
			parts = append(parts, "全部记录加载失败，项目/搜索仅筛选当前页")
		case m.browse.project.Get() != "" || m.browse.query.Get() != "":
			parts = append(parts, "项目/搜索仅筛选当前页")
		}
	}
	if !data.LastSuccess.IsZero() {
		parts = append(parts, "上次刷新 "+data.LastSuccess.Local().Format("2006-01-02 15:04"))
	}
	return strings.Join(parts, " · ")
}

// workbenchHeaderCard 是内容区顶部的深松色标题卡：范围名、说明行，右侧是
// 动效插画（header_art.go）。
func workbenchHeaderCard(cx *core.Scope, m *workbenchModel) core.Node {
	return core.View{
		TestID: "workbench-header",
		Style: core.Style{
			Direction: core.Row, AlignItems: core.AlignCenter, Height: core.Pt(98), FlexShrink: 0,
			Padding: core.Edges{Left: 24}, CornerRadius: 12, Background: core.RGB(pine), Overflow: core.Hidden,
		},
		Children: []core.Node{
			core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), Gap: 5}, Children: []core.Node{
				core.Text{
					TestID: "workbench-title", ContentFunc: m.scopeTitle, Role: core.RoleHeader, MaxLines: 1,
					Style: core.Style{FontSize: 27, FontWeight: ui.Semibold, Color: core.RGB(pineText)},
				},
				core.Text{
					TestID: "workbench-subtitle", ContentFunc: m.scopeSubtitle, MaxLines: 1,
					Style: core.Style{FontSize: 12.5, Color: core.RGB(pineMuted)},
				},
			}},
			// 插画宽度固定，窗口放不下时让位给标题与说明。
			core.Show{When: func() bool { return cx.Env().Window().Width >= 900 }, Then: headerArtView},
		},
	}
}

// workbenchSearchRow 是标题卡下面的一行：搜索框占满剩余宽度，右边是本页的
// 主操作「立即刷新」。窄窗口里导航栏默认收起，行首多一个展开按钮。
func workbenchSearchRow(cx *core.Scope, m *workbenchModel) core.Node {
	refreshing := func() bool { return m.props.data().Loading }
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10}, Children: []core.Node{
		core.Show{When: func() bool { return cx.Env().Window().Width < sidebarWindowWidth }, Then: func(cx *core.Scope) core.Node {
			// 展开状态跟着 sidebarPinned 变，所以包在 Dynamic 里重建。
			return core.Dynamic(func(cx *core.Scope) core.Node {
				pinned := m.sidebarPinned.Get()
				label := "展开导航栏"
				if pinned {
					label = "收起导航栏"
				}
				return ui.IconButton{
					TestID: "toggle-sidebar", Icon: lucide.PanelLeft, Size: 42, IconSize: 17, Label: label,
					Selected: m.sidebarPinned.Get,
					Tint: func() core.Color {
						if pinned {
							return ui.ColorsOf(cx).Accent()
						}
						return ui.ColorsOf(cx).Muted()
					},
					OnPress: func() { m.sidebarPinned.Set(!m.sidebarPinned.Get()) },
				}
			})
		}},
		m.browse.searchBox(cx),
		ui.Button{
			Text: "立即刷新", TestID: "refresh", Icon: lucide.RefreshCw, Variant: ui.ButtonOutline,
			Style: core.Style{Height: core.Pt(42), CornerRadius: 8, FlexShrink: 0},
			Busy:  refreshing, BusyLabel: "刷新中…",
			Disabled: func() bool { return refreshing() || m.props.data().NeedsLogin },
			OnPress: func() {
				if m.props.OnRefresh != nil {
					showFeedback(m.toaster, ui.ToastInfo, "正在刷新", "后台读取最近变化和总数")
					m.props.OnRefresh()
				}
			},
		},
	}}
}

// workbenchToolbar 是筛选行：类型胶囊、「本轮变化」、筛选与排序、「新建」、
// 已选项目，右侧是「列表 / 分栏」视图切换（窗口放得下分栏时才出现）。
func workbenchToolbar(cx *core.Scope, m *workbenchModel) core.Node {
	// 「本轮变化」与「其它」是互斥的范围；类型胶囊在哪个范围里都生效。
	toggle := func() {
		m.othersOnly.Set(false)
		m.changesOnly.Set(!m.changesOnly.Get())
	}
	// 类型胶囊的计数跟着范围走：「其它」里数的是其它记录，平时是未完结指派。
	typeCount := func(kind itemFilter) func() int {
		return func() int {
			if m.othersOnly.Get() {
				counts := m.othersCounts()
				switch kind {
				case itemFilterTask:
					return counts.tasks
				case itemFilterStory:
					return counts.stories
				case itemFilterBug:
					return counts.bugs
				}
				return counts.total
			}
			counts := m.kpis()
			switch kind {
			case itemFilterTask:
				return counts.tasks
			case itemFilterStory:
				return counts.stories
			case itemFilterBug:
				return counts.bugs
			}
			return counts.total
		}
	}
	nodes := []core.Node{
		filterChip(cx, "filter-all", "全部", typeCount(itemFilterAll), func() bool { return m.filter.Get() == itemFilterAll && !m.changesOnly.Get() },
			func() { m.filter.Set(itemFilterAll) }),
		filterChip(cx, "filter-task", "任务", typeCount(itemFilterTask), func() bool { return m.filter.Get() == itemFilterTask },
			func() { m.filter.Set(itemFilterTask) }),
		filterChip(cx, "filter-story", "需求", typeCount(itemFilterStory), func() bool { return m.filter.Get() == itemFilterStory },
			func() { m.filter.Set(itemFilterStory) }),
		filterChip(cx, "filter-bug", "Bug", typeCount(itemFilterBug), func() bool { return m.filter.Get() == itemFilterBug },
			func() { m.filter.Set(itemFilterBug) }),
		filterChip(cx, "changes-only", "本轮变化", func() int { return len(m.props.data().Changes) }, m.changesOnly.Get, toggle),
		listOptionsChip(cx, m),
	}
	// 新建入口：列表正按一种类型筛选时预选那种对象。
	if m.create.available() {
		nodes = append(nodes, core.Dynamic(func(cx *core.Scope) core.Node { return m.create.button(m.filter.Get()) }))
	}
	// 多选模式：进去后每行前面有勾选框，表头下面是批量栏。
	if m.batch.available() && !m.othersOnly.Get() {
		nodes = append(nodes, m.batch.button())
	}
	if project := m.browse.project.Get(); project != "" {
		nodes = append(nodes, projectChip(cx, project, func() {
			m.browse.project.Set("")
			showFeedback(m.toaster, ui.ToastSuccess, "已取消项目筛选", "列表回到分页视图")
		}))
	}
	nodes = append(nodes, core.View{Style: core.Style{FlexGrow: 1}})
	if cx.Env().Window().Width >= splitWindowWidth {
		nodes = append(nodes, viewToggle(cx, m.view, m.closeDetail))
	}
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Wrap: core.Wrap}, Children: nodes}
}

// filterChip 是一枚筛选胶囊：文字 + 计数，选中时铺满强调色。
func filterChip(cx *core.Scope, testID, label string, count func() int, selected func() bool, onPress func()) core.Node {
	colors := ui.ColorsOf(cx)
	style := chipStyle(cx)
	text := colors.Text
	if selected() {
		style.Background = colors.AccentFill()
		style.BorderColor = colors.AccentFill()
		style.Hover = &core.Style{Background: cx.Palette().AccentHover}
		text = colors.OnAccent
	}
	return core.View{
		TestID: testID, Role: core.RoleButton,
		Label:    fmt.Sprintf("%s，%d 条", label, count()),
		Selected: func() bool { return selected() },
		OnPress:  func(core.PressEvent) { onPress() },
		Style:    style,
		Children: []core.Node{
			core.Text{Content: label, MaxLines: 1, Style: core.Style{FontSize: 12}, StyleFunc: ui.Colored(text)},
			core.Text{
				TestID: testID + "-count", ContentFunc: func() string { return fmt.Sprintf("%d", count()) }, MaxLines: 1,
				Style: core.Style{FontSize: 10.5}, StyleFunc: ui.Colored(text),
			},
		},
	}
}

// projectChip 是已选项目的胶囊：按下取消项目筛选。
func projectChip(cx *core.Scope, project string, clear func()) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: "clear-project", Role: core.RoleButton, Label: "取消项目筛选：" + project,
		OnPress: func(core.PressEvent) { clear() },
		Style:   chipStyle(cx),
		Children: []core.Node{
			ui.Icon(lucide.Folder, 13, colors.Accent),
			core.Text{Content: project, MaxLines: 1, Style: core.Style{MaxWidth: core.Pt(220), FontSize: 12}, StyleFunc: ui.Colored(colors.Text)},
			ui.Icon(lucide.X, 12, colors.Muted),
		},
	}
}

// chipStyle 是筛选胶囊的常态：白底细边、30 高，悬浮换一层浅底。
func chipStyle(cx *core.Scope) core.Style {
	colors := ui.ColorsOf(cx)
	return core.Style{
		Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6,
		Height: core.Pt(30), Padding: core.Edges{Left: 10, Right: 10},
		CornerRadius: 7, BorderWidth: 1, FocusVisible: ui.FocusRing(cx, -2),
		Background: colors.Surface(), BorderColor: colors.Border(),
		Hover: &core.Style{Background: colors.Hover()},
	}
}

// viewToggle 是「列表 / 分栏」切换，当前视图高亮；窗口放得下分栏时才出现。
// 切换时调用 onSwitch 收起详情：否则从分栏切到列表，右栏里的详情会变成弹窗
// 突然盖上来。
func viewToggle(cx *core.Scope, view *core.Signal[viewMode], onSwitch func()) core.Node {
	colors := ui.ColorsOf(cx)
	segment := func(mode viewMode, label string, icon func() *core.SVG) core.Node {
		// 选中态一律从信号里读：按钮不必靠外层重建才更新高亮。
		active := func() bool { return view.Get() == mode }
		tint := func() core.Color {
			if active() {
				return colors.Accent()
			}
			return colors.Muted()
		}
		return core.View{
			TestID: "view-" + string(mode), Role: core.RoleButton, Label: label + "视图",
			Selected: active,
			OnPress: func(core.PressEvent) {
				view.Set(mode)
				onSwitch()
			},
			Style: core.Style{
				Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 5,
				Height: core.Pt(28), Padding: core.Symmetric(0, 9), CornerRadius: 5, FocusVisible: ui.FocusRing(cx, -2),
			},
			StyleFunc: func() core.Style {
				if active() {
					return core.Style{Background: colors.Surface(), BorderWidth: 1, BorderColor: colors.Border()}
				}
				return core.Style{Hover: &core.Style{Background: colors.Hover()}}
			},
			Children: []core.Node{
				ui.Icon(icon, 15, tint),
				core.Text{Content: label, Style: core.Style{FontSize: 12, FontWeight: ui.Semibold}, StyleFunc: ui.Colored(tint)},
			},
		}
	}
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, Padding: core.All(3),
			Background: colors.Inset(), CornerRadius: 8, FlexShrink: 0},
		Children: []core.Node{segment(viewList, "列表", lucide.List), segment(viewSplit, "分栏", lucide.PanelRight)},
	}
}

// workbenchListCard 是内容区的列表卡：一张白卡，分栏时卡内再分「列表 |
// 详情」，列表视图时详情走弹窗。
func workbenchListCard(cx *core.Scope, m *workbenchModel) core.Node {
	colors := ui.ColorsOf(cx)
	card := core.View{
		Style: core.Style{
			FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0), Direction: core.Row,
			Background: colors.Surface(), CornerRadius: 10, BorderWidth: 1, BorderColor: colors.Border(), Overflow: core.Hidden,
		},
	}
	if m.split() {
		card.TestID = "workbench-split"
		card.Children = []core.Node{ui.ResizablePanelGroup{
			TestID: "workbench-panes", HandleLabel: "调整列表与详情的宽度",
			Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinHeight: core.Pt(0)},
			Panels: []base.ResizablePanel{
				{MinSize: listPaneMinWidth, Children: []core.Node{workbenchListPart(cx, m)}},
				{Size: m.detailWidth, MinSize: detailPaneMinWidth, Children: []core.Node{
					itemDetailPane(cx, m.actions.selected, m.props.OnOpenURL, m.closeDetail, m.actions, m.exportItem, m.dispatchItem,
						m.dispatchLabel, m.toaster, m.props.OnLoadItemDetail, m.props.OnLoadImage, m.props.OnAddItemComment, m.reload),
				}},
			},
		}}
		return card
	}
	card.Children = []core.Node{workbenchListPart(cx, m)}
	// 弹窗只在列表视图里构造：读详情是构造弹窗时的副作用，分栏时若也构造
	// 一份，每次选中都会多读一遍详情。
	return core.Group{card, itemDetailDialog(cx, m.actions.selected, m.props.OnOpenURL, m.closeDetail, m.actions, m.exportItem, m.dispatchItem,
		m.dispatchLabel, m.toaster, m.props.OnLoadItemDetail, m.props.OnLoadImage, m.props.OnAddItemComment, m.reload)}
}

// workbenchListPart 是列表卡里的列表部分：表头、加载与重试提示、事项列表、
// 分页。
func workbenchListPart(cx *core.Scope, m *workbenchModel) core.Node {
	colors := ui.ColorsOf(cx)
	data := m.props.data
	entries, filter, changesOnly, browse, batch := m.entries, m.filter, m.changesOnly, m.browse, m.batch
	return core.View{
		TestID: "list-panel",
		Style:  core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0)},
		Children: []core.Node{
			// 表头与参考应用的表头同款：浅灰绿底、下压一条细线。
			core.View{
				TestID: "list-columns",
				Style: core.Style{
					Direction: core.Row, AlignItems: core.AlignCenter, Height: core.Pt(32), FlexShrink: 0,
					Padding:    core.Edges{Left: 18, Right: 18},
					Background: colors.Inset(), BorderColor: colors.Line(), Borders: core.Edges{Bottom: 1},
				},
				Children: []core.Node{
					// 多选模式下表头第一格是全选框。
					core.Show{When: batch.active.Get, Then: func(cx *core.Scope) core.Node { return batch.checkAllBox(cx) }},
					core.Text{Content: "事项", MaxLines: 1, Style: core.Style{FontSize: 12, FontWeight: ui.Semibold}, StyleFunc: ui.Colored(colors.Accent)},
					core.View{Style: core.Style{FlexGrow: 1}},
					core.Text{Content: "状态 / 更新", MaxLines: 1, Style: core.Style{FontSize: 12, FontWeight: ui.Semibold}, StyleFunc: ui.Colored(colors.Muted)},
				},
			},
			core.Show{When: batch.active.Get, Then: func(cx *core.Scope) core.Node {
				return core.Dynamic(func(cx *core.Scope) core.Node { return batch.bar(cx) })
			}},
			core.Show{When: func() bool { return data().PageLoading }, Then: func(*core.Scope) core.Node {
				return core.Text{Content: "正在加载分页数据…", TestID: "page-loading", MaxLines: 1,
					Style:     core.Style{FontSize: 11.5, Padding: core.Edges{Left: 18, Top: 8}},
					StyleFunc: ui.Colored(colors.Muted)}
			}},
			core.Show{When: func() bool {
				return m.loadPage != nil && (browse.project.Get() != "" || browse.query.Get() != "" || browse.options.Get().Active() || m.othersOnly.Get()) && data().AllError != "" && !data().AllLoading
			}, Then: func(*core.Scope) core.Node {
				// 全量集失败后不自动重试（避免反复打服务端），这里给一个明确的
				// 重试入口。「其它」分不出哪些记录还在指派里，退回列出本机全部
				// 记录，这里把口径说清楚。
				note, retry := "全部记录加载失败，项目/搜索仅筛选当前页", "重试完整筛选"
				switch {
				case m.othersOnly.Get():
					note, retry = "全部未完成指派加载失败，暂时列出本机全部记录（含仍在指派里的）", "重试"
				case browse.options.Get().Active():
					note = "全部记录加载失败，筛选与排序只在已加载的这一页上生效"
				}
				return core.View{TestID: "full-filter-error", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, Wrap: core.Wrap,
					Padding: core.Symmetric(6, 18)}, Children: []core.Node{
					core.Text{Content: note, MaxLines: 2,
						Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), FontSize: 12}, StyleFunc: ui.Colored(colors.Danger)},
					ui.Button{Text: retry, TestID: "retry-full-filter", Variant: ui.ButtonOutline, OnPress: func() {
						if data().AllError != "" && m.props.OnLoadAll != nil {
							m.props.OnLoadAll()
						}
					}},
				}}
			}},
			ui.List{
				TestID: "item-list", Label: "禅道待办事项", Selection: m.selection, OnSelectionChange: m.onSelectionChange, Ref: m.listRef,
				Count: func() int { return len(entries()) },
				Key: func(i int) any {
					if entry := entries()[i]; entry.header {
						return groupKeyPrefix + entry.name
					}
					return entries()[i].item.Key()
				},
				RowLabel: func(i int) string {
					entry := entries()[i]
					if entry.header {
						return entry.name
					}
					return entry.item.Title
				}, EstimatedSize: 56, Gap: 6,
				Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinHeight: core.Pt(0), Padding: core.Edges{Left: 6, Right: 6}},
				Empty: core.Dynamic(func(cx *core.Scope) core.Node {
					if m.initialLoad() {
						return loadingState(cx)
					}
					clearFilters := filter.Get() != itemFilterAll || changesOnly.Get() || m.othersOnly.Get() || browse.query.Get() != "" || browse.project.Get() != "" || browse.options.Get().Active()
					clear := func() {
						filter.Set(itemFilterAll)
						changesOnly.Set(false)
						m.othersOnly.Set(false)
						browse.draft.Set("")
						browse.query.Set("")
						browse.project.Set("")
						browse.options.Set(listOptions{})
					}
					reference, hasReference := itemReferenceOf(browse.query.Get(), filter.Get())
					return core.View{TestID: "empty-state", Style: core.Style{Padding: core.All(24), Gap: 10, AlignItems: core.AlignCenter}, Children: []core.Node{
						illustration("empty-list-art", inboxAtRest, 162, 105),
						core.Text{ContentFunc: m.emptyMessage, Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)},
						core.Show{When: func() bool { return clearFilters }, Then: func(*core.Scope) core.Node {
							return ui.Button{Text: "清除全部筛选", TestID: "clear-all-filters", Variant: ui.ButtonOutline, OnPress: clear}
						}},
						// 搜索框写的是精确编号而列表里没有：它可能在别的页、已完结或
						// 不是指派给我的，按编号直接读详情。
						core.Show{When: func() bool { return hasReference && m.props.OnOpenItemByID != nil }, Then: func(cx *core.Scope) core.Node {
							return openReferenceRow(cx, reference, m.props.OnOpenItemByID, m.toaster)
						}},
					}}
				}),
				Row: func(rowCx *core.Scope, row core.ListRow) core.Node {
					current := core.NewMemo(rowCx, func() listEntry {
						rows, i := entries(), row.Index()
						if i < 0 || i >= len(rows) {
							return listEntry{}
						}
						return rows[i]
					})
					return core.Dynamic(func(cx *core.Scope) core.Node {
						entry := current.Get()
						if entry.header {
							return projectGroupHeader(cx, entry)
						}
						if entry.item.ID == "" {
							return core.View{}
						}
						lead := core.Show{When: batch.active.Get, Then: func(cx *core.Scope) core.Node { return batch.rowCheck(entry.item) }}
						return listItemRow(cx, entry.item, filter.Get() == itemFilterAll, lead)
					})
				},
			},
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter}, StyleFunc: func() core.Style {
				return core.Style{Padding: core.Edges{Left: 14, Right: 14, Top: 6, Bottom: 10}, BorderColor: colors.Line(), Borders: core.Edges{Top: 1}}
			}, Children: []core.Node{
				workbenchPagination(cx, m.totalItems, m.loadPage, m.page, m.pageSize, data, m.localPaging),
			}},
		},
	}
}

// listItemRow 是列表里的一条事项：禅道 ID 与标题同一行（ID 在左），优先级、
// 截止日期、状态徽标与更新时间在下一行；「全部」视图在行尾保留类型标签。
// lead 是行首的附加内容（多选模式下的勾选框），可以为空。
func listItemRow(cx *core.Scope, item domain.Item, allFilter bool, lead core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	// 状态为 active 是最常见的默认态，逐行重复没有信息量；其它状态
	// （doing/wait/closed…）仍保留徽标。
	meta := make([]core.Node, 0, 4)
	if item.PriorityLabel() != "" {
		meta = append(meta, listPriorityBadge(cx, item))
	}
	if item.Deadline != "" {
		meta = append(meta, listDeadline(cx, item))
	}
	if strings.ToLower(strings.TrimSpace(item.Status)) != "active" {
		meta = append(meta, statusBadge(cx, func() string { return item.Status }))
	}
	if updated := formatUpdatedAt(item.UpdatedAt); updated != "—" {
		meta = append(meta, core.Text{Content: updated, MaxLines: 1, Style: ui.TypeCaption.Merge(core.Style{FontFamily: Mono}), StyleFunc: ui.Colored(colors.Muted)})
	}
	content := []core.Node{core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 6, MinWidth: core.Pt(0)}, Children: []core.Node{
		core.Text{Content: "#" + item.ID, MaxLines: 1, Style: ui.TypeCaption.Merge(core.Style{FontFamily: Mono}), StyleFunc: ui.Colored(colors.Muted)},
		core.Text{Content: item.Title, MaxLines: 2, Style: ui.TypeLabel.Merge(core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)})},
	}}}
	if len(meta) > 0 {
		content = append(content, core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Wrap: core.Wrap}, Children: meta})
	}
	children := []core.Node{core.View{Style: core.Style{Gap: 4, FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}, Children: content}}
	if allFilter {
		children = append(children, typePill(cx, item.Type))
	}
	if lead != nil {
		children = append([]core.Node{lead}, children...)
	}
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), Cursor: core.CursorPointer}, Children: children}
}

// listPriorityBadge 是列表行里的优先级：P1、P2 用醒目的颜色，P3、P4 是常规色。
func listPriorityBadge(cx *core.Scope, item domain.Item) core.Node {
	ink := ui.ColorsOf(cx).Muted
	switch item.Pri {
	case 1:
		ink = ui.ColorsOf(cx).Danger
	case 2:
		ink = ui.ColorsOf(cx).Warn
	}
	return core.View{
		TestID: "item-pri", Label: "优先级 " + item.PriorityLabel(),
		Style:     core.Style{Padding: core.Edges{Top: 0.5, Bottom: 0.5, Left: 4, Right: 4}, CornerRadius: 4, BorderWidth: 1},
		StyleFunc: func() core.Style { return core.Style{BorderColor: ink(), Background: ui.Alpha(ink(), 0.08)} },
		Children: []core.Node{core.Text{Content: item.PriorityLabel(), MaxLines: 1,
			Style: ui.TypeCaption.Merge(core.Style{FontSize: 10, FontWeight: ui.Semibold}), StyleFunc: ui.Colored(ink)}},
	}
}

// listDeadline 是列表行里的截止日期：当年的省掉年份；已延期的标红，一周内
// 到期的用提醒色。
func listDeadline(cx *core.Scope, item domain.Item) core.Node {
	ink := ui.ColorsOf(cx).Muted
	switch {
	case item.Overdue(time.Now()):
		ink = ui.ColorsOf(cx).Danger
	case item.DueSoon(time.Now()):
		ink = ui.ColorsOf(cx).Warn
	}
	return core.Text{Content: "截止 " + shortDeadline(item.Deadline, time.Now()), TestID: "item-deadline", MaxLines: 1,
		Style: ui.TypeCaption.Merge(core.Style{FontFamily: Mono}), StyleFunc: ui.Colored(ink)}
}

// shortDeadline 把当年的截止日期省成「月-日」，别的年份写全。
func shortDeadline(deadline string, today time.Time) string {
	if len(deadline) == len(domain.DateLayout) && strings.HasPrefix(deadline, strconv.Itoa(today.Year())+"-") {
		return deadline[5:]
	}
	return deadline
}

// workbenchFooter 是内容区底部的状态栏：左侧账号、连接状态与上次刷新，右侧
// 是快捷键提示。调用方放在 Dynamic 里，数据变化时重建。
func workbenchFooter(cx *core.Scope, m *workbenchModel) core.Node {
	colors := ui.ColorsOf(cx)
	data := m.props.data()
	account := strings.TrimSpace(data.Account)
	if account == "" {
		account = "未登录"
	}
	connection := "未连接"
	statusColor := colors.Warn
	if data.Connected {
		connection = "已连接"
		switch data.SyncMode {
		case "api":
			connection = "已连接 · API 同步"
		case "hybrid":
			connection = "已连接 · API + 网页"
		case "web":
			connection = "已连接 · 网页抓取"
		}
		statusColor = colors.Up
	}
	lastSuccess := "尚未刷新"
	if !data.LastSuccess.IsZero() {
		lastSuccess = "上次刷新 " + data.LastSuccess.Local().Format("2006-01-02 15:04")
	}
	note := core.Style{FontSize: 11}
	return core.View{
		TestID: "workbench-footer",
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexShrink: 0},
		Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}, Children: []core.Node{
				core.View{Style: core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: ui.RadiusFull, FlexShrink: 0},
					StyleFunc: func() core.Style { return core.Style{Background: statusColor()} }},
				core.Text{Content: account, MaxLines: 1, Style: note, StyleFunc: ui.Colored(colors.Muted)},
				core.Text{Content: connection, MaxLines: 1, Style: note, StyleFunc: ui.Colored(statusColor)},
				core.Text{Content: lastSuccess, MaxLines: 1, Style: note, StyleFunc: ui.Colored(colors.Muted)},
			}},
			core.Show{When: func() bool { return cx.Env().Window().Width >= sidebarWindowWidth }, Then: func(*core.Scope) core.Node {
				return core.Text{Content: "Ctrl+K 命令　·　Ctrl+R 刷新", MaxLines: 1, Style: core.Style{FontSize: 11.5}, StyleFunc: ui.Colored(colors.Faint)}
			}},
		},
	}
}

func workbenchPagination(cx *core.Scope, totalItems func() int, loadPage func(int, int), page, pageSize *core.Signal[int], data func() WorkbenchData, localPaging func() bool) core.Node {
	colors := ui.ColorsOf(cx)
	// busy 区分两种加载：本地分页看全量集，服务器分页看当前页请求。
	busy := func() bool {
		if localPaging() {
			return data().AllLoading
		}
		return data().PageLoading
	}
	changePage := func(next int) {
		if busy() {
			return
		}
		if loadPage != nil && !localPaging() {
			loadPage(next, pageSize.Get())
			return
		}
		page.Set(next)
	}
	changeSize := func(size int) {
		if busy() {
			return
		}
		if loadPage != nil && !localPaging() {
			pageSize.Set(size)
			page.Set(1)
			loadPage(1, size)
			return
		}
		pageSize.Set(size)
		page.Set(1)
	}
	totalPages := func() int {
		pages, _, _ := pageBounds(totalItems(), 1, pageSize.Get())
		return pages
	}
	rangeText := func() string {
		total := totalItems()
		if total == 0 {
			return "第 0 条 / 共 0 条"
		}
		_, start, end := pageBounds(total, page.Get(), pageSize.Get())
		return fmt.Sprintf("第 %d–%d 条 / 共 %d 条", start+1, end, total)
	}
	return core.View{
		TestID: "list-pagination",
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 12, Wrap: core.Wrap},
		Children: []core.Node{
			core.Text{TestID: "page-range", ContentFunc: rangeText, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, Wrap: core.Wrap}, Children: []core.Node{
				ui.Tabs[int]{
					Label: "每页条数", Value: pageSize.Get, OnChange: changeSize,
					Options: []ui.Option[int]{
						{Value: 10, Label: "10 条", TestID: "page-size-10"},
						{Value: 20, Label: "20 条", TestID: "page-size-20"},
						{Value: 50, Label: "50 条", TestID: "page-size-50"},
						{Value: 100, Label: "100 条", TestID: "page-size-100"},
					},
				},
				ui.Pagination{
					TestID: "item-pagination", Label: "待办列表分页", PreviousLabel: "上一页", NextLabel: "下一页",
					Page: page.Get, TotalPages: totalPages, VisiblePages: 5, OnChange: changePage, Disabled: busy,
				},
			}},
		},
	}
}

func paginateItems(items []domain.Item, page, pageSize int) ([]domain.Item, int, int) {
	totalPages, start, end := pageBounds(len(items), page, pageSize)
	return items[start:end], totalPages, start
}

// itemTypeRank 是三类的固定排列顺序：Bug、需求、任务，与按页合并的顺序一致。
func itemTypeRank(kind domain.ItemType) int {
	switch kind {
	case domain.ItemBug:
		return 0
	case domain.ItemStory:
		return 1
	default:
		return 2
	}
}

// SortItemsForList 把全量筛选结果排成与按页列表一致的顺序：先按类型
// （Bug、需求、任务），同类型内按编号倒序，新的事项在前。
func SortItemsForList(items []domain.Item) {
	sort.SliceStable(items, func(i, j int) bool {
		if ri, rj := itemTypeRank(items[i].Type), itemTypeRank(items[j].Type); ri != rj {
			return ri < rj
		}
		return compareItemID(items[i].ID, items[j].ID) > 0
	})
}

// compareItemID 比较禅道编号：两边都是数字时按数值比，否则按字符串比。
func compareItemID(a, b string) int {
	ai, aErr := strconv.ParseUint(a, 10, 64)
	bi, bErr := strconv.ParseUint(b, 10, 64)
	if aErr == nil && bErr == nil {
		switch {
		case ai > bi:
			return 1
		case ai < bi:
			return -1
		}
		return 0
	}
	return strings.Compare(a, b)
}

// othersKpis 是「其它」里按类型的条数。
type othersKpis struct{ total, tasks, stories, bugs int }

// otherRecords 从本机基线里挑出「其它」记录：已经不在当前指派（全部未完成
// 指派）里的那些。按页模式下全量集没到位就分不出来，先返回空等加载；全量
// 集加载失败时整份本机记录都算其它，界面另行说明口径。
func otherRecords(data WorkbenchData) []domain.Item {
	if len(data.LocalItems) == 0 {
		return nil
	}
	if !data.AllLoaded {
		if data.AllError == "" || data.AllLoading {
			return nil
		}
		return data.LocalItems
	}
	assigned := make(map[string]struct{}, len(data.AllItems))
	for _, item := range data.AllItems {
		assigned[item.Key()] = struct{}{}
	}
	var out []domain.Item
	for _, item := range data.LocalItems {
		if _, ok := assigned[item.Key()]; !ok {
			out = append(out, item)
		}
	}
	return out
}

// countOthers 数「其它」里各类型的条数。
func countOthers(items []domain.Item) othersKpis {
	var counts othersKpis
	for _, item := range items {
		counts.total++
		switch item.Type {
		case domain.ItemTask:
			counts.tasks++
		case domain.ItemStory:
			counts.stories++
		case domain.ItemBug:
			counts.bugs++
		}
	}
	return counts
}

func pageBounds(total, page, pageSize int) (totalPages, start, end int) {
	pageSize = max(pageSize, 1)
	totalPages = max(1, (total+pageSize-1)/pageSize)
	page = min(max(page, 1), totalPages)
	start = (page - 1) * pageSize
	return totalPages, start, min(start+pageSize, total)
}

// listEntry 是列表行流的一行：项目分组头或一条事项。
type listEntry struct {
	header bool
	name   string
	count  int
	item   domain.Item
}

const groupKeyPrefix = "proj:"

// projectEntries 把事项按项目分组：组头按首次出现顺序排，事项保持原
// 相对顺序；空项目归入「未分组」。
func projectEntries(items []domain.Item) []listEntry {
	var order []string
	groups := make(map[string][]listEntry)
	for _, item := range items {
		project := projectName(item.Project)
		if _, exists := groups[project]; !exists {
			order = append(order, project)
		}
		groups[project] = append(groups[project], listEntry{item: item})
	}
	out := make([]listEntry, 0, len(items)+len(order))
	for _, project := range order {
		rows := groups[project]
		out = append(out, listEntry{header: true, name: project, count: len(rows)})
		out = append(out, rows...)
	}
	return out
}

// projectGroupHeader 是项目分组头：项目色条 + 项目名 + 条数，作为列表
// 分区的视觉锚点；不参与选中。色条与行首色点同色，滚动时也能分辨项目。
func projectGroupHeader(cx *core.Scope, entry listEntry) core.Node {
	colors := ui.ColorsOf(cx)
	tone := projectAccent(entry.name)
	return core.View{
		TestID: "project-group-" + entry.name,
		Style: core.Style{
			Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8,
			Padding:  core.Edges{Top: core.Points(10), Bottom: core.Points(4), Left: core.Points(2)},
			MinWidth: core.Pt(0),
		},
		StyleFunc: func() core.Style {
			return core.Style{BorderColor: ui.Alpha(colors.Border(), 0.7), Borders: core.Edges{Top: 1}}
		},
		Children: []core.Node{
			core.View{Style: core.Style{Width: core.Pt(3), Height: core.Pt(14), CornerRadius: 2, FlexShrink: 0}, StyleFunc: func() core.Style {
				return core.Style{Background: tone}
			}},
			core.Text{Content: entry.name, MaxLines: 1, Style: ui.TypeLabel.Merge(core.Style{FontWeight: ui.Semibold}), StyleFunc: ui.Colored(colors.Text)},
			core.View{Style: core.Style{Padding: core.Symmetric(1, 7), CornerRadius: 999, FlexShrink: 0}, StyleFunc: func() core.Style {
				return core.Style{Background: ui.Alpha(tone, 0.10)}
			}, Children: []core.Node{
				core.Text{ContentFunc: func() string { return fmt.Sprintf("%d 项", entry.count) }, Style: ui.TypeCaption, StyleFunc: func() core.Style {
					return core.Style{Color: tone}
				}},
			}},
		},
	}
}

// projectAccents 是按项目名稳定取色的低饱和色板：同一项目在分组头与
// 行内色点上始终同色，跨页也不会变。
var projectAccents = []core.Color{
	core.RGB(0x3558B2), core.RGB(0x2F8F83), core.RGB(0xB07A2E),
	core.RGB(0x8C5BB5), core.RGB(0xC0576B), core.RGB(0x4F7A46),
}

func projectAccent(name string) core.Color {
	h := fnv.New32a()
	_, _ = h.Write([]byte(strings.ToLower(strings.TrimSpace(name))))
	return projectAccents[int(h.Sum32())%len(projectAccents)]
}

// statusBadge 是行内状态胶囊：语义色由状态映射（进行中任务蓝、活跃 Bug
// 红、待处理琥珀、完结绿），文本保持禅道原词。
func statusBadge(cx *core.Scope, status func() string) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		switch strings.ToLower(strings.TrimSpace(status())) {
		case "doing":
			// 主色是松绿，和「已完结」的绿分不开，「进行中」单独用任务蓝。
			return tintedBadge(cx, status, core.RGB(taskInk))
		case "active":
			return ui.Badge{TextFunc: status, Variant: ui.BadgeDanger}
		case "wait":
			return ui.Badge{TextFunc: status, Variant: ui.BadgeWarn}
		case "closed", "done", "completed", "cancelled", "resolved", "fixed":
			return ui.Badge{TextFunc: status, Variant: ui.BadgeSuccess}
		case "blocked":
			return ui.Badge{TextFunc: status, Variant: ui.BadgeDanger}
		}
		return ui.Badge{TextFunc: status}
	})
}

// tintedBadge 是按指定颜色染色的状态胶囊，观感与 ui.Badge 的染色变体一致，
// 用于内置变体覆盖不到的语义色。
func tintedBadge(cx *core.Scope, text func() string, tint core.Color) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		Style: core.Style{Padding: core.Symmetric(2, 8), AlignSelf: core.AlignStart, CornerRadius: 12, JustifyContent: core.JustifyCenter, BorderWidth: 1},
		StyleFunc: func() core.Style {
			return core.Style{Background: ui.Mix(colors.Background(), tint, 0.12), BorderColor: ui.Mix(colors.Background(), tint, 0.3)}
		},
		Children: []core.Node{ui.Textf(text, 11, ui.Medium, func() core.Color { return ui.Mix(tint, colors.Text(), 0.3) })},
	}
}

func errorBanner(cx *core.Scope, message func() string) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: "error-banner", Role: core.RoleAlert,
		Style: core.Style{Padding: core.Symmetric(10, 14), Gap: 8, CornerRadius: ui.RadiusControl},
		StyleFunc: func() core.Style {
			return core.Style{Background: ui.Alpha(colors.Danger(), 0.08), BorderWidth: 1, BorderColor: ui.Alpha(colors.Danger(), 0.22)}
		},
		Children: []core.Node{core.Text{ContentFunc: message, Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Danger)}},
	}
}

// loadingState 是列表的加载骨架屏：几行脉冲占位块加一句说明，比单一
// 文案更接近加载完成后的列表形态。
func loadingState(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	rows := make([]core.Node, 0, 4)
	for i := range 4 {
		rows = append(rows, core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10},
			Children: []core.Node{
				ui.SkeletonBlock{Width: core.Pt(44), Height: core.Pt(16), Index: i},
				ui.SkeletonBlock{Width: core.Pct(float32(78 - i*14)), Height: core.Pt(12), Index: i + 1},
			},
		})
	}
	return core.View{
		TestID: "loading-state",
		Style:  core.Style{Padding: core.Symmetric(10, 12), Gap: 10, CornerRadius: ui.RadiusControl},
		StyleFunc: func() core.Style {
			return core.Style{
				Background:  colors.Inset(),
				Gradients:   []core.Gradient{core.LinearGradient(180, core.RGBA(surfaceWhite, 0), core.RGBA(accent, 0.04))},
				BorderWidth: 1, BorderColor: colors.Border(),
			}
		},
		Children: append(rows, core.Text{Content: "正在加载禅道数据…", Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Accent)}),
	}
}

func typePill(cx *core.Scope, itemType domain.ItemType) core.Node {
	tone := itemTone(itemType)
	return core.View{
		Style: core.Style{Padding: core.Symmetric(2, 8), CornerRadius: 6, BorderWidth: 1, FlexShrink: 0},
		StyleFunc: func() core.Style {
			return core.Style{Background: core.RGB(tone.fill), BorderColor: core.RGB(tone.line)}
		},
		Children: []core.Node{core.Text{
			Content: itemTypeLabel(itemType), Style: ui.TypeCaption,
			StyleFunc: func() core.Style { return core.Style{Color: core.RGB(tone.ink)} },
		}},
	}
}

type kpiCounts struct {
	total, tasks, bugs, stories, added, statusChanges int
}

func workbenchKPIs(data WorkbenchData) kpiCounts {
	var counts kpiCounts
	for _, item := range data.Items {
		switch item.Type {
		case domain.ItemTask:
			if !finishedStatus(item.Status) {
				counts.tasks++
			}
		case domain.ItemBug:
			if !finishedStatus(item.Status) {
				counts.bugs++
			}
		case domain.ItemStory:
			if !finishedStatus(item.Status) {
				counts.stories++
			}
		}
	}
	if len(data.Totals) > 0 {
		counts.tasks = data.Totals[domain.ItemTask]
		counts.bugs = data.Totals[domain.ItemBug]
		counts.stories = data.Totals[domain.ItemStory]
	}
	counts.total = counts.tasks + counts.bugs + counts.stories
	for _, change := range data.Changes {
		switch change.Kind {
		case domain.ChangeNew:
			counts.added++
		case domain.ChangeStatus:
			counts.statusChanges++
		}
	}
	return counts
}

func finishedStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "done", "closed", "cancel", "cancelled", "finished", "completed", "resolved",
		"已完成", "已关闭", "已取消", "已解决":
		return true
	default:
		return false
	}
}

// monoCap 是参考页 .cap/.code 的等宽小字代号角色：小号、加粗、字距排开。
func monoCap(cx *core.Scope, content string, colored func() core.Color) core.Node {
	return core.Text{
		Content: content,
		Style:   ui.TypeCaption.Merge(core.Style{FontFamily: Mono, FontWeight: ui.Semibold, LetterSpacingEm: 0.12}),
		StyleFunc: func() core.Style {
			style := ui.Colored(colored)()
			style.FontFamily = Mono
			return style
		},
	}
}

// accentChip 是标题行图标的松绿软座：浅松绿底、松绿边、松绿线性图标，仅用于
// 标签行，不承担操作。
func accentChip(cx *core.Scope, svg func() *core.SVG) core.Node {
	tint, line, ink := core.RGB(accentSoft), core.RGB(accentLine), core.RGB(accentDeep)
	return core.View{
		Style:     core.Style{Width: core.Pt(28), Height: core.Pt(28), CornerRadius: 7, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, BorderWidth: 1},
		StyleFunc: func() core.Style { return core.Style{Background: tint, BorderColor: line} },
		Children: []core.Node{core.Icon{
			SVG: svg(), Label: "",
			Style: core.Style{FontSize: 16}, StyleFunc: func() core.Style { return core.Style{Color: ink} },
		}},
	}
}

// paperSurface 是主内容卡面：白底、细描边、12px 圆角加两层很轻的投影，
// 对应 cloud-accent 的白卡材质：近处一条硬边，远处一层钴调柔雾。
func paperSurface(cx *core.Scope) core.Style {
	colors := ui.ColorsOf(cx)
	return core.Style{
		Background: colors.Surface(), BorderWidth: 1, BorderColor: colors.Border(),
		CornerRadius: 12, BorderCurve: core.BorderCurveContinuous,
		Shadows: []core.BoxShadow{cardShadow(), cardLift()},
	}
}

// cardShadow 是白卡的贴地阴影，勾出卡片边缘。
func cardShadow() core.BoxShadow {
	return ui.Shadow(0, 1, 2, 0, core.RGBA(textInk, 0.05))
}

// cardLift 是白卡的悬浮柔雾，用低饱和钴色代替灰黑，层次更干净。
func cardLift() core.BoxShadow {
	return ui.Shadow(0, 10, 28, -6, core.RGBA(accent, 0.10))
}

// dialogChrome 是 cloud-accent 的对话框壳：白底、细边、14px 圆角加一层
// 明确的深投影，设置弹窗和详情弹窗共用。
func dialogChrome(cx *core.Scope) core.Style {
	colors := ui.ColorsOf(cx)
	return core.Style{
		Background: colors.Surface(), BorderWidth: 1, BorderColor: core.RGB(champagneLine),
		CornerRadius: 14, BorderCurve: core.BorderCurveContinuous,
		// 阴影收薄：原来 0.22/72 的深阴影在边缘会糊成一条很重的黑边。
		Shadows: []core.BoxShadow{
			ui.Shadow(0, 2, 10, 0, core.RGBA(textInk, 0.06)),
			ui.Shadow(0, 20, 52, -10, core.RGBA(textInk, 0.13)),
		},
	}
}

// settingsDialogChrome 是设置弹窗的尺寸：字段较多（含项目代码路径映射），
// 宽度比默认对话框更宽，长内容在固定高度内滚动。
func settingsDialogChrome(cx *core.Scope) core.Style {
	window := cx.Env().Window()
	width := min(core.Points(820), max(core.Points(320), window.Width-80))
	height := min(core.Points(760), max(core.Points(420), window.Height-80))
	return dialogChrome(cx).Merge(core.Style{Width: core.Pt(width), Height: core.Pt(height)})
}

// detailDialogChrome 是窄窗口里事项详情弹窗的尺寸与外壳：宽度按正文阅读
// 放大到 760，长内容在固定高度内滚动，窄窗口自动让位给弹窗边距。
func detailDialogChrome(cx *core.Scope) core.Style {
	window := cx.Env().Window()
	width := min(core.Points(760), max(core.Points(320), window.Width-80))
	height := min(core.Points(760), max(core.Points(480), window.Height-80))
	return dialogChrome(cx).Merge(core.Style{Width: core.Pt(width), Height: core.Pt(height)})
}

func formatUpdatedAt(value string) string {
	if value == "" {
		return "—"
	}
	if parsed, err := time.Parse(time.RFC3339, value); err == nil {
		return parsed.Local().Format("2006-01-02 15:04")
	}
	return value
}

// itemTypeLabel 是事项类型在界面上的名字。禅道自己的「待办」叫「禅道待办」：
// 这个应用把指派给我的任务、需求、 Bug 也叫待办（待办列表），两个词要分得开。
func itemTypeLabel(itemType domain.ItemType) string {
	switch itemType {
	case domain.ItemBug:
		return "Bug"
	case domain.ItemStory:
		return "需求"
	case domain.ItemTodo:
		return "禅道待办"
	case domain.ItemTestCase:
		return "用例"
	case domain.ItemTestTask:
		return "测试单"
	}
	return "任务"
}

// ItemTypeLabel 是事项类型在界面上的名字；工作台以外的入口（按编号打开）
// 拼兜底标题也用它。
func ItemTypeLabel(itemType domain.ItemType) string {
	return itemTypeLabel(itemType)
}
