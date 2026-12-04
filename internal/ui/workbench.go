package ui

import (
	"fmt"
	"hash/fnv"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"chandao/zentaotray/internal/domain"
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
	notifyHistoryOpen := core.NewSignal(cx, false)
	agentRunsOpen := core.NewSignal(cx, false)
	cliFlowsOpen := core.NewSignal(cx, false)
	logsOpen := core.NewSignal(cx, false)
	paletteOpen := core.NewSignal(cx, false)
	openMyDashboard := func() {
		if props.OnOpenMyDashboard != nil {
			props.OnOpenMyDashboard()
		}
	}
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
	filteredItems := core.NewMemoFunc(cx, func() []domain.Item {
		data := props.data()
		query, project := browse.query.Get(), browse.project.Get()
		kind, onlyChanged := filter.Get(), changesOnly.Get()
		// 按页模式下，项目/搜索必须覆盖全部未完成指派，而不是只看已加载
		// 的那一页；全量集就绪后本地筛选，翻页也走本地。
		useAll := serverPaged && (project != "" || query != "") && data.AllLoaded
		changedKeys := make(map[string]struct{}, len(data.Changes))
		for _, change := range data.Changes {
			changedKeys[change.Item.Key()] = struct{}{}
		}
		candidates := data.Items
		if useAll {
			candidates = data.AllItems
		}
		if onlyChanged {
			// 「仅看本轮变化」还要包含已离开待办的终态事项（done/resolved 等），
			// 否则变化计数与列表对不上、通知也定位不到。复制一份再追加，
			// 避免写到 data.Items 的底层数组。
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
			if (kind == itemFilterAll || string(item.Type) == string(kind)) && matchesLocalQuery(item, query) {
				visible = append(visible, item)
			}
		}
		if useAll {
			SortItemsForList(visible)
		}
		return visible
	}, slices.Equal)
	// filterActive 表示当前有项目或搜索条件；useFullSet 表示这次筛选已经
	// 拿到全量集，可以跨页统计与翻页。
	filterActive := func() bool { return browse.project.Get() != "" || browse.query.Get() != "" }
	useFullSet := func() bool { return serverPaged && filterActive() && props.data().AllLoaded }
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
			page.Set(pageNumber)
			listRef.ScrollToIndex(0, false)
		})
	}
	totalItems := func() int {
		if !serverPaged || useFullSet() {
			return len(filteredItems.Get())
		}
		data := props.data()
		if filter.Get() == itemFilterAll {
			if data.Total > 0 {
				return data.Total
			}
			return data.Totals[domain.ItemTask] + data.Totals[domain.ItemBug] + data.Totals[domain.ItemStory]
		}
		return data.Totals[domain.ItemType(filter.Get())]
	}
	cx.Effect(func() {
		loggedIn.Get()
		filter.Get()
		page.Set(1)
		// 全量筛选已就绪时列表走本地数据，不必再取服务器分页；这里用
		// Untracked 读取，避免把轮询更新变成新的依赖。
		allLoaded := core.Untracked(cx, func() bool { return props.data().AllLoaded })
		if serverPaged && loggedIn.Get() && !allLoaded {
			core.Untracked(cx, func() bool { requestPage(1, pageSize.Get()); return true })
		}
	})
	cx.Effect(func() {
		changesOnly.Get()
		browse.query.Get()
		browse.project.Get()
		page.Set(1)
	})
	// 全量集就绪/失效是「切换分页口径」的时刻，只在跳变时处理：
	// 到位后列表从服务器分页切到本地分页，回到第一页；取消项目/搜索后回到
	// 按页模式，页码必须与重新请求的页对齐，否则会出现「页码 1 显示第 3 页
	// 内容」。轮询带来的普通数据更新不该把用户弹回第一页。
	wasFullSet := false
	cx.Effect(func() {
		full := useFullSet()
		if full && !wasFullSet {
			page.Set(1)
		}
		if wasFullSet && !full && serverPaged && loggedIn.Get() {
			core.Untracked(cx, func() bool { requestPage(page.Get(), pageSize.Get()); return true })
		}
		wasFullSet = full
	})
	// 按页模式下，项目/搜索条件一出现就按需拉全量；失败后不自动重试，
	// 交给用户手动刷新。
	if serverPaged && props.OnLoadAll != nil {
		cx.Effect(func() {
			if !filterActive() || props.data().NeedsLogin {
				return
			}
			if props.data().AllLoaded || props.data().AllLoading || props.data().AllError != "" {
				return
			}
			core.Untracked(cx, func() bool { props.OnLoadAll(); return true })
		})
	}
	cx.Effect(func() {
		totalPages, _, _ := pageBounds(totalItems(), page.Get(), pageSize.Get())
		page.Set(min(max(page.Get(), 1), totalPages))
	})
	pageItems := core.NewMemoFunc(cx, func() []domain.Item {
		if serverPaged && !useFullSet() {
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
	// 按页模式才需要按需拉全量；全量快照模式直接统计已加载事项。
	var requestAll func()
	if serverPaged && props.OnLoadAll != nil {
		requestAll = props.OnLoadAll
	}
	return core.View{
		TestID: "workbench",
		Style: core.Style{
			FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0), Gap: 18,
		},
		StyleFunc: workbenchCanvas(cx),
		Children: []core.Node{
			workbenchHeader(cx, props, settingsOpen, notifyHistoryOpen, agentRunsOpen, cliFlowsOpen, logsOpen, openMyDashboard, toaster),
			settingsDialog(cx, props, settingsOpen),
			cliFlowsDialog(cx, func() []CLIFlowView { return props.data().CLIFlows }, cliFlowsOpen,
				props.OnApproveCLIFlow, props.OnRejectCLIFlow, props.OnRetryCLIFlow, props.OnCLIFlowDetail, toaster),
			agentRunsDialog(cx, func() []AgentRunView { return props.data().AgentRuns }, agentRunsOpen,
				props.OnImportAgentResult, props.OnWriteBackComment, props.OnAgentRunDetail, props.OnFocusAgentRunItem, toaster),
			notificationHistoryDialog(cx, props.NotifyHistory, notifyHistoryOpen),
			logsDialog(cx, logsOpen, props.OnLoadLogs, toaster),
			commandDialog(cx, props, settingsOpen, notifyHistoryOpen, changesOnly, paletteOpen),
			actions.confirmDialog(cx),
			actions.formDialog(cx),
			browse.overview(cx, props.data, requestAll),
			WindowFrameGlow(cx),
			core.Show{
				When: func() bool { return strings.TrimSpace(props.data().ErrorMessage) != "" },
				Then: func(cx *core.Scope) core.Node {
					return errorBanner(cx, func() string { return props.data().ErrorMessage })
				},
			},
			workbenchSummary(cx, kpis.Get),
			core.Show{
				When: func() bool { return props.data().NeedsLogin },
				Then: func(cx *core.Scope) core.Node { return loginPanel(cx, props) },
				Else: func(cx *core.Scope) core.Node {
					return workbenchBody(cx, props, listEntries.Get, totalItems, loadPage, page, pageSize, selection, onSelectionChange, selectedKey, filter, changesOnly, actions, browse, exportItem, dispatchItem, dispatchLabel, toaster, &listRef, useFullSet, detailReload)
				},
			},
			TopToasts(toaster, "workbench-toasts"),
		},
	}
}

// cloudCanvas 铺云白画布（cloud-cobalt 的扁平底色），窄窗口收一档页边距。
// 画布顶部叠一层极淡的钴蓝雾气渐变，给白卡留出层次，不改变留白与尺寸。
func workbenchCanvas(cx *core.Scope) func() core.Style {
	return func() core.Style {
		padding := core.Points(28)
		if cx.Env().Window().Width < 720 {
			padding = 16
		}
		colors := ui.ColorsOf(cx)
		return core.Style{
			Background: colors.Background(),
			Gradients: []core.Gradient{core.LinearGradient(180,
				core.RGBA(cobalt, 0.05),
				core.RGBA(cloudSurface, 0),
				core.RGBA(cloudSurface, 0),
			)},
			Padding: core.All(padding),
		}
	}
}

type itemFilter string

const (
	itemFilterAll   itemFilter = "all"
	itemFilterTask  itemFilter = "task"
	itemFilterStory itemFilter = "story"
	itemFilterBug   itemFilter = "bug"
)

func workbenchFilters(cx *core.Scope, filter *core.Signal[itemFilter], changesOnly *core.Signal[bool]) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 16, Wrap: core.Wrap}, Children: []core.Node{
		ui.Tabs[itemFilter]{
			Label: "按类型筛选", Value: filter.Get, OnChange: filter.Set,
			Options: []ui.Option[itemFilter]{
				{Value: itemFilterAll, Label: "全部", TestID: "filter-all"},
				{Value: itemFilterTask, Label: "任务", TestID: "filter-task"},
				{Value: itemFilterStory, Label: "需求", TestID: "filter-story"},
				{Value: itemFilterBug, Label: "Bug", TestID: "filter-bug"},
			},
		},
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
			ui.Switch{Label: "仅看本轮变化", TestID: "changes-only", Checked: changesOnly.Get, OnChange: changesOnly.Set},
			core.Text{Content: "仅看本轮变化", Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)},
		}},
	}}
}

