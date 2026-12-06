package ui

import (
	"fmt"
	"testing"

	"chandao/zentaotray/internal/domain"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
)

func TestMyDashboardWindowTablesAndTabs(t *testing.T) {
	summary := domain.MyDashboard{
		Greeting: "示例用户，中午好！", Date: "2026年11月30日",
		TaskCount: 1, BugCount: 1, StoryCount: 1, Overdue: 1, OverdueKnown: true,
		Projects: []domain.DashboardProject{{Name: "示例项目", Owner: "负责人", Status: "进行中", People: "16", Consumed: "0h", RemainingStory: 1}},
	}
	loadItems := func(view domain.MyListView, done func([]domain.Item, string)) {
		items := map[domain.ItemType][]domain.Item{
			domain.ItemTask:  {{ID: "1", Type: domain.ItemTask, Title: "示例任务", Project: "示例项目", Status: "doing"}},
			domain.ItemStory: {{ID: "2", Type: domain.ItemStory, Title: "示例需求", Project: "示例项目", Status: "active"}},
			domain.ItemBug:   {{ID: "3", Type: domain.ItemBug, Title: "示例缺陷", Project: "示例项目", Status: "active"}},
		}
		done(items[view.Kind], "")
	}
	loadDetail := func(item domain.Item, done func(domain.ItemDetail, string)) {
		done(domain.ItemDetail{Main: "浏览器同款详细描述", Side: "所属产品 示例项目"}, "")
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return myDashboardBody(cx, func(done func(domain.MyDashboard, string)) { done(summary, "") }, myListViews{Load: loadItems}, loadDetail, nil, nil, nil, nil)
	}, workbenchTestOptions()...)

	app.Find("id:my-dashboard")
	app.Find("text:示例用户，中午好！")
	if got := app.Find("id:my-task-count-value").Text; got != "1" {
		t.Fatalf("task count = %q", got)
	}
	app.Find("id:my-dashboard-table")
	app.Find("text:示例任务")

	app.Press("id:my-tab-story")
	app.Settle()
	app.Find("text:示例需求")
	app.Press("id:my-tab-bug")
	app.Settle()
	app.Find("text:示例缺陷")
	app.Press("id:my-tab-projects")
	app.Settle()
	app.Find("text:示例项目")
	app.Find("text:进行中")

	app.Find("id:dashboard-planner")
	app.Resize(420, 760)
	if app.Exists("id:dashboard-planner") {
		t.Fatal("narrow dashboard still shows the header illustration")
	}
	task := app.Find("id:my-task-count").Bounds()
	bug := app.Find("id:my-bug-count").Bounds()
	if bug.Origin.Y < task.Origin.Y+task.Size.Height || bug.Origin.X != task.Origin.X {
		t.Fatalf("narrow dashboard should put the bug tile below tasks: task=%v bug=%v", task, bug)
	}
}

// 「已延期」数不出来时显示「—」，不拿 0 冒充；数得出来时显示数量，真是 0
// 才显示 0。
func TestMyDashboardOverdueTile(t *testing.T) {
	var summary *core.Signal[*domain.MyDashboard]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		summary = core.NewSignal(cx, &domain.MyDashboard{})
		return myDashboardWindowSummary(cx, func() domain.MyDashboard { return *summary.Get() }, false, "", func(myDashboardTab) {}, nil)
	}, workbenchTestOptions()...)
	if got := app.Find("id:my-overdue-value").Text; got != "—" {
		t.Fatalf("unknown overdue = %q, want —", got)
	}
	app.Post(func() { summary.Set(&domain.MyDashboard{Overdue: 3, OverdueKnown: true}) })
	app.Settle()
	if got := app.Find("id:my-overdue-value").Text; got != "3" {
		t.Fatalf("overdue = %q, want 3", got)
	}
	app.Post(func() { summary.Set(&domain.MyDashboard{OverdueKnown: true}) })
	app.Settle()
	if got := app.Find("id:my-overdue-value").Text; got != "0" {
		t.Fatalf("zero overdue = %q, want 0", got)
	}
}

func TestMyDashboardIgnoresOlderResponses(t *testing.T) {
	var summaryDone func(domain.MyDashboard, string)
	var requests []func([]domain.Item, string)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return myDashboardBody(cx, func(done func(domain.MyDashboard, string)) {
			summaryDone = done
		}, myListViews{Load: func(_ domain.MyListView, done func([]domain.Item, string)) {
			requests = append(requests, done)
		}}, nil, nil, nil, nil, nil)
	}, workbenchTestOptions()...)
	app.Press("id:my-tab-task")
	app.Press("id:my-tab-bug")
	app.Press("id:my-tab-task")
	app.Post(func() { summaryDone(domain.MyDashboard{BugCount: 1}, "") })
	app.Settle()
	if len(requests) != 3 {
		t.Fatalf("late summary changed the selected tab: got %d list requests, want 3", len(requests))
	}
	app.Post(func() {
		requests[2]([]domain.Item{{ID: "3", Title: "当前任务"}}, "")
		requests[1](nil, "旧错误")
		requests[0]([]domain.Item{{ID: "1", Title: "旧任务"}}, "")
	})
	app.Settle()
	app.Find("text:当前任务")
	if app.Exists("text:旧任务") || app.Exists("id:my-table-error") {
		t.Fatal("an older response replaced the active list")
	}
}

