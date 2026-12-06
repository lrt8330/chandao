package ui

import (
	"slices"
	"testing"
	"time"

	"chandao/zentaotray/internal/domain"
)

// 筛选条件的口径：已延期与禅道一致，优先级可以多选，截止日期有三种口径；
// 条件可以叠加。
func TestListOptionsFilterItems(t *testing.T) {
	today := time.Date(2026, 12, 6, 10, 0, 0, 0, time.Local)
	overdue := domain.Item{ID: "1", Type: domain.ItemTask, Status: "doing", Deadline: "2026-12-01", Pri: 1}
	soon := domain.Item{ID: "2", Type: domain.ItemTask, Status: "doing", Deadline: "2026-12-10", Pri: 2}
	later := domain.Item{ID: "3", Type: domain.ItemBug, Status: "active", Deadline: "2027-01-05", Pri: 3}
	plain := domain.Item{ID: "4", Type: domain.ItemStory, Status: "active"}
	for _, tc := range []struct {
		name     string
		options  listOptions
		want     []string
		count    int
		describe []string
	}{
		{"不筛不排", listOptions{}, []string{"1", "2", "3", "4"}, 0, nil},
		{"只看已延期", listOptions{overdue: true}, []string{"1"}, 1, []string{"已延期"}},
		{"P1 和 P2", listOptions{pri: 1<<1 | 1<<2}, []string{"1", "2"}, 1, []string{"P1 P2"}},
		{"一周内到期", listOptions{deadline: deadlineWeek}, []string{"2"}, 1, []string{"一周内到期"}},
		{"有截止日期", listOptions{deadline: deadlineSet}, []string{"1", "2", "3"}, 1, []string{"有截止日期"}},
		{"没填截止日期", listOptions{deadline: deadlineUnset}, []string{"4"}, 1, []string{"无截止日期"}},
		{"已延期的 P3：没有", listOptions{overdue: true, pri: 1 << 3}, nil, 2, []string{"已延期", "P3"}},
		{"筛选加排序", listOptions{overdue: true, sort: sortDeadline}, []string{"1"}, 1, []string{"已延期", "按截止日期排序"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			for _, item := range []domain.Item{overdue, soon, later, plain} {
				if tc.options.matches(item, today) {
					got = append(got, item.ID)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("matches = %v, want %v", got, tc.want)
			}
			if tc.options.filterCount() != tc.count {
				t.Fatalf("filterCount() = %d, want %d", tc.options.filterCount(), tc.count)
			}
			if !slices.Equal(tc.options.describe(), tc.describe) {
				t.Fatalf("describe() = %v, want %v", tc.options.describe(), tc.describe)
			}
			// 只有排序、没有筛选时不算「有筛选条件」，但同样要在整份列表上生效。
			filtered := tc.options.filtered()
			active := tc.options.Active()
			if filtered != (tc.count > 0) || active != (tc.count > 0 || tc.options.sort != sortDefault) {
				t.Fatalf("filtered/Active = %v/%v", filtered, active)
			}
		})
	}
}

// 排序：默认与禅道一致（Bug、需求、任务，各自按编号倒序）；按优先级、截止
// 日期、更新时间时三类混排，最要紧的在前，没有值（没填截止日期、没有优先级）
// 的排在最后。
func TestSortListItemsPutsUrgentFirst(t *testing.T) {
	items := func() []domain.Item {
		return []domain.Item{
			{ID: "5", Type: domain.ItemTask, Status: "doing", Deadline: "2026-12-20", Pri: 3, UpdatedAt: "2026-12-01 10:00:00"},
			{ID: "7", Type: domain.ItemTask, Status: "doing", Deadline: "", Pri: 1, UpdatedAt: "2026-12-05 10:00:00"},
			{ID: "3", Type: domain.ItemBug, Status: "active", Deadline: "2026-12-08", Pri: 2, UpdatedAt: "2026-12-04 10:00:00"},
			{ID: "9", Type: domain.ItemStory, Status: "active", Pri: 0, UpdatedAt: "2026-12-06 10:00:00"},
			{ID: "1", Type: domain.ItemBug, Status: "active", Deadline: "2026-12-08", Pri: 2, UpdatedAt: "2026-12-03 10:00:00"},
		}
	}
	for _, tc := range []struct {
		name string
		by   listSort
		want []string
	}{
		{"默认", sortDefault, []string{"3", "1", "9", "7", "5"}},
		{"优先级", sortPriority, []string{"7", "3", "1", "5", "9"}},
		{"截止日期", sortDeadline, []string{"3", "1", "5", "7", "9"}},
		{"更新时间", sortUpdated, []string{"9", "7", "3", "1", "5"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := items()
			sortListItems(got, tc.by)
			var ids []string
			for _, item := range got {
				ids = append(ids, item.ID)
			}
			if !slices.Equal(ids, tc.want) {
				t.Fatalf("order = %v, want %v", ids, tc.want)
			}
		})
	}
}

// 截止日期在列表里省掉当年的年份；别的年份写全。
func TestShortDeadline(t *testing.T) {
	today := time.Date(2026, 12, 6, 10, 0, 0, 0, time.Local)
	for _, tc := range []struct{ deadline, want string }{
		{"2026-12-10", "12-10"},
		{"2027-01-05", "2027-01-05"},
		{"", ""},
		{"2026-12-10 00:00:00", "2026-12-10 00:00:00"},
	} {
		if got := shortDeadline(tc.deadline, today); got != tc.want {
			t.Errorf("shortDeadline(%q) = %q, want %q", tc.deadline, got, tc.want)
		}
	}
}