func workbenchBody(cx *core.Scope, props WorkbenchProps, entries func() []listEntry, totalItems func() int, loadPage func(int, int), page, pageSize *core.Signal[int], selection *ui.Selection, onSelectionChange func(*ui.Selection), selectedKey *core.Signal[string], filter *core.Signal[itemFilter], changesOnly *core.Signal[bool], actions *itemActionController, browse *localBrowse, exportItem, dispatchItem func(domain.Item), dispatchLabel func() string, toaster *ui.Toaster, listRef *core.Ref, useFullSet func() bool, reload *core.Signal[int]) core.Node {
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
		if useFullSet() {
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
		if useFullSet() {
			return false
		}
		return len(entries()) == 0 && (data.PageLoading || data.Loading && data.LastSuccess.IsZero() && len(data.Items) == 0)
	}
	return core.Dynamic(func(cx *core.Scope) core.Node {
		// 详情统一放在独立弹窗里，列表保持整宽，窄窗口也不挤压内容。
		return core.View{
			Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0)},
			Children: []core.Node{
				workbenchList(cx, entries, totalItems, loadPage, page, pageSize, selection, onSelectionChange, emptyMessage, initialLoad, filter, changesOnly, browse, props.data, listRef, useFullSet, props.OnLoadAll),
				itemDetailDialog(cx, selectedItem, props.OnOpenURL, closeDetail, actions, exportItem, dispatchItem, dispatchLabel, toaster, props.OnLoadItemDetail, props.OnLoadImage, props.OnAddItemComment, reload),
			},
		}
	})
}

