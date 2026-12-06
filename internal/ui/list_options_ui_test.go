package ui

import (
	"slices"
	"sort"
	"testing"
	"time"

	"chandao/zentaotray/internal/domain"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// 列表行里带出优先级与截止日期：没有的不占位。
func TestListRowsShowPriorityAndDeadline(t *testing.T) {
	today := time.Now()
	yesterday := today.AddDate(0, 0, -1).Format(domain.DateLayout)
	items := []domain.Item{
		{ID: "108", Type: domain.ItemTask, Title: "已延期的任务", Project: "示例项目", Status: "doing", Pri: 1, Deadline: yesterday},
		{ID: "109", Type: domain.ItemBug, Title: "没填截止日期的 Bug", Project: "示例项目", Status: "active", Pri: 3},
		{ID: "110", Type: domain.ItemStory, Title: "没有优先级的需求", Project: "示例项目", Status: "active"},
	}
	app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{Connected: true, Items: items}})

	if got := len(app.Query("id:item-pri")); got != 2 {
		t.Fatalf("priority badges = %d, want 2 (P1 and P3)", got)
	}
	app.Find("id:item-list >> text:P1")
	app.Find("id:item-list >> text:P3")
	if app.Exists("id:item-list >> text:P2") {
		t.Fatal("a row without a matching priority badge shows one")
	}
	app.Find("id:item-list >> text:截止 " + shortDeadline(yesterday, today))
	if got := len(app.Query("id:item-deadline")); got != 1 {
		t.Fatalf("deadline captions = %d, want 1", got)
	}
}

// 「筛选」对话框：已延期、优先级（可多选）、截止日期三个条件与排序，点
// 「完成」生效，「恢复默认」清空；列表只留下符合条件的记录，标题卡的说明行
// 写出条件。
func TestListFiltersAndSortsThroughTheDialog(t *testing.T) {
	today := time.Now()
	yesterday := today.AddDate(0, 0, -1).Format(domain.DateLayout)
	inThreeDays := today.AddDate(0, 0, 3).Format(domain.DateLayout)
	overdue := domain.Item{ID: "108", Type: domain.ItemTask, Title: "已延期的任务", Project: "示例项目", Status: "doing", Pri: 1, Deadline: yesterday, UpdatedAt: today.AddDate(0, 0, -3).Format("2006-01-02") + " 09:00:00"}
	soon := domain.Item{ID: "107", Type: domain.ItemTask, Title: "快到期的任务", Project: "示例项目", Status: "doing", Pri: 2, Deadline: inThreeDays, UpdatedAt: today.AddDate(0, 0, -2).Format("2006-01-02") + " 09:00:00"}
	bug := domain.Item{ID: "312130", Type: domain.ItemBug, Title: "没填截止日期的 Bug", Project: "示例项目", Status: "active", Pri: 3, UpdatedAt: today.AddDate(0, 0, -1).Format("2006-01-02") + " 09:00:00"}
	story := domain.Item{ID: "9", Type: domain.ItemStory, Title: "没有优先级的需求", Project: "示例项目", Status: "active", UpdatedAt: today.Format("2006-01-02") + " 09:00:00"}
	items := []domain.Item{overdue, soon, bug, story}
	app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{Connected: true, Items: items}})

	order := func() []string { return listOrder(app, items) }
	// apply 打开对话框，点完给定的选项后点「完成」。
	apply := func(options ...string) {
		t.Helper()
		app.Press("id:list-filters")
		app.Settle()
		app.Find("id:list-options")
		app.Press("id:reset-list-options")
		app.Settle()
		for _, option := range options {
			app.Press("id:" + option)
			app.Settle()
		}
		app.Press("id:apply-list-options")
		app.Settle()
		app.WaitForGone("id:list-options", time.Second)
	}
	assertOrder := func(step string, want ...string) {
		t.Helper()
		if got := order(); !slices.Equal(got, want) {
			t.Fatalf("%s: order = %v, want %v", step, got, want)
		}
	}

	assertOrder("默认", "108", "107", "312130", "9")
	if app.Exists("id:list-sort-label") {
		t.Fatal("the default sort is spelled out on the filter chip")
	}

	apply("option-overdue")
	assertOrder("只看已延期", "108")
	app.Find("text:1 条记录")
	app.Find("text:筛选：已延期")

	apply("option-pri-2", "option-pri-3")
	assertOrder("P2 和 P3", "107", "312130")
	app.Find("text:筛选：P2 P3")

	apply("option-deadline-unset")
	assertOrder("没填截止日期", "312130", "9")

	// 只有排序、没有筛选：三类混排，最要紧的在前；胶囊上写出排序。
	apply("option-sort-priority")
	assertOrder("按优先级", "108", "107", "312130", "9")
	app.Find("id:list-sort-label")

	apply("option-sort-updated")
	assertOrder("按更新时间", "9", "312130", "107", "108")

	// 直接关掉对话框不生效：选了「已延期」后按 ESC，列表不变。
	app.Press("id:list-filters")
	app.Settle()
	app.Press("id:option-overdue")
	app.Settle()
	app.Key("escape")
	app.Settle()
	app.WaitForGone("id:list-options", time.Second)
	assertOrder("关掉对话框不生效", "9", "312130", "107", "108")

	apply()
	assertOrder("恢复默认", "108", "107", "312130", "9")
	if app.Exists("id:list-sort-label") {
		t.Fatal("the sort label stays after the options were reset")
	}
}

