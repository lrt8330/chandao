package ui

import (
	"fmt"
	"strconv"
	"testing"
	"time"

	"chandao/zentaotray/internal/domain"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// 按页模式下选中项目后只显示当前页里的几条，是这个用例要守住的回归点：
// 项目/搜索筛选必须覆盖全部未完成指派，而不是只看已加载的那一页。
func TestWorkbenchProjectFilterCoversAllPages(t *testing.T) {
	const (
		project = "智慧停车云平台"
		total   = 30 // 服务器 recTotal：含已完成记录
	)
	// 第 1 页 10 条里只有 6 条属于该项目，其余属于别的项目。
	pageItems := make([]domain.Item, 0, 10)
	for index := 0; index < 10; index++ {
		owner := project
		if index >= 6 {
			owner = "广告平台"
		}
		id := strconv.Itoa(2340 - index)
		pageItems = append(pageItems, domain.Item{ID: id, Type: domain.ItemStory, Title: "需求 " + id, Project: owner, Status: "active"})
	}
	// 全量未完成指派：该项目 18 条 + 别的项目 5 条。
	allItems := make([]domain.Item, 0, 23)
	for index := 0; index < 18; index++ {
		id := strconv.Itoa(2340 - index)
		allItems = append(allItems, domain.Item{ID: id, Type: domain.ItemStory, Title: "需求 " + id, Project: project, Status: "active"})
	}
	for index := 0; index < 5; index++ {
		id := strconv.Itoa(500 - index)
		allItems = append(allItems, domain.Item{ID: id, Type: domain.ItemBug, Title: "缺陷 " + id, Project: "广告平台", Status: "active"})
	}

	var data *core.Signal[WorkbenchData]
	var app *nsgotest.App
	var pageCalls, loadAllCalls int
	app = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		data = core.NewSignalFunc(cx, WorkbenchData{
			Connected: true,
			Totals:    map[domain.ItemType]int{domain.ItemStory: total},
			Total:     total,
		}, nil)
		return core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0)}, Children: []core.Node{
			Workbench(cx, WorkbenchProps{
				DataFunc: data.Get,
				OnLoadPage: func(kind domain.ItemType, page, size int, done func([]domain.Item, int, string)) {
					pageCalls++
					next := data.Get()
					next.Items = pageItems
					next.Page = page
					next.PageSize = size
					next.PageLoading = false
					next.Total = total
					data.Set(next)
					done(pageItems, total, "")
				},
				OnLoadAll: func() {
					loadAllCalls++
					next := data.Get()
					next.AllLoading = true
					data.Set(next)
					app.Post(func() {
						next := data.Get()
						next.AllLoading = false
						next.AllItems = allItems
						next.AllLoaded = true
						data.Set(next)
					})
				},
			}),
		}}
	}, workbenchTestOptions()...)
	app.Settle()

	// 默认视图仍是服务器分页：第 1 页只有该项目 6 条。
	app.Find("text:30 条记录")
	app.Find("id:project-group-" + project + " >> text:6 项")

	// 打开项目概览即按需拉全量，统计覆盖全部未完成指派。
	app.Press("id:open-projects")
	app.Settle()
	if loadAllCalls != 1 {
		t.Fatalf("full load calls = %d, want 1", loadAllCalls)
	}
	app.Find("id:local-projects >> text:任务 0 · 需求 18 · Bug 0")
	app.Find("text:全部未完成指派 23 条")

	app.Press("id:local-projects >> label:" + project)
	app.Settle()
	app.WaitForGone("id:project-overview", time.Second)

	// 选完项目：18 条（不是当前页的 6 条），并且翻页走本地、不再请求服务器。
	app.Find("text:18 条记录")
	app.Find("text:第 1–10 条 / 共 18 条")
	if pageCalls != 1 {
		t.Fatalf("server page calls = %d, want the filtered list to stay local", pageCalls)
	}
	app.Press("label:下一页")
	app.Settle()
	app.Find("text:第 11–18 条 / 共 18 条")
	if pageCalls != 1 {
		t.Fatalf("server page calls after paging = %d, want 1", pageCalls)
	}
	// 后台轮询带来的数据更新不该把本地页码弹回第一页。
	app.Post(func() {
		next := data.Get()
		next.LastSuccess = time.Now()
		data.Set(next)
	})
	app.Settle()
	app.Find("text:第 11–18 条 / 共 18 条")

	// 类型筛选也在全量集上本地完成：Bug 那 5 条属于别的项目，切到 Bug
	// 应当是空的，且不产生服务器请求。
	app.Press("id:filter-bug")
	app.Settle()
	app.Find("id:empty-state")
	app.Find("text:0 条记录")
	app.Press("id:filter-story")
	app.Settle()
	app.Find("text:18 条记录")
	app.Press("id:filter-all")
	app.Settle()
	app.Find("text:18 条记录") // 项目限制仍在，切回全部不会多出别的项目
	if pageCalls != 1 {
		t.Fatalf("server page calls after type tabs = %d, want local filtering only", pageCalls)
	}

	// 搜索同样覆盖全量：搜「广告平台」命中的 5 条 Bug 不在当前页里。
	app.Press("id:clear-project")
	app.Settle()
	app.Type("id:local-query", "广告平台")
	app.Press("id:local-search")
	app.Settle()
	app.Find("text:5 条记录")
	if loadAllCalls != 1 {
		t.Fatalf("full load calls after search = %d, want the loaded set to be reused", loadAllCalls)
	}
}