func workbenchList(cx *core.Scope, entries func() []listEntry, totalItems func() int, loadPage func(int, int), page, pageSize *core.Signal[int], selection *ui.Selection, onSelectionChange func(*ui.Selection), emptyMessage func() string, loading func() bool, filter *core.Signal[itemFilter], changesOnly *core.Signal[bool], browse *localBrowse, data func() WorkbenchData, listRef *core.Ref, useFullSet func() bool, retryAll func()) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: "list-panel",
		Style:  core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0), Padding: core.All(18), Gap: 12},
		StyleFunc: func() core.Style {
			return paperSurface(cx)
		},
		Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween}, Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
					core.Icon{SVG: lucide.ListTodo(), Label: "", Style: core.Style{FontSize: 15}, StyleFunc: ui.Colored(colors.Accent)},
					core.Text{Content: "指派记录", Style: ui.TypeTitle},
				}},
				core.Text{ContentFunc: func() string { return fmt.Sprintf("%d 条记录", totalItems()) }, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
			}},
			// 筛选和「仅看本轮变化」收进列表卡，靠近内容，参考页分区头的做法。
			workbenchFilters(cx, filter, changesOnly),
			browse.controls(cx),
			core.Show{When: func() bool { return data().PageLoading }, Then: func(*core.Scope) core.Node {
				return core.Text{Content: "正在加载分页数据…", TestID: "page-loading", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)}
			}},
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Wrap: core.Wrap}, Children: []core.Node{
				core.Text{ContentFunc: func() string {
					scope := snapshotScope(data())
					if project := browse.project.Get(); project != "" {
						scope += " · 项目：" + project
					}
					if q := browse.query.Get(); q != "" {
						scope += " · 搜索：" + q
					}
					if loadPage != nil {
						switch {
						case data().AllLoading:
							scope += " · 正在加载全部未完成记录…"
						case useFullSet():
							scope += fmt.Sprintf(" · 项目/搜索覆盖全部未完成记录（共 %d 条）", len(data().AllItems))
						case data().AllError != "":
							scope += " · 全部记录加载失败，项目/搜索仅筛选当前页"
						case browse.project.Get() != "" || browse.query.Get() != "":
							scope += " · 项目/搜索仅筛选当前页"
						}
					}
					return scope
				}, MaxLines: 2, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
				core.Show{When: func() bool {
					return retryAll != nil && loadPage != nil && (browse.project.Get() != "" || browse.query.Get() != "") && data().AllError != "" && !data().AllLoading
				}, Then: func(*core.Scope) core.Node {
					return ui.Button{Text: "重试完整筛选", TestID: "retry-full-filter", Variant: ui.ButtonGhost, OnPress: func() {
						if data().AllError != "" {
							// The effect intentionally avoids automatic retries after a
							// failure. This button is the explicit retry entry point.
							retryAll()
						}
					}}
				}},
			}},

			ui.List{
				TestID: "item-list", Label: "禅道待办事项", Selection: selection, OnSelectionChange: onSelectionChange, Ref: listRef,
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
				Empty: core.Dynamic(func(cx *core.Scope) core.Node {
					if loading() {
						return loadingState(cx)
					}
					clearFilters := filter.Get() != itemFilterAll || changesOnly.Get() || browse.query.Get() != "" || browse.project.Get() != ""
					clear := func() {
						filter.Set(itemFilterAll)
						changesOnly.Set(false)
						browse.draft.Set("")
						browse.query.Set("")
						browse.project.Set("")
					}
					return core.View{TestID: "empty-state", Style: core.Style{Padding: core.All(24), Gap: 10, AlignItems: core.AlignCenter, CornerRadius: 10}, StyleFunc: func() core.Style {
						return core.Style{
							Background:  colors.Inset(),
							Gradients:   []core.Gradient{core.LinearGradient(180, core.RGBA(cloudSurface, 0), core.RGBA(cobalt, 0.06))},
							BorderWidth: 1, BorderColor: core.RGBA(cobaltChipLine, 0.65),
						}
					}, Children: []core.Node{
						illustration("empty-list-art", inboxAtRest, 162, 105),
						core.Text{ContentFunc: emptyMessage, Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)},
						core.Show{When: func() bool { return clearFilters }, Then: func(*core.Scope) core.Node {
							return ui.Button{Text: "清除全部筛选", TestID: "clear-all-filters", Variant: ui.ButtonOutline, OnPress: clear}
						}},
					}}
				}),
				Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinHeight: core.Pt(0)},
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
						item := entry.item
						if item.ID == "" {
							return core.View{}
						}
						allFilter := filter.Get() == itemFilterAll
						idText := core.Text{Content: "#" + item.ID, MaxLines: 1, Style: ui.TypeCaption.Merge(core.Style{FontFamily: Mono}), StyleFunc: ui.Colored(colors.Muted)}
						// 状态为 active 是这里最常见的默认态，逐行重复没有信息量；
						// 其它状态（doing/wait/closed…）仍保留徽标。
						meta := make([]core.Node, 0, 2)
						if strings.ToLower(strings.TrimSpace(item.Status)) != "active" {
							meta = append(meta, statusBadge(func() string { return item.Status }))
						}
						if updated := formatUpdatedAt(item.UpdatedAt); updated != "—" {
							meta = append(meta, core.Text{Content: updated, MaxLines: 1, Style: ui.TypeCaption.Merge(core.Style{FontFamily: Mono}), StyleFunc: ui.Colored(colors.Muted)})
						}
						// 禅道 ID 与标题同一行（ID 在左），避免标题下面多出一行；
						// 「全部」页保留类型标签并靠右对齐。
						title := core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 6, MinWidth: core.Pt(0)}, Children: []core.Node{
							idText,
							core.Text{Content: item.Title, MaxLines: 2, Style: ui.TypeLabel.Merge(core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)})},
						}}
						content := []core.Node{title}
						if len(meta) > 0 {
							content = append(content, core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Wrap: core.Wrap}, Children: meta})
						}
						children := []core.Node{core.View{Style: core.Style{Gap: 4, FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}, Children: content}}
						if allFilter {
							children = append(children, typePill(cx, item.Type))
						}
						return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), Cursor: core.CursorPointer}, Children: children}
					})
				},
			},
			workbenchPagination(cx, totalItems, loadPage, page, pageSize, data, useFullSet),
		},
	}
}

