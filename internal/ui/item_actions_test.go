package ui

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"chandao/zentaotray/internal/domain"
)

// 操作流：选中进行中的任务 → 详情出现操作按钮 → 按完成 → 确认弹窗 →
// 确认后回调收到正确的对象与动作；错误信息回显到操作行。
func TestItemActionFlowFromDetailToConfirm(t *testing.T) {
	var (
		actionItem domain.Item
		actionID   string
		invokeDone func(string)
	)
	props := WorkbenchProps{Data: WorkbenchData{Connected: true, Items: []domain.Item{
		{ID: "108", Type: domain.ItemTask, Title: "并发压测-任务", Project: "示例项目", Status: "doing", UpdatedAt: "2026-11-27 10:30:00", URL: "https://zentao.example.invalid/biz/task-view-108.html"},
	}}}
	props.OnRunItemAction = func(item domain.Item, action string, fields map[string][]string, _ string, _ string, done func(string)) {
		actionItem, actionID, invokeDone = item, action, done
	}
	app := startWorkbench(t, props)

	app.Press("id:item-list >> text:并发压测-任务")
	app.Settle()
	app.Find("id:item-detail")
	// doing 任务的操作是 完成/暂停/取消。
	app.Find("id:item-action-finish")
	app.Find("id:item-action-pause")
	app.Find("id:item-action-cancel")

	app.Press("id:item-action-finish")
	app.Settle()
	app.Find("id:item-action-confirm")
	app.Find(`id:item-action-confirm >> text:确认完成？`)

	app.Press("id:confirm-item-action")
	app.Settle()
	if actionID != "finish" || actionItem.ID != "108" || actionItem.Type != domain.ItemTask {
		t.Fatalf("OnRunItemAction item=%#v action=%q", actionItem, actionID)
	}
	if invokeDone == nil {
		t.Fatal("done callback missing")
	}
	app.Post(func() { invokeDone("网络连接异常或禅道暂时不可用，请稍后重试。") })
	app.Settle()
	if !app.Exists(`id:item-actions >> text:网络连接异常或禅道暂时不可用，请稍后重试。`) {
		t.Fatal("action error feedback is not shown")
	}
	app.Find("text:操作失败")
}

// 取消路径：打开确认弹窗后点取消，不触发任何回调。
func TestItemActionCancelDoesNotInvoke(t *testing.T) {
	called := false
	props := WorkbenchProps{Data: WorkbenchData{Connected: true, Items: []domain.Item{
		{ID: "109", Type: domain.ItemBug, Title: "登录页样式错乱", Project: "示例项目", Status: "active", UpdatedAt: "2026-11-27 11:00:00", URL: "https://zentao.example.invalid/biz/bug-view-109.html"},
	}}}
	props.OnRunItemAction = func(item domain.Item, action string, fields map[string][]string, _ string, _ string, done func(string)) {
		called = true
	}
	app := startWorkbench(t, props)

	app.Press("id:item-list >> text:登录页样式错乱")
	app.Settle()
	app.Find("id:item-action-resolve")
	// 激活的 Bug 禅道不给关闭，要先解决。
	if app.Exists("id:item-action-close") {
		t.Fatal("an active bug must not offer close")
	}

	app.Press("id:item-action-resolve")
	app.Settle()
	app.Find("id:item-action-confirm")
	app.Press("id:cancel-item-action")
	app.Settle()
	app.WaitForGone("id:item-action-confirm", 1<<10)
	if called {
		t.Fatal("cancel must not invoke the action callback")
	}
}

// 确认框打开后状态被刷新改变：关闭确认框且不提交过期操作。
func TestConfirmRejectsStatusChangedWhileOpen(t *testing.T) {
	items := []domain.Item{
		{ID: "108", Type: domain.ItemTask, Title: "并发压测-任务", Project: "示例项目", Status: "doing", URL: "https://zentao.example.invalid/biz/task-view-108.html"},
	}
	calls := 0
	var state *core.Signal[WorkbenchData]
	props := WorkbenchProps{
		DataFunc: func() WorkbenchData { return state.Get() },
		OnRunItemAction: func(domain.Item, string, map[string][]string, string, string, func(string)) {
			calls++
		},
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		state = core.NewSignalFunc(cx, WorkbenchData{Connected: true, Items: items}, nil)
		return Workbench(cx, props)
	}, workbenchTestOptions()...)

	app.Press("id:item-list >> text:并发压测-任务")
	app.Settle()
	app.Press("id:item-action-finish")
	app.Settle()
	app.Find("id:item-action-confirm")

	paused := append([]domain.Item(nil), items...)
	paused[0].Status = "pause"
	app.Post(func() { state.Set(WorkbenchData{Connected: true, Items: paused}) })
	app.Settle()
	app.WaitForGone("id:item-action-confirm", time.Second)
	if calls != 0 {
		t.Fatalf("stale action submitted %d times", calls)
	}
}

