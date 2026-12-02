package ui

import (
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
	props.OnRunItemAction = func(item domain.Item, action string, fields map[string]string, done func(string)) {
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
	props.OnRunItemAction = func(item domain.Item, action string, fields map[string]string, done func(string)) {
		called = true
	}
	app := startWorkbench(t, props)

	app.Press("id:item-list >> text:登录页样式错乱")
	app.Settle()
	app.Find("id:item-action-resolve")
	app.Find("id:item-action-close")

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
		OnRunItemAction: func(domain.Item, string, map[string]string, func(string)) {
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
	props.OnRunItemAction = func(_ domain.Item, _ string, _ map[string]string, callback func(string)) { calls++; done = callback }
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

// 「开始」不再是简单确认框：弹出与禅道一致的工时表单，预填操作页字段，
// 提交时把指派、实际开始、总计消耗、预计剩余与备注一起交给后台。
func TestStartActionFormPrefillsAndSubmits(t *testing.T) {
	props := WorkbenchProps{Data: WorkbenchData{Connected: true, Items: []domain.Item{
		{ID: "108", Type: domain.ItemTask, Title: "开始表单任务", Project: "示例项目", Status: "wait", URL: "https://zentao.example.invalid/biz/task-view-108.html"},
	}}}
	loaded := 0
	props.OnLoadItemActionFields = func(_ domain.Item, action string, done func(map[string]string, string)) {
		loaded++
		if action != "start" {
			t.Errorf("loaded action = %q, want start", action)
		}
		done(map[string]string{
			"assignedTo":  "alice",
			"realStarted": "2026-12-02 09:40:24",
			"consumed":    "2",
			"left":        "6",
			"comment":     "来自禅道",
		}, "")
	}
	var gotItem domain.Item
	var gotAction string
	var gotFields map[string]string
	calls := 0
	props.OnRunItemAction = func(item domain.Item, action string, fields map[string]string, done func(string)) {
		calls++
		gotItem, gotAction, gotFields = item, action, fields
		done("")
	}
	app := startWorkbench(t, props)

	app.Press("id:item-list >> text:开始表单任务")
	app.Settle()
	app.Press("id:item-action-start")
	app.Settle()
	app.Find("id:item-action-start-form")
	if loaded != 1 {
		t.Fatalf("form fields loaded %d times, want 1", loaded)
	}
	if got := app.Find("id:start-assigned-to").Text; got != "alice" {
		t.Errorf("assigned-to prefilled %q, want alice", got)
	}
	// 实际开始拆成 NSGo 日历 + 时/分/秒选择器，日期与时刻都以文本可见。
	app.Find("id:start-real-date >> text:2026-12-02")
	app.Find("id:start-real-hour >> text:09")
	app.Find("id:start-real-minute >> text:40")
	app.Find("id:start-real-second >> text:24")
	if got := app.Find("id:start-consumed").Text; got != "2" {
		t.Errorf("consumed prefilled %q, want 2", got)
	}
	if got := app.Find("id:start-left").Text; got != "6" {
		t.Errorf("left prefilled %q, want 6", got)
	}

	app.Clear("id:start-comment")
	app.Type("id:start-comment", "开始执行")
	app.Press("id:confirm-item-action-form")
	app.Settle()

	if calls != 1 {
		t.Fatalf("action calls = %d, want 1", calls)
	}
	if gotItem.Key() != "task:108" || gotAction != "start" {
		t.Fatalf("submitted %s %s", gotItem.Key(), gotAction)
	}
	want := map[string]string{
		"assignedTo":  "alice",
		"realStarted": "2026-12-02 09:40:24",
		"consumed":    "2",
		"left":        "6",
		"comment":     "开始执行",
	}
	for key, value := range want {
		if gotFields[key] != value {
			t.Errorf("submitted %s = %q, want %q", key, gotFields[key], value)
		}
	}
	app.WaitForGone("id:item-action-start-form", time.Second)
}

// 工时填了非数字：在表单内提示并阻止提交。
func TestStartActionFormRejectsInvalidHours(t *testing.T) {
	props := WorkbenchProps{Data: WorkbenchData{Connected: true, Items: []domain.Item{
		{ID: "108", Type: domain.ItemTask, Title: "开始表单任务", Project: "示例项目", Status: "wait", URL: "https://zentao.example.invalid/biz/task-view-108.html"},
	}}}
	calls := 0
	props.OnRunItemAction = func(domain.Item, string, map[string]string, func(string)) { calls++ }
	app := startWorkbench(t, props)

	app.Press("id:item-list >> text:开始表单任务")
	app.Settle()
	app.Press("id:item-action-start")
	app.Settle()
	app.Clear("id:start-consumed")
	app.Type("id:start-consumed", "abc")
	app.Press("id:confirm-item-action-form")
	app.Settle()

	if calls != 0 {
		t.Fatalf("invalid form submitted %d times", calls)
	}
	app.Find("text:总计消耗请填写不小于 0 的数字。")
	app.Find("id:item-action-start-form")
}

// 在「时」面板里选中数字：面板可滚动展开在弹窗内，点选不会关掉整个弹窗，
// 选中值回写到实际开始。
func TestStartActionFormClockPickerKeepsDialog(t *testing.T) {
	props := WorkbenchProps{Data: WorkbenchData{Connected: true, Items: []domain.Item{
		{ID: "108", Type: domain.ItemTask, Title: "时钟面板任务", Project: "示例项目", Status: "wait", URL: "https://zentao.example.invalid/biz/task-view-108.html"},
	}}}
	props.OnLoadItemActionFields = func(_ domain.Item, _ string, done func(map[string]string, string)) {
		done(map[string]string{"realStarted": "2026-12-02 09:40:24", "assignedTo": "alice"}, "")
	}
	var gotFields map[string]string
	props.OnRunItemAction = func(_ domain.Item, _ string, fields map[string]string, done func(string)) {
		gotFields = fields
		done("")
	}
	app := startWorkbench(t, props)

	app.Press("id:item-list >> text:时钟面板任务")
	app.Settle()
	app.Press("id:item-action-start")
	app.Settle()
	app.Press("id:start-real-hour")
	app.Settle()
	app.Find("id:start-clock-list")
	app.Press("id:start-clock-hour-20")
	app.Settle()

	app.Find("id:item-action-start-form")
	app.Find("id:start-real-hour >> text:20")

	app.Press("id:confirm-item-action-form")
	app.Settle()
	if gotFields["realStarted"] != "2026-12-02 20:40:24" {
		t.Fatalf("realStarted = %q, want 2026-12-02 20:40:24", gotFields["realStarted"])
	}
}
