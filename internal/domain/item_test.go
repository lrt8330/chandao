package domain

import (
	"testing"
	"time"
)

// 「已延期」的口径与禅道欢迎总览一致：截止日期早于今天的、未开始/进行中的
// 任务与激活的 Bug；暂停的任务、已解决/已关闭的不算，需求没有截止日期。
func TestItemOverdueFollowsZentaoDelayedRule(t *testing.T) {
	today := time.Date(2026, 12, 6, 10, 0, 0, 0, time.Local)
	for _, tc := range []struct {
		name string
		item Item
		want bool
	}{
		{"过期的进行中任务", Item{Type: ItemTask, Status: "doing", Deadline: "2026-12-05"}, true},
		{"过期的未开始任务", Item{Type: ItemTask, Status: "wait", Deadline: "2026-11-30"}, true},
		{"截止日就是今天", Item{Type: ItemTask, Status: "doing", Deadline: "2026-12-06"}, false},
		{"还没到期", Item{Type: ItemTask, Status: "doing", Deadline: "2026-12-07"}, false},
		{"没填截止日期", Item{Type: ItemTask, Status: "doing"}, false},
		{"暂停的任务", Item{Type: ItemTask, Status: "pause", Deadline: "2026-12-05"}, false},
		{"已完成的任务", Item{Type: ItemTask, Status: "done", Deadline: "2026-12-05"}, false},
		{"过期的激活 Bug", Item{Type: ItemBug, Status: "active", Deadline: "2026-12-05"}, true},
		{"已解决的 Bug", Item{Type: ItemBug, Status: "resolved", Deadline: "2026-12-05"}, false},
		{"已关闭的 Bug", Item{Type: ItemBug, Status: "closed", Deadline: "2026-12-05"}, false},
		{"需求没有截止日期", Item{Type: ItemStory, Status: "active", Deadline: "2026-12-05"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.item.Overdue(today); got != tc.want {
				t.Fatalf("Overdue() = %v, want %v", got, tc.want)
			}
		})
	}
}

// 「一周内到期」：截止日期落在今天到第七天之间（含两端），已延期的另算；
// 优先级的写法只有 1–4 才有。
func TestItemDueSoonAndPriorityLabel(t *testing.T) {
	today := time.Date(2026, 12, 6, 10, 0, 0, 0, time.Local)
	for _, tc := range []struct {
		name  string
		item  Item
		due   bool
		label string
	}{
		{"今天到期", Item{Type: ItemTask, Status: "doing", Deadline: "2026-12-06", Pri: 1}, true, "P1"},
		{"第七天到期", Item{Type: ItemTask, Status: "doing", Deadline: "2026-12-13", Pri: 4}, true, "P4"},
		{"第八天到期", Item{Type: ItemTask, Status: "doing", Deadline: "2026-12-14", Pri: 3}, false, "P3"},
		{"已经延期", Item{Type: ItemTask, Status: "doing", Deadline: "2026-12-01", Pri: 2}, false, "P2"},
		{"没填截止日期", Item{Type: ItemBug, Status: "active", Pri: 0}, false, ""},
		{"行里没有的优先级", Item{Type: ItemBug, Status: "active", Deadline: "2026-12-10", Pri: 7}, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.item.DueSoon(today); got != tc.due {
				t.Fatalf("DueSoon() = %v, want %v", got, tc.due)
			}
			if got := tc.item.PriorityLabel(); got != tc.label {
				t.Fatalf("PriorityLabel() = %q, want %q", got, tc.label)
			}
		})
	}
}
