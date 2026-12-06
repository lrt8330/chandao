package ui

import (
	"fmt"
	"strings"

	"chandao/zentaotray/internal/domain"
)

// directActions 是请求即执行的操作：禅道没有表单页，地址一被请求就执行。
// 详情页给了链接才提供（见 itemActionCatalog 的 linkOnly）。
//
// 按对象分：禅道待办的开始、完成、激活、关闭没有表单页，任务同名的开始、关闭
// 却是表单。
var directActions = map[domain.ItemType]map[string]bool{
	domain.ItemTask:  {"confirmStoryChange": true},
	domain.ItemStory: {"recall": true},
	domain.ItemTodo:  {"start": true, "finish": true, "activate": true, "close": true},
}

func isDirectAction(itemType domain.ItemType, action string) bool {
	for name := range directActions[itemType] {
		if name == action {
			return true
		}
	}
	return false
}

// directActionText 是请求即执行的操作在确认框里的说明，写的是禅道 22.7 的
// 实际效果（task::confirmStoryChange、story::recall、todo 的四个状态操作）。
func directActionText(item domain.Item, action string) string {
	switch {
	case action == "confirmStoryChange":
		return "将直接在禅道确认研发需求的变动：任务记下需求的最新版本，「需求已变更」的提示随之消失。"
	case action == "recall" && strings.EqualFold(strings.TrimSpace(item.Status), "changing"):
		return "将直接在禅道撤销这条需求的变更：内容回退到变更前的版本，状态回到「激活」。"
	case action == "recall":
		return "将直接在禅道撤销这条需求的评审：需求回到「草稿」，可以改完再提交评审。"
	case item.Type == domain.ItemTodo && action == "start":
		return "将直接在禅道把这条待办标为「进行中」。"
	case item.Type == domain.ItemTodo && action == "finish":
		return "将直接在禅道把这条待办标为「已完成」。"
	case item.Type == domain.ItemTodo && action == "close":
		return "将直接在禅道关闭这条待办（已完成 → 已关闭）。"
	case item.Type == domain.ItemTodo && action == "activate":
		return "将直接在禅道激活这条待办：回到「未开始」。"
	}
	return fmt.Sprintf("将直接在禅道执行「%s %s：%s」。", itemTypeLabel(item.Type), item.ID, item.Title)
}

// convertEntry 是详情操作栏里的一条转化入口：从这条事项出发再建一条。
type convertEntry struct {
	// id 是入口的名字（toStory、toTask、createTask、copy），测试里按它找按钮。
	id    string
	label string
	// kind 是要建的对象，ctx 是新建的来路。
	kind domain.ItemType
	ctx  domain.CreateContext
	// scope 是已经知道的范围（复制建在原执行 / 产品下，Bug 转需求建在原产品
	// 下），空表示让用户选执行（Bug 转任务、需求建任务）。scopeLabel 是它的
	// 名字，取自详情里的「所属执行」「所属产品」。
	scope      string
	scopeLabel string
}

// itemConvertEntries 按禅道 22.7 详情页的入口列出这条事项的转化：
//
//   - Bug：转需求（只对激活的 Bug；保存后禅道自动关闭它）、转任务、转用例（保存后
//     用例的「相关 Bug」里有它，Bug 本身不变）、复制 Bug；
//   - 需求：建任务（只对激活的需求，禅道的 createtask 规则）、复制需求；
//   - 任务：复制任务。
//
// 范围取自详情的「所属产品 / 所属执行」（见 domain.DetailScope），读不到的
// 入口不给：转需求、转用例要带产品的新建页，复制要建在原范围里。
func itemConvertEntries(item domain.Item, detail domain.ItemDetail) []convertEntry {
	status := strings.ToLower(strings.TrimSpace(item.Status))
	if item.ID == "" {
		return nil
	}
	switch item.Type {
	case domain.ItemBug:
		var entries []convertEntry
		if status == "active" && detail.Scope.Product != "" {
			entries = append(entries, convertEntry{id: "toStory", label: "转需求", kind: domain.ItemStory,
				ctx:        domain.CreateContext{FromBug: item.ID, Branch: detail.Scope.Branch},
				scope:      detail.Scope.Product,
				scopeLabel: detail.Scope.ProductLabel})
		}
		entries = append(entries, convertEntry{id: "toTask", label: "转任务", kind: domain.ItemTask,
			ctx: domain.CreateContext{FromBug: item.ID}})
		// 禅道的「建用例」不按 Bug 的状态限制（testcase::create 在 Bug 详情里一直
		// 可点）。
		if detail.Scope.Product != "" {
			entries = append(entries, convertEntry{id: "toCase", label: "转用例", kind: domain.ItemTestCase,
				ctx:        domain.CreateContext{FromBug: item.ID, Branch: detail.Scope.Branch},
				scope:      detail.Scope.Product,
				scopeLabel: detail.Scope.ProductLabel})
		}
		if detail.Scope.Product != "" {
			entries = append(entries, convertEntry{id: "copy", label: "复制 Bug", kind: domain.ItemBug,
				ctx:        domain.CreateContext{CopyOf: item.ID, Branch: detail.Scope.Branch},
				scope:      detail.Scope.Product,
				scopeLabel: detail.Scope.ProductLabel})
		}
		return entries
	case domain.ItemStory:
		var entries []convertEntry
		if status == "active" {
			entries = append(entries, convertEntry{id: "createTask", label: "建任务", kind: domain.ItemTask,
				ctx: domain.CreateContext{FromStory: item.ID}})
		}
		if detail.Scope.Product != "" {
			entries = append(entries, convertEntry{id: "copy", label: "复制需求", kind: domain.ItemStory,
				ctx:        domain.CreateContext{CopyOf: item.ID},
				scope:      detail.Scope.Product,
				scopeLabel: detail.Scope.ProductLabel})
		}
		return entries
	case domain.ItemTask:
		if detail.Scope.Execution == "" {
			return nil
		}
		return []convertEntry{{id: "copy", label: "复制任务", kind: domain.ItemTask,
			ctx:        domain.CreateContext{CopyOf: item.ID},
			scope:      detail.Scope.Execution,
			scopeLabel: detail.Scope.ExecutionLabel}}
	}
	return nil
}
