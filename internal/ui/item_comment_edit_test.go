package ui

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"

	"chandao/zentaotray/internal/domain"
)

// 「修改备注」只给禅道标成可改的那条备注（详情页的 EditableComment）：打开后
// 预填当前文字，保存时把备注编号和新文字交给运行时；成功后关窗，失败留在
// 窗里显示原因。
func TestDetailEditsTheEditableComment(t *testing.T) {
	items := []domain.Item{
		{ID: "108", Type: domain.ItemTask, Title: "并发压测-任务", Project: "示例项目", Status: "doing", URL: "https://zentao.example.invalid/biz/task-view-108.html"},
	}
	var (
		edits     int
		gotItem   domain.Item
		gotAction string
		gotText   string
		editDone  func(string)
	)
	props := WorkbenchProps{Data: WorkbenchData{Connected: true, Items: items}}
	props.OnLoadItemDetail = func(item domain.Item, done func(domain.ItemDetail, string)) {
		done(domain.ItemDetail{Main: "正文", EditableComment: &domain.EditableComment{ActionID: "650", Comment: "压测通过，可以上线"}}, "")
	}
	props.OnEditItemComment = func(item domain.Item, actionID, comment string, done func(string)) {
		edits++
		gotItem, gotAction, gotText, editDone = item, actionID, comment, done
	}
	app := startWorkbench(t, props)

	app.Press("id:item-list >> text:并发压测-任务")
	app.Settle()
	app.Press("id:edit-item-comment")
	app.Settle()
	app.Find("id:item-comment-edit")
	app.Find("text:禅道只允许修改事项最后一条记录上、自己写的备注，也不支持删除备注。")

	// 修改框预填当前文字：接着写，保存的是「原文 + 新写的」。
	app.Type("id:item-comment-edit-text", "，限流 500")
	app.Settle()
	app.Press("id:submit-item-comment-edit")
	app.Settle()
	if edits != 1 || gotItem.ID != "108" || gotAction != "650" || gotText != "压测通过，可以上线，限流 500" {
		t.Fatalf("edits = %d, item = %q, action = %q, text = %q", edits, gotItem.ID, gotAction, gotText)
	}
	// 保存中显示「保存中…」，按钮和「取消」都不接受点击（按下去会被测试工具
	// 判成点了不可用的控件），所以不会再提交一次。
	if !app.Find("id:submit-item-comment-edit").Props.Busy {
		t.Fatal("the save button does not show it is busy")
	}
	if app.Enabled("id:submit-item-comment-edit") || app.Enabled("id:cancel-item-comment-edit") {
		t.Fatal("the edit dialog still takes input while saving")
	}
	app.Post(func() { editDone("") })
	app.Settle()
	app.WaitForGone("id:item-comment-edit", time.Second)

	// 清空后不能保存。
	app.Press("id:edit-item-comment")
	app.Settle()
	app.Clear("id:item-comment-edit-text")
	app.Settle()
	if app.Enabled("id:submit-item-comment-edit") {
		t.Fatal("an empty edit can be saved")
	}
	app.Type("id:item-comment-edit-text", "再改一次")
	app.Settle()
	app.Press("id:submit-item-comment-edit")
	app.Settle()
	if edits != 2 {
		t.Fatalf("edits = %d, want 2", edits)
	}
	// 保存失败（例如这条备注已经不能改）：留在窗里说明原因，文字还在，可以
	// 直接再保存，也可以取消。
	app.Post(func() {
		editDone("这条备注已经不能修改：禅道只允许改事项最后一条记录上、自己写的备注。")
	})
	app.Settle()
	app.Find("id:item-comment-edit")
	app.Find("id:item-comment-edit-error")
	// 窗里的说明和右下角的失败提示是同一句话：只认修改窗里的那一份。
	app.Find("id:item-comment-edit >> text:这条备注已经不能修改：禅道只允许改事项最后一条记录上、自己写的备注。")
	app.Press("id:submit-item-comment-edit")
	app.Settle()
	if edits != 3 || gotText != "再改一次" {
		t.Fatalf("retry after a failed save = %d edits, text %q", edits, gotText)
	}
	app.Post(func() { editDone("") })
	app.Settle()
	app.WaitForGone("id:item-comment-edit", time.Second)

	// 取消不提交。
	app.Press("id:edit-item-comment")
	app.Settle()
	app.Type("id:item-comment-edit-text", "不会保存的改动")
	app.Settle()
	app.Press("id:cancel-item-comment-edit")
	app.Settle()
	app.WaitForGone("id:item-comment-edit", time.Second)
	if edits != 3 {
		t.Fatalf("cancel submitted the edit: %d edits", edits)
	}
}

