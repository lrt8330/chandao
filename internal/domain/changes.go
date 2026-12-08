package domain

import "sort"

type ChangeKind string

const (
	ChangeNew    ChangeKind = "new"
	ChangeStatus ChangeKind = "status"
)

type Change struct {
	Kind ChangeKind
	Item Item
	Old  string
	New  string
}

// NotificationID 是一条变化的稳定标识：新增按事项只算一次，状态变化按「事项 +
// 新状态」算一次。用户关掉某条提醒后，任何通道（主列表轮询、「我的工作」轮询）
// 再检出同一个变化都能按同一个标识认出来，不再重弹。
func (c Change) NotificationID() string {
	if c.Kind == ChangeStatus {
		return "status:" + c.Item.Key() + ":" + c.New
	}
	return "new:" + c.Item.Key()
}

func DetectChanges(previous, current map[string]Item, first bool) []Change {
	if first {
		return nil
	}

	var changes []Change
	for key, item := range current {
		previousItem, exists := previous[key]
		switch {
		case !exists:
			changes = append(changes, Change{Kind: ChangeNew, Item: item})
		case previousItem.Status != item.Status:
			changes = append(changes, Change{
				Kind: ChangeStatus,
				Item: item,
				Old:  previousItem.Status,
				New:  item.Status,
			})
		}
	}

	sort.Slice(changes, func(i, j int) bool {
		return changes[i].Item.Key() < changes[j].Item.Key()
	})
	return changes
}
