package main

import (
	"testing"

	"chandao/zentaotray/internal/domain"
)

func bugItem(id, status string) domain.Item {
	return domain.Item{ID: id, Type: domain.ItemBug, Status: status, Title: "鸿蒙元服务 " + id}
}

// 「我的工作」轮询不能拿「和上一轮做差集」当新增：列表因为翻页边界、服务端
// 返回残页或重新排序暂时少了几条，再回来时不该重新弹一遍——用户早就关过了。
func TestMyWorkChangesReportsEachItemOnlyOnce(t *testing.T) {
	seen := make(map[string]string)
	known := map[string]string{}
	firstCycle := map[string]domain.Item{
		"bug:74185": bugItem("74185", "active"),
		"bug:74188": bugItem("74188", "active"),
	}

	// 首轮只建立基线。
	if changes := myWorkChanges(seen, known, firstCycle, true); len(changes) != 0 {
		t.Fatalf("first cycle changes = %#v, want none", changes)
	}
	// 列表整体空了一轮（残页/翻页边界），再回来不算新增。
	myWorkChanges(seen, known, map[string]domain.Item{}, false)
	if changes := myWorkChanges(seen, known, firstCycle, false); len(changes) != 0 {
		t.Fatalf("reappeared items reported as new: %#v", changes)
	}
	// 真正第一次见到的事项仍然要报。
	arrived := map[string]domain.Item{
		"bug:74185": bugItem("74185", "active"),
		"bug:74188": bugItem("74188", "active"),
		"bug:74192": bugItem("74192", "active"),
	}
	changes := myWorkChanges(seen, known, arrived, false)
	if len(changes) != 1 || changes[0].Kind != domain.ChangeNew || changes[0].Item.ID != "74192" {
		t.Fatalf("new item changes = %#v, want only bug:74192", changes)
	}
	// 状态变化要报，且带上旧状态。
	resolved := bugItem("74192", "resolved")
	changes = myWorkChanges(seen, known, map[string]domain.Item{"bug:74192": resolved}, false)
	if len(changes) != 1 || changes[0].Kind != domain.ChangeStatus || changes[0].Old != "active" || changes[0].New != "resolved" {
		t.Fatalf("status change = %#v, want active → resolved", changes)
	}
}

// 主轮询基线里已有的事项，「我的工作」轮询不再重复报：同一个 Bug 被两条通道
// 各弹一次，是「刚点关闭又弹出来」的另一半原因。
func TestMyWorkChangesSkipsItemsTheMainPollTracks(t *testing.T) {
	seen := make(map[string]string)
	known := map[string]string{"bug:74190": "active"}
	current := map[string]domain.Item{"bug:74190": bugItem("74190", "active")}

	if changes := myWorkChanges(seen, known, current, true); len(changes) != 0 {
		t.Fatalf("first cycle changes = %#v, want none", changes)
	}
	if changes := myWorkChanges(seen, known, current, false); len(changes) != 0 {
		t.Fatalf("tracked item reported by the my-work watcher: %#v", changes)
	}
	// 状态变化同样交给主轮询报，这里不重复。
	changed := map[string]domain.Item{"bug:74190": bugItem("74190", "resolved")}
	if changes := myWorkChanges(seen, known, changed, false); len(changes) != 0 {
		t.Fatalf("tracked status change reported by the my-work watcher: %#v", changes)
	}
	// 主轮询还没看到它时（比如只在「我创建的」里），仍然照报。
	untracked := map[string]domain.Item{"bug:74191": bugItem("74191", "active")}
	changes := myWorkChanges(seen, known, untracked, false)
	if len(changes) != 1 || changes[0].Item.ID != "74191" {
		t.Fatalf("untracked item changes = %#v, want bug:74191", changes)
	}
}
