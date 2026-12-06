package ui

import (
	"testing"
	"time"

	"chandao/zentaotray/internal/domain"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// createdBugActive / createdBugResolved 是「我创建的 Bug」页签的两行样例：
// 一条激活、一条已解决。
var (
	createdBugActive   = domain.Item{ID: "312130", Type: domain.ItemBug, Title: "登录偶发白屏", Project: "企业管理系统", Status: "active"}
	createdBugResolved = domain.Item{ID: "312129", Type: domain.ItemBug, Title: "导出少一列", Project: "企业管理系统", Status: "resolved"}
)

// createdBugView 是「我创建的 Bug」页签读的地盘列表。
var createdBugView = domain.MyListView{Source: domain.MyListContribute, Kind: domain.ItemBug, BrowseType: "openedBy"}

// startMyDashboard 以指定的列表读取回调启动「我的」页；views 是详情里的禅道
// 操作与备注。
func startMyDashboard(t *testing.T, load func(domain.MyListView, func([]domain.Item, string)), loadDetail func(domain.Item, func(domain.ItemDetail, string)), views myListViews) *nsgotest.App {
	t.Helper()
	views.Load = load
	summary := func(done func(domain.MyDashboard, string)) { done(domain.MyDashboard{TaskCount: 1}, "") }
	return nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return myDashboardBody(cx, summary, views, loadDetail, nil, nil, nil, nil)
	}, workbenchTestOptions()...)
}

// 页签下的「范围」随对象类型变化：换范围就换一张列表读，页签落到该范围所在的
// 页签上；换页签时范围回到默认值；「项目」页签没有范围。
func TestMyDashboardScopesSwitchLists(t *testing.T) {
	var loaded []domain.MyListView
	load := func(view domain.MyListView, done func([]domain.Item, string)) {
		loaded = append(loaded, view)
		done([]domain.Item{{ID: view.BrowseType, Type: view.Kind, Title: "列表 " + view.Key()}}, "")
	}
	app := startMyDashboard(t, load, nil, myListViews{})
	// 概览默认落在任务页签：读的是「指派给我」。
	app.Find("id:my-scopes")
	app.Find("id:my-scope-assignedTo")
	app.Find("id:my-scope-openedBy")
	if app.Exists("id:my-scope-unconfirmed") {
		t.Fatal("tasks offer the bug-only unconfirmed scope")
	}
	if len(loaded) != 1 || loaded[0].Key() != "work/task/assignedTo" {
		t.Fatalf("loaded = %v, want the assigned tasks", loaded)
	}

	app.Press("id:my-scope-openedBy")
	app.Settle()
	app.Find("text:列表 contribute/task/openedBy")
	if len(loaded) != 2 || loaded[1].Key() != "contribute/task/openedBy" {
		t.Fatalf("loaded = %v, want the created tasks", loaded)
	}
	// 任务页签仍选着，范围换成「我创建的」。
	if !app.Find("id:my-tab-task").Props.Selected || !app.Find("id:my-scope-openedBy").Props.Selected {
		t.Fatal("switching scope moved the tab selection or left the old scope selected")
	}

	// 换页签：范围回到「指派给我」。
	app.Press("id:my-tab-bug")
	app.Settle()
	if len(loaded) != 3 || loaded[2].Key() != "work/bug/assignedTo" || !app.Find("id:my-scope-assignedTo").Props.Selected {
		t.Fatalf("after switching tab loaded = %v", loaded)
	}

	// 「需要我确认」：禅道没有这种浏览方式，读的是待处理的 Bug，再筛未确认的。
	app.Press("id:my-scope-unconfirmed")
	app.Settle()
	if len(loaded) != 4 || loaded[3].Key() != "work/bug/assignedTo?unconfirmed" {
		t.Fatalf("loaded = %v, want the unconfirmed bugs", loaded)
	}

	// Bug 的「我创建的」有自己的页签：选这个范围时页签跟着过去；反过来点这个
	// 页签，范围落在「我创建的」上。
	app.Press("id:my-scope-openedBy")
	app.Settle()
	if !app.Find("id:my-tab-created-bug").Props.Selected || len(loaded) != 5 || loaded[4] != createdBugView {
		t.Fatalf("the opened scope did not land on the created-bug tab: %v", loaded)
	}
	app.Press("id:my-tab-bug")
	app.Settle()
	if !app.Find("id:my-scope-assignedTo").Props.Selected {
		t.Fatal("the bug tab did not reset the scope")
	}
	app.Press("id:my-tab-created-bug")
	app.Settle()
	if !app.Find("id:my-scope-openedBy").Props.Selected {
		t.Fatal("the created-bug tab did not select the opened scope")
	}

	app.Press("id:my-tab-projects")
	app.Settle()
	if app.Exists("id:my-scopes") {
		t.Fatal("the projects tab shows list scopes")
	}
}

