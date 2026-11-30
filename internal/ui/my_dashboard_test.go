package ui

import (
	"testing"

	"chandao/zentaotray/internal/domain"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMyDashboardWindowTablesAndTabs(t *testing.T) {
	summary := domain.MyDashboard{
		Greeting: "示例用户，中午好！", Date: "2026年11月30日",
		TaskCount: 1, BugCount: 1, StoryCount: 1, Overdue: "已延期 1",
		Projects: []domain.DashboardProject{{Name: "示例项目", Owner: "负责人", Status: "进行中", People: "16", Consumed: "0h", RemainingStory: 1}},
	}
	loadPage := func(kind domain.ItemType, page, pageSize int, done func([]domain.Item, int, string)) {
		items := map[domain.ItemType][]domain.Item{
			domain.ItemTask:  {{ID: "1", Type: domain.ItemTask, Title: "示例任务", Project: "示例项目", Status: "doing"}},
			domain.ItemStory: {{ID: "2", Type: domain.ItemStory, Title: "示例需求", Project: "示例项目", Status: "active"}},
			domain.ItemBug:   {{ID: "3", Type: domain.ItemBug, Title: "示例缺陷", Project: "示例项目", Status: "active"}},
		}
		done(items[kind], 1, "")
	}
	loadDetail := func(item domain.Item, done func(domain.ItemDetail, string)) {
		done(domain.ItemDetail{Main: "浏览器同款详细描述", Side: "所属产品 示例项目"}, "")
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return myDashboardWindowBody(cx, func(done func(domain.MyDashboard, string)) { done(summary, "") }, loadPage, loadDetail, nil)
	}, workbenchTestOptions()...)

	app.Find("id:my-dashboard-window")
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
}

func TestMyDashboardDetailDialogShowsZentaoContent(t *testing.T) {
	item := domain.Item{ID: "2", Type: domain.ItemStory, Title: "示例需求", Project: "示例项目", Status: "active"}
	var open *core.Signal[bool]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		open = core.NewSignal(cx, false)
		return myDashboardDetailDialog(cx,
			func() domain.Item { return item }, open,
			func() domain.ItemDetail {
				return domain.ItemDetail{Main: "浏览器同款详细描述", Side: "所属产品 示例项目"}
			},
			func() bool { return false }, func() string { return "" }, nil)
	}, workbenchTestOptions()...)
	app.Post(func() { open.Set(true) })
	app.Settle()
	app.Find("id:my-item-detail")
	app.Find("text:浏览器同款详细描述")
	app.Find("text:所属产品 示例项目")
	app.Press("id:close-my-item-detail")
}
