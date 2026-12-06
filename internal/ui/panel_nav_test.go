package ui

import (
	"path/filepath"
	"testing"
	"time"

	"chandao/zentaotray/internal/domain"
	"chandao/zentaotray/internal/infrastructure/agentflow"
	"chandao/zentaotray/internal/infrastructure/notifyhistory"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// 左侧导航栏是统一的路由：点「待我评审」「我的」「报表」时右侧内容区换成
// 对应的页面，指派列表收起，导航行的选中态跟着走；轮询带来的数据更新不
// 重建当前页；回到「全部指派」时列表回来。
func TestSidebarSwitchesRightPanel(t *testing.T) {
	store, err := notifyhistory.Open(filepath.Join(t.TempDir(), "notify.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()
	reviewLoads, summaryLoads := 0, 0
	snapshot := WorkbenchData{Connected: true, Items: testItems(), LastSuccess: time.Now()}
	var state *core.Signal[WorkbenchData]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		state = core.NewSignalFunc(cx, snapshot, nil)
		return Workbench(cx, WorkbenchProps{
			DataFunc:          state.Get,
			OnLoadReviewItems: func(done func([]domain.Item, string)) { reviewLoads++; done(nil, "") },
			OnLoadMyDashboard: func(done func(domain.MyDashboard, string)) {
				summaryLoads++
				done(domain.MyDashboard{Greeting: "早上好"}, "")
			},
			OnLoadMyListView:      func(domain.MyListView, func([]domain.Item, string)) {},
			NotifyHistory:          store,
		})
	}, workbenchTestOptions()...)

	app.Find("id:workbench-list")
	if !app.Find("id:nav-assigned").Props.Selected {
		t.Fatal("「全部指派」is not marked selected at start")
	}

	app.Press("id:nav-review")
	app.Settle()
	app.Find("id:review-panel")
	if app.Exists("id:workbench-list") {
		t.Fatal("the assigned list is still shown under the review page")
	}
	if !app.Find("id:nav-review").Props.Selected || app.Find("id:nav-assigned").Props.Selected {
		t.Fatal("selection did not follow the page: review should be selected, assigned not")
	}
	if reviewLoads != 1 {
		t.Fatalf("review list loads = %d, want 1", reviewLoads)
	}
	// 轮询更新数据：当前页不该被重建，待我评审列表不会被重读。
	app.Post(func() {
		next := snapshot
		next.LastSuccess = time.Now().Add(time.Second)
		state.Set(next)
	})
	app.Settle()
	app.Find("id:review-panel")
	if reviewLoads != 1 {
		t.Fatalf("review list was reloaded by a data update: %d loads", reviewLoads)
	}

	app.Press("id:nav-my")
	app.Settle()
	app.Find("id:my-dashboard")
	if app.Exists("id:review-panel") {
		t.Fatal("the review page is still shown under the my page")
	}
	if summaryLoads != 1 || !app.Find("id:nav-my").Props.Selected {
		t.Fatalf("summary loads = %d, my selected = %v", summaryLoads, app.Find("id:nav-my").Props.Selected)
	}

	app.Press("id:nav-report")
	app.Settle()
	app.Find("id:report")
	app.Find("id:report-reload")
	if app.Exists("id:my-dashboard") {
		t.Fatal("the my page is still shown under the report page")
	}
	if app.Exists("id:close-report") {
		t.Fatal("the report page has a close button: pages are left through the sidebar")
	}

	// 「本轮变化」「其它」、项目行也是指派列表的不同范围：从别的页按它们，
	// 回到列表。
	app.Press("id:nav-changes")
	app.Settle()
	app.Find("id:workbench-list")
	if !app.Find("id:nav-changes").Props.Selected {
		t.Fatal("「本轮变化」did not become selected")
	}
	app.Press("id:nav-report")
	app.Settle()
	app.Find("id:report")
	app.Press("id:nav-assigned")
	app.Settle()
	app.Find("id:workbench-list")
	if app.Exists("id:report") || !app.Find("id:nav-assigned").Props.Selected {
		t.Fatal("returning to 「全部指派」did not bring the list back")
	}
}

// 切到别的页再回来，指派列表的选中还在，详情照旧显示。
func TestSidebarKeepsListSelectionAcrossPages(t *testing.T) {
	store, err := notifyhistory.Open(filepath.Join(t.TempDir(), "notify.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()
	props := WorkbenchProps{Data: WorkbenchData{Connected: true, Items: testItems()}, NotifyHistory: store}
	app := startWorkbench(t, props)

	app.Press("id:item-list >> text:登录后白屏")
	app.Settle()
	assertDetailBesideList(t, app)
	app.Find("id:detail-pane")

	app.Press("id:nav-report")
	app.Settle()
	app.Find("id:report")
	app.Press("id:nav-assigned")
	app.Settle()
	if app.Exists("id:detail-pane") == false {
		t.Fatal("the selected item was dropped when the list page came back")
	}
	if got := app.Find("id:detail-title").Text; got != "登录后白屏" {
		t.Fatalf("detail title after returning = %q", got)
	}
}

// 消息弹窗、智能体运行记录按编号定位事项时只改 SelectedKey：人停在别的页
// 上也要回到指派列表，详情才看得见。
func TestSelectingAnItemReturnsToTheListPage(t *testing.T) {
	store, err := notifyhistory.Open(filepath.Join(t.TempDir(), "notify.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()
	var selectedKey *core.Signal[string]
	props := WorkbenchProps{Data: WorkbenchData{Connected: true, Items: testItems()}, NotifyHistory: store}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		selectedKey = core.NewSignal(cx, "")
		props.SelectedKey = selectedKey
		return Workbench(cx, props)
	}, workbenchTestOptions()...)

	app.Press("id:nav-report")
	app.Settle()
	app.Find("id:report")
	app.Post(func() { selectedKey.Set("task:1") })
	app.Settle()
	app.Find("id:workbench-list")
	if app.Exists("id:report") {
		t.Fatal("the report page is still shown after an item was selected")
	}
	if got := app.Find("id:detail-title").Text; got != "修复登录页" {
		t.Fatalf("detail title = %q", got)
	}
}

// 「处理」「系统」两组里的四页——智能体、处理流程、通知、日志——同样在右侧
// 内容区里切换：选中态跟着走，没有关闭按钮；轮询带来的数据更新不重建当前
// 页；回「全部指派」时列表回来。
func TestSidebarSwitchesToolPages(t *testing.T) {
	store, err := notifyhistory.Open(filepath.Join(t.TempDir(), "notify.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()
	logLoads := 0
	snapshot := WorkbenchData{
		Connected: true, Items: testItems(), LastSuccess: time.Now(),
		Flows: []agentflow.Record{{ID: "20261206-100000", ItemKey: "bug:2339", ItemType: "bug", ItemID: "2339", Title: "登录白屏", Project: "p", Stage: agentflow.StagePlanReview, UpdatedAt: time.Now()}},
	}
	var state *core.Signal[WorkbenchData]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		state = core.NewSignalFunc(cx, snapshot, nil)
		return Workbench(cx, WorkbenchProps{
			DataFunc:      state.Get,
			Flow:          FlowHandlers{Start: func(domain.Item, func(string)) {}},
			OnLoadLogs:    func(func([]LogEntryView, string)) { logLoads++ },
			NotifyHistory: store,
		})
	}, workbenchTestOptions()...)

	pages := []struct{ nav, page string }{
		{"nav-agents", "agent-runs"},
		{"nav-flows", "flows"},
		{"nav-notify", "notify-history"},
		{"nav-logs", "logs"},
	}
	for _, p := range pages {
		app.Press("id:" + p.nav)
		app.Settle()
		app.Find("id:" + p.page)
		if !app.Find("id:"+p.nav).Props.Selected || app.Find("id:nav-assigned").Props.Selected {
			t.Fatalf("selection did not follow the page: %s should be selected, assigned not", p.nav)
		}
		if app.Exists("id:workbench-list") {
			t.Fatalf("the assigned list is still shown under %s", p.nav)
		}
	}
	// 换页后只有当前这一页留着。
	for _, p := range pages[:3] {
		if app.Exists("id:" + p.page) {
			t.Fatalf("%s is still shown under the logs page", p.page)
		}
	}
	if logLoads != 1 {
		t.Fatalf("log loads after entering the page = %d, want 1", logLoads)
	}

	// 轮询更新数据：当前页不该被重建，日志不会被重读。
	app.Post(func() {
		next := snapshot
		next.LastSuccess = time.Now().Add(time.Second)
		state.Set(next)
	})
	app.Settle()
	app.Find("id:logs")
	if logLoads != 1 {
		t.Fatalf("logs were reloaded by a data update: %d loads", logLoads)
	}

	// 离开再进来才重读。
	app.Press("id:nav-agents")
	app.Settle()
	app.Find("id:agent-runs")
	app.Press("id:nav-logs")
	app.Settle()
	app.Find("id:logs")
	if logLoads != 2 {
		t.Fatalf("log loads after re-entering = %d, want 2", logLoads)
	}

	app.Press("id:nav-assigned")
	app.Settle()
	app.Find("id:workbench-list")
	for _, p := range pages {
		if app.Exists("id:" + p.page) {
			t.Fatalf("%s is still shown after returning to the list", p.page)
		}
	}
}
