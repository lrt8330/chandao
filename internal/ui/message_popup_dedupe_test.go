package ui

import (
	"testing"
	"time"

	"chandao/zentaotray/internal/domain"
)

// 主列表轮询与「我的工作」轮询各自算变化，同一个 Bug 会被两边各报一次。
// 用户关掉第一个弹窗后，第二个通道再到时必须被抑制，否则就是「刚关掉又
// 弹出来」。
func TestPopupDropsAcknowledgedChanges(t *testing.T) {
	manager := &MessagePopupManager{}
	bug := domain.Item{ID: "74131", Type: domain.ItemBug, Title: "开票记录显示空白"}
	acknowledged := domain.Change{Kind: domain.ChangeNew, Item: bug}.NotificationID()
	manager.rememberAcknowledged([]string{acknowledged})

	if kept := manager.dropAcknowledged([]domain.Change{{Kind: domain.ChangeNew, Item: bug}}); len(kept) != 0 {
		t.Fatalf("acknowledged change kept: %#v", kept)
	}
	other := domain.Item{ID: "74132", Type: domain.ItemBug, Title: "开票提示重叠"}
	if kept := manager.dropAcknowledged([]domain.Change{{Kind: domain.ChangeNew, Item: other}}); len(kept) != 1 {
		t.Fatalf("unrelated change dropped: %#v", kept)
	}

	// 抑制窗口过后仍然要能提醒（用户关掉的是这次弹窗，不是这个事项）。
	manager.acknowledged[acknowledged] = time.Now().Add(-acknowledgeSuppressWindow - time.Second)
	if kept := manager.dropAcknowledged([]domain.Change{{Kind: domain.ChangeStatus, Item: bug}}); len(kept) != 1 {
		t.Fatalf("change after window dropped: %#v", kept)
	}
	if _, still := manager.acknowledged[acknowledged]; still {
		t.Fatal("expired acknowledgement not cleaned up")
	}
}

// 同一事项已经在弹时不再关掉重开：面板会闪一下又出来，看着像重复弹窗。
func TestPopupDoesNotReopenActiveItem(t *testing.T) {
	manager := &MessagePopupManager{}
	manager.active = []*messagePopup{{id: "bug:74131", ids: []string{"new:bug:74131"}}}
	manager.show(domain.Change{Kind: domain.ChangeStatus, Item: domain.Item{ID: "74131", Type: domain.ItemBug}}, 0)
	if len(manager.active) != 1 {
		t.Fatalf("active popups = %d, want 1", len(manager.active))
	}
}

// 关掉一张卡片只该确认它代表的那次变化：同一个 Bug 的新增和后来的状态变化
// 是两件事，关掉「新增」不能顺带把状态变化也吃掉。
func TestPopupAcknowledgesOnlyTheChangesItShows(t *testing.T) {
	bug := domain.Item{ID: "74131", Type: domain.ItemBug, Title: "开票记录显示空白"}
	added := domain.Change{Kind: domain.ChangeNew, Item: bug}
	resolved := domain.Change{Kind: domain.ChangeStatus, Item: bug, Old: "active", New: "resolved"}
	if added.NotificationID() == resolved.NotificationID() {
		t.Fatalf("new and status change share an id: %s", added.NotificationID())
	}
	manager := &MessagePopupManager{}
	manager.rememberAcknowledged([]string{added.NotificationID()})
	if kept := manager.dropAcknowledged([]domain.Change{resolved}); len(kept) != 1 {
		t.Fatalf("status change dropped by the new-change acknowledgement: %#v", kept)
	}
}