// 请求执行中再次点击同一操作的确认：不得重复提交。
func TestItemActionSubmitsOnceWhileRunning(t *testing.T) {
	items := []domain.Item{
		{ID: "108", Type: domain.ItemTask, Title: "慢请求任务", Project: "示例项目", Status: "doing", URL: "https://zentao.example.invalid/biz/task-view-108.html"},
	}
	calls := 0
	var done func(string)
	props := WorkbenchProps{Data: WorkbenchData{Connected: true, Items: items}}
	props.OnRunItemAction = func(_ domain.Item, _ string, _ map[string][]string, _ string, _ string, callback func(string)) {
		calls++
		done = callback
	}
	app := startWorkbench(t, props)

	app.Press("id:item-list >> text:慢请求任务")
	app.Settle()
	app.Press("id:item-action-finish")
	app.Settle()
	app.Press("id:confirm-item-action")
	app.Settle()
	if calls != 1 {
		t.Fatalf("action calls = %d, want 1", calls)
	}
	// 执行中按钮应禁用，重复点击不会再次弹确认框或提交。
	if !app.Find("id:item-action-finish").Props.Disabled {
		t.Fatal("action button is not disabled while the request is running")
	}
	if app.Exists("id:item-action-confirm") {
		t.Fatal("confirm dialog reopened while a request was running")
	}
	if calls != 1 {
		t.Fatalf("action calls = %d, want 1", calls)
	}
	if done == nil {
		t.Fatal("done callback missing")
	}
	app.Post(func() { done("") })
	app.Settle()
	app.Find("text:操作已提交")
}

// 操作表单：解决 Bug 时读取禅道字段，改备注后提交，字段随动作一起发出。
func TestItemActionFormLoadsFieldsAndSubmits(t *testing.T) {
	items := []domain.Item{
		{ID: "109", Type: domain.ItemBug, Title: "登录页样式错乱", Project: "示例项目", Status: "active", URL: "https://zentao.example.invalid/biz/bug-view-109.html"},
	}
	var (
		gotAction  string
		gotFields  map[string][]string
		submitDone func(string)
	)
	props := WorkbenchProps{Data: WorkbenchData{Connected: true, Items: items}}
	props.OnLoadItemActionForm = func(item domain.Item, action string, _ string, done func(domain.ActionForm, string)) {
		done(domain.ActionForm{Action: action, Fields: []domain.ActionField{
			{Name: "resolution", Label: "解决方案", Kind: domain.ActionFieldSelect, Value: "fixed", Required: true,
				Options: []domain.ActionOption{{Value: "fixed", Label: "已解决"}, {Value: "wontfix", Label: "不予解决"}}},
			{Name: "comment", Label: "备注", Kind: domain.ActionFieldTextarea},
			{Name: "mailto", Label: "抄送给", Kind: domain.ActionFieldCheckbox, Values: []string{"a"},
				Options: []domain.ActionOption{{Value: "a", Label: "张三"}}},
		}}, "")
	}
	props.OnRunItemAction = func(item domain.Item, action string, fields map[string][]string, _ string, _ string, done func(string)) {
		gotAction, gotFields, submitDone = action, fields, done
	}
	app := startWorkbench(t, props)

	app.Press("id:item-list >> text:登录页样式错乱")
	app.Settle()
	app.Press("id:item-action-resolve")
	app.Settle()
	app.Find("id:item-action-form")
	app.Find("text:请核对预填内容与必填项，提交时沿用未修改字段的当前值。")
	app.Find("text:解决方案")
	app.Find("id:action-field-row-comment")
	app.Type("id:action-field-comment", "已修复并自测")
	app.Press("id:confirm-item-action")
	app.Settle()

	if gotAction != "resolve" {
		t.Fatalf("action = %q, want resolve", gotAction)
	}
	if got := gotFields["resolution"]; len(got) != 1 || got[0] != "fixed" {
		t.Fatalf("resolution fields = %#v", got)
	}
	if got := gotFields["comment"]; len(got) != 1 || got[0] != "已修复并自测" {
		t.Fatalf("comment fields = %#v", got)
	}
	if got := gotFields["mailto"]; len(got) != 1 || got[0] != "a" {
		t.Fatalf("mailto fields = %#v", got)
	}
	if submitDone == nil {
		t.Fatal("done callback missing")
	}
	app.Post(func() { submitDone("") })
	app.Settle()
	app.WaitForGone("id:item-action-form", time.Second)
}