// 全量加载失败时不能卡在空列表：回退到按页筛选，并明确提示。
func TestWorkbenchProjectFilterFallsBackWhenFullLoadFails(t *testing.T) {
	items := []domain.Item{
		{ID: "1", Type: domain.ItemStory, Title: "需求 1", Project: "云平台", Status: "active"},
		{ID: "2", Type: domain.ItemStory, Title: "需求 2", Project: "云平台", Status: "active"},
	}
	var data *core.Signal[WorkbenchData]
	var app *nsgotest.App
	app = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		data = core.NewSignalFunc(cx, WorkbenchData{
			Connected: true,
			Totals:    map[domain.ItemType]int{domain.ItemStory: 2},
			Total:     2,
		}, nil)
		return core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0)}, Children: []core.Node{
			Workbench(cx, WorkbenchProps{
				DataFunc: data.Get,
				OnLoadPage: func(kind domain.ItemType, page, size int, done func([]domain.Item, int, string)) {
					next := data.Get()
					next.Items = items
					next.PageLoading = false
					data.Set(next)
					done(items, 2, "")
				},
				OnLoadAll: func() {
					next := data.Get()
					next.AllLoading = true
					data.Set(next)
					app.Post(func() {
						next := data.Get()
						next.AllLoading = false
						next.AllError = "网络连接异常或禅道暂时不可用，请稍后重试。"
						data.Set(next)
					})
				},
			}),
		}}
	}, workbenchTestOptions()...)
	app.Settle()

	app.Press("id:open-projects")
	app.Settle()
	app.Find("text:全部记录加载失败，暂按当前页统计")
	app.Press("id:local-projects >> label:云平台")
	app.Settle()

	app.Find("text:2 条记录")
	app.Find(`id:list-panel >> text:本机快照 · 仅指派给我 · 项目：云平台 · 全部记录加载失败，项目/搜索仅筛选当前页`)
	if !app.Exists("label:需求 1") || !app.Exists("label:需求 2") {
		t.Fatal("fallback should still filter the loaded page")
	}
}

func TestProjectOverviewRetriesFullLoadAfterFailure(t *testing.T) {
	var app *nsgotest.App
	var data *core.Signal[WorkbenchData]
	var calls int
	app = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		data = core.NewSignalFunc(cx, WorkbenchData{
			Connected: true,
			Totals:    map[domain.ItemType]int{domain.ItemTask: 1},
			Total:     1,
		}, nil)
		return Workbench(cx, WorkbenchProps{
			DataFunc: data.Get,
			OnLoadPage: func(_ domain.ItemType, _, _ int, done func([]domain.Item, int, string)) {
				done([]domain.Item{{ID: "1", Type: domain.ItemTask, Title: "本机任务", Project: "本机项目"}}, 1, "")
			},
			OnLoadAll: func() {
				calls++
				next := data.Get()
				next.AllLoading = false
				next.AllError = ""
				if calls == 1 {
					next.AllError = "模拟读取失败"
				} else {
					next.AllLoaded = true
					next.AllItems = []domain.Item{{ID: "2", Type: domain.ItemTask, Title: "完整列表任务", Project: "本机项目"}}
				}
				data.Set(next)
			},
		})
	}, workbenchTestOptions()...)
	app.Press("id:open-projects")
	app.Settle()
	app.Find("text:全部记录加载失败，暂按当前页统计")
	app.Press("id:retry-project-overview")
	app.Settle()
	app.Find("text:全部未完成指派 1 条")
	app.Find("id:local-projects >> text:任务 1 · 需求 0 · Bug 0")
	if calls != 2 {
		t.Fatalf("full-load attempts = %d, want 2", calls)
	}
}