func workbenchPagination(cx *core.Scope, totalItems func() int, loadPage func(int, int), page, pageSize *core.Signal[int], data func() WorkbenchData, useFullSet func() bool) core.Node {
	colors := ui.ColorsOf(cx)
	// busy 区分两种加载：本地分页看全量集，服务器分页看当前页请求。
	busy := func() bool {
		if useFullSet() {
			return data().AllLoading
		}
		return data().PageLoading
	}
	changePage := func(next int) {
		if busy() {
			return
		}
		if loadPage != nil && !useFullSet() {
			loadPage(next, pageSize.Get())
			return
		}
		page.Set(next)
	}
	changeSize := func(size int) {
		if busy() {
			return
		}
		if loadPage != nil && !useFullSet() {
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
	accent := projectAccent(entry.name)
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
				return core.Style{Background: accent}
			}},
			core.Text{Content: entry.name, MaxLines: 1, Style: ui.TypeLabel.Merge(core.Style{FontWeight: ui.Semibold}), StyleFunc: ui.Colored(colors.Text)},
			core.View{Style: core.Style{Padding: core.Symmetric(1, 7), CornerRadius: 999, FlexShrink: 0}, StyleFunc: func() core.Style {
				return core.Style{Background: ui.Alpha(accent, 0.10)}
			}, Children: []core.Node{
				core.Text{ContentFunc: func() string { return fmt.Sprintf("%d 项", entry.count) }, Style: ui.TypeCaption, StyleFunc: func() core.Style {
					return core.Style{Color: accent}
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

// statusBadge 是行内状态胶囊：语义色由状态映射（进行中钴蓝、活跃 Bug
// 红、待处理琥珀、完结绿），文本保持禅道原词。
func statusBadge(status func() string) core.Node {
	return ui.Badge{
		TextFunc: status,
		VariantFunc: func() ui.BadgeVariant {
			switch strings.ToLower(strings.TrimSpace(status())) {
			case "doing":
				return ui.BadgeAccent
			case "active":
				return ui.BadgeDanger
			case "wait":
				return ui.BadgeWarn
			case "closed", "done", "completed", "cancelled", "resolved", "fixed":
				return ui.BadgeSuccess
			}
			return ui.BadgeNeutral
		},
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
				Gradients:   []core.Gradient{core.LinearGradient(180, core.RGBA(cloudSurface, 0), core.RGBA(cobalt, 0.04))},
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

// workbenchHeader 是账户型头部：kicker、账号名主标题、连接与刷新元信息，
// 右侧保留设置和唯一主操作「立即刷新」。
func workbenchHeader(cx *core.Scope, props WorkbenchProps, settingsOpen, notifyHistoryOpen, agentRunsOpen, cliFlowsOpen, logsOpen *core.Signal[bool], openMyDashboard func(), toaster *ui.Toaster) core.Node {
	colors := ui.ColorsOf(cx)
	account := func() string {
		value := strings.TrimSpace(props.data().Account)
		if value == "" {
			return "未登录"
		}
		return value
	}
	connection := func() string {
		if !props.data().Connected {
			return "未连接"
		}
		switch props.data().SyncMode {
		case "api":
			return "已连接 · API 同步"
		case "hybrid":
			return "已连接 · API + 网页"
		case "web":
			return "已连接 · 网页抓取"
		}
		return "已连接"
	}
	statusColor := func() core.Color {
		if props.data().Connected {
			return colors.Up()
		}
		return colors.Warn()
	}
	lastSuccess := func() string {
		value := props.data().LastSuccess
		if value.IsZero() {
			return "尚未刷新"
		}
		return "上次刷新 " + value.Local().Format("2006-01-02 15:04")
	}

	workspaceActions := []core.Node{}
	if !props.data().NeedsLogin {
		workspaceActions = append(workspaceActions, ui.Button{
			Text: "我的", TestID: "open-my", Variant: ui.ButtonOutline,
			Icon: lucide.LayoutDashboard, OnPress: openMyDashboard,
		})
	}
	if props.NotifyHistory != nil {
		workspaceActions = append(workspaceActions,
			ui.Button{
				Text: "报表", TestID: "open-report", Variant: ui.ButtonOutline,
				Icon: lucide.ChartLine, OnPress: func() {
					if props.OnOpenReport != nil {
						props.OnOpenReport()
					}
				},
			},
		)
	}
	activityActions := []core.Node{ui.Button{
		Text: "智能体", TestID: "open-agent-runs", Variant: ui.ButtonOutline,
		Icon: lucide.Bot, OnPress: func() { agentRunsOpen.Set(true) },
	}}
	if props.OnStartCLIFlow != nil {
		activityActions = append(activityActions, ui.Button{
			Text: "CLI 流程", TestID: "open-cli-flows", Variant: ui.ButtonOutline,
			Icon: lucide.Activity,
			TextFunc: func() string {
				pending := 0
				for _, flow := range props.data().CLIFlows {
					if flow.AwaitingApproval() {
						pending++
					}
				}
				if pending > 0 {
					return fmt.Sprintf("CLI 流程 · %d 待批", pending)
				}
				return "CLI 流程"
			},
			OnPress: func() { cliFlowsOpen.Set(true) },
		})
	}
	systemActions := []core.Node{}
	if props.NotifyHistory != nil {
		systemActions = append(systemActions, ui.Button{
			Text: "通知", TestID: "open-notify-history", Variant: ui.ButtonOutline,
			Icon: lucide.Bell, OnPress: func() { notifyHistoryOpen.Set(true) },
		})
	}
	if props.OnLoadLogs != nil {
		systemActions = append(systemActions, ui.Button{
			Text: "日志", TestID: "open-logs", Variant: ui.ButtonOutline,
			Icon: lucide.ScrollText, OnPress: func() { logsOpen.Set(true) },
		})
	}
	settings := ui.Button{
		Text: "设置", TestID: "open-settings", Variant: ui.ButtonOutline,
		Icon: lucide.Settings, OnPress: func() { settingsOpen.Set(true) },
	}
	// 立即刷新是本页唯一主操作：cloud-cobalt 的钴蓝实心按钮。
	refresh := ui.Button{
		Text: "立即刷新", TestID: "refresh", Size: ui.SizeLarge,
		Icon:      lucide.RefreshCw,
		Color:     ui.Fixed(core.RGB(cobalt)),
		TextStyle: core.Style{Color: core.RGB(0xFFFFFF)},
		Tint:      ui.Fixed(core.RGB(0xFFFFFF)),
		Busy:      func() bool { return props.data().Loading }, BusyLabel: "刷新中…",
		Disabled: func() bool { return props.data().Loading || props.data().NeedsLogin },
	}
	if props.OnRefresh != nil {
		refresh.OnPress = func() {
			showFeedback(toaster, ui.ToastInfo, "正在刷新", "后台读取最近变化和总数")
			props.OnRefresh()
		}
	}

	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 16, Wrap: core.Wrap},
		Children: []core.Node{
			core.Show{When: func() bool { return cx.Env().Window().Width >= 1050 && cx.Env().Window().Height >= 620 }, Then: func(*core.Scope) core.Node { return illustration("workbench-planner", dayPlanner, 117, 57) }},
			core.View{Style: core.Style{Gap: 5, FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}, Children: []core.Node{
				monoCap(cx, "禅道助手 · 工作台", colors.Accent),
				core.Text{
					ContentFunc: account, Role: core.RoleHeader,
					Style: ui.TypeHeading.Merge(core.Style{FontSize: 26, LineHeight: 32, LetterSpacingEm: -0.02}),
				},
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, Wrap: core.Wrap}, Children: []core.Node{
					core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
						core.View{Style: core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: ui.RadiusFull}, StyleFunc: func() core.Style { return core.Style{Background: statusColor()} }},
						core.Text{ContentFunc: connection, Style: ui.TypeCaption, StyleFunc: ui.Colored(statusColor)},
					}},
					core.Text{ContentFunc: lastSuccess, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
				}},
			}},
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Wrap: core.Wrap}, Children: []core.Node{
				workbenchToolGroup(cx, "工作区", workspaceActions),
				workbenchToolGroup(cx, "处理", activityActions),
				workbenchToolGroup(cx, "系统", append(systemActions, settings)),
				refresh,
			}},
		},
	}
}

