package domain

// ActionCreate 是新建事项的操作名。任务、需求、Bug 的新建页与操作页是同一
// 类表单，界面上按同一个操作对待，只是不对应已有的事项。
const ActionCreate = "create"

// CreateScope 是新建事项的范围：任务建在某个执行下，需求、Bug 与用例建在某个
// 产品下。禅道待办不属于任何产品或执行，新建时没有范围（见 CreateNeedsScope）。
type CreateScope struct {
	// ID 是执行或产品的编号。
	ID string
	// Label 是执行或产品的名字。
	Label string
	// Note 是跟在名字后面的提示：执行所属的项目、产品所属的项目集。没有
	// 时为空。
	Note string
}

// CreateScopeLabel 是某种对象新建时范围的名字：任务叫「执行」，需求、Bug 与
// 用例叫「产品」。
func CreateScopeLabel(itemType ItemType) string {
	if itemType == ItemTask {
		return "执行"
	}
	return "产品"
}

// CreateScopeField 是新建页上代表范围的字段名：任务是 execution，需求、Bug
// 与用例是 product。禅道按提交内容里的这个字段决定新事项建在哪里。没有范围
// 的对象（禅道待办）返回空串。
func CreateScopeField(itemType ItemType) string {
	if !CreateNeedsScope(itemType) {
		return ""
	}
	if itemType == ItemTask {
		return "execution"
	}
	return "product"
}

// CanCreate 表示这类事项能不能在应用里新建：任务、需求、Bug、用例，以及不属于
// 任何产品或执行的禅道待办。测试单的新建要在产品下再选执行与提测构建（级联的
// 下拉），这里不做。
func CanCreate(itemType ItemType) bool {
	switch itemType {
	case ItemTask, ItemBug, ItemStory, ItemTestCase, ItemTodo:
		return true
	}
	return false
}

// CreateNeedsScope 表示这类对象新建时要先选范围（任务的执行、需求与 Bug 的
// 产品）。禅道待办记在当前账号名下，没有范围，打开新建页直接填表。
func CreateNeedsScope(itemType ItemType) bool {
	return itemType != ItemTodo && CanCreate(itemType)
}

// CreateContext 是新建页的来路：带着一条已有事项打开禅道的新建页时，标题、
// 描述、指派给这些从那条事项带过来（22.7 实机）。零值是从工具栏直接新建。
type CreateContext struct {
	// FromBug 从这个 Bug 转需求、建任务或转用例。转需求保存后禅道自动关闭这条
	// Bug（关闭原因「转为需求」）；建任务保存后 Bug 记下转到的任务；转用例保存
	// 后用例的「相关 Bug」里有这条 Bug，Bug 本身不变。
	FromBug string
	// FromStory 从这个需求建任务：新任务关联到这条需求。
	FromStory string
	// CopyOf 复制这个事项：标题、描述、工时等原样带过来，保存后是一条新事项。
	CopyOf string
	// Branch 是来路事项所在产品的分支编号，产品开了分支时才有；没有时是 0。
	Branch string
}

// IsZero 表示不带任何来路。
func (c CreateContext) IsZero() bool {
	return c.FromBug == "" && c.FromStory == "" && c.CopyOf == ""
}

// ValidFor 核对来路与要建的对象对得上：一次只带一条来路事项，任务可以从
// Bug、需求来或复制任务，需求可以从 Bug 来或复制需求，用例可以从 Bug 来，
// Bug 只能复制。
func (c CreateContext) ValidFor(itemType ItemType) bool {
	if c.FromBug != "" && c.FromStory != "" || c.FromBug != "" && c.CopyOf != "" || c.FromStory != "" && c.CopyOf != "" {
		return false
	}
	switch {
	case c.FromBug != "":
		return itemType == ItemTask || itemType == ItemStory || itemType == ItemTestCase
	case c.FromStory != "":
		return itemType == ItemTask
	case c.CopyOf != "":
		return itemType == ItemTask || itemType == ItemStory || itemType == ItemBug
	}
	return CanCreate(itemType)
}

// Source 返回来路事项的类型与编号；不带来路时 ok 为 false。复制的来路与要
// 建的对象同类，所以 itemType（要建的对象）也传进来。
func (c CreateContext) Source(itemType ItemType) (source ItemType, id string, ok bool) {
	switch {
	case c.FromBug != "":
		return ItemBug, c.FromBug, true
	case c.FromStory != "":
		return ItemStory, c.FromStory, true
	case c.CopyOf != "":
		return itemType, c.CopyOf, true
	}
	return "", "", false
}