func TestItemActionFormIgnoresResponseFromClosedRequest(t *testing.T) {
	items := []domain.Item{
		{ID: "110", Type: domain.ItemBug, Title: "竞态测试", Status: "active"},
	}
	var callbacks []func(domain.ActionForm, string)
	props := WorkbenchProps{Data: WorkbenchData{Connected: true, Items: items}}
	props.OnLoadItemActionForm = func(_ domain.Item, _ string, _ string, done func(domain.ActionForm, string)) {
		callbacks = append(callbacks, done)
	}
	app := startWorkbench(t, props)
	app.Press("id:item-list >> text:竞态测试")
	app.Settle()
	app.Press("id:item-action-resolve")
	app.Settle()
	app.Find("id:item-action-form-loading")
	app.Press("id:cancel-item-action")
	app.Press("id:item-action-resolve")
	app.Settle()
	if len(callbacks) != 2 {
		t.Fatalf("form-load requests = %d, want 2", len(callbacks))
	}
	app.Post(func() {
		callbacks[1](domain.ActionForm{Action: "resolve", Fields: []domain.ActionField{
			{Name: "latest", Label: "最新表单", Kind: domain.ActionFieldText, Value: "new"},
		}}, "")
		callbacks[0](domain.ActionForm{Action: "resolve", Fields: []domain.ActionField{
			{Name: "stale", Label: "过期表单", Kind: domain.ActionFieldText, Value: "old"},
		}}, "")
	})
	app.Settle()
	app.Find("text:最新表单")
	if app.Exists("text:过期表单") {
		t.Fatal("late response from the closed form replaced the active form")
	}
}

// 提交失败后修改任一字段就清掉错误提示，避免用户改完仍看到旧错误。
func TestItemActionFormErrorClearsWhenFieldChanges(t *testing.T) {
	items := []domain.Item{
		{ID: "111", Type: domain.ItemBug, Title: "错误清除", Status: "active"},
	}
	var done func(string)
	props := WorkbenchProps{Data: WorkbenchData{Connected: true, Items: items}}
	props.OnLoadItemActionForm = func(_ domain.Item, _ string, _ string, callback func(domain.ActionForm, string)) {
		callback(domain.ActionForm{Action: "resolve", Fields: []domain.ActionField{
			{Name: "comment", Label: "备注", Kind: domain.ActionFieldText},
		}}, "")
	}
	props.OnRunItemAction = func(_ domain.Item, _ string, _ map[string][]string, _ string, _ string, callback func(string)) {
		done = callback
	}
	app := startWorkbench(t, props)
	app.Press("id:item-list >> text:错误清除")
	app.Settle()
	app.Press("id:item-action-resolve")
	app.Settle()
	app.Find("id:item-action-form")
	app.Press("id:confirm-item-action")
	app.Settle()
	if done == nil {
		t.Fatal("OnRunItemAction not called")
	}
	app.Post(func() { done("模拟提交失败") })
	app.Settle()
	app.Find("id:item-action-form >> text:模拟提交失败")
	app.Type("id:action-field-comment", "补充说明")
	app.Settle()
	if app.Exists("id:item-action-form >> text:模拟提交失败") {
		t.Fatal("stale form error still shown after editing a field")
	}
}

