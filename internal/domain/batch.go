package domain

// 批量操作：列表里多选同类事项后一次提交，走禅道的批量接口（task / bug /
// story 的 batch* 方法）。只收不需要表单页的那几个——禅道列表的批量栏对它们
// 是直接提交编号清单；需求的批量关闭、Bug 的批量激活要先填一张表单页，
// 不在这里，用单条操作。
const (
	BatchAssignTo = "assignTo"
	BatchCancel   = "cancel"
	BatchClose    = "close"
	BatchConfirm  = "confirm"
	BatchResolve  = "resolve"
	BatchReview   = "review"
)

// BatchAction 是一种对象的一个批量操作。
type BatchAction struct {
	// ID 是操作名（BatchAssignTo 这些），Label 是按钮上的文字。
	ID, Label string
}

// BatchActions 按禅道 22.7 各列表批量栏的顺序列出某种对象支持的批量操作；
// 不支持批量的对象返回空。
func BatchActions(itemType ItemType) []BatchAction {
	switch itemType {
	case ItemTask:
		return []BatchAction{
			{ID: BatchAssignTo, Label: "指派"},
			{ID: BatchClose, Label: "关闭"},
			{ID: BatchCancel, Label: "取消"},
		}
	case ItemBug:
		return []BatchAction{
			{ID: BatchAssignTo, Label: "指派"},
			{ID: BatchConfirm, Label: "确认"},
			{ID: BatchResolve, Label: "解决"},
			{ID: BatchClose, Label: "关闭"},
		}
	case ItemStory:
		return []BatchAction{
			{ID: BatchAssignTo, Label: "指派"},
			{ID: BatchReview, Label: "评审"},
		}
	}
	return nil
}

// CanBatch 表示这种对象支持这个批量操作。
func CanBatch(itemType ItemType, action string) bool {
	for _, candidate := range BatchActions(itemType) {
		if candidate.ID == action {
			return true
		}
	}
	return false
}
