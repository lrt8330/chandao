package ui

import (
	"testing"

	"chandao/zentaotray/internal/domain"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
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
		return myDashboardWindowBody(cx, func(done func(domain.MyDashboard, string)) { done(summary, "") }, loadPage, loadDetail, nil, nil, nil, nil)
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

func TestMyDashboardDetailDialogShowsZentaoContent(t *testing.T) {
	item := domain.Item{ID: "2", Type: domain.ItemStory, Title: "示例需求", Project: "示例项目", Status: "active"}
	var open *core.Signal[bool]
	var exported, dispatched int
	exportItem := func(domain.Item, func(domain.ItemDetail, string)) { exported++ }
	dispatch := func(domain.Item, func(string)) { dispatched++ }
	loadImage := func(string, func([]byte, string)) {}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		open = core.NewSignal(cx, false)
		return myDashboardDetailDialog(cx,
			func() domain.Item { return item }, open,
			func() domain.ItemDetail {
				return domain.ItemDetail{Main: "浏览器同款详细描述", Side: "所属产品 示例项目", Images: []string{"http://zentao.example/biz/file-read-1.png"}}
			},
			func() bool { return false }, func() string { return "" }, exportItem, dispatch, nil, ui.NewToaster(cx), loadImage)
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
