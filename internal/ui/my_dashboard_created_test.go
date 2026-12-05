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

func startMyDashboard(t *testing.T, lists func(domain.ItemType, func([]domain.Item, string)), loadDetail func(domain.Item, func(domain.ItemDetail, string)), created myCreatedBugs) *nsgotest.App {
	t.Helper()
	summary := func(done func(domain.MyDashboard, string)) { done(domain.MyDashboard{TaskCount: 1}, "") }
	return nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return myDashboardBody(cx, summary, lists, loadDetail, nil, nil, nil, nil, created)
	}, workbenchTestOptions()...)
}

// 「我创建的 Bug」页签：列表来自禅道「贡献 → Bug」，不经过「我的」那三类的
// 读取；没配读取回调时不出这一页签。
func TestMyDashboardCreatedBugTabListsOpenedBugs(t *testing.T) {
	var createdLoads, listLoads int
	lists := func(kind domain.ItemType, done func([]domain.Item, string)) {
		listLoads++
		done([]domain.Item{{ID: "1", Type: kind, Title: "分给我的任务"}}, "")
	}
	created := myCreatedBugs{LoadItems: func(done func([]domain.Item, string)) {
		createdLoads++
		done([]domain.Item{createdBugActive, createdBugResolved}, "")
	}}
	app := startMyDashboard(t, lists, nil, created)
	// 概览默认落在任务页签：那是「我的」列表。
	app.Find("id:my-tab-created-bug")
	if createdLoads != 0 || listLoads != 1 {
		t.Fatalf("loads before switching = created %d, lists %d", createdLoads, listLoads)
	}
	app.Press("id:my-tab-created-bug")
	app.Settle()
	app.Find("text:登录偶发白屏")
	app.Find("text:导出少一列")
	app.Find("text:共 2 条记录")
	if createdLoads != 1 || listLoads != 1 {
		t.Fatalf("loads after switching = created %d, lists %d, want 1 / 1", createdLoads, listLoads)
	}

	without := startMyDashboard(t, lists, nil, myCreatedBugs{})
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
	created := myCreatedBugs{
		LoadItems: func(done func([]domain.Item, string)) {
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
		RunAction: func(_ domain.Item, action string, fields map[string][]string, pagePath string, done func(string)) {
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
	app := startMyDashboard(t, func(domain.ItemType, func([]domain.Item, string)) {}, loadDetail, created)
	app.Press("id:my-tab-created-bug")
	app.Settle()
	app.Press("id:my-dashboard-table >> text:登录偶发白屏")
	app.Settle()
	app.Find("id:item-detail")
	if app.Exists("id:my-item-detail") {
		t.Fatal("a bug opened from the created-bug tab showed the read-only detail")
	}
	app.Find("id:detail-main")
	for _, id := range []string{"assignTo", "resolve", "close", "edit"} {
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

// 操作成功后重读失败：保留旧列表并给出错误，重试走整页重读；详情仍可读。没
// 配表单回调时操作走确认框（旧通道）。
func TestMyDashboardCreatedBugRereadFailureKeepsList(t *testing.T) {
	var loads int
	var hold func([]domain.Item, string)
	created := myCreatedBugs{
		LoadItems: func(done func([]domain.Item, string)) {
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
		RunAction: func(_ domain.Item, _ string, _ map[string][]string, _ string, done func(string)) { done("") },
	}
	app := startMyDashboard(t, func(domain.ItemType, func([]domain.Item, string)) {}, nil, created)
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

// 其余页签（我的任务 / 研发需求 / Bug）的详情仍是只读的那一份：没有禅道操作
// 与备注，即使页面上配了这些回调。
func TestMyDashboardOtherTabsKeepReadOnlyDetail(t *testing.T) {
	mine := domain.Item{ID: "2339", Type: domain.ItemBug, Title: "分给我的缺陷", Project: "企业管理系统", Status: "active"}
	lists := func(_ domain.ItemType, done func([]domain.Item, string)) { done([]domain.Item{mine}, "") }
	created := myCreatedBugs{
		LoadItems:      func(done func([]domain.Item, string)) { done(nil, "") },
		LoadActionForm: func(domain.Item, string, string, func(domain.ActionForm, string)) {},
		RunAction: func(domain.Item, string, map[string][]string, string, func(string)) {
			t.Error("a read-only detail submitted a Zentao action")
		},
		AddComment: func(domain.Item, string, []core.File, func(string)) {},
	}
	app := startMyDashboard(t, lists, func(item domain.Item, done func(domain.ItemDetail, string)) {
		done(domain.ItemDetail{Main: "重现步骤", ActionLinks: map[string]string{"resolve": "bug-resolve-2339.html"}}, "")
	}, created)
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
}

// 整个工作台里的接线：左侧导航进「我的」后，「我创建的 Bug」页签由
// OnLoadCreatedBugs 供数；没配这个回调时不出页签。
func TestWorkbenchMyPageOffersCreatedBugTab(t *testing.T) {
	var createdLoads int
	props := WorkbenchProps{
		Data:                   WorkbenchData{Connected: true, Items: testItems()},
		OnLoadMyDashboard:      func(done func(domain.MyDashboard, string)) { done(domain.MyDashboard{TaskCount: 1}, "") },
		OnLoadMyDashboardItems: func(domain.ItemType, func([]domain.Item, string)) {},
		OnLoadCreatedBugs: func(done func([]domain.Item, string)) {
			createdLoads++
			done([]domain.Item{createdBugActive}, "")
		},
	}
	app := startWorkbench(t, props)
	app.Press("id:nav-my")
	app.Settle()
	app.Find("id:my-dashboard")
	app.Press("id:my-tab-created-bug")
	app.Settle()
	app.Find("text:登录偶发白屏")
	if createdLoads != 1 {
		t.Fatalf("created-bug loads = %d, want 1", createdLoads)
	}

	without := props
	without.OnLoadCreatedBugs = nil
	app = startWorkbench(t, without)
	app.Press("id:nav-my")
	app.Settle()
	if app.Exists("id:my-tab-created-bug") {
		t.Fatal("the created-bug tab is offered without OnLoadCreatedBugs")
	}
}