// 读取不到操作表单时，仍可按页面默认值执行。
func TestItemActionFormFallsBackToDefaults(t *testing.T) {
	items := []domain.Item{
		{ID: "109", Type: domain.ItemBug, Title: "登录页样式错乱", Project: "示例项目", Status: "active", URL: "https://zentao.example.invalid/biz/bug-view-109.html"},
	}
	called := 0
	props := WorkbenchProps{Data: WorkbenchData{Connected: true, Items: items}}
	props.OnLoadItemActionForm = func(item domain.Item, action string, _ string, done func(domain.ActionForm, string)) {
		done(domain.ActionForm{}, "读取操作表单超时")
	}
	props.OnRunItemAction = func(item domain.Item, action string, fields map[string][]string, _ string, _ string, done func(string)) {
		called++
		if len(fields) != 0 {
			t.Fatalf("fields = %#v, want none", fields)
		}
	}
	app := startWorkbench(t, props)

	app.Press("id:item-list >> text:登录页样式错乱")
	app.Settle()
	app.Press("id:item-action-resolve")
	app.Settle()
	app.Find("id:item-action-form-error")
	app.Press("id:item-action-defaults")
	app.Settle()
	if called != 1 {
		t.Fatalf("action calls = %d, want 1", called)
	}
}

// 详情里的备注入口：填写后提交到禅道，成功后关闭弹窗。
func TestItemCommentDialogSubmits(t *testing.T) {
	items := []domain.Item{
		{ID: "109", Type: domain.ItemBug, Title: "登录页样式错乱", Project: "示例项目", Status: "active", URL: "https://zentao.example.invalid/biz/bug-view-109.html"},
	}
	var (
		gotComment  string
		commentDone func(string)
	)
	props := WorkbenchProps{Data: WorkbenchData{Connected: true, Items: items}}
	props.OnAddItemComment = func(item domain.Item, comment string, files []core.File, done func(string)) {
		gotComment, commentDone = comment, done
	}
	app := startWorkbench(t, props)

	app.Press("id:item-list >> text:登录页样式错乱")
	app.Settle()
	app.Press("id:add-item-comment")
	app.Settle()
	app.Find("id:item-comment")
	app.Type("id:item-comment-text", "已定位到样式覆盖问题")
	app.Press("id:submit-item-comment")
	app.Settle()
	if gotComment != "已定位到样式覆盖问题" {
		t.Fatalf("comment = %q", gotComment)
	}
	if commentDone == nil {
		t.Fatal("done callback missing")
	}
	app.Post(func() { commentDone("") })
	app.Settle()
	app.WaitForGone("id:item-comment", time.Second)
}

// 操作成功后详情重新拉取，刚写入的备注/状态不用关掉再开。
func TestItemActionReloadsDetailAfterSuccess(t *testing.T) {
	items := []domain.Item{
		{ID: "109", Type: domain.ItemBug, Title: "登录页样式错乱", Project: "示例项目", Status: "active", URL: "https://zentao.example.invalid/biz/bug-view-109.html"},
	}
	loads := 0
	var submitDone func(string)
	props := WorkbenchProps{Data: WorkbenchData{Connected: true, Items: items}}
	props.OnLoadItemDetail = func(item domain.Item, done func(domain.ItemDetail, string)) {
		loads++
		done(domain.ItemDetail{Main: "正文"}, "")
	}
	props.OnLoadItemActionForm = func(item domain.Item, action string, _ string, done func(domain.ActionForm, string)) {
		done(domain.ActionForm{Action: action}, "")
	}
	props.OnRunItemAction = func(item domain.Item, action string, fields map[string][]string, _ string, _ string, done func(string)) {
		submitDone = done
	}
	app := startWorkbench(t, props)

	app.Press("id:item-list >> text:登录页样式错乱")
	app.Settle()
	baseline := loads
	if baseline == 0 {
		t.Fatal("detail was not loaded")
	}
	app.Press("id:item-action-resolve")
	app.Settle()
	app.Press("id:confirm-item-action")
	app.Settle()
	if submitDone == nil {
		t.Fatal("done callback missing")
	}
	app.Post(func() { submitDone("") })
	app.Settle()
	if loads <= baseline {
		t.Fatalf("detail loads after action = %d, want more than %d", loads, baseline)
	}
}

