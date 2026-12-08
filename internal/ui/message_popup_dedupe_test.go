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
	manager.rememberAcknowledged([]string{bug.Key()})

	if kept := manager.dropAcknowledged([]domain.Change{{Kind: domain.ChangeNew, Item: bug}}); len(kept) != 0 {
		t.Fatalf("acknowledged change kept: %#v", kept)
	}
	other := domain.Item{ID: "74132", Type: domain.ItemBug, Title: "开票提示重叠"}
	if kept := manager.dropAcknowledged([]domain.Change{{Kind: domain.ChangeNew, Item: other}}); len(kept) != 1 {
		t.Fatalf("unrelated change dropped: %#v", kept)
	}

	// 抑制窗口过后仍然要能提醒（用户关掉的是这次弹窗，不是这个事项）。
	manager.acknowledged[bug.Key()] = time.Now().Add(-acknowledgeSuppressWindow - time.Second)
	if kept := manager.dropAcknowledged([]domain.Change{{Kind: domain.ChangeStatus, Item: bug}}); len(kept) != 1 {
		t.Fatalf("change after window dropped: %#v", kept)
	}
	if _, still := manager.acknowledged[bug.Key()]; still {
		t.Fatal("expired acknowledgement not cleaned up")
	}
}

// 同一事项已经在弹时不再关掉重开：面板会闪一下又出来，看着像重复弹窗。
func TestPopupDoesNotReopenActiveItem(t *testing.T) {
	manager := &MessagePopupManager{}
	manager.active = []*messagePopup{{id: "bug:74131", keys: []string{"bug:74131"}}}
	manager.show(domain.Change{Kind: domain.ChangeStatus, Item: domain.Item{ID: "74131", Type: domain.ItemBug}}, 0)
	if len(manager.active) != 1 {
		t.Fatalf("active popups = %d, want 1", len(manager.active))
	}
}
