package domain

import "strings"

// 「我的」页的列表来自禅道地盘的两个栏目。
const (
	// MyListWork 是「待处理」：指派给我的任务、研发需求、Bug。
	MyListWork = "work"
	// MyListContribute 是「贡献」：我创建的、我解决的、我指派的……
	MyListContribute = "contribute"
	// MyListTodo 是地盘的「待办」栏目：禅道待办只有这一张列表，地址是
	// my&f=todo&browseType=…（undone 未完成、all 未关闭）。
	MyListTodo = "todo"
)

// MyListView 是禅道地盘里的一张列表：某个栏目（待处理 / 贡献）下、某一类事项
// 的一种浏览方式。浏览方式对应禅道的 browseType（assignedTo、openedBy、
// resolvedBy、assignedBy……），地址是
// my&f={栏目}&mode={类型}&browseType={浏览方式}。
type MyListView struct {
	Source     string
	Kind       ItemType
	BrowseType string
	// Unconfirmed 只留未确认的 Bug。禅道没有对应的浏览方式，「需要我确认的
	// Bug」是从「指派给我」里筛出来的（见 Item.Unconfirmed）。
	Unconfirmed bool
}

// Validate 检查列表的定义是否完整。浏览方式按名字拼进地址，只认字母。
func (v MyListView) Validate() bool {
	switch v.Kind {
	case ItemTodo:
		// 待办只有地盘「待办」这一个来源，浏览方式是 undone / all。
		return v.Source == MyListTodo && !v.Unconfirmed && browseTypeName(v.BrowseType)
	case ItemTask, ItemBug, ItemStory, ItemTestCase, ItemTestTask:
	default:
		return false
	}
	if v.Source != MyListWork && v.Source != MyListContribute {
		return false
	}
	if !browseTypeName(v.BrowseType) {
		return false
	}
	return !v.Unconfirmed || (v.Kind == ItemBug && v.Source == MyListWork && v.BrowseType == "assignedTo")
}

// Key 是这张列表的名字（如 work/bug/assignedTo、contribute/task/openedBy），用作
// 日志、错误信息与操作复核的基线名。
func (v MyListView) Key() string {
	key := v.Source + "/" + string(v.Kind) + "/" + v.BrowseType
	if v.Unconfirmed {
		key += "?unconfirmed"
	}
	return key
}

// browseTypeName 表示浏览方式是个只含字母的名字（它要拼进地址）。
func browseTypeName(browseType string) bool {
	return browseType != "" && strings.Trim(browseType, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ") == ""
}

// MyListScope 是「我的」页某一类事项下的一份范围。ID 多数就是禅道的浏览方式
// （assignedTo、openedBy、resolvedBy……）；unconfirmed 例外：禅道没有「未确认」
// 这种浏览方式，它是从「指派给我」里筛出来的。Source 是这张列表在地盘的哪个
// 栏目里；禅道待办不分栏目，固定是 MyListTodo。Label 是界面与 MCP 里显示的
// 名字。
type MyListScope struct {
	ID     string
	Label  string
	Source string
}

// myListScopes 按事项类型列出「范围」，第一项是该页签的默认范围。顺序照禅道
// 地盘的浏览方式栏（22.7）：先是「待处理」的指派给我，再是「贡献」里的各种。
// 禅道待办、用例、测试单的范围名与 browseType 取自地盘页签自己的链接（禅道的
// module/my/lang/zh-cn.php：用例「指派给我」是 assigntome、「我建的用例」是
// openedbyme，测试单「我参与的」是 wait、「已测测试单」是 done）。界面与 MCP
// 共用这一份。
var myListScopes = map[ItemType][]MyListScope{
	ItemTask: {
		{"assignedTo", "指派给我", MyListWork}, {"openedBy", "我创建的", MyListContribute}, {"finishedBy", "我完成的", MyListContribute},
		{"myInvolved", "我参与的", MyListContribute}, {"closedBy", "我关闭的", MyListContribute}, {"canceledBy", "我取消的", MyListContribute},
		{"assignedBy", "我指派的", MyListContribute},
	},
	ItemStory: {
		{"assignedTo", "指派给我", MyListWork}, {"openedBy", "我创建的", MyListContribute}, {"reviewedBy", "我评审过", MyListContribute},
		{"closedBy", "我关闭的", MyListContribute}, {"assignedBy", "我指派的", MyListContribute},
	},
	ItemBug: {
		{"assignedTo", "指派给我", MyListWork}, {"unconfirmed", "需要我确认", MyListWork}, {"openedBy", "我创建的", MyListContribute},
		{"resolvedBy", "我解决的", MyListContribute}, {"closedBy", "我关闭的", MyListContribute}, {"assignedBy", "我指派的", MyListContribute},
	},
	// 禅道待办的地盘页签：指派给我（全部未关闭的）、未完成、待定、今日、本周、本月。
	ItemTodo: {
		{"undone", "未完成", MyListTodo}, {"all", "指派给我", MyListTodo}, {"today", "今日", MyListTodo},
		{"thisWeek", "本周", MyListTodo}, {"thisMonth", "本月", MyListTodo}, {"future", "待定", MyListTodo},
	},
	ItemTestCase: {
		{"assigntome", "指派给我", MyListWork}, {"openedbyme", "我创建的", MyListContribute},
	},
	ItemTestTask: {
		{"wait", "我参与的", MyListWork}, {"done", "已测测试单", MyListContribute},
	},
}

// MyListScopes 返回某一类事项在「我的」页的范围清单，第一项是默认范围；这类
// 事项没有地盘列表（或类型不认识）时为 nil。返回的是共享的切片，不要改。
func MyListScopes(kind ItemType) []MyListScope { return myListScopes[kind] }

// MyListScopeOf 返回某一类事项下指定范围的清单项（名字不分大小写）；清单里
// 没有这个名字时 ok 为 false。外部给的输入（如 MCP 的参数）先过这一关，不
// 让随意的名字拼进地址。
func MyListScopeOf(kind ItemType, scope string) (MyListScope, bool) {
	for _, entry := range myListScopes[kind] {
		if strings.EqualFold(entry.ID, scope) {
			return entry, true
		}
	}
	return MyListScope{}, false
}

// MyListDefaultScope 返回某一类事项默认的范围（清单的第一项）；没有清单的
// （如「项目」页签）按 assignedTo。
func MyListDefaultScope(kind ItemType) string {
	if scopes := myListScopes[kind]; len(scopes) > 0 {
		return scopes[0].ID
	}
	return "assignedTo"
}

// MyListViewFor 把「类型 + 范围」翻成要读的地盘列表（范围见 MyListScopes）：
// 「需要我确认」从待处理的 Bug 里筛；清单里没有的范围按「指派给我在待处理里，
// 其余在贡献里」处理。
func MyListViewFor(kind ItemType, scope string) MyListView {
	if scope == "unconfirmed" {
		return MyListView{Source: MyListWork, Kind: kind, BrowseType: "assignedTo", Unconfirmed: true}
	}
	for _, entry := range myListScopes[kind] {
		if entry.ID == scope {
			return MyListView{Source: entry.Source, Kind: kind, BrowseType: scope}
		}
	}
	source := MyListContribute
	if scope == "assignedTo" {
		source = MyListWork
	}
	return MyListView{Source: source, Kind: kind, BrowseType: scope}
}
