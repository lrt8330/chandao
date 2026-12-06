package ui

import (
	"fmt"
	"strings"

	"chandao/zentaotray/internal/domain"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// itemCreateController 新建任务、需求、Bug、用例与禅道待办。分两步：先选对象与
// 范围（任务建在执行下，需求、Bug 与用例建在产品下），再填禅道的新建页表单。
// 禅道待办没有范围，不进第一步。表单、附件栏、提交按钮（需求的「保存」「存为
// 草稿」）与操作表单是同一套，所以第二步用一个自己的 itemActionController，
// 把读写回调换成新建的那几个。
//
// 详情操作栏里的转化入口（Bug 转需求 / 转任务 / 转用例、需求建任务、复制）也走
// 这里：来路记在 ctx，范围已经知道时（复制、转需求、转用例）不选范围，直接进
// 表单。
type itemCreateController struct {
	props   WorkbenchProps
	toaster *ui.Toaster
	// open 是第一步（选对象与范围）的对话框开没开。
	open *core.Signal[bool]
	// kind 是选中的对象，scopeID 是选中的执行 / 产品编号（禅道待办为空）。
	kind    *core.Signal[domain.ItemType]
	scopeID *core.Signal[string]
	// scopes 是当前对象的范围清单：读取中、失败原因，或者清单本身。
	scopes *core.Signal[*createScopes]
	// lastScope 记每种对象上次建在了哪个范围，下次打开还选它。只在界面线程
	// 读写。
	lastScope map[domain.ItemType]string
	// request 让过期的读取结果作废（换对象、关掉再开之后才回来的那份）。
	request uint64
	// created 是刚建好的事项，新建表单收尾时拿它提示与打开。
	created domain.Item
	form    *itemActionController
	// ctx 是这次新建的来路，source 是来路的那条事项：从详情的转化入口进来
	// 时才有，提交前复核它没变；工具栏上的「新建」把它们清空。
	ctx    *core.Signal[domain.CreateContext]
	source *core.Signal[domain.Item]
	// afterCreate 在新建成功、提示发出之后调用（「我的」页用它重读当前的列表，
	// 刚建的禅道待办才出现在列表里）。只在界面线程调用。
	afterCreate func()
}

// createScopes 是范围清单的一次读取结果：loading 时还在读，errMessage 是
// 失败原因，list 是读到的清单。
type createScopes struct {
	loading    bool
	errMessage string
	list       []domain.CreateScope
}

func newItemCreateController(cx *core.Scope, props WorkbenchProps, toaster *ui.Toaster) *itemCreateController {
	c := &itemCreateController{
		props:     props,
		toaster:   toaster,
		open:      core.NewSignal(cx, false),
		kind:      core.NewSignal(cx, domain.ItemTask),
		scopeID:   core.NewSignal(cx, ""),
		scopes:    core.NewSignal(cx, &createScopes{}),
		lastScope: map[domain.ItemType]string{},
		ctx:       core.NewSignal(cx, domain.CreateContext{}),
		source:    core.NewSignal(cx, domain.Item{}),
	}
	// 新建表单用的是操作表单那一套，三个回调换成新建的：读哪张新建页、建
	// 完怎么收尾，都由这里的对象、范围与来路决定。
	createProps := props
	if props.OnLoadCreateForm != nil {
		createProps.OnLoadItemActionForm = func(item domain.Item, _, _ string, done func(domain.ActionForm, string)) {
			props.OnLoadCreateForm(item.Type, c.scopeID.Get(), c.ctx.Get(), done)
		}
	}
	if props.OnCreateItem != nil {
		createProps.OnRunItemAction = func(item domain.Item, _ string, fields map[string][]string, _, button string, done func(string)) {
			c.submit(item.Type, fields, nil, button, done)
		}
		createProps.OnRunItemActionWithFiles = func(item domain.Item, _ string, fields map[string][]string, files []core.File, _, button string, done func(string)) {
			c.submit(item.Type, fields, files, button, done)
		}
	}
	c.form = newItemActionController(cx, createProps, func() domain.Item { return domain.Item{} }, toaster, nil)
	c.form.back = c.backToScope
	c.form.onCreated = c.showCreated
	// 详情操作栏里的转化入口由这里的来路驱动：提示、标题按它变。
	c.form.convert = c.convert
	c.form.createContext = c.ctx.Get
	c.form.createTitle = func(item domain.Item) string { return createHeading(item.Type, c.ctx.Get()) }
	return c
}

// available 表示现在能不能新建：已登录、这个禅道不是只读的，并且运行时配了
// 新建的三个回调。只读的禅道不给入口，与详情里的禅道操作一致。
func (c *itemCreateController) available() bool {
	data := c.props.data()
	return !data.NeedsLogin && !data.ReadOnly &&
		c.props.OnLoadCreateScopes != nil && c.props.OnLoadCreateForm != nil && c.props.OnCreateItem != nil
}

// start 打开第一步。kind 是预选的对象（列表上正按这种类型筛选时），空或
// 不支持的类型按任务算。工具栏上的「新建」不带来路。
func (c *itemCreateController) start(kind domain.ItemType) {
	if !domain.CanCreate(kind) {
		kind = domain.ItemTask
	}
	c.form.closeForm()
	c.ctx.Set(domain.CreateContext{})
	c.source.Set(domain.Item{})
	c.kind.Set(kind)
	c.form.back = c.backToScope
	c.loadScopes()
	c.open.Set(true)
}

// backToScope 是新建表单里的「上一步」：退回去换对象或范围。
func (c *itemCreateController) backToScope() { c.open.Set(true) }

// convert 是详情操作栏里的转化入口（转需求、转任务、建任务、复制）：从 item
// 出发新建一条 entry.kind。范围已经知道时（复制建在原执行 / 产品下，Bug 转
// 需求建在原产品下）直接打开表单；要选执行的（Bug 转任务、需求建任务）先
// 选执行。
func (c *itemCreateController) convert(item domain.Item, entry convertEntry) {
	if !c.available() {
		return
	}
	c.form.closeForm()
	c.ctx.Set(entry.ctx)
	c.source.Set(item)
	c.kind.Set(entry.kind)
	if entry.scope != "" {
		// 范围是定的：没有可退回去的那一步。
		c.open.Set(false)
		c.form.back = nil
		c.scopeID.Set(entry.scope)
		label := entry.scopeLabel
		if label == "" {
			label = domain.CreateScopeLabel(entry.kind) + " #" + entry.scope
		}
		c.form.open(domain.Item{Type: entry.kind, Title: label}, itemActionDef{id: domain.ActionCreate, label: createHeading(entry.kind, entry.ctx)}, "")
		return
	}
	c.scopeID.Set("")
	c.form.back = c.backToScope
	c.loadScopes()
	c.open.Set(true)
}

// loadScopes 读取当前对象的范围清单。上次用过的范围还在清单里就沿用它，
// 否则选第一个：多数时候直接点「下一步」就行。禅道待办没有范围，清单里放
// 一个空的占位，下一步照常走。
func (c *itemCreateController) loadScopes() {
	kind := c.kind.Get()
	c.request++
	request := c.request
	if !domain.CreateNeedsScope(kind) {
		c.scopeID.Set("")
		c.scopes.Set(&createScopes{list: []domain.CreateScope{{}}})
		return
	}
	c.scopes.Set(&createScopes{loading: true})
	c.props.OnLoadCreateScopes(kind, func(list []domain.CreateScope, errMessage string) {
		if request != c.request || kind != c.kind.Get() {
			return
		}
		if errMessage != "" {
			c.scopes.Set(&createScopes{errMessage: errMessage})
			return
		}
		chosen := ""
		for _, scope := range list {
			if scope.ID == c.lastScope[kind] {
				chosen = scope.ID
			}
		}
		if chosen == "" && len(list) > 0 {
			chosen = list[0].ID
		}
		c.scopeID.Set(chosen)
		c.scopes.Set(&createScopes{list: list})
	})
}

// currentScope 是选中的范围；没选或清单里没有时 ok 为 false。没有范围的对象
// （禅道待办）总是 ok。
func (c *itemCreateController) currentScope() (domain.CreateScope, bool) {
	if !domain.CreateNeedsScope(c.kind.Get()) {
		return domain.CreateScope{}, true
	}
	id := c.scopeID.Get()
	for _, scope := range c.scopes.Get().list {
		if scope.ID != "" && scope.ID == id {
			return scope, true
		}
	}
	return domain.CreateScope{}, false
}

// chooseKind 换一种对象：范围清单重新读，范围跟着换。
func (c *itemCreateController) chooseKind(kind domain.ItemType) {
	if kind == c.kind.Get() || !domain.CanCreate(kind) {
		return
	}
	c.kind.Set(kind)
	c.scopeID.Set("")
	c.loadScopes()
}

// next 进到第二步：按选中的对象与范围打开禅道的新建页表单。
func (c *itemCreateController) next() {
	scope, ok := c.currentScope()
	if !ok {
		return
	}
	c.open.Set(false)
	// 新建表单上的「事项」是范围的占位：类型决定读哪张新建页，标题显示范围的
	// 名字（表单的说明一行写着「建在：…」）。
	c.form.open(domain.Item{Type: c.kind.Get(), Title: scope.Label},
		itemActionDef{id: domain.ActionCreate, label: createHeading(c.kind.Get(), c.ctx.Get())}, "")
}

// submit 提交新建表单。建成功时记下这次的范围，并把新事项留给表单收尾。
func (c *itemCreateController) submit(kind domain.ItemType, fields map[string][]string, files []core.File, button string, done func(string)) {
	// 从详情的转化入口进来时先复核来路事项：填表期间它变了（如 Bug 已被
	// 解决，不能再转需求）就不提交，与其它禅道操作一样。
	if message := c.sourceChanged(); message != "" {
		done(message)
		return
	}
	scopeID := c.scopeID.Get()
	createCtx := c.ctx.Get()
	c.props.OnCreateItem(kind, scopeID, createCtx, fields, files, button, func(item domain.Item, message string) {
		if message == "" {
			c.lastScope[kind] = scopeID
			c.created = item
		}
		done(message)
	})
}

// sourceChanged 返回来路事项已经变了的原因；没变、或不是从详情进来时为空。
func (c *itemCreateController) sourceChanged() string {
	source := c.source.Get()
	if source.ID == "" {
		return ""
	}
	from := itemTypeLabel(source.Type) + " #" + source.ID
	for _, item := range c.form.baseline() {
		if item.Key() != source.Key() {
			continue
		}
		if item.Status != source.Status {
			return from + " 的状态已变化，请刷新后从它的详情里重新选择转化。"
		}
		return ""
	}
	return from + " 已不在当前列表中，可能已被移除，请刷新后重试。"
}

// showCreated 在新建表单因成功关掉之后提示新事项；运行时已经选中它，详情
// 跟着打开。编号都没拿到时（详情读失败）只提示刷新。
func (c *itemCreateController) showCreated() {
	item := c.created
	heading := "已" + createHeading(item.Type, c.ctx.Get())
	c.created = domain.Item{}
	c.ctx.Set(domain.CreateContext{})
	c.source.Set(domain.Item{})
	if item.ID == "" {
		return
	}
	detail := strings.TrimSpace(item.Title)
	showFeedback(c.toaster, ui.ToastSuccess, heading, strings.TrimSpace(fmt.Sprintf("%s #%s %s", itemTypeLabel(item.Type), item.ID, detail)))
	if c.afterCreate != nil {
		c.afterCreate()
	}
}

// converting 表示这次新建是从详情的转化入口进来的（带着来路）。
func (c *itemCreateController) converting() bool { return !c.ctx.Get().IsZero() }

// convertDescription 是转化时第一步（选执行）对话框的说明。
func (c *itemCreateController) convertDescription() string {
	source := c.source.Get()
	from := itemTypeLabel(source.Type) + " #" + source.ID
	createCtx := c.ctx.Get()
	switch {
	case createCtx.FromBug != "" && c.kind.Get() == domain.ItemTestCase:
		return "从 " + from + " 转用例：用例建在所选的产品下，保存后用例的「相关 Bug」里有这条 Bug。"
	case createCtx.FromBug != "":
		return "从 " + from + " 转任务：任务建在所选的执行下，保存后这条 Bug 记下转到的任务。"
	case createCtx.FromStory != "":
		return "从 " + from + " 建任务：任务关联到这条需求，建在所选的执行下。"
	}
	return "从 " + from + " 新建" + itemTypeLabel(c.kind.Get()) + "。"
}

// createKinds 是「新建」对话框里能选的对象，按这个顺序排。
var createKinds = []struct {
	kind  domain.ItemType
	label string
}{
	{domain.ItemTask, "任务"}, {domain.ItemStory, "需求"}, {domain.ItemBug, "Bug"},
	{domain.ItemTestCase, "用例"}, {domain.ItemTodo, "禅道待办"},
}

// button 是列表工具栏上的「新建」：filter 是列表正按着筛选的类型，预选为
// 要建的对象。
func (c *itemCreateController) button(filter itemFilter) core.Node {
	kind := domain.ItemTask
	switch filter {
	case itemFilterStory:
		kind = domain.ItemStory
	case itemFilterBug:
		kind = domain.ItemBug
	}
	return ui.Button{
		Text: "新建", TestID: "open-item-create", Variant: ui.ButtonOutline,
		Icon:    lucide.Plus,
		OnPress: func() { c.start(kind) },
	}
}

// dialog 是第一步：选对象与范围。范围清单读不到时给出原因和「重试」；一种
// 范围都没有时提示到禅道里先建执行 / 产品。从详情的转化进来时（转任务、
// 建任务）对象已定，只选执行。
func (c *itemCreateController) dialog(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	kind := func() domain.ItemType { return c.kind.Get() }
	return ui.Dialog{
		TestID: "item-create",
		TitleFunc: func() string {
			if c.converting() {
				return createHeading(kind(), c.ctx.Get())
			}
			return "新建"
		},
		DescriptionFunc: func() string {
			if c.converting() {
				return c.convertDescription()
			}
			return "在禅道里新建一条事项：先选建在哪里，再填禅道新建页的内容。"
		},
		Open: c.open.Get,
		OnOpenChange: func(shown bool, _ base.Reason) {
			if !shown {
				c.open.Set(false)
			}
		},
		Style: dialogChrome(cx),
		Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				groups := []core.Node{}
				if !c.converting() {
					kinds := []core.Node{}
					for _, entry := range createKinds {
						entry := entry
						kinds = append(kinds, choiceChip(cx, "create-kind-"+string(entry.kind), entry.label,
							func() bool { return kind() == entry.kind },
							func() { c.chooseKind(entry.kind) }))
					}
					groups = append(groups, settingsGroup(cx, []core.Node{
						createRow("类型", core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, ColumnGap: 6, RowGap: 6}, Children: kinds}),
					}))
				}
				state := c.scopes.Get()
				scopeLabel := domain.CreateScopeLabel(kind())
				var scope core.Node
				switch {
				case !domain.CreateNeedsScope(kind()):
					// 禅道待办记在当前账号名下，没有执行或产品可选。
					scope = core.Text{Content: createScopelessNote(kind()), TestID: "create-scope-none",
						Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)}
				case state.loading:
					scope = core.Text{Content: "正在读取" + scopeLabel + "…", TestID: "create-scope-loading",
						Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)}
				case state.errMessage != "":
					scope = core.View{TestID: "create-scope-error", Style: core.Style{Gap: 6}, Children: []core.Node{
						settingsError(cx, func() string { return state.errMessage }, "create-scope-error-message"),
						ui.Button{Text: "重试", TestID: "retry-item-create", Variant: ui.ButtonOutline, OnPress: c.loadScopes},
					}}
				case len(state.list) == 0:
					scope = core.Text{Content: "这个禅道里没有可以新建的" + scopeLabel + "。请先在禅道里建一个，或者确认账号有权限。",
						TestID: "create-scope-empty", MaxLines: 3, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Danger)}
				default:
					options := make([]ui.Option[string], 0, len(state.list))
					for _, entry := range state.list {
						label := entry.Label
						if entry.Note != "" {
							label += "（" + entry.Note + "）"
						}
						options = append(options, ui.Option[string]{Value: entry.ID, Label: label})
					}
					scope = ui.Select[string]{
						Options: options, TestID: "create-scope", Searchable: true, SearchPlaceholder: "搜索" + scopeLabel,
						Placeholder: "选择" + scopeLabel,
						Value:       c.scopeID.Get,
						OnChange:    c.scopeID.Set,
					}
				}
				rowLabel := scopeLabel
				if !domain.CreateNeedsScope(kind()) {
					rowLabel = "范围"
				}
				groups = append(groups, settingsGroup(cx, []core.Node{
					createRow(rowLabel, scope),
					core.Text{Content: createScopeHint(kind()), TestID: "create-scope-hint", MaxLines: 3,
						Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
				}))
				return core.View{TestID: "item-create-body", Style: core.Style{Gap: 14}, Children: groups}
			}),
		},
		Footer: []core.Node{
			ui.Button{Text: "取消", TestID: "cancel-item-create", Variant: ui.ButtonGhost, OnPress: func() { c.open.Set(false) }},
			ui.Button{Text: "下一步", TestID: "next-item-create", Variant: ui.ButtonPrimary,
				Disabled: func() bool {
					_, ok := c.currentScope()
					return !ok
				},
				OnPress: c.next,
			},
		},
	}
}