func workbenchToolGroup(cx *core.Scope, label string, actions []core.Node) core.Node {
	if len(actions) == 0 {
		return core.View{}
	}
	colors := ui.ColorsOf(cx)
	return core.View{
		Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Wrap: core.Wrap, Padding: core.Symmetric(4, 6), BorderWidth: 1, CornerRadius: 10, FlexShrink: 1},
		StyleFunc: func() core.Style { return core.Style{Background: colors.Inset(), BorderColor: colors.Border()} },
		Children: []core.Node{
			core.Text{Content: label, Style: ui.TypeCaption.Merge(core.Style{FontWeight: ui.Semibold}), StyleFunc: ui.Colored(colors.Muted)},
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, Wrap: core.Wrap}, Children: actions},
		},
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

func workbenchSummary(cx *core.Scope, kpis func() kpiCounts) core.Node {
	colors := ui.ColorsOf(cx)
	group := func(nodes ...core.Node) core.Node {
		return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, Wrap: core.Wrap, MinWidth: core.Pt(0), FlexShrink: 1}, Children: nodes}
	}
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Wrap: core.Wrap, Gap: 12, Padding: core.Symmetric(10, 16)}, StyleFunc: func() core.Style {
		style := paperSurface(cx)
		// 统计条右侧铺一层淡淡的钴蓝斜光，和画布雾气同向。
		style.Gradients = []core.Gradient{core.LinearGradient(115, core.RGBA(cobalt, 0), core.RGBA(cobalt, 0.07))}
		return style
	}, Children: []core.Node{
		group(ui.Tooltip{Text: "当前指派给我的全部记录，包含已完结事项", Trigger: monoCap(cx, "指派记录", colors.Muted)},
			core.Text{TestID: "kpi-open-value", ContentFunc: func() string { k := kpis(); return strconv.Itoa(k.total) }, Style: ui.TypeHeading, StyleFunc: ui.Colored(colors.Accent)},
			anchorStat(cx, "指派任务", func() int { return kpis().tasks }, "kpi-tasks-value"),
			anchorStat(cx, "指派需求", func() int { return kpis().stories }, "kpi-stories-value"),
			anchorStat(cx, "指派 Bug", func() int { return kpis().bugs }, "kpi-bugs-value")),
		group(ui.Tooltip{Text: "相对上次刷新的变化；可用「仅看本轮变化」查看明细", Trigger: monoCap(cx, "本轮动态", colors.Muted)},
			anchorStat(cx, "新增", func() int { return kpis().added }, "kpi-new-value"),
			anchorStat(cx, "状态变化", func() int { return kpis().statusChanges }, "kpi-status-value")),
	}}
}

