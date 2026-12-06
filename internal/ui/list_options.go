package ui

import (
	"sort"
	"strconv"
	"strings"
	"time"

	"chandao/zentaotray/internal/domain"
)

// 列表的「筛选与排序」：比类型胶囊更细的条件（已延期、优先级、截止日期）和
// 排序。条件是对整份列表说的——按页模式下只要有条件或排序不是默认，列表就
// 用全量集本地筛、本地排（见 Workbench 的 filterActive）：只筛当前一页，会
// 让人以为别的页没有符合条件的记录。

// deadlineFilter 是按截止日期筛的几种口径。
type deadlineFilter string

const (
	deadlineAny   deadlineFilter = ""      // 不限
	deadlineWeek  deadlineFilter = "week"  // 一周内到期（不含已延期）
	deadlineSet   deadlineFilter = "set"   // 填了截止日期
	deadlineUnset deadlineFilter = "unset" // 没填截止日期
)

// listSort 是列表的排序。默认顺序与禅道一致；其余三种把 Bug、需求、任务
// 混在一起排，最要紧的在前。
type listSort string

const (
	sortDefault  listSort = ""
	sortPriority listSort = "priority" // 优先级高的在前
	sortDeadline listSort = "deadline" // 截止日期近的在前
	sortUpdated  listSort = "updated"  // 最近更新的在前
)

// listOptions 是当前的筛选与排序。字段都可比较（选中的优先级用位图），可以
// 整个放进信号里；零值不筛不排。
type listOptions struct {
	overdue  bool
	pri      uint8 // 第 N 位（1–4）表示选中了 PN
	deadline deadlineFilter
	sort     listSort
}

// filtered 表示有筛选条件；Active 连排序也算上：两者都要在整份列表上生效。
func (o listOptions) filtered() bool { return o.overdue || o.pri != 0 || o.deadline != deadlineAny }
func (o listOptions) Active() bool   { return o.filtered() || o.sort != sortDefault }

func (o listOptions) hasPriority(pri int) bool {
	return pri >= 1 && pri <= 8 && o.pri&(1<<pri) != 0
}

func (o listOptions) togglePriority(pri int) listOptions {
	if pri >= 1 && pri <= 8 {
		o.pri ^= 1 << pri
	}
	return o
}

// filterCount 是启用的筛选条件数（排序不算）。
func (o listOptions) filterCount() int {
	count := 0
	if o.overdue {
		count++
	}
	for pri := 1; pri <= 4; pri++ {
		if o.hasPriority(pri) {
			count++
			break
		}
	}
	if o.deadline != deadlineAny {
		count++
	}
	return count
}

// describe 列出生效的条件与排序，用在标题卡的说明行上。
func (o listOptions) describe() []string {
	var parts []string
	if o.overdue {
		parts = append(parts, "已延期")
	}
	var priorities []string
	for pri := 1; pri <= 4; pri++ {
		if o.hasPriority(pri) {
			priorities = append(priorities, "P"+strconv.Itoa(pri))
		}
	}
	if len(priorities) > 0 {
		parts = append(parts, strings.Join(priorities, " "))
	}
	switch o.deadline {
	case deadlineWeek:
		parts = append(parts, "一周内到期")
	case deadlineSet:
		parts = append(parts, "有截止日期")
	case deadlineUnset:
		parts = append(parts, "无截止日期")
	}
	if label := o.sort.Label(); label != "" {
		parts = append(parts, label)
	}
	return parts
}

// Label 返回排序在界面上的名字；默认排序没有名字。
func (by listSort) Label() string {
	switch by {
	case sortPriority:
		return "按优先级排序"
	case sortDeadline:
		return "按截止日期排序"
	case sortUpdated:
		return "按更新时间排序"
	}
	return ""
}

// matches 判断一条记录是否通过筛选。
func (o listOptions) matches(item domain.Item, today time.Time) bool {
	switch {
	case o.overdue && !item.Overdue(today):
		return false
	case o.pri != 0 && !o.hasPriority(item.Pri):
		return false
	}
	switch o.deadline {
	case deadlineWeek:
		return item.DueSoon(today)
	case deadlineSet:
		return item.Deadline != ""
	case deadlineUnset:
		return item.Deadline == ""
	}
	return true
}

// sortListItems 把筛出来的记录排成列表顺序：默认与禅道一致（Bug、需求、
// 任务，各自按编号倒序），其余最要紧的在前。
func sortListItems(items []domain.Item, by listSort) {
	if by == sortDefault {
		SortItemsForList(items)
		return
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		var first int
		switch by {
		case sortPriority:
			first = comparePriority(a, b)
			if first == 0 {
				first = compareDeadline(a, b)
			}
		case sortDeadline:
			first = compareDeadline(a, b)
			if first == 0 {
				first = comparePriority(a, b)
			}
		case sortUpdated:
			first = compareUpdated(a, b)
		}
		if first != 0 {
			return first < 0
		}
		if ri, rj := itemTypeRank(a.Type), itemTypeRank(b.Type); ri != rj {
			return ri < rj
		}
		return compareItemID(a.ID, b.ID) > 0
	})
}

// comparePriority 优先级小的在前；没有优先级的排在最后。
func comparePriority(a, b domain.Item) int {
	return compareRanked(a.Pri, b.Pri)
}

// compareDeadline 截止日期早的在前；没填的排在最后。
func compareDeadline(a, b domain.Item) int {
	return compareOptional(a.Deadline, b.Deadline)
}

// compareUpdated 最近更新的在前；没有更新时间的排在最后。
func compareUpdated(a, b domain.Item) int {
	return compareOptional(b.UpdatedAt, a.UpdatedAt)
}

// compareRanked 按数值升序，0（没有）排在最后。负数表示 a 在前。
func compareRanked(a, b int) int {
	switch {
	case a == b:
		return 0
	case a == 0:
		return 1
	case b == 0:
		return -1
	case a < b:
		return -1
	}
	return 1
}

// compareOptional 按字符串升序，空串排在最后。负数表示 a 在前。
func compareOptional(a, b string) int {
	switch {
	case a == b:
		return 0
	case a == "":
		return 1
	case b == "":
		return -1
	case a < b:
		return -1
	}
	return 1
}
