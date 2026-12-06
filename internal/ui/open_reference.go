package ui

import (
	"fmt"
	"strconv"
	"strings"

	"chandao/zentaotray/internal/domain"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// itemReference 是搜索框里的一个精确编号：类型加编号。
type itemReference struct {
	itemType domain.ItemType
	id       string
}

// itemReferenceOf 解析搜索框里的精确编号。带类型前缀的写法（bug:108）在
// 任何类型筛选下都算；只写 #108 时类型取当前的类型筛选，「全部」下说不准
// 是哪一类，不算。禅道待办、用例、测试单也能按编号打开（todo:5、testcase:5、
// testtask:2），只是没有只写 # 编号的写法（它们不在类型筛选里）。其余搜索词
// 都返回 false。
func itemReferenceOf(query string, filter itemFilter) (itemReference, bool) {
	if kind, id, ok := strings.Cut(query, ":"); ok {
		if domain.ItemType(kind).Known() && isItemNumber(id) {
			return itemReference{itemType: domain.ItemType(kind), id: id}, true
		}
		return itemReference{}, false
	}
	if id, ok := strings.CutPrefix(query, "#"); ok && filter != itemFilterAll && isItemNumber(id) {
		return itemReference{itemType: domain.ItemType(filter), id: id}, true
	}
	return itemReference{}, false
}

// isItemNumber 判断是不是一个正整数编号：纯数字，不带正负号。
func isItemNumber(id string) bool {
	number, err := strconv.Atoi(id)
	return err == nil && number > 0 && !strings.ContainsAny(id, "+-")
}

// openReferenceRow 是空列表里「按编号打开」的入口：搜索框写的是 bug:108
// 这类精确编号，而已加载的列表里没有它（在别的页、已完结、不是指派给
// 我的），可以直接按编号读详情。
func openReferenceRow(cx *core.Scope, ref itemReference, open func(domain.ItemType, string, func(domain.Item, string)), toaster *ui.Toaster) core.Node {
	busy := core.NewSignal(cx, false)
	errMessage := core.NewSignal(cx, "")
	return core.View{
		TestID: "open-reference",
		Style:  core.Style{AlignItems: core.AlignCenter, Gap: 8},
		Children: []core.Node{
			ui.Button{
				Text: fmt.Sprintf("直接打开 %s #%s", itemTypeLabel(ref.itemType), ref.id), TestID: "open-item-by-id",
				Variant: ui.ButtonOutline, Icon: lucide.ExternalLink,
				Busy: busy.Get, BusyLabel: "正在读取…",
				OnPress: func() {
					busy.Set(true)
					errMessage.Set("")
					open(ref.itemType, ref.id, func(item domain.Item, message string) {
						busy.Set(false)
						if message != "" {
							errMessage.Set(message)
							return
						}
						showFeedback(toaster, ui.ToastSuccess, "已打开", fmt.Sprintf("%s #%s", itemTypeLabel(item.Type), item.ID))
					})
				},
			},
			core.Show{When: func() bool { return errMessage.Get() != "" }, Then: func(cx *core.Scope) core.Node {
				return settingsError(cx, errMessage.Get, "open-item-by-id-error")
			}},
		},
	}
}