// 「我创建的 Bug」页签：列表来自禅道「贡献 → Bug」，不经过「我的」那三类的
// 读取；没配读取回调时不出这一页签。
func TestMyDashboardCreatedBugTabListsOpenedBugs(t *testing.T) {
	var loaded []domain.MyListView
	load := func(view domain.MyListView, done func([]domain.Item, string)) {
		loaded = append(loaded, view)
		if view == createdBugView {
			done([]domain.Item{createdBugActive, createdBugResolved}, "")
			return
		}
		done([]domain.Item{{ID: "1", Type: view.Kind, Title: "分给我的事项"}}, "")
	}
	app := startMyDashboard(t, load, nil, myListViews{})
	// 概览默认落在任务页签：那是「我的」列表。
	app.Find("id:my-tab-created-bug")
	if len(loaded) != 1 || loaded[0].Key() != "work/task/assignedTo" {
		t.Fatalf("loads before switching = %v", loaded)
	}
	app.Press("id:my-tab-created-bug")
	app.Settle()
	app.Find("text:登录偶发白屏")
	app.Find("text:导出少一列")
	app.Find("text:共 2 条记录")
	if len(loaded) != 2 || loaded[1] != createdBugView {
		t.Fatalf("loads after switching = %v, want the created bugs", loaded)
	}

	without := startMyDashboard(t, nil, nil, myListViews{})
	if without.Exists("id:my-tab-created-bug") {
		t.Fatal("the created-bug tab is offered without a loader")
	}
}

// 「我创建的 Bug」的详情带禅道操作与备注：操作页链接与提交走主工作台同一套
// 回调；操作成功后列表重读，选中的那条换成最新状态，操作按钮跟着变——解决
// 之后「解决」没有了，「激活」出现，详情不用关掉重开。
func TestMyDashboardCreatedBugDetailRunsZentaoActions(t *testing.T) {
	var loads, formLoads, runs int
	var gotAction, gotFormPath, runPath string
	var runFields map[string][]string
	var runDone func(string)
	// resolvedOnServer 模拟禅道那边的状态：操作成功后详情页操作栏里的链接
	// 跟着变，「解决」没有了。
	var resolvedOnServer bool
	views := myListViews{
		Load: func(view domain.MyListView, done func([]domain.Item, string)) {
			if view != createdBugView {
				done(nil, "")
				return
			}
			loads++
			if loads > 1 {
				// 解决成功后重读：禅道已经把这条标成已解决。
				done([]domain.Item{createdBugResolved, {ID: createdBugActive.ID, Type: domain.ItemBug,
					Title: createdBugActive.Title, Project: createdBugActive.Project, Status: "resolved"}}, "")
				return
			}
			done([]domain.Item{createdBugActive, createdBugResolved}, "")
		},
		LoadActionForm: func(_ domain.Item, action, pagePath string, done func(domain.ActionForm, string)) {
			formLoads++
			gotAction, gotFormPath = action, pagePath
			done(domain.ActionForm{Action: action, Fields: []domain.ActionField{
				{Name: "resolution", Label: "解决方案", Kind: domain.ActionFieldSelect, Value: "fixed", Required: true,
					Options: []domain.ActionOption{{Value: "fixed", Label: "已解决"}, {Value: "notrepro", Label: "无法重现"}}},
			}}, "")
		},
		RunAction: func(_ domain.Item, action string, fields map[string][]string, pagePath string, _ string, done func(string)) {
			runs++
			gotAction, runPath, runFields = action, pagePath, fields
			resolvedOnServer = true
			runDone = done
		},
		AddComment: func(domain.Item, string, []core.File, func(string)) {},
	}
	loadDetail := func(item domain.Item, done func(domain.ItemDetail, string)) {
		links := map[string]string{"resolve": "bug-resolve-" + item.ID + ".html"}
		if resolvedOnServer {
			links = map[string]string{"activate": "bug-activate-" + item.ID + ".html"}
		}
		done(domain.ItemDetail{Main: "重现步骤", ActionLinks: links}, "")
	}
	app := startMyDashboard(t, views.Load, loadDetail, views)
	app.Press("id:my-tab-created-bug")
	app.Settle()
	app.Press("id:my-dashboard-table >> text:登录偶发白屏")
	app.Settle()
	app.Find("id:item-detail")
	if app.Exists("id:my-item-detail") {
		t.Fatal("a bug opened from the created-bug tab showed the read-only detail")
	}
	app.Find("id:detail-main")
	for _, id := range []string{"assignTo", "resolve", "edit"} {
		app.Find("id:item-action-" + id)
	}
	app.Find("id:add-item-comment")

	app.Press("id:item-action-resolve")
	app.Settle()
	if formLoads != 1 || gotAction != "resolve" || gotFormPath != "bug-resolve-312130.html" {
		t.Fatalf("form loads = %d, action = %q, page path = %q", formLoads, gotAction, gotFormPath)
	}
	app.Find("id:item-action-form")
	app.Press("id:confirm-item-action")
	app.Settle()
	if runs != 1 || gotAction != "resolve" || runPath != "bug-resolve-312130.html" || runFields["resolution"][0] != "fixed" {
		t.Fatalf("runs = %d, action = %q, path = %q, fields = %v", runs, gotAction, runPath, runFields)
	}
	app.Post(func() { runDone("") })
	app.Settle()
	app.WaitForGone("id:item-action-form", time.Second)
	if loads != 2 {
		t.Fatalf("list loads = %d, want 2 (initial + after the action)", loads)
	}
	app.Find("id:item-detail")
	if app.Exists("id:item-action-resolve") {
		t.Fatal("resolve is still offered after the bug was resolved")
	}
	app.Find("id:item-action-activate")
	app.Find("id:item-action-close")
	// 重读结束后「已提交，正在刷新…」收掉，不在按钮下面一直留着。
	if app.Exists("text:已提交，正在刷新…") {
		t.Fatal("the refreshing note is still shown after the list was reread")
	}
	// 关掉详情后列表里是重读出来的顺序与状态。
	app.Press("id:close-item-detail")
	app.Settle()
	if app.Exists("id:item-detail") {
		t.Fatal("detail is still open after closing")
	}
}