func anchorStat(cx *core.Scope, label string, value func() int, testID string) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignEnd, Gap: 5}, Children: []core.Node{
		core.Text{ContentFunc: func() string { return strconv.Itoa(value()) }, TestID: testID, Style: ui.TypeTitle.Merge(core.Style{FontSize: 15, LineHeight: 20})},
		core.Text{Content: label, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
	}}
}

// accentChip 是参考页导航图标的钴蓝软座：浅钴底、钴边、钴蓝线性图标，
// 夜色下换成半透明钴底保持对比，仅用于标签行，不承担操作。
func accentChip(cx *core.Scope, svg func() *core.SVG) core.Node {
	tint, line, ink := core.RGB(cobaltSoft), core.RGB(cobaltChipLine), core.RGB(cobaltDark)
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
// 对应 cloud-cobalt 的白卡材质：近处一条硬边，远处一层钴调柔雾。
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
	return ui.Shadow(0, 1, 2, 0, core.RGBA(cloudInk, 0.05))
}

// cardLift 是白卡的悬浮柔雾，用低饱和钴色代替灰黑，层次更干净。
func cardLift() core.BoxShadow {
	return ui.Shadow(0, 10, 28, -6, core.RGBA(cobalt, 0.10))
}

// dialogChrome 是 cloud-cobalt 的对话框壳：白底、细边、14px 圆角加一层
// 明确的深投影，设置弹窗和详情弹窗共用。
func dialogChrome(cx *core.Scope) core.Style {
	colors := ui.ColorsOf(cx)
	return core.Style{
		Background: colors.Surface(), BorderWidth: 1, BorderColor: core.RGB(champagneLine),
		CornerRadius: 14, BorderCurve: core.BorderCurveContinuous,
		// 阴影收薄：原来 0.22/72 的深阴影在边缘会糊成一条很重的黑边。
		Shadows: []core.BoxShadow{
			ui.Shadow(0, 2, 10, 0, core.RGBA(cloudInk, 0.06)),
			ui.Shadow(0, 20, 52, -10, core.RGBA(cloudInk, 0.13)),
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

// detailDialogChrome 是事项详情弹窗的尺寸与外壳：宽度按正文阅读放大到 760，
// 长内容在固定高度内滚动，窄窗口自动让位给弹窗边距。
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

func itemTypeLabel(itemType domain.ItemType) string {
	switch itemType {
	case domain.ItemBug:
		return "Bug"
	case domain.ItemStory:
		return "需求"
	}
	return "任务"
}
