package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"chandao/zentaotray/internal/domain"
)

// 禅道只读：详情里不给禅道操作和备注，换成一条说明；在禅道打开这些只读
// 入口照常。关掉只读后，已经开着的详情跟着把操作放回来。
func TestReadOnlyDetailHidesActionsAndComment(t *testing.T) {
	items := []domain.Item{
		{ID: "108", Type: domain.ItemTask, Title: "并发压测-任务", Project: "示例项目", Status: "doing", UpdatedAt: "2026-11-27 10:30:00", URL: "https://zentao.example.invalid/biz/task-view-108.html"},
	}
	calls := 0
	var state *core.Signal[WorkbenchData]
	props := WorkbenchProps{
		DataFunc:         func() WorkbenchData { return state.Get() },
		OnOpenURL:        func(string) {},
		OnRunItemAction:  func(domain.Item, string, map[string][]string, string, string, func(string)) { calls++ },
		OnAddItemComment: func(domain.Item, string, []core.File, func(string)) { calls++ },
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		state = core.NewSignalFunc(cx, WorkbenchData{Connected: true, ReadOnly: true, Items: items}, nil)
		return Workbench(cx, props)
	}, workbenchTestOptions()...)

	app.Press("id:item-list >> text:并发压测-任务")
	app.Settle()
	app.Find("id:item-detail")
	app.Find("id:item-readonly")
	app.Find("text:只读模式：这个禅道只看不改")
	for _, id := range []string{"item-action-finish", "item-action-pause", "item-action-cancel", "add-item-comment"} {
		if app.Exists("id:" + id) {
			t.Fatalf("read-only detail still offers %s", id)
		}
	}
	app.Find("id:open-zentao")
	if calls != 0 {
		t.Fatalf("a write callback was triggered in read-only mode: %d", calls)
	}

	app.Post(func() { state.Set(WorkbenchData{Connected: true, Items: items}) })
	app.Settle()
	if app.Exists("id:item-readonly") {
		t.Fatal("the read-only notice stays after read-only mode was turned off")
	}
	app.Find("id:item-action-finish")
	app.Find("id:add-item-comment")
}

// 设置里的只读开关切换后立即交给运行时，不必点保存；勾选状态跟着工作台
// 数据走，保存失败时给出原因，开关自己弹回去。
func TestSettingsReadOnlySwitchAppliesImmediately(t *testing.T) {
	var state *core.Signal[WorkbenchData]
	var requested []bool
	var report func(string)
	props := WorkbenchProps{
		DataFunc: func() WorkbenchData { return state.Get() },
		OnReadOnly: func(readOnly bool, done func(string)) {
			requested = append(requested, readOnly)
			report = done
		},
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		state = core.NewSignalFunc(cx, WorkbenchData{Connected: true, PollSeconds: 60, NotificationsEnabled: true, PopupSeconds: 8}, nil)
		return Workbench(cx, props)
	}, workbenchTestOptions()...)

	app.Press("id:open-settings")
	app.Settle()
	app.Find("id:settings-dialog")
	if app.Find("id:readonly-mode").Props.Checked {
		t.Fatal("read-only switch is on for a writable instance")
	}
	app.Find("text:打开后这个禅道只看不改：不提交禅道操作和备注，CLI 自动处理与写回也不可用。")

	app.Press("id:readonly-mode")
	app.Settle()
	if len(requested) != 1 || !requested[0] {
		t.Fatalf("read-only requests = %v, want one request to turn it on", requested)
	}
	// 运行时还没把新状态推回来：开关仍是关。保存失败时显示原因。
	if app.Find("id:readonly-mode").Props.Checked {
		t.Fatal("the switch flipped before the runtime confirmed")
	}
	app.Post(func() { report("只读开关保存失败，请检查数据目录的写入权限。") })
	app.Settle()
	app.Find("id:readonly-error")
	app.Find("text:只读开关保存失败，请检查数据目录的写入权限。")

	// 运行时确认后开关打开，说明换成「已打开」。
	app.Press("id:readonly-mode")
	app.Settle()
	if len(requested) != 2 || !requested[1] {
		t.Fatalf("read-only requests = %v, want a second request to turn it on", requested)
	}
	app.Post(func() {
		state.Update(func(data WorkbenchData) WorkbenchData {
			data.ReadOnly = true
			return data
		})
		report("")
	})
	app.Settle()
	if !app.Find("id:readonly-mode").Props.Checked {
		t.Fatal("the switch did not follow the confirmed read-only state")
	}
	app.Find("text:已打开：这个禅道只看不改，不提交禅道操作和备注，CLI 自动处理与写回也不可用。")
	if app.Exists("id:readonly-error") {
		t.Fatal("the earlier save error is still shown after a successful switch")
	}

	// 关掉：再请求一次，运行时推回后开关弹回。
	app.Press("id:readonly-mode")
	app.Settle()
	if len(requested) != 3 || requested[2] {
		t.Fatalf("read-only requests = %v, want a third request to turn it off", requested)
	}
}

// 智能体页的「写回禅道备注」是写操作：禅道只读时不可用。
func TestAgentRunsPageReadOnlyDisablesWriteBack(t *testing.T) {
	writebacks := 0
	app := startWorkbench(t, WorkbenchProps{
		Data: WorkbenchData{Connected: true, PollSeconds: 60, ReadOnly: true, AgentRuns: []AgentRunView{
			{ItemKey: "task-998", Status: "timeout", Message: "等待结果超时。"},
		}},
		OnWriteBackComment: func(done func(string)) { writebacks++; done("") },
	})
	app.Press("id:nav-agents")
	app.Settle()
	if !app.Find("id:writeback-agent-comment").Props.Disabled {
		t.Fatal("write-back is offered while the instance is read-only")
	}
	if writebacks != 0 {
		t.Fatalf("write-back was triggered %d times in read-only mode", writebacks)
	}
}