func actionIDs(defs []itemActionDef) []string {
	ids := make([]string, 0, len(defs))
	for _, def := range defs {
		ids = append(ids, def.id)
	}
	return ids
}

// 操作按钮按禅道 22.7 各对象 isClickable 的状态规则给出；详情页读到了操作
// 链接时，链接里有的操作一并开放——取决于「是否已确认」的 Bug 确认、地址带
// 执行编号的任务指派都只认链接。
func TestItemActionsFollowZentao227Catalog(t *testing.T) {
	for _, tc := range []struct {
		name  string
		item  domain.Item
		links map[string]string
		want  []string
	}{
		{"任务 未开始", domain.Item{Type: domain.ItemTask, Status: "wait"}, nil,
			[]string{"start", "recordWorkhour", "finish", "cancel", "edit"}},
		{"任务 进行中", domain.Item{Type: domain.ItemTask, Status: "doing"}, nil,
			[]string{"recordWorkhour", "pause", "finish", "cancel", "edit"}},
		{"任务 已暂停用 restart 继续", domain.Item{Type: domain.ItemTask, Status: "pause"}, nil,
			[]string{"recordWorkhour", "restart", "finish", "cancel", "edit"}},
		{"任务 已完成", domain.Item{Type: domain.ItemTask, Status: "done"}, nil,
			[]string{"recordWorkhour", "activate", "close", "edit"}},
		{"任务 已取消", domain.Item{Type: domain.ItemTask, Status: "cancel"}, nil,
			[]string{"recordWorkhour", "activate", "close", "edit"}},
		{"任务 已关闭", domain.Item{Type: domain.ItemTask, Status: "closed"}, nil,
			[]string{"recordWorkhour", "activate", "edit"}},
		// 激活的 Bug 禅道不给关闭：要先解决。
		{"Bug 激活", domain.Item{Type: domain.ItemBug, Status: "active"}, nil,
			[]string{"assignTo", "resolve", "edit"}},
		{"Bug 已解决", domain.Item{Type: domain.ItemBug, Status: "resolved"}, nil,
			[]string{"assignTo", "close", "activate", "edit"}},
		{"Bug 已关闭", domain.Item{Type: domain.ItemBug, Status: "closed"}, nil,
			[]string{"activate", "edit"}},
		// 提交评审、评审取决于权限与评审人，只认详情页里的链接。
		{"需求 草稿", domain.Item{Type: domain.ItemStory, Status: "draft"}, nil,
			[]string{"assignTo", "close", "edit"}},
		{"需求 评审中", domain.Item{Type: domain.ItemStory, Status: "reviewing"}, nil,
			[]string{"assignTo", "close", "edit"}},
		{"需求 变更中", domain.Item{Type: domain.ItemStory, Status: "changing"}, nil,
			[]string{"assignTo", "close", "edit"}},
		{"需求 详情里有提交评审链接", domain.Item{Type: domain.ItemStory, Status: "changing"},
			map[string]string{"submitReview": "index.php?m=story&f=submitReview&storyID=9&storyType=story"},
			[]string{"submitReview", "assignTo", "close", "edit"}},
		{"需求 激活", domain.Item{Type: domain.ItemStory, Status: "active"}, nil,
			[]string{"change", "assignTo", "close", "edit"}},
		{"需求 已关闭", domain.Item{Type: domain.ItemStory, Status: "closed"}, nil,
			[]string{"activate", "edit"}},
		{"任务 详情里有指派链接", domain.Item{Type: domain.ItemTask, Status: "doing"},
			map[string]string{"assignTo": "task-assignTo-57-108.html"},
			[]string{"assignTo", "recordWorkhour", "pause", "finish", "cancel", "edit"}},
		{"Bug 详情里有确认链接", domain.Item{Type: domain.ItemBug, Status: "active"},
			map[string]string{"confirm": "bug-confirm-109.html"},
			[]string{"confirm", "assignTo", "resolve", "edit"}},
		{"需求 详情里有撤销评审链接", domain.Item{Type: domain.ItemStory, Status: "reviewing"},
			map[string]string{"recall": "story-recall-2340-view-no-story.html"},
			[]string{"recall", "assignTo", "close", "edit"}},
		{"任务 详情里有确认需求变更链接", domain.Item{Type: domain.ItemTask, Status: "doing"},
			map[string]string{"confirmStoryChange": "index.php?m=task&f=confirmStoryChange&taskID=28"},
			[]string{"confirmStoryChange", "recordWorkhour", "pause", "finish", "cancel", "edit"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := actionIDs(itemActionsFor(tc.item, tc.links)); !slices.Equal(got, tc.want) {
				t.Fatalf("actions = %v, want %v", got, tc.want)
			}
		})
	}
}