func TestSearchFullLoadFailureCanBeRetried(t *testing.T) {
	var app *nsgotest.App
	var data *core.Signal[WorkbenchData]
	var calls int
	app = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		data = core.NewSignalFunc(cx, WorkbenchData{
			Connected: true,
			Totals:    map[domain.ItemType]int{domain.ItemTask: 1},
			Total:     1,
		}, nil)
		return Workbench(cx, WorkbenchProps{
			DataFunc: data.Get,
			OnLoadPage: func(_ domain.ItemType, _, _ int, done func([]domain.Item, int, string)) {
				done([]domain.Item{{ID: "1", Type: domain.ItemTask, Title: "匹配任务", Project: "项目"}}, 1, "")
			},
			OnLoadAll: func() {
				calls++
				next := data.Get()
				next.AllError = ""
				next.AllLoading = false
				if calls == 1 {
					next.AllError = "模拟读取失败"
				} else {
					next.AllLoaded = true
					next.AllItems = []domain.Item{{ID: "2", Type: domain.ItemTask, Title: "匹配任务", Project: "项目"}}
				}
				data.Set(next)
			},
		})
	}, workbenchTestOptions()...)
	app.Type("id:local-query", "匹配")
	app.Press("id:local-search")
	app.Settle()
	app.Find("id:retry-full-filter")
	app.Press("id:retry-full-filter")
	app.Settle()
	app.Find("text:1 条记录")
	if calls != 2 {
		t.Fatalf("full-load attempts = %d, want 2", calls)
	}
}

func TestEmptyFilteredListCanClearAllFilters(t *testing.T) {
	item := domain.Item{ID: "7", Type: domain.ItemTask, Title: "可见任务", Project: "示例项目", Status: "wait"}
	var app *nsgotest.App
	var data *core.Signal[WorkbenchData]
	app = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		data = core.NewSignalFunc(cx, WorkbenchData{
			Connected: true,
			Totals:    map[domain.ItemType]int{domain.ItemTask: 1},
			Total:     1,
		}, nil)
		return Workbench(cx, WorkbenchProps{
			DataFunc: data.Get,
			OnLoadPage: func(_ domain.ItemType, page, size int, done func([]domain.Item, int, string)) {
				next := data.Get()
				next.Items = []domain.Item{item}
				next.Page, next.PageSize = page, size
				next.PageLoading = false
				next.Total = 1
				data.Set(next)
				done([]domain.Item{item}, 1, "")
			},
			OnLoadAll: func() {
				next := data.Get()
				next.AllItems = []domain.Item{item}
				next.AllLoaded = true
				next.AllLoading = false
				data.Set(next)
			},
		})
	}, workbenchTestOptions()...)
	app.Settle()
	app.Type("id:local-query", "不存在的事项")
	app.Press("id:local-search")
	app.Settle()
	app.Find("id:empty-state")
	app.Press("id:clear-all-filters")
	app.Settle()
	app.Find("text:1 条记录")
	app.Find("label:可见任务")
}

func TestSortItemsForListOrdersByTypeThenNewestID(t *testing.T) {
	items := []domain.Item{
		{ID: "9", Type: domain.ItemTask},
		{ID: "10", Type: domain.ItemTask},
		{ID: "3", Type: domain.ItemBug},
		{ID: "7", Type: domain.ItemStory},
		{ID: "2", Type: domain.ItemBug},
	}
	SortItemsForList(items)
	want := []string{"bug:3", "bug:2", "story:7", "task:10", "task:9"}
	got := make([]string, len(items))
	for index, item := range items {
		got[index] = item.Key()
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
}
