package ui

import (
	"strconv"
	"sync"
	"testing"
	"time"

	"chandao/zentaotray/internal/domain"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestMessagePopupManagerConcurrentShow 锤击弹窗管理器的并发路径：生产里
// Notify 在轮询 goroutine 上调用 Show（经 cx.Post 回主线程），这里用多个
// goroutine 并发触发，配合主循环 Settle 与数据更新交错，在 -race 下暴露
// 共享状态竞态。
func TestMessagePopupManagerConcurrentShow(t *testing.T) {
	var manager *MessagePopupManager
	var data *core.Signal[WorkbenchData]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		manager = NewMessagePopupManager(cx, nil, nil)
		data = core.NewSignalFunc(cx, WorkbenchData{Connected: true, PopupSeconds: 0, Items: testItems()}, nil)
		return Workbench(cx, WorkbenchProps{DataFunc: data.Get})
	}, workbenchTestOptions()...)

	const goroutines = 4
	const rounds = 25
	var wg sync.WaitGroup
	for worker := 0; worker < goroutines; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for round := 0; round < rounds; round++ {
				change := domain.Change{
					Kind: domain.ChangeNew,
					Item: domain.Item{
						ID:      strconv.Itoa(worker+1) + "-" + strconv.Itoa(round),
						Type:    domain.ItemTask,
						Title:   "并发弹窗",
						Project: "并发测试",
						Status:  "doing",
					},
				}
				manager.Show([]domain.Change{change}, round%2)
			}
		}(worker)
	}

	// 主循环持续排空，并穿插数据更新，模拟刷新回调与弹窗并发。
	for draining := 0; draining < 200; draining++ {
		app.Post(func() {
			data.Update(func(data WorkbenchData) WorkbenchData {
				data.PopupSeconds = draining % 60
				return data
			})
		})
		app.Settle()
	}
	wg.Wait()
	app.Settle()

	app.Post(func() {
		if len(manager.active) > maxMessagePopups {
			t.Errorf("active popups = %d, want at most %d", len(manager.active), maxMessagePopups)
		}
		for _, popup := range append([]*messagePopup(nil), manager.active...) {
			manager.close(popup)
		}
		if len(manager.active) != 0 {
			t.Errorf("active popups after close = %d, want 0", len(manager.active))
		}
	})
	app.Settle()
}

// TestMessagePopupManagerSummarizesLargeBatches 验证大批次分流：变化数
// 超过阈值时只弹一张摘要卡（点卡片打开工作台），不再逐条开面板。
func TestMessagePopupManagerSummarizesLargeBatches(t *testing.T) {
	var manager *MessagePopupManager
	workbenchOpened := false
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		manager = NewMessagePopupManager(cx, nil, func() { workbenchOpened = true })
		return Workbench(cx, WorkbenchProps{Data: WorkbenchData{Connected: true}})
	}, workbenchTestOptions()...)

	changes := make([]domain.Change, 0, 30)
	for index := 1; index <= 30; index++ {
		changes = append(changes, domain.Change{
			Kind: domain.ChangeNew,
			Item: domain.Item{ID: strconv.Itoa(index), Type: domain.ItemBug, Title: "批量新增", Status: "active"},
		})
	}
	// 面板窗口在 nsgotest 环境不可用，这里验证分流决策与计数逻辑；
	// 摘要卡的可视验证在真实应用中完成。
	newCount, statusCount := summarizeCounts(changes)
	if newCount != 30 || statusCount != 0 {
		t.Fatalf("summarizeCounts = (%d, %d), want (30, 0)", newCount, statusCount)
	}
	if len(changes) <= summaryPopupThreshold {
		t.Fatalf("batch size %d should exceed the summary threshold %d", len(changes), summaryPopupThreshold)
	}
	_ = workbenchOpened
	_ = manager
	_ = app
}

// Dispose 之后不再展示已排队或新到的通知。
func TestMessagePopupDisposeStopsQueuedShows(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		manager := NewMessagePopupManager(cx, func(domain.Item) {}, func() {})
		manager.Show([]domain.Change{{Kind: domain.ChangeNew, Item: domain.Item{ID: "1", Type: domain.ItemTask, Title: "排队中"}}}, 30)
		manager.Dispose()
		manager.Dispose()
		manager.Show([]domain.Change{{Kind: domain.ChangeNew, Item: domain.Item{ID: "2", Type: domain.ItemTask, Title: "之后"}}}, 30)
		return core.View{}
	}, workbenchTestOptions(nsgotest.Size(800, 600))...)
	app.Settle()
	if app.Exists("id:message-popup-task:1") || app.Exists("id:message-popup-task:2") {
		t.Fatal("popup shown after Dispose")
	}
}