// 详情页操作栏里的链接随操作透传：读表单和提交都用它，任务指派才不会指到
// 别的对象上；没有链接时这个按钮不出现。
func TestItemActionPassesDetailPageLinkToFormAndSubmit(t *testing.T) {
	items := []domain.Item{
		{ID: "108", Type: domain.ItemTask, Title: "带执行编号的指派", Project: "示例项目", Status: "doing"},
		{ID: "109", Type: domain.ItemTask, Title: "没有链接的任务", Project: "示例项目", Status: "doing"},
	}
	var formPath, submitPath string
	props := WorkbenchProps{Data: WorkbenchData{Connected: true, Items: items}}
	props.OnLoadItemDetail = func(item domain.Item, done func(domain.ItemDetail, string)) {
		detail := domain.ItemDetail{Main: "正文"}
		if item.ID == "108" {
			detail.ActionLinks = map[string]string{"assignTo": "task-assignTo-57-108.html"}
		}
		done(detail, "")
	}
	props.OnLoadItemActionForm = func(_ domain.Item, _ string, pagePath string, done func(domain.ActionForm, string)) {
		formPath = pagePath
		done(domain.ActionForm{Action: "assignTo", Fields: []domain.ActionField{
			{Name: "assignedTo", Label: "指派给", Kind: domain.ActionFieldSelect, Value: "dev", Required: true,
				Options: []domain.ActionOption{{Value: "dev", Label: "开发"}, {Value: "tester", Label: "测试"}}},
		}}, "")
	}
	props.OnRunItemAction = func(_ domain.Item, _ string, _ map[string][]string, pagePath string, _ string, done func(string)) {
		submitPath = pagePath
		done("")
	}
	app := startWorkbench(t, props)

	// 详情里没有指派链接的任务不给「指派」。
	app.Press("id:item-list >> text:没有链接的任务")
	app.Settle()
	app.Find("id:item-detail")
	if app.Exists("id:item-action-assignTo") {
		t.Fatal("assign button offered without the link from the detail page")
	}

	app.Press("id:item-list >> text:带执行编号的指派")
	app.Settle()
	app.Find("id:item-action-assignTo")
	app.Press("id:item-action-assignTo")
	app.Settle()
	if formPath != "task-assignTo-57-108.html" {
		t.Fatalf("form loaded from %q, want the link from the detail page", formPath)
	}
	app.Find("id:item-action-form")
	app.Press("id:confirm-item-action")
	app.Settle()
	if submitPath != "task-assignTo-57-108.html" {
		t.Fatalf("action submitted with page path %q, want the link from the detail page", submitPath)
	}
	app.WaitForGone("id:item-action-form", time.Second)
}

// 需求不再是只读：评审中的需求给出评审、指派、关闭、编辑，按钮走同一套表单。
func TestStoryActionsOpenForm(t *testing.T) {
	items := []domain.Item{
		{ID: "2340", Type: domain.ItemStory, Title: "登录流程改版", Project: "示例项目", Status: "reviewing"},
	}
	var gotAction, gotPath string
	props := WorkbenchProps{Data: WorkbenchData{Connected: true, Items: items}}
	props.OnLoadItemDetail = func(_ domain.Item, done func(domain.ItemDetail, string)) {
		done(domain.ItemDetail{Main: "正文", ActionLinks: map[string]string{
			"review":   "story-review-2340-product-story.html",
			"assignTo": "story-assignTo-2340-default--story.html",
		}}, "")
	}
	props.OnLoadItemActionForm = func(_ domain.Item, action, pagePath string, done func(domain.ActionForm, string)) {
		gotAction, gotPath = action, pagePath
		done(domain.ActionForm{Action: action, Fields: []domain.ActionField{
			{Name: "reviewResult", Label: "评审结果", Kind: domain.ActionFieldSelect, Value: "pass", Required: true,
				Options: []domain.ActionOption{{Value: "pass", Label: "通过"}, {Value: "reject", Label: "拒绝"}}},
			{Name: "comment", Label: "备注", Kind: domain.ActionFieldTextarea},
		}}, "")
	}
	app := startWorkbench(t, props)

	app.Press("id:item-list >> text:登录流程改版")
	app.Settle()
	for _, id := range []string{"review", "assignTo", "close", "edit"} {
		app.Find("id:item-action-" + id)
	}
	app.Press("id:item-action-review")
	app.Settle()
	if gotAction != "review" || gotPath != "story-review-2340-product-story.html" {
		t.Fatalf("loaded action %q from %q", gotAction, gotPath)
	}
	app.Find("id:item-action-form")
	app.Find("text:评审结果")
}