// 我的任务 / 研发需求 / Bug 的详情同样带禅道操作与备注：按当前列表复核状态，
// 操作之后重读的是这张列表。
func TestMyDashboardOtherTabsRunZentaoActions(t *testing.T) {
	mine := domain.Item{ID: "2339", Type: domain.ItemTask, Title: "分给我的任务", Project: "企业管理系统", Status: "doing"}
	var loaded []domain.MyListView
	var gotItem domain.Item
	views := myListViews{
		Load: func(view domain.MyListView, done func([]domain.Item, string)) {
			loaded = append(loaded, view)
			done([]domain.Item{mine}, "")
		},
		LoadActionForm: func(_ domain.Item, _ string, _ string, done func(domain.ActionForm, string)) {
			done(domain.ActionForm{Action: "pause", Fields: []domain.ActionField{
				{Name: "comment", Label: "备注", Kind: domain.ActionFieldTextarea},
			}}, "")
		},
		RunAction: func(item domain.Item, _ string, _ map[string][]string, _ string, _ string, done func(string)) {
			gotItem = item
			done("")
		},
		AddComment: func(domain.Item, string, []core.File, func(string)) {},
	}
	app := startMyDashboard(t, views.Load, func(item domain.Item, done func(domain.ItemDetail, string)) {
		done(domain.ItemDetail{Main: "任务描述", ActionLinks: map[string]string{"pause": "task-pause-" + item.ID + ".html"}}, "")
	}, views)
	app.Press("id:my-tab-task")
	app.Settle()
	app.Press("id:my-dashboard-table >> text:分给我的任务")
	app.Settle()
	if app.Exists("id:my-item-detail") {
		t.Fatal("a task opened from the assigned tab showed the read-only detail")
	}
	app.Find("id:item-detail")
	app.Find("id:item-action-pause")
	app.Find("id:add-item-comment")

	app.Press("id:item-action-pause")
	app.Settle()
	app.Press("id:confirm-item-action")
	app.Settle()
	if gotItem.Key() != mine.Key() {
		t.Fatalf("action ran on %#v, want %#v", gotItem, mine)
	}
	// 操作成功后重读当前列表（我的任务），不是别的页签。
	if len(loaded) != 2 || loaded[1].Key() != "work/task/assignedTo" {
		t.Fatalf("list loads = %v", loaded)
	}
}

