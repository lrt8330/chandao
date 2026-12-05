package ui

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"chandao/zentaotray/internal/infrastructure/notifyhistory"
)

// 左侧导航栏的「通知」是右侧内容区的一页：进去时读通知历史，全部标为已读
// 照旧生效；页面没有关闭按钮，回「全部指派」时收起。
func TestSidebarOpensNotifyHistoryPage(t *testing.T) {
	store, err := notifyhistory.Open(filepath.Join(t.TempDir(), "notify.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()
	at := time.Date(2026, 11, 28, 9, 30, 0, 0, time.Local)
	if err := store.Append(context.Background(), at, []notifyhistory.Entry{
		{Kind: "new", ItemType: "bug", ItemID: "7", Title: "弹窗压测-Bug-0001", Project: "并发压测产品", NewStatus: "active"},
		{Kind: "status", ItemType: "task", ItemID: "9", Title: "完成任务", Project: "Web 平台", OldStatus: "doing", NewStatus: "done"},
	}); err != nil {
		t.Fatalf("Append: %v", err)
	}

	props := WorkbenchProps{Data: WorkbenchData{Connected: true}}
	props.NotifyHistory = store
	app := startWorkbench(t, props)
	app.Press("id:nav-notify")
	app.Settle()
	app.Find("id:notify-history")
	app.Find("text:\"弹窗压测-Bug-0001\"")
	app.Find("text:\"完成任务\"")
	// 标题行报未读数。
	app.Find("text:未读 2 条。最近已通知的变化记录（本地保留，最多 100 条）。")
	if !app.Find("id:nav-notify").Props.Selected {
		t.Fatal("「通知」is not marked selected on its page")
	}
	if app.Exists("id:workbench-list") || app.Exists("id:close-notify-history") {
		t.Fatal("the notify page must replace the list and have no close button")
	}

	app.Press("id:mark-notifications-read")
	app.Settle()
	if unread, _ := store.UnreadCount(context.Background()); unread != 0 {
		t.Fatalf("unread after mark-all-read = %d, want 0", unread)
	}
	app.Find("text:最近已通知的变化记录（本地保留，最多 100 条）。")

	app.Press("id:nav-assigned")
	app.Settle()
	app.WaitForGone("id:notify-history", time.Second)
	app.Find("id:workbench-list")
}

// 已读状态改变但条数不变时，列表必须重绘；否则行上会残留未读点。
func TestHistoryEntriesCompareContent(t *testing.T) {
	at := time.Now()
	read := []notifyhistory.Entry{{ID: 1, Time: at, Kind: "new", Title: "a", Read: true}}
	unread := []notifyhistory.Entry{{ID: 1, Time: at, Kind: "new", Title: "a"}}
	if sameHistoryEntries(read, unread) {
		t.Fatal("entries differing only in read state compared equal")
	}
	if !sameHistoryEntries(read, read) {
		t.Fatal("identical entries compared different")
	}
}

// 每次进入这一页都重读：停在别的页时到达的通知，再进来能看到；停在这一页
// 时到达的，按「刷新」看到。
func TestNotificationHistoryReloadsOnEntry(t *testing.T) {
	store, err := notifyhistory.Open(filepath.Join(t.TempDir(), "notify.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()
	props := WorkbenchProps{Data: WorkbenchData{Connected: true}, NotifyHistory: store}
	app := startWorkbench(t, props)

	app.Press("id:nav-notify")
	app.Settle()
	app.Find("id:notify-history-empty")
	app.Press("id:nav-assigned")
	app.Settle()

	at := time.Now()
	appendEntry := func(itemID, title string) {
		t.Helper()
		if err := store.Append(context.Background(), at, []notifyhistory.Entry{
			{Kind: "new", ItemType: "bug", ItemID: itemID, Title: title, Project: "Web 平台", NewStatus: "active"},
		}); err != nil {
			t.Fatalf("Append: %v", err)
		}
	}
	appendEntry("11", "打开后才到")
	app.Press("id:nav-notify")
	app.Settle()
	app.Find(`text:"打开后才到"`)

	appendEntry("12", "停在页面上时到达")
	if app.Exists(`text:"停在页面上时到达"`) {
		t.Fatal("an entry that arrived while the page was open showed up without a refresh")
	}
	app.Press("id:notify-refresh")
	app.Settle()
	app.Find(`text:"停在页面上时到达"`)
	app.Find("text:未读 2 条。最近已通知的变化记录（本地保留，最多 100 条）。")
}

func TestWorkbenchHidesNotifyHistoryWithoutStore(t *testing.T) {
	app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{Connected: true}})
	if app.Exists("id:nav-notify") {
		t.Fatal("notify history row is visible without a store")
	}
}