// 需求变更有两个提交按钮（禅道页面上的「保存」「保存暂不提交」），提交后需求的
// 状态不同：表单底部照禅道的文字各给一个，点哪个就把哪个按钮的状态交给回调。
// 只带一个提交按钮的表单仍是普通的「提交」，不带按钮状态。
func TestItemActionFormOffersPageSubmitButtons(t *testing.T) {
	items := []domain.Item{
		{ID: "9", Type: domain.ItemStory, Title: "登录态失效", Project: "示例产品", Status: "active"},
		{ID: "109", Type: domain.ItemBug, Title: "登录页样式错乱", Project: "示例项目", Status: "active"},
	}
	var got []string
	var done func(string)
	props := WorkbenchProps{Data: WorkbenchData{Connected: true, Items: items}}
	props.OnLoadItemActionForm = func(_ domain.Item, action string, _ string, callback func(domain.ActionForm, string)) {
		form := domain.ActionForm{Action: action, Fields: []domain.ActionField{
			{Name: "comment", Label: "备注", Kind: domain.ActionFieldTextarea},
		}}
		if action == "change" {
			form.Submits = []domain.ActionSubmit{{Label: "保存", Status: "active"}, {Label: "保存暂不提交", Status: "draft"}}
		}
		callback(form, "")
	}
	props.OnRunItemAction = func(_ domain.Item, action string, _ map[string][]string, _ string, submit string, callback func(string)) {
		got = append(got, action+"="+submit)
		done = callback
	}
	app := startWorkbench(t, props)

	app.Press("id:item-list >> text:登录态失效")
	app.Settle()
	app.Press("id:item-action-change")
	app.Settle()
	app.Find("id:item-action-form")
	app.Find("id:item-action-tip")
	app.Find("id:confirm-item-action >> text:保存")
	app.Find("id:confirm-item-action-draft >> text:保存暂不提交")
	if app.Exists("id:confirm-item-action >> text:提交") {
		t.Fatal("with page submit buttons the primary must use the page label")
	}

	app.Press("id:confirm-item-action-draft")
	app.Settle()
	if len(got) != 1 || got[0] != "change=draft" {
		t.Fatalf("submits = %v, want [change=draft]", got)
	}
	app.Post(func() { done("『评审人员』不能为空") })
	app.Settle()
	app.Find("id:item-action-form-submit-error")

	app.Press("id:confirm-item-action")
	app.Settle()
	if len(got) != 2 || got[1] != "change=active" {
		t.Fatalf("submits = %v, want the primary to submit active", got)
	}
	app.Post(func() { done("") })
	app.Settle()
	app.WaitForGone("id:item-action-form", time.Second)

	// 普通表单：一个「提交」按钮，不带按钮状态。
	app.Press("id:item-list >> text:登录页样式错乱")
	app.Settle()
	app.Press("id:item-action-resolve")
	app.Settle()
	app.Find("id:confirm-item-action >> text:提交")
	if app.Exists("id:confirm-item-action-draft") {
		t.Fatal("a plain form must not show page submit buttons")
	}
	app.Press("id:confirm-item-action")
	app.Settle()
	if len(got) != 3 || got[2] != "resolve=" {
		t.Fatalf("submits = %v, want the plain form to submit without a button status", got)
	}
	app.Post(func() { done("") })
	app.Settle()
}