// 按页模式下，「筛选与排序」的条件要覆盖全部未完成指派：条件一出现就按需拉
// 全量集，在它上面筛、排、翻页，不再一页页请求服务器；条件清掉后回到服务器
// 分页。
func TestListFiltersLoadTheFullSet(t *testing.T) {
	today := time.Now()
	yesterday := today.AddDate(0, 0, -1).Format(domain.DateLayout)
	overdue := domain.Item{ID: "108", Type: domain.ItemTask, Title: "已延期的任务", Project: "示例项目", Status: "doing", Pri: 1, Deadline: yesterday}
	soon := domain.Item{ID: "107", Type: domain.ItemTask, Title: "快到期的任务", Project: "示例项目", Status: "doing", Pri: 2, Deadline: today.AddDate(0, 0, 3).Format(domain.DateLayout)}
	bug := domain.Item{ID: "312130", Type: domain.ItemBug, Title: "没填截止日期的 Bug", Project: "示例项目", Status: "active", Pri: 3}
	// 服务器第 1 页里没有那条已延期的：只看当前页会以为没有已延期的记录。
	pageItems := []domain.Item{soon, bug}
	allItems := []domain.Item{overdue, soon, bug}

	var data *core.Signal[WorkbenchData]
	var app *nsgotest.App
	pageCalls, loadAllCalls := 0, 0
	app = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		data = core.NewSignalFunc(cx, WorkbenchData{
			Connected: true,
			Totals:    map[domain.ItemType]int{domain.ItemTask: 2, domain.ItemBug: 1},
			Total:     3,
		}, nil)
		return core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0)}, Children: []core.Node{
			Workbench(cx, WorkbenchProps{
				DataFunc: data.Get,
				OnLoadPage: func(kind domain.ItemType, page, size int, done func([]domain.Item, int, string)) {
					pageCalls++
					next := data.Get()
					next.Items = pageItems
					next.Page, next.PageSize, next.PageLoading = page, size, false
					data.Set(next)
					done(pageItems, 3, "")
				},
				OnLoadAll: func() {
					loadAllCalls++
					next := data.Get()
					next.AllLoading = true
					data.Set(next)
					app.Post(func() {
						next := data.Get()
						next.AllLoading, next.AllLoaded, next.AllItems = false, true, allItems
						data.Set(next)
					})
				},
			}),
		}}
	}, workbenchTestOptions()...)
	app.Settle()
	if pageCalls != 1 || loadAllCalls != 0 {
		t.Fatalf("initial loads: page = %d, all = %d, want 1 / 0", pageCalls, loadAllCalls)
	}
	if app.Exists("text:" + overdue.Title) {
		t.Fatal("the overdue task is on the server page; the test data is wrong")
	}

	// 只看已延期：拉一次全量集，在它上面筛出第 1 页里没有的那条。
	app.Press("id:list-filters")
	app.Settle()
	app.Press("id:option-overdue")
	app.Settle()
	app.Press("id:apply-list-options")
	app.Settle()
	app.WaitForGone("id:list-options", time.Second)
	if loadAllCalls != 1 {
		t.Fatalf("full load calls = %d, want 1 once a filter is on", loadAllCalls)
	}
	app.Find("text:" + overdue.Title)
	if app.Exists("text:"+soon.Title) || app.Exists("text:"+bug.Title) {
		t.Fatal("records that are not overdue are still listed under the overdue filter")
	}
	app.Find("text:1 条记录")

	// 换条件、换排序都在全量集上做，不再拉、也不再请求服务器页。
	app.Press("id:list-filters")
	app.Settle()
	app.Press("id:reset-list-options")
	app.Settle()
	app.Press("id:option-sort-priority")
	app.Settle()
	app.Press("id:apply-list-options")
	app.Settle()
	app.WaitForGone("id:list-options", time.Second)
	if loadAllCalls != 1 || pageCalls != 1 {
		t.Fatalf("after changing the options: page = %d, all = %d, want 1 / 1", pageCalls, loadAllCalls)
	}
	if got := listOrder(app, allItems); !slices.Equal(got, []string{"108", "107", "312130"}) {
		t.Fatalf("priority order on the full set = %v, want [108 107 312130]", got)
	}

	// 条件清掉：回到服务器分页，重新取当前页。
	app.Press("id:list-filters")
	app.Settle()
	app.Press("id:reset-list-options")
	app.Settle()
	app.Press("id:apply-list-options")
	app.Settle()
	app.WaitForGone("id:list-options", time.Second)
	if pageCalls != 2 {
		t.Fatalf("server page calls after clearing the options = %d, want 2", pageCalls)
	}
	if app.Exists("text:" + overdue.Title) {
		t.Fatal("the list still shows the full set after the options were cleared")
	}
}

// listOrder 返回列表里这些记录在屏幕上的上下顺序（编号）。列表是带键的虚拟
// 列表：记录换位置时节点在树里的先后不跟着变（app.Texts() 看不出顺序），
// 所以按每一行在屏幕上的纵坐标排：从标题往上找到滚动区的直接子节点。
func listOrder(app *nsgotest.App, items []domain.Item) []string {
	type placed struct {
		id string
		y  float32
	}
	var shown []placed
	for _, item := range items {
		matches := app.Query("text:" + item.Title)
		if len(matches) == 0 {
			continue
		}
		row := matches[0]
		for row.Parent != nil && row.Parent.Kind != nsgotest.KindScroll {
			row = row.Parent
		}
		if row.Parent == nil {
			continue
		}
		shown = append(shown, placed{item.ID, float32(row.Frame.Origin.Y)})
	}
	sort.Slice(shown, func(i, j int) bool { return shown[i].y < shown[j].y })
	var ids []string
	for _, entry := range shown {
		ids = append(ids, entry.id)
	}
	return ids
}