// 没配执行回调时，即使配了读表单的回调，详情也是只读的那一份：没有禅道操作
// 与备注。
func TestMyDashboardDetailIsReadOnlyWithoutActionCallbacks(t *testing.T) {
	mine := domain.Item{ID: "2339", Type: domain.ItemBug, Title: "分给我的缺陷", Project: "企业管理系统", Status: "active"}
	for _, tc := range []struct {
		name  string
		views myListViews
	}{
		{"none", myListViews{}},
		{"only form loader", myListViews{LoadActionForm: func(domain.Item, string, string, func(domain.ActionForm, string)) {}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := startMyDashboard(t, func(_ domain.MyListView, done func([]domain.Item, string)) { done([]domain.Item{mine}, "") },
				func(item domain.Item, done func(domain.ItemDetail, string)) {
					done(domain.ItemDetail{Main: "重现步骤", ActionLinks: map[string]string{"resolve": "bug-resolve-2339.html"}}, "")
				}, tc.views)
			app.Press("id:my-tab-bug")
			app.Settle()
			app.Press("id:my-dashboard-table >> text:分给我的缺陷")
			app.Settle()
			app.Find("id:my-item-detail")
			app.Find("id:detail-main")
			for _, id := range []string{"item-detail", "item-actions", "item-action-resolve", "add-item-comment"} {
				if app.Exists("id:" + id) {
					t.Fatalf("the read-only detail offers %q", id)
				}
			}
			app.Press("id:close-my-item-detail")
			app.Settle()
			if app.Exists("id:my-item-detail") {
				t.Fatal("the read-only detail is still open after closing")
			}
		})
	}
}

// 操作成功后重读失败：保留旧列表并给出错误，重试走整页重读；详情仍可读。没
// 配表单回调时操作走确认框（旧通道）。
func TestMyDashboardCreatedBugRereadFailureKeepsList(t *testing.T) {
	var loads int
	var hold func([]domain.Item, string)
	views := myListViews{
		Load: func(view domain.MyListView, done func([]domain.Item, string)) {
			if view != createdBugView {
				done(nil, "")
				return
			}
			loads++
			switch loads {
			case 1:
				done([]domain.Item{createdBugActive, createdBugResolved}, "")
			case 2:
				done(nil, "网络连接异常或禅道暂时不可用，请稍后重试。")
			default:
				hold = done
			}
		},
		RunAction: func(_ domain.Item, _ string, _ map[string][]string, _ string, _ string, done func(string)) { done("") },
	}
	app := startMyDashboard(t, views.Load, nil, views)
	app.Press("id:my-tab-created-bug")
	app.Settle()
	app.Press("id:my-dashboard-table >> text:登录偶发白屏")
	app.Settle()
	app.Find("id:item-detail")
	app.Press("id:item-action-resolve")
	app.Settle()
	app.Find("id:item-action-confirm")
	app.Press("id:confirm-item-action")
	app.Settle()
	app.WaitForGone("id:item-action-confirm", time.Second)
	if loads != 2 {
		t.Fatalf("list loads = %d, want 2", loads)
	}
	// 重读失败：错误与重试出现，列表与详情都还在。
	app.Find("id:my-table-error")
	app.Find("id:item-detail")
	app.Press("id:close-item-detail")
	app.Settle()
	app.Press("id:my-table-retry")
	app.Settle()
	if loads != 3 || hold == nil {
		t.Fatalf("retry did not reload: loads = %d", loads)
	}
	app.Post(func() { hold([]domain.Item{createdBugResolved}, "") })
	app.Settle()
	if app.Exists("id:my-table-error") {
		t.Fatal("error still shown after a successful retry")
	}
	app.Find("text:导出少一列")
	if app.Exists("text:登录偶发白屏") {
		t.Fatal("the list still shows the stale rows after a successful retry")
	}
}

// 整个工作台里的接线：左侧导航进「我的」后，「我创建的 Bug」页签由
// OnLoadMyListView 供数；没配这个回调时不出页签，导航里也没有「我的」。
func TestWorkbenchMyPageOffersCreatedBugTab(t *testing.T) {
	var loaded []domain.MyListView
	props := WorkbenchProps{
		Data:              WorkbenchData{Connected: true, Items: testItems()},
		OnLoadMyDashboard: func(done func(domain.MyDashboard, string)) { done(domain.MyDashboard{TaskCount: 1}, "") },
		OnLoadMyListView: func(view domain.MyListView, done func([]domain.Item, string)) {
			loaded = append(loaded, view)
			if view == createdBugView {
				done([]domain.Item{createdBugActive}, "")
				return
			}
			done(nil, "")
		},
	}
	app := startWorkbench(t, props)
	app.Press("id:nav-my")
	app.Settle()
	app.Find("id:my-dashboard")
	app.Press("id:my-tab-created-bug")
	app.Settle()
	app.Find("text:登录偶发白屏")
	if len(loaded) != 2 || loaded[1] != createdBugView {
		t.Fatalf("loads = %v, want the assigned tasks then the created bugs", loaded)
	}

	without := props
	without.OnLoadMyListView = nil
	app = startWorkbench(t, without)
	if app.Exists("id:nav-my") {
		t.Fatal("the my page is offered without OnLoadMyListView")
	}
}
