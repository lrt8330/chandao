package ui

import (
	"testing"
	"time"

	"chandao/zentaotray/internal/domain"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// 「待我评审」窗口：列出等我评审的需求，选中后详情里给出评审等操作，操作
// 页链接与提交走主工作台同一套回调；评审成功后列表重读，评审掉的需求移出。
func TestReviewWindowListsAndReviewsStories(t *testing.T) {
	stories := []domain.Item{
		{ID: "2340", Type: domain.ItemStory, Title: "登录流程改版", Project: "示例项目", Status: "reviewing"},
		{ID: "2341", Type: domain.ItemStory, Title: "导出支持 CSV", Project: "示例项目", Status: "reviewing"},
	}
	var loads, formLoads, runs int
	var gotAction, gotFormPath, submitPath string
	var submitDone func(string)
	callbacks := ReviewCallbacks{
		LoadDetail: func(item domain.Item, done func(domain.ItemDetail, string)) {
			done(domain.ItemDetail{Main: "需求正文", ActionLinks: map[string]string{
				"review": "story-review-" + item.ID + "-product-story.html",
			}}, "")
		},
		LoadActionForm: func(_ domain.Item, action, pagePath string, done func(domain.ActionForm, string)) {
			formLoads++
			gotAction, gotFormPath = action, pagePath
			done(domain.ActionForm{Action: action, Fields: []domain.ActionField{
				{Name: "reviewResult", Label: "评审结果", Kind: domain.ActionFieldSelect, Value: "pass", Required: true,
					Options: []domain.ActionOption{{Value: "pass", Label: "通过"}, {Value: "reject", Label: "拒绝"}}},
			}}, "")
		},
		RunAction: func(_ domain.Item, _ string, _ map[string][]string, pagePath string, done func(string)) {
			runs++
			submitPath = pagePath
			submitDone = done
		},
		OpenURL: func(string) {},
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return reviewWindowBody(cx, func(done func([]domain.Item, string)) {
			loads++
			if loads > 1 {
				// 评审成功后重读：2340 已经评审完，禅道把它移出了待我评审。
				done(stories[1:], "")
				return
			}
			done(stories, "")
		}, callbacks)
	}, workbenchTestOptions()...)

	app.Find("id:review-window")
	app.Find("id:review-item-story-2340")
	app.Find("id:review-item-story-2341")
	if got := app.Find("id:review-count").Text; got != "共 2 条" {
		t.Fatalf("count = %q", got)
	}

	app.Press("id:review-item-story-2340")
	app.Settle()
	app.Find("id:item-detail")
	app.Find("id:detail-main")
	for _, id := range []string{"review", "assignTo", "close", "edit"} {
		app.Find("id:item-action-" + id)
	}
	app.Press("id:item-action-review")
	app.Settle()
	if formLoads != 1 || gotAction != "review" || gotFormPath != "story-review-2340-product-story.html" {
		t.Fatalf("form loads = %d, action = %q, page path = %q", formLoads, gotAction, gotFormPath)
	}
	app.Find("id:item-action-form")
	app.Find("text:评审结果")
	app.Press("id:confirm-item-action")
	app.Settle()
	if runs != 1 || submitPath != "story-review-2340-product-story.html" {
		t.Fatalf("runs = %d, submit page path = %q", runs, submitPath)
	}
	app.Post(func() { submitDone("") })
	app.Settle()
	app.WaitForGone("id:item-action-form", time.Second)
	// 列表重读后 2340 移出，它的详情也收起；另一条还在。
	app.WaitForGone("id:review-item-story-2340", time.Second)
	if app.Exists("id:item-detail") {
		t.Fatal("detail of the reviewed story is still open after it left the list")
	}
	app.Find("id:review-item-story-2341")
	if loads != 2 {
		t.Fatalf("list loads = %d, want 2 (initial + after the action)", loads)
	}
}

// 读取失败时给出重试；没有等我评审的需求时是空状态而不是报错。
func TestReviewWindowErrorRetryAndEmptyStates(t *testing.T) {
	var calls int
	callbacks := ReviewCallbacks{OpenURL: func(string) {}}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return reviewWindowBody(cx, func(done func([]domain.Item, string)) {
			calls++
			switch calls {
			case 1:
				done(nil, "禅道页面数据解析失败，请稍后重试或联系管理员。")
			case 2:
				done(nil, "")
			default:
				done([]domain.Item{{ID: "9", Type: domain.ItemStory, Title: "补进来的需求", Project: "示例项目", Status: "reviewing"}}, "")
			}
		}, callbacks)
	}, workbenchTestOptions()...)

	app.Find("id:review-error")
	app.Find("text:禅道页面数据解析失败，请稍后重试或联系管理员。")
	app.Press("id:review-retry")
	app.Settle()
	app.Find("id:review-empty")
	if app.Exists("id:review-error") {
		t.Fatal("error state still shown after a successful retry")
	}
	app.Press("id:review-refresh")
	app.Settle()
	app.Find("id:review-item-story-9")
}

// 登录后导航栏「工作台」分组里有「待我评审」入口；未登录时不出现。
func TestSidebarOffersReviewEntry(t *testing.T) {
	opened := 0
	props := WorkbenchProps{Data: WorkbenchData{Connected: true, Items: testItems()}, OnOpenReview: func() { opened++ }}
	app := startWorkbench(t, props)
	app.Find("id:open-review")
	app.Press("id:open-review")
	app.Settle()
	if opened != 1 {
		t.Fatalf("review window opened %d times, want 1", opened)
	}

	signedOut := WorkbenchProps{Data: WorkbenchData{NeedsLogin: true}, OnOpenReview: func() {}}
	app = startWorkbench(t, signedOut)
	if app.Exists("id:open-review") {
		t.Fatal("review entry offered before login")
	}
}