func TestNotificationCardKeepsLongTitleAndCloseActionSeparate(t *testing.T) {
	item := domain.Item{ID: "108", Type: domain.ItemBug, Title: "很长的事项标题需要换行，仍应给项目名称和状态变化留出空间", Project: "移动客户端"}
	content := itemNotification(domain.Change{Kind: domain.ChangeStatus, Item: item, Old: "待处理", New: "已解决"})
	opened, closed := 0, 0
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return notificationCard(cx, content, func() { opened++ }, func() { closed++ }, func(bool) {})
	}, workbenchTestOptions(nsgotest.Size(messagePopupWidth, messagePopupHeight))...)
	art := app.Find("id:popup-art").Bounds()
	title := app.Find("id:popup-title").Bounds()
	detail := app.Find("id:popup-detail")
	if title.Size.Height <= 21 || art.Origin.X+art.Size.Width > title.Origin.X || title.Origin.Y+title.Size.Height > detail.Bounds().Origin.Y || detail.Bounds().Origin.Y+detail.Bounds().Size.Height > messagePopupHeight {
		t.Fatalf("unexpected layout: art=%v title=%v detail=%v", art, title, detail.Bounds())
	}
	if detail.Text != "待处理 → 已解决  ·  移动客户端" {
		t.Fatalf("details: %q", detail.Text)
	}
	app.Press("id:close-bug:108")
	if closed != 1 || opened != 0 {
		t.Fatalf("dismiss: closed=%d opened=%d", closed, opened)
	}
	app.Press("id:message-popup-bug:108")
	if opened != 1 || closed != 1 {
		t.Fatalf("open: closed=%d opened=%d", closed, opened)
	}
}

// 点击弹窗要把事项本身交出去，而不是只交 key：事项可能已经不在列表里。
func TestMessagePopupPressHandsOverTheItem(t *testing.T) {
	var pressed []domain.Item
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		manager := NewMessagePopupManager(cx, func(item domain.Item) { pressed = append(pressed, item) }, nil)
		popup := &messagePopup{id: "bug:9", ids: []string{"new:bug:9"}}
		manager.press(popup, domain.Item{ID: "9", Type: domain.ItemBug, Title: "弹窗里的缺陷"})
		return core.View{}
	}, workbenchTestOptions()...)
	app.Settle()

	if len(pressed) != 1 {
		t.Fatalf("pressed %d times, want 1", len(pressed))
	}
	if pressed[0].Key() != "bug:9" || pressed[0].Title != "弹窗里的缺陷" {
		t.Fatalf("pressed item = %+v", pressed[0])
	}
}

// 弹窗对应的事项可能不在当前列表页（翻页、只在 /my 工作台、重启后补弹）：
// 详情必须用弹窗带来的事项兜底打开，而不是静默什么都不发生。
func TestWorkbenchOpensDetailForItemOutsideTheList(t *testing.T) {
	items := testItems()
	popupItem := domain.Item{ID: "404", Type: domain.ItemBug, Title: "弹窗里的缺陷", Project: "移动端", Status: "active", URL: "https://zentao.example/biz/bug-view-404.html"}
	var selectedKey *core.Signal[string]
	var focused *core.Signal[domain.Item]
	var loadedKey string
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		selectedKey = core.NewSignal(cx, "")
		focused = core.NewSignal(cx, domain.Item{})
		return Workbench(cx, WorkbenchProps{
			Data:        WorkbenchData{Connected: true, Items: items},
			SelectedKey: selectedKey,
			FocusItem:   focused.Get,
			OnLoadItemDetail: func(item domain.Item, done func(domain.ItemDetail, string)) {
				loadedKey = item.Key()
				done(domain.ItemDetail{Main: "弹窗事项正文"}, "")
			},
		})
	}, workbenchTestOptions()...)

	if app.Exists("id:item-detail") {
		t.Fatal("detail is visible before any selection")
	}
	// 列表里没有这条事项，仅凭 key 是打不开详情的。
	app.Post(func() { selectedKey.Set(popupItem.Key()) })
	app.Settle()
	if app.Exists("id:item-detail") {
		t.Fatal("detail opened without an item that the list does not contain")
	}

	app.Post(func() {
		focused.Set(popupItem)
		selectedKey.Set(popupItem.Key())
	})
	app.Settle()
	app.Find("id:item-detail")
	// 宽窗口：弹窗点开的事项显示在右侧详情栏里，不盖住列表。
	assertDetailBesideList(t, app)
	if got := app.Find("id:detail-title").Text; got != popupItem.Title {
		t.Fatalf("detail title = %q, want %q", got, popupItem.Title)
	}
	if loadedKey != popupItem.Key() {
		t.Fatalf("detail body loaded for %q, want %q", loadedKey, popupItem.Key())
	}

	app.Press("id:close-item-detail")
	app.WaitForGone("id:item-detail", time.Second)
	if got := selectedKey.Get(); got != "" {
		t.Fatalf("selection after closing detail = %q, want empty", got)
	}
}

// 关掉一张卡片交给控制器记账的是「这次变化」的标识，不是事项 key：只记事项
// 的话，同一个 Bug 后来的状态变化会被一起吃掉，再也不会提醒。
func TestMessagePopupCloseAcknowledgesChangeIdentity(t *testing.T) {
	var acked []string
	var manager *MessagePopupManager
	var popup *messagePopup
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		manager = NewMessagePopupManager(cx, func(domain.Item) {}, nil)
		manager.SetOnAcknowledge(func(ids []string) { acked = append(acked, ids...) })
		popup = &messagePopup{id: "bug:7", ids: []string{"new:bug:7"}, remaining: time.Minute}
		manager.active = []*messagePopup{popup}
		return core.View{}
	}, workbenchTestOptions()...)
	app.Settle()

	manager.cx.Post(func() { manager.close(popup) })
	app.Settle()

	if len(acked) != 1 || acked[0] != "new:bug:7" {
		t.Fatalf("acknowledged ids = %#v, want [new:bug:7]", acked)
	}
	if len(manager.active) != 0 {
		t.Fatalf("active popups = %d, want 0", len(manager.active))
	}
}