func TestMyDashboardRetriesAndPagesLocally(t *testing.T) {
	var summaryCalls, listCalls int
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return myDashboardBody(cx, func(done func(domain.MyDashboard, string)) {
			summaryCalls++
			if summaryCalls == 1 {
				done(domain.MyDashboard{}, "概览读取超时")
				return
			}
			done(domain.MyDashboard{TaskCount: 21}, "")
		}, myListViews{Load: func(view domain.MyListView, done func([]domain.Item, string)) {
			listCalls++
			if listCalls == 1 {
				done(nil, "列表读取超时")
				return
			}
			if view.Kind == domain.ItemBug {
				done(nil, "")
				return
			}
			var items []domain.Item
			for i := 1; i <= 21; i++ {
				items = append(items, domain.Item{ID: fmt.Sprint(i), Type: view.Kind, Title: fmt.Sprintf("任务 %d", i)})
			}
			done(items, "")
		}}, nil, nil, nil, nil, nil)
	}, workbenchTestOptions()...)
	app.Find("id:my-summary-error")
	// 概览读不到：数量卡不显示空数据，但列表照常读——整页不能只剩一条错误。
	if app.Exists("id:my-task-count-value") {
		t.Fatal("failed summary displayed empty counts")
	}
	app.Find("id:my-table-error")
	if listCalls != 1 {
		t.Fatalf("list reads after a failed summary = %d, want the default tab loaded once", listCalls)
	}
	app.Press("id:my-summary-retry")
	app.Settle()
	// 概览回来后不重读列表，页签也不动。
	if listCalls != 1 || app.Exists("id:my-summary-error") {
		t.Fatalf("summary retry reloaded the page: lists=%d", listCalls)
	}
	app.Find("id:my-table-error")
	app.Press("id:my-table-retry")
	app.Find("text:第 1–20 条 / 共 21 条")
	app.Press("label:下一页")
	app.Find("text:第 21–21 条 / 共 21 条")
	app.Find("text:任务 21")
	if listCalls != 2 || summaryCalls != 2 {
		t.Fatalf("unexpected reads after paging: lists=%d summaries=%d", listCalls, summaryCalls)
	}
	app.Press("id:my-tab-bug")
	app.Find("text:暂无记录")
	if app.Exists("id:my-pagination") {
		t.Fatal("empty category still shows pagination")
	}
	app.Press("id:my-tab-task")
	app.Find("text:第 1–20 条 / 共 21 条")
}

func TestMyDashboardDetailDialogShowsZentaoContent(t *testing.T) {
	item := domain.Item{ID: "2", Type: domain.ItemStory, Title: "示例需求", Project: "示例项目", Status: "active"}
	var open *core.Signal[bool]
	var exported, dispatched int
	exportItem := func(domain.Item, func(domain.ItemDetail, string)) { exported++ }
	dispatchItem := func(domain.Item) { dispatched++ }
	loadImage := func(string, func([]byte, string)) {}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		open = core.NewSignal(cx, false)
		return myDashboardDetailDialog(cx,
			func() domain.Item { return item }, open.Get, func() { open.Set(false) },
			func() domain.ItemDetail {
				return domain.ItemDetail{Main: "浏览器同款详细描述", Side: "所属产品 示例项目", Images: []string{"http://zentao.example/biz/file-read-1.png"}}
			},
			func() bool { return false }, func() string { return "" }, exportItem, dispatchItem, nil, ui.NewToaster(cx), loadImage)
	}, workbenchTestOptions()...)
	app.Post(func() { open.Set(true) })
	app.Settle()
	app.Find("id:my-item-detail")
	if got := app.Find("id:my-item-detail").Frame.Size.Width; got != 760 {
		t.Fatalf("my detail dialog width = %v, want 760", got)
	}
	app.Find("text:浏览器同款详细描述")
	app.Find("text:所属产品 示例项目")
	app.Find("id:detail-image-0")
	app.Find("text:http://zentao.example/biz/file-read-1.png")
	app.Press("id:my-item-export")
	app.Press("id:my-item-dispatch")
	if exported != 1 || dispatched != 1 {
		t.Fatalf("export/dispatch calls = %d/%d, want 1/1", exported, dispatched)
	}
	app.Press("id:close-my-item-detail")
}