// 没有可改的备注、运行时不支持修改、禅道只读：详情里不给「修改备注」。
func TestDetailOffersCommentEditingOnlyWhenAllowed(t *testing.T) {
	items := []domain.Item{
		{ID: "108", Type: domain.ItemTask, Title: "并发压测-任务", Project: "示例项目", Status: "doing", URL: "https://zentao.example.invalid/biz/task-view-108.html"},
	}
	for _, tc := range []struct {
		name               string
		editable, callback bool
		readOnly           bool
	}{
		{"没有可改的备注", false, true, false},
		{"运行时不支持修改", true, false, false},
		{"禅道只读", true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			props := WorkbenchProps{Data: WorkbenchData{Connected: true, ReadOnly: tc.readOnly, Items: items}}
			props.OnLoadItemDetail = func(item domain.Item, done func(domain.ItemDetail, string)) {
				detail := domain.ItemDetail{Main: "正文"}
				if tc.editable {
					detail.EditableComment = &domain.EditableComment{ActionID: "650", Comment: "旧文字"}
				}
				done(detail, "")
			}
			if tc.callback {
				props.OnEditItemComment = func(domain.Item, string, string, func(string)) {
					t.Error("a comment edit was submitted")
				}
			}
			app := startWorkbench(t, props)
			app.Press("id:item-list >> text:并发压测-任务")
			app.Settle()
			app.Find("id:item-detail")
			if app.Exists("id:edit-item-comment") {
				t.Fatalf("the detail still offers editing a comment: %s", tc.name)
			}
		})
	}
}

// 「我的」页和「待我评审」页的详情同样带「修改备注」，走主工作台同一个回调。
func TestMyAndReviewPagesEditTheEditableComment(t *testing.T) {
	mine := domain.Item{ID: "2339", Type: domain.ItemTask, Title: "分给我的任务", Project: "企业管理系统", Status: "doing", URL: "https://zentao.example.invalid/biz/task-view-2339.html"}
	editable := &domain.EditableComment{ActionID: "650", Comment: "旧文字"}

	var gotItem, gotAction, gotText string
	// 「我的」页配了执行回调时详情才带禅道操作与备注，与运行时的接线一致。
	views := myListViews{
		Load:       func(view domain.MyListView, done func([]domain.Item, string)) { done([]domain.Item{mine}, "") },
		RunAction:  func(domain.Item, string, map[string][]string, string, string, func(string)) {},
		AddComment: func(domain.Item, string, []core.File, func(string)) {},
		EditComment: func(item domain.Item, actionID, comment string, done func(string)) {
			gotItem, gotAction, gotText = item.Key(), actionID, comment
			done("")
		},
	}
	myApp := startMyDashboard(t, views.Load, func(item domain.Item, done func(domain.ItemDetail, string)) {
		done(domain.ItemDetail{Main: "任务描述", EditableComment: editable}, "")
	}, views)
	myApp.Press("id:my-tab-task")
	myApp.Settle()
	myApp.Press("id:my-dashboard-table >> text:分给我的任务")
	myApp.Settle()
	myApp.Press("id:edit-item-comment")
	myApp.Settle()
	myApp.Clear("id:item-comment-edit-text")
	myApp.Type("id:item-comment-edit-text", "在我的页改的")
	myApp.Settle()
	myApp.Press("id:submit-item-comment-edit")
	myApp.Settle()
	if gotItem != mine.Key() || gotAction != "650" || gotText != "在我的页改的" {
		t.Fatalf("my page edit = %q / %q / %q", gotItem, gotAction, gotText)
	}

	reviewApp := startPage(t, func(cx *core.Scope) core.Node {
		return reviewBody(cx, func(done func([]domain.Item, string)) { done([]domain.Item{mine}, "") }, ReviewCallbacks{
			LoadDetail: func(item domain.Item, done func(domain.ItemDetail, string)) {
				done(domain.ItemDetail{Main: "需求描述", EditableComment: editable}, "")
			},
			AddComment: func(domain.Item, string, []core.File, func(string)) {},
			EditComment: func(item domain.Item, actionID, comment string, done func(string)) {
				gotItem, gotAction, gotText = item.Key(), actionID, comment
				done("")
			},
		})
	})
	reviewApp.Press("id:review-item-task-2339")
	reviewApp.Settle()
	reviewApp.Press("id:edit-item-comment")
	reviewApp.Settle()
	reviewApp.Clear("id:item-comment-edit-text")
	reviewApp.Type("id:item-comment-edit-text", "在评审页改的")
	reviewApp.Settle()
	reviewApp.Press("id:submit-item-comment-edit")
	reviewApp.Settle()
	if gotItem != mine.Key() || gotAction != "650" || gotText != "在评审页改的" {
		t.Fatalf("review page edit = %q / %q / %q", gotItem, gotAction, gotText)
	}
}