// createRow 是对话框里的一行：左边标签，右边控件。
func createRow(label string, control core.Node) core.Node {
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, ColumnGap: 12, RowGap: 6, Wrap: core.Wrap}, Children: []core.Node{
		core.Text{Content: label, Style: ui.TypeLabel.Merge(core.Style{Width: core.Pt(40), FlexShrink: 0})},
		control,
	}}
}

// createScopeHint 是范围下面的一句说明。
func createScopeHint(kind domain.ItemType) string {
	switch kind {
	case domain.ItemTask:
		return "任务建在所选的执行下。禅道按执行给出模块、父任务与相关需求的候选，换执行要回到这一步。"
	case domain.ItemStory:
		return "需求建在所选的产品下。禅道 22.7 新建需求必须选评审人，「存为草稿」也一样。"
	case domain.ItemTestCase:
		return "用例建在所选的产品下。所属模块、相关需求这些候选跟着产品走，换产品要回到这一步。"
	case domain.ItemTodo:
		return "禅道待办只有名称、日期、起止时间、优先级和指派给，不属于任何产品或执行。"
	}
	return "Bug 建在所选的产品下。影响版本、模块这些候选跟着产品走，换产品要回到这一步。"
}

// choiceChip 是一行里的一枚单选胶囊：文字，选中时铺满强调色。
func choiceChip(cx *core.Scope, testID, label string, selected func() bool, onPress func()) core.Node {
	colors := ui.ColorsOf(cx)
	style := chipStyle(cx)
	text := colors.Text
	if selected() {
		style.Background, style.BorderColor, style.Hover = colors.AccentFill(), colors.AccentFill(), &core.Style{Background: cx.Palette().AccentHover}
		text = colors.OnAccent
	}
	return core.View{
		TestID: testID, Role: core.RoleButton, Label: label, Selected: selected,
		OnPress: func(core.PressEvent) { onPress() },
		Style:   style,
		Children: []core.Node{
			core.Text{Content: label, MaxLines: 1, Style: core.Style{FontSize: 12}, StyleFunc: ui.Colored(text)},
		},
	}
}
