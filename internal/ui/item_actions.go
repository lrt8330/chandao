package ui

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"chandao/zentaotray/internal/domain"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// itemActionDef 是一条禅道生命周期操作：id 对应禅道 22.7 的操作方法名。
// 它是确认框信号里的值，必须可比较，所以不带切片字段。
type itemActionDef struct {
	id, label string
}

// actionFieldTestSuffix 把字段名里的方括号换成测试标识里安全的字符。
var actionFieldTestSuffix = strings.NewReplacer("[", "-", "]", "")

// itemActionRule 是操作目录里的一条：操作加上「按状态是否提供」的规则。
// statuses 为空表示禅道不按状态限制；linkOnly 表示还取决于状态以外的条件
// （如 Bug 是否已确认），只有详情页操作栏里读到了该操作的链接才提供；
// direct 表示请求即执行的操作（禅道 22.7 的确认研发需求变动、撤销评审）：
// 没有表单可读，点了先确认，再让禅道通道直接执行链接。
type itemActionRule struct {
	def      itemActionDef
	statuses []string
	linkOnly bool
	direct   bool
}

// itemActionCatalog 按禅道 22.7 详情页操作栏的顺序列出各对象支持的操
// 作，statuses 取自各模块 isClickable 的状态规则。需求此前整类只读，这里
// 把评审、关闭、指派、变更与编辑一并开放。
func itemActionCatalog(itemType domain.ItemType) []itemActionRule {
	any := func(id, label string) itemActionRule { return itemActionRule{def: itemActionDef{id: id, label: label}} }
	in := func(id, label string, statuses ...string) itemActionRule {
		return itemActionRule{def: itemActionDef{id: id, label: label}, statuses: statuses}
	}
	switch itemType {
	case domain.ItemTask:
		return []itemActionRule{
			// 关联的研发需求变更后，任务详情标题旁才有「确认」；点了直接执行。
			{def: itemActionDef{id: "confirmStoryChange", label: "确认需求变更"}, linkOnly: true, direct: true},
			// 任务指派的地址带执行编号，只有详情页里的链接拼得对。
			{def: itemActionDef{id: "assignTo", label: "指派"}, linkOnly: true},
			in("start", "开始", "wait"),
			in("recordWorkhour", "记录工时"),
			in("restart", "继续", "pause"),
			in("pause", "暂停", "doing"),
			in("finish", "完成", "wait", "doing", "pause"),
			in("activate", "激活", "done", "cancel", "closed"),
			in("close", "关闭", "done", "cancel"),
			in("cancel", "取消", "wait", "doing", "pause"),
			any("edit", "编辑"),
		}
	case domain.ItemBug:
		return []itemActionRule{
			{def: itemActionDef{id: "confirm", label: "确认"}, linkOnly: true},
			in("assignTo", "指派", "active", "resolved"),
			in("resolve", "解决", "active"),
			// 禅道只对「已解决」的 Bug 给关闭，激活的 Bug 要先解决。
			in("close", "关闭", "resolved"),
			in("activate", "激活", "resolved", "closed"),
			any("edit", "编辑"),
		}
	case domain.ItemStory:
		// 状态规则取自禅道 22.7 story 模块的 isClickable：变更只对激活的需求，
		// 提交评审只在草稿 / 变更中，评审只在评审中；编辑不按状态限制。提交
		// 评审还要账号有「需求 → 提交评审」的权限，评审要是该需求的评审人，
		// 都不是看状态能判断的：只认详情页操作栏里的链接。
		return []itemActionRule{
			in("change", "变更", "active"),
			{def: itemActionDef{id: "submitReview", label: "提交评审"}, linkOnly: true},
			// 撤销评审（禅道叫 recall）只对评审中 / 变更中的需求，点了直接执行。
			{def: itemActionDef{id: "recall", label: "撤销评审"}, linkOnly: true, direct: true},
			{def: itemActionDef{id: "review", label: "评审"}, linkOnly: true},
			in("assignTo", "指派", "draft", "reviewing", "changing", "active"),
			in("close", "关闭", "draft", "reviewing", "changing", "active"),
			in("activate", "激活", "closed"),
			any("edit", "编辑"),
		}
	case domain.ItemTodo:
		// 禅道待办。开始、完成、激活、关闭请求即执行，没有表单；只认详情页底部
		// 工具条里的链接（todo::isClickable：开始只对未开始、关闭只对已完成的，
		// 周期待办不给开始和完成）。22.7 的详情页与地盘列表里都没有「指派」的
		// 链接，指派按状态给（未开始、进行中；私人事务不给，见 itemActionsFor），
		// 地址由通道按对象拼；编辑不按状态限制。
		return []itemActionRule{
			{def: itemActionDef{id: "start", label: "开始"}, linkOnly: true, direct: true},
			{def: itemActionDef{id: "finish", label: "完成"}, linkOnly: true, direct: true},
			{def: itemActionDef{id: "activate", label: "激活"}, linkOnly: true, direct: true},
			{def: itemActionDef{id: "close", label: "关闭"}, linkOnly: true, direct: true},
			in("assignTo", "指派", "wait", "doing"),
			any("edit", "编辑"),
		}
	case domain.ItemTestTask:
		// 测试单的开始、阻塞、关闭、激活、编辑都是表单页（POST 才执行）。状态规则
		// 取自 testtask::isClickable，但这几个操作账号要有权限才有：禅道只把它们
		// 画进有权限的人的工具条，所以只认详情页里的链接；编辑不按状态限制。
		return []itemActionRule{
			{def: itemActionDef{id: "start", label: "开始"}, linkOnly: true},
			{def: itemActionDef{id: "block", label: "阻塞"}, linkOnly: true},
			{def: itemActionDef{id: "activate", label: "激活"}, linkOnly: true},
			{def: itemActionDef{id: "close", label: "关闭"}, linkOnly: true},
			any("edit", "编辑"),
		}
	case domain.ItemTestCase:
		// 用例的评审只在需要评审、状态是待评审、且当前账号是评审人时（都要禅道
		// 判断），只认详情页里的链接；编辑不按状态限制。
		return []itemActionRule{
			{def: itemActionDef{id: "review", label: "评审"}, linkOnly: true},
			any("edit", "编辑"),
		}
	}
	return nil
}

// itemActionsFor 返回事项在当前状态下可用的操作。详情页操作栏里读到了链接
// 时，禅道按当前账号的权限和事项状态给出的那些操作一并开放；读不到的仍按
// 状态规则给，离线快照下也不至于没有按钮。
func itemActionsFor(item domain.Item, links map[string]string) []itemActionDef {
	status := strings.ToLower(strings.TrimSpace(item.Status))
	available := make([]itemActionDef, 0, 8)
	for _, rule := range itemActionCatalog(item.Type) {
		def := rule.def
		// 禅道把变更中的需求的 recall 叫「撤销变更」，评审中的叫「撤销评审」。
		if def.id == "recall" && status == "changing" {
			def.label = "撤销变更"
		}
		if _, linked := links[def.id]; linked {
			available = append(available, def)
			continue
		}
		if rule.linkOnly || rule.statuses != nil && !slices.Contains(rule.statuses, status) {
			continue
		}
		// 禅道待办的「指派」除了状态，私人事务也不给（todo::isClickable）；标记
		// 来自地盘列表的行。
		if item.Type == domain.ItemTodo && item.Private && def.id == "assignTo" {
			continue
		}
		available = append(available, def)
	}
	return available
}

// itemActionRequest 是待确认的一次操作（请求即执行的操作、以及读不到表单时的
// 旧通道）。pagePath 是详情页操作栏里该操作的链接。
type itemActionRequest struct {
	item     domain.Item
	action   itemActionDef
	pagePath string
}

// itemActionFeedback 把提示绑定到具体事项，避免一个请求的结果出现在另一
// 条事项的操作行上。
type itemActionFeedback struct {
	key     string
	message string
}

// itemActionFormState 是操作表单对话框的状态：先加载字段，再让用户填写。
type itemActionFormState struct {
	item    domain.Item
	action  itemActionDef
	loading bool
	form    domain.ActionForm
	// errMessage 是读取表单失败的原因；此时仍可按页面默认值执行。
	errMessage string
	// pagePath 是详情页操作栏里该操作的链接，读取表单和提交都用它。
	pagePath string
}

// itemActionValues 是表单里用户当前填写的值。single 对应文本/下拉/单选，
// multi 对应多选与复选组。
type itemActionValues struct {
	single map[string]string
	multi  map[string][]string
}

func actionValuesFromForm(form domain.ActionForm) itemActionValues {
	values := itemActionValues{single: map[string]string{}, multi: map[string][]string{}}
	for _, field := range form.Fields {
		switch field.Kind {
		case domain.ActionFieldMultiSelect, domain.ActionFieldCheckbox:
			values.multi[field.Name] = append([]string(nil), field.Values...)
		default:
			values.single[field.Name] = field.Value
		}
	}
	return values
}

// itemActionController 承载操作按钮、字段表单与提交状态。
type itemActionController struct {
	props       WorkbenchProps
	selected    func() domain.Item
	pending     *core.Signal[itemActionRequest]
	form        *core.Signal[itemActionFormState]
	values      *core.Signal[itemActionValues]
	formErr     *core.Signal[string]
	feedback    *core.Signal[itemActionFeedback]
	formRequest uint64
	// running 记录正在执行的事项；同一事项在完成前不接受重复提交。
	running *core.Signal[string]
	// reload 在写操作成功后自增，通知详情重新拉取正文与历史。
	reload *core.Signal[int]
	// attachments 是操作表单附件栏里选的或粘贴进来的文件，随表单一起提交。
	attachments *core.Signal[*[]core.File]
	toaster     *ui.Toaster
	// back 让表单对话框多一个「上一步」按钮（新建表单返回去选范围），没有时
	// 为 nil。onCreated 在新建成功后调用，由新建那边打开刚建的事项。
	back      func()
	onCreated func()
	// convert 由新建控制器提供：详情操作栏里的转化入口（转需求、建任务、复制）
	// 点下去，从那条事项出发打开新建。没有时不显示这些入口。
	convert func(item domain.Item, entry convertEntry)
	// createContext、createTitle 由新建控制器提供：新建表单的来路（提示文字
	// 按它变）与标题（新建任务、转需求、复制 Bug……）。只对新建表单调用。
	createContext func() domain.CreateContext
	createTitle   func(item domain.Item) string
	// dateControls 缓存表单里日期字段的控件节点，表单打开期间不变（见
	// dateControl）。打开或关掉表单时清空。
	dateControls map[string]core.Node
	// flowStarting 是正在发起处理流程的事项：发起要几秒（读详情、下附件），
	// 这期间按钮显示进行中，也不接受重复点击。
	flowStarting *core.Signal[string]
	// showFlows 发起成功后把内容区切到「处理流程」页。
	showFlows func()
}

func newItemActionController(cx *core.Scope, props WorkbenchProps, selected func() domain.Item, toaster *ui.Toaster, reload *core.Signal[int]) *itemActionController {
	c := &itemActionController{
		props:        props,
		selected:     selected,
		pending:      core.NewSignal(cx, itemActionRequest{}),
		form:         core.NewSignalFunc(cx, itemActionFormState{}, nil),
		values:       core.NewSignalFunc(cx, itemActionValues{}, nil),
		formErr:      core.NewSignal(cx, ""),
		feedback:     core.NewSignal(cx, itemActionFeedback{}),
		running:      core.NewSignal(cx, ""),
		reload:       reload,
		attachments:  core.NewSignal(cx, &[]core.File{}),
		toaster:      toaster,
		flowStarting: core.NewSignal(cx, ""),
	}
	// 待确认的事项被刷新移除、状态变化或用户改选其他事项时，关闭确认框，
	// 避免对着过期内容点确认。
	cx.Effect(func() {
		current := c.pending.Get()
		if current.action.id == "" {
			return
		}
		if c.staleMessage(current) != "" || c.selected().Key() != current.item.Key() {
			c.pending.Set(itemActionRequest{})
		}
	})
	// 表单打开期间事项状态变了，同样关掉表单。新建表单不对应已有的事项，
	// 不跟着列表走。
	cx.Effect(func() {
		current := c.form.Get()
		if current.action.id == "" || current.action.id == domain.ActionCreate {
			return
		}
		if c.staleMessage(itemActionRequest{item: current.item, action: current.action}) != "" ||
			c.selected().Key() != current.item.Key() {
			c.closeForm()
		}
	})
	return c
}

// readOnly 表示当前禅道是否只读（按实例保存的开关）：只读时详情里不给
// 禅道操作，运行时也会拒掉写请求。
func (c *itemActionController) readOnly() bool { return c.props.data().ReadOnly }

// readOnlyBadge 是只读模式下详情里代替禅道操作的那条提示。
func readOnlyBadge(cx *core.Scope) core.Node {
	return core.View{
		TestID: "item-readonly",
		Style: core.Style{
			Direction: core.Row, AlignItems: core.AlignCenter, Height: core.Pt(26),
			Padding: core.Edges{Left: 10, Right: 10}, CornerRadius: 13,
			Background: core.RGB(0xFCF1DA), BorderWidth: 1, BorderColor: core.RGB(0xDBC497),
		},
		Children: []core.Node{core.Text{
			Content: "只读模式：这个禅道只看不改", Style: ui.TypeCaption.Merge(core.Style{Color: core.RGB(warningInk)}),
		}},
	}
}

// bar 是详情里的操作按钮行；没有可用操作（如需求）时为空视图。detail 是
// 当前事项的详情，操作栏里的链接随它到位；离线或读取失败时为空。
func (c *itemActionController) bar(cx *core.Scope, item func() domain.Item, detail func() domain.ItemDetail) core.Node {
	if c.readOnly() {
		return readOnlyBadge(cx)
	}
	// 已离开待办的终态事项不做应用内操作：控制器会按基线拒绝过期写入，
	// 这里直接不给按钮，避免误导。
	if !c.inBaseline(item().Key()) {
		return core.View{}
	}
	defs := itemActionsFor(item(), actionLinks(detail))
	entries := c.convertEntries(item(), detail())
	if len(defs) == 0 && len(entries) == 0 {
		return core.View{}
	}
	colors := ui.ColorsOf(cx)
	children := make([]core.Node, 0, len(defs)+len(entries)+2)
	for _, def := range defs {
		def := def
		children = append(children, ui.Button{
			Text: def.label, TestID: "item-action-" + def.id, Variant: ui.ButtonOutline,
			Disabled: func() bool { return c.running.Get() == item().Key() },
			OnPress: func() {
				if c.running.Get() != "" {
					return
				}
				c.open(item(), def, actionLinks(detail)[def.id])
			},
		})
	}
	// 转化入口：从这条事项出发再建一条（禅道的转需求、转任务、复制）。
	if len(entries) > 0 {
		children = append(children, core.Text{Content: "转化", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)})
	}
	for _, entry := range entries {
		entry := entry
		children = append(children, ui.Button{
			Text: entry.label, TestID: "item-convert-" + entry.id, Variant: ui.ButtonOutline,
			OnPress: func() {
				if c.convert == nil || c.running.Get() != "" {
					return
				}
				c.convert(item(), entry)
			},
		})
	}
	children = append(children, core.Dynamic(func(cx *core.Scope) core.Node {
		feedback := c.feedback.Get()
		if feedback.key != "" && feedback.key == item().Key() && feedback.message != "" {
			return core.Text{Content: feedback.message, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Danger)}
		}
		return core.View{}
	}))
	// 操作栏是底部操作区（detailActionRow）里的一个弹性项：允许它收窄，里面的
	// 按钮才会换行。不收窄时它按内容的整行宽度撑出去，详情栏窄的时候排在后面的
	// 按钮（复制 Bug）会被挤出栏外。
	return core.View{
		TestID: "item-actions",
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Wrap: core.Wrap, FlexShrink: 1, MinWidth: core.Pt(0)},
		Children: append([]core.Node{
			core.Text{Content: "禅道操作", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
		}, children...),
	}
}

// convertEntries 返回这条事项的转化入口（见 itemConvertEntries）；没有接上
// 新建控制器时为空。
func (c *itemActionController) convertEntries(item domain.Item, detail domain.ItemDetail) []convertEntry {
	if c.convert == nil {
		return nil
	}
	return itemConvertEntries(item, detail)
}

// open 先读取操作页字段；请求即执行的操作与通道不支持表单时走确认框。
// pagePath 是详情页操作栏里该操作的链接，禅道已经把执行、需求类型等参数
// 拼在里面。
func (c *itemActionController) open(item domain.Item, def itemActionDef, pagePath string) {
	c.formRequest++
	request := c.formRequest
	c.feedback.Set(itemActionFeedback{})
	c.formErr.Set("")
	c.attachments.Set(&[]core.File{})
	c.dateControls = nil
	if isDirectAction(item.Type, def.id) || c.props.OnLoadItemActionForm == nil {
		c.pending.Set(itemActionRequest{item: item, action: def, pagePath: pagePath})
		return
	}
	c.form.Set(itemActionFormState{item: item, action: def, loading: true, pagePath: pagePath})
	c.props.OnLoadItemActionForm(item, def.id, pagePath, func(form domain.ActionForm, errMessage string) {
		current := c.form.Get()
		if request != c.formRequest || current.item.Key() != item.Key() || current.action.id != def.id {
			return
		}
		if errMessage != "" {
			c.form.Set(itemActionFormState{item: item, action: def, errMessage: errMessage, pagePath: pagePath})
			return
		}
		c.values.Set(actionValuesFromForm(form))
		c.form.Set(itemActionFormState{item: item, action: def, form: form, pagePath: pagePath})
	})
}

// actionLinks 返回详情页操作栏里的操作链接；详情还没读出来或读取失败时为空。
func actionLinks(detail func() domain.ItemDetail) map[string]string {
	if detail == nil {
		return nil
	}
	return detail().ActionLinks
}

// bumpReload 让详情重新拉一次，操作写入的备注与状态能立即看到。
func (c *itemActionController) bumpReload() {
	if c.reload != nil {
		c.reload.Set(c.reload.Get() + 1)
	}
}

// clearFeedback 收掉操作行下面的提示。列表重读完成后「已提交，正在刷新…」
// 已经过时：详情还开着的时候不该一直留着它。
func (c *itemActionController) clearFeedback() {
	c.feedback.Set(itemActionFeedback{})
}

func (c *itemActionController) closeForm() {
	c.formRequest++
	c.form.Set(itemActionFormState{})
	c.values.Set(itemActionValues{})
	c.formErr.Set("")
	c.dateControls = nil
}

func (c *itemActionController) setSingle(name, value string) {
	current := c.values.Get()
	next := itemActionValues{single: make(map[string]string, len(current.single)+1), multi: current.multi}
	for key, item := range current.single {
		next.single[key] = item
	}
	next.single[name] = value
	c.values.Set(next)
	c.formErr.Set("")
}

func (c *itemActionController) toggleMulti(name, value string, checked bool) {
	current := c.values.Get()
	next := itemActionValues{single: current.single, multi: make(map[string][]string, len(current.multi)+1)}
	for key, list := range current.multi {
		next.multi[key] = append([]string(nil), list...)
	}
	list := next.multi[name]
	index := -1
	for i, item := range list {
		if item == value {
			index = i
			break
		}
	}
	if checked && index < 0 {
		list = append(list, value)
	}
	if !checked && index >= 0 {
		list = append(list[:index], list[index+1:]...)
	}
	next.multi[name] = list
	c.values.Set(next)
	c.formErr.Set("")
}

// allowsAttachments 表示当前操作表单能不能带附件：禅道的操作页带附件栏，且
// 运行时配了带附件提交的回调。
func (c *itemActionController) allowsAttachments() bool {
	current := c.form.Get()
	return current.form.Attachments && c.props.OnRunItemActionWithFiles != nil
}

// formDialog 渲染操作表单：字段来自禅道操作页，未修改的保持页面默认值。
func (c *itemActionController) formDialog(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	state := func() itemActionFormState { return c.form.Get() }
	close := func() { c.closeForm() }
	// submit 提交表单；button 是点中的提交按钮在 Submits 里的 Status，空表示
	// 主按钮。
	submit := func(fields map[string][]string, button string) {
		current := state()
		if current.action.id == "" || c.props.OnRunItemAction == nil {
			return
		}
		key := current.item.Key()
		if c.running.Get() != "" {
			c.formErr.Set("上一个操作仍在执行，请稍候。")
			return
		}
		if message := c.staleMessage(itemActionRequest{item: current.item, action: current.action}); message != "" {
			c.closeForm()
			c.feedback.Set(itemActionFeedback{key: key, message: message})
			return
		}
		c.running.Set(key)
		c.formErr.Set("")
		done := func(errorMessage string) {
			c.running.Set("")
			if errorMessage == "" {
				c.closeForm()
				if current.action.id == domain.ActionCreate {
					// 新建：没有已有的事项可刷新，提示与打开新事项由新建那边收尾。
					if c.onCreated != nil {
						c.onCreated()
					}
					return
				}
				c.feedback.Set(itemActionFeedback{key: key, message: "已提交，正在刷新…"})
				c.bumpReload()
				showFeedback(c.toaster, ui.ToastSuccess, "操作已提交", current.action.label+"成功，正在刷新事项状态")
				return
			}
			c.formErr.Set(errorMessage)
			if current.action.id == domain.ActionCreate {
				showFeedback(c.toaster, ui.ToastError, c.createHeading(current.item)+"失败", errorMessage)
				return
			}
			showFeedback(c.toaster, ui.ToastError, "操作失败", errorMessage)
		}
		// 附件栏里选了或粘贴了文件：随表单一起上传。
		if files := *c.attachments.Get(); len(files) > 0 && c.props.OnRunItemActionWithFiles != nil {
			c.props.OnRunItemActionWithFiles(current.item, current.action.id, fields, files, current.pagePath, button, done)
			return
		}
		c.props.OnRunItemAction(current.item, current.action.id, fields, current.pagePath, button, done)
	}
	return ui.Dialog{
		TestID: "item-action-form",
		Open:   func() bool { return state().action.id != "" },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				close()
			}
		},
		TitleFunc: func() string {
			current := state()
			if current.action.id == "" {
				return ""
			}
			if current.action.id == domain.ActionCreate {
				return c.createHeading(current.item)
			}
			return fmt.Sprintf("%s %s #%s", current.action.label, itemTypeLabel(current.item.Type), current.item.ID)
		},
		DescriptionFunc: func() string {
			current := state()
			if current.action.id == "" {
				return ""
			}
			// 新建表单的「事项」是范围的占位，标题里写着执行 / 产品的名字。禅道待办
			// 没有范围（记在当前账号名下）。
			if current.action.id == domain.ActionCreate {
				if !domain.CreateNeedsScope(current.item.Type) {
					return createScopelessNote(current.item.Type)
				}
				return "建在：" + current.item.Title
			}
			return current.item.Title
		},
		StyleFunc: func() core.Style { return settingsDialogChrome(cx) },
		Children: []core.Node{
			ui.ScrollView{Style: ui.FillRest, ContentStyle: core.Style{Gap: 12, Padding: core.Edges{Right: 4}}, Children: []core.Node{
				core.Dynamic(func(cx *core.Scope) core.Node {
					current := state()
					if current.loading {
						return core.Text{Content: "正在读取禅道操作表单…", TestID: "item-action-form-loading",
							Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)}
					}
					if current.errMessage != "" {
						return core.View{Style: core.Style{Gap: 8}, Children: []core.Node{
							settingsError(cx, func() string { return current.errMessage }, "item-action-form-error"),
							core.Text{Content: "读取不到表单字段，仍可按禅道页面默认值执行。", Style: ui.TypeCaption,
								StyleFunc: ui.Colored(colors.Muted)},
							ui.Button{Text: "按默认值执行", TestID: "item-action-defaults", Variant: ui.ButtonOutline,
								OnPress: func() { submit(nil, "") }},
						}}
					}
					children := make([]core.Node, 0, len(current.form.Fields)+2)
					children = append(children, core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(8, 10), CornerRadius: 8},
						StyleFunc: func() core.Style {
							return core.Style{Background: core.RGBA(accent, 0.07), BorderWidth: 1, BorderColor: core.RGBA(accentLine, 0.7)}
						},
						Children: []core.Node{
							core.Icon{SVG: lucide.Info(), Label: "", Style: core.Style{FontSize: 15}, StyleFunc: ui.Colored(colors.Accent)},
							core.Text{Content: formBanner(current.action.id), Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
						},
					})
					if len(current.form.Fields) == 0 {
						children = append(children, core.Text{Content: "该操作没有可填字段，将按禅道页面默认值执行。",
							Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)})
					}
					if tip := actionTip(current.item.Type, current.action.id, c.createContextOf()); tip != "" {
						children = append(children, core.Text{Content: tip, TestID: "item-action-tip", MaxLines: 3,
							Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)})
					}
					// 禅道给字段标了分组的（基本信息、工时信息……），按组排并加小标题；
					// 没有分组或只有一组的页面照原样平铺。
					grouped := actionFormGrouped(current.form.Fields)
					lastGroup := ""
					for _, field := range current.form.Fields {
						if grouped && field.Group != lastGroup {
							children = append(children, actionFormGroupTitle(cx, field.Group))
							lastGroup = field.Group
						}
						children = append(children, c.fieldNode(cx, field))
					}
					// 禅道的操作页带附件栏（完成、解决、变更……）：附件与字段在同一个
					// 表单里提交，备注框里粘贴的截图也接到这里。
					if c.allowsAttachments() {
						children = append(children, commentAttachmentRow(cx, c.attachments, c.formErr.Set))
					}
					children = append(children, core.Dynamic(func(cx *core.Scope) core.Node {
						if message := c.formErr.Get(); message != "" {
							return settingsError(cx, func() string { return message }, "item-action-form-submit-error")
						}
						return core.View{}
					}))
					return core.View{TestID: "item-action-fields", Style: core.Style{Gap: 12}, Children: children}
				}),
			}},
		},
		Footer: []core.Node{
			ui.Button{Text: "取消", TestID: "cancel-item-action", Variant: ui.ButtonGhost, OnPress: close},
			core.Show{When: func() bool { return c.back != nil && state().action.id == domain.ActionCreate }, Then: func(cx *core.Scope) core.Node {
				// 新建表单的第二步：退回去换对象或范围。
				return ui.Button{Text: "上一步", TestID: "back-item-action", Variant: ui.ButtonGhost, OnPress: func() {
					close()
					c.back()
				}}
			}},
			core.Dynamic(func(cx *core.Scope) core.Node {
				current := state()
				if len(current.form.Submits) < 2 {
					// 普通表单只有一个提交按钮，照常提交。
					return c.submitButton(current, 0, submit)
				}
				// 页面给了多个提交按钮（需求变更的「保存」「保存暂不提交」）：照
				// 禅道的文字各给一个，主按钮排在最右。点不同的按钮提交后的状态不同。
				children := make([]core.Node, 0, len(current.form.Submits))
				for index := range current.form.Submits {
					children = append(children, c.submitButton(current, index, submit))
				}
				return core.View{TestID: "item-action-submits", Style: core.Style{Direction: core.Row, Gap: 8}, Children: children}
			}),
		},
	}
}

// submitButton 是表单底部第 index 个提交按钮。表单只带一个（或不带）有状态
// 的按钮时它就是普通的「提交」；带多个时每个按钮用自己的文字与状态，第一个
// 是主按钮。submit 见 formDialog。
func (c *itemActionController) submitButton(current itemActionFormState, index int, submit func(fields map[string][]string, button string)) core.Node {
	buttons := current.form.Submits
	text, testID, variant, status := "提交", "confirm-item-action", ui.ButtonPrimary, ""
	if current.action.id == domain.ActionCreate {
		// 禅道新建页的按钮叫「保存」；带多个按钮时（需求的保存 / 存为草稿）用页面上的文字。
		text = "保存"
	}
	if len(buttons) >= 2 {
		text, status = buttons[index].Label, buttons[index].Status
		if index > 0 {
			testID = "confirm-item-action-" + actionFieldTestSuffix.Replace(status)
			variant = ui.ButtonOutline
		}
	}
	return ui.Button{
		Text: text, TestID: testID, Variant: variant,
		Busy:      func() bool { return index == 0 && c.running.Get() == current.item.Key() },
		BusyLabel: "提交中…",
		Disabled: func() bool {
			return current.loading || current.errMessage != "" || c.running.Get() != ""
		},
		OnPress: func() {
			current := c.form.Get()
			fields, message := c.overrides(current.form, c.values.Get())
			if message != "" {
				c.formErr.Set(message)
				return
			}
			submit(fields, status)
		},
	}
}

// actionTip 是个别操作在禅道那边的隐含规则，填表前提醒一句。都是 22.7 实机
// 核对过的行为。createCtx 是新建的来路：转需求、建任务、复制各有一句。
func actionTip(itemType domain.ItemType, action string, createCtx domain.CreateContext) string {
	if action == domain.ActionCreate {
		if tip := createContextTip(itemType, createCtx); tip != "" {
			return tip
		}
		switch itemType {
		case domain.ItemTask:
			return "任务建在所选的执行下；要换执行请点上一步。"
		case domain.ItemStory:
			return "「保存」会提交评审（评审人必填），「存为草稿」只保存、不送审。"
		case domain.ItemTestCase:
			return "用例步骤不在这里填：保存后到禅道里补。"
		case domain.ItemTodo:
			return "保存后记在你的禅道待办里；勾上「日期待定」就归到禅道的「待定」那一份。"
		}
		return ""
	}
	switch {
	case itemType == domain.ItemStory && action == "change":
		return "「保存」会把变更提交评审（要选评审人），「保存暂不提交」则停在「变更中」，之后在详情里点「提交评审」。要改到标题、需求描述或验收标准才会改变需求状态，只写备注不会。"
	case itemType == domain.ItemTask && action == "finish":
		return "总计消耗为 0 的任务要先填「本次消耗」，否则禅道不允许完成。"
	case itemType == domain.ItemTask && action == "activate":
		return "激活后禅道按任务是否开始过回到「进行中」或「未开始」，剩余工时以这里填的为准。"
	}
	return ""
}

// createContextOf 是新建表单的来路；没接上新建控制器时是零值。
func (c *itemActionController) createContextOf() domain.CreateContext {
	if c.createContext == nil {
		return domain.CreateContext{}
	}
	return c.createContext()
}

// createHeading 是新建表单的标题：新建任务、转需求、复制 Bug……，由新建控制
// 器按来路给（见 createHeading）；没接上时是「新建 + 对象」。
func (c *itemActionController) createHeading(item domain.Item) string {
	if c.createTitle != nil {
		if title := c.createTitle(item); title != "" {
			return title
		}
	}
	return "新建" + itemTypeLabel(item.Type)
}

// createHeading 是新建表单与提示里的叫法，按来路分（禅道 22.7 的叫法：
// 转研发需求、转任务、复制）。
func createHeading(kind domain.ItemType, createCtx domain.CreateContext) string {
	switch {
	case createCtx.FromBug != "" && kind == domain.ItemStory:
		return "转需求"
	case createCtx.FromBug != "" && kind == domain.ItemTask:
		return "转任务"
	case createCtx.FromBug != "" && kind == domain.ItemTestCase:
		return "转用例"
	case createCtx.FromStory != "":
		return "建任务"
	case createCtx.CopyOf != "":
		return "复制" + itemTypeLabel(kind)
	}
	return "新建" + itemTypeLabel(kind)
}

// createScopelessNote 是没有范围的那类对象（禅道待办）在新建表单说明一栏里的
// 一句话，顶替别的对象的「建在：某执行 / 某产品」。
func createScopelessNote(kind domain.ItemType) string {
	if kind == domain.ItemTodo {
		return "记在你的禅道待办里，不属于任何产品或执行。"
	}
	return ""
}

// createContextTip 是带来路的新建在表单里的一句说明（禅道 22.7 的实际效果）。
func createContextTip(itemType domain.ItemType, createCtx domain.CreateContext) string {
	switch {
	case createCtx.FromBug != "" && itemType == domain.ItemStory:
		return "标题、需求描述从这条 Bug 带过来。保存后禅道会自动关闭这条 Bug，关闭原因是「转为需求」。"
	case createCtx.FromBug != "" && itemType == domain.ItemTask:
		return "任务名称、指派给从这条 Bug 带过来。保存后这条 Bug 记下转到的任务。"
	case createCtx.FromBug != "" && itemType == domain.ItemTestCase:
		return "标题从这条 Bug 带过来。保存后用例的「相关 Bug」里有这条 Bug，Bug 本身不变；用例步骤不在这里填，保存后到禅道里补。"
	case createCtx.FromStory != "":
		return "任务关联到这条需求，建在所选的执行下；要换执行请点上一步。"
	case createCtx.CopyOf != "":
		return "标题、描述这些从原事项原样带过来，改完保存就是一条新的" + itemTypeLabel(itemType) + "，原事项不变。"
	}
	return ""
}

// actionFormGrouped 判断表单要不要按组排版：页面给了两个以上的分组名才值得
// 加小标题。
func actionFormGrouped(fields []domain.ActionField) bool {
	seen := map[string]bool{}
	for _, field := range fields {
		if field.Group == "" || seen[field.Group] {
			continue
		}
		seen[field.Group] = true
		if len(seen) > 1 {
			return true
		}
	}
	return false
}

// actionFormGroupTitle 是一组字段上面的小标题。
func actionFormGroupTitle(cx *core.Scope, group string) core.Node {
	if group == "" {
		return core.View{Style: core.Style{Height: core.Pt(4)}}
	}
	return core.Text{Content: group, TestID: "action-group-" + group, MaxLines: 1,
		Style:     core.Style{FontSize: 12, FontWeight: ui.Semibold, Padding: core.Edges{Top: 8, Bottom: 2}},
		StyleFunc: ui.Colored(ui.ColorsOf(cx).Accent)}
}

// formBanner 是表单顶上那句提醒：操作沿用预填值，新建按必填项填。
func formBanner(action string) string {
	if action == domain.ActionCreate {
		return "带 * 的是必填项；没改的字段按禅道新建页的默认值提交。"
	}
	return "请核对预填内容与必填项，提交时沿用未修改字段的当前值。"
}

// actionDateValue 匹配日期字段能提交的写法：YYYY-MM-DD，或带时间的
// YYYY-MM-DD HH:MM[:SS]（有的实例预填成这样）。
var actionDateValue = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}(?: \d{2}:\d{2}(?::\d{2})?)?$`)

// overrides 把表单当前值转成提交字段；必填项为空时返回给用户看的提示。
func (c *itemActionController) overrides(form domain.ActionForm, values itemActionValues) (map[string][]string, string) {
	fields := make(map[string][]string, len(form.Fields))
	for _, field := range form.Fields {
		switch field.Kind {
		case domain.ActionFieldMultiSelect, domain.ActionFieldCheckbox:
			list := values.multi[field.Name]
			// 勾了「无需评审」就不必再选评审人：禅道按 needNotReview 放行。
			if field.Required && len(list) == 0 && !(actionFieldLabelKey(field.Name) == "reviewer" && needNotReviewChecked(values)) {
				return nil, "请选择「" + field.Label + "」。"
			}
			if len(list) == 0 {
				// nil 让提交时移除该字段（取消勾选），与空字符串区分。
				fields[field.Name] = nil
				continue
			}
			fields[field.Name] = append([]string(nil), list...)
		default:
			value := values.single[field.Name]
			if field.Required && strings.TrimSpace(value) == "" {
				return nil, "请填写「" + field.Label + "」。"
			}
			if field.Kind == domain.ActionFieldDate && strings.TrimSpace(value) != "" && !actionDateValue.MatchString(strings.TrimSpace(value)) {
				return nil, "「" + field.Label + "」请按 2026-12-31 的格式填写。"
			}
			// 禅道待办的日期在页面上不是必填：留空提交时禅道把它归到「待定」，
			// 新建的待办就不挂在任何一天上。没勾「日期待定」时要选一天。
			if field.Kind == domain.ActionFieldDate && field.Name == "date" && c.form.Get().item.Type == domain.ItemTodo &&
				strings.TrimSpace(value) == "" && !todoDateUndecided(values) {
				return nil, "请给「" + field.Label + "」选一天，或者勾上「日期待定」。"
			}
			// 没改动的富文本（任务描述、需求描述）不重发：页面里预填的 HTML 由
			// 禅道通道原样提交，复制、转需求带过来的排版与图片才留得住。表单里
			// 显示的是转成文字的样子，再转回去会丢格式。
			if field.HTML && strings.TrimSpace(value) != "" && value == field.Value {
				continue
			}
			fields[field.Name] = []string{value}
		}
	}
	return fields, ""
}

func (c *itemActionController) fieldNode(cx *core.Scope, field domain.ActionField) core.Node {
	colors := ui.ColorsOf(cx)
	label := field.Label
	if label == "" {
		label = field.Name
	}
	if field.Required {
		label += " *"
	}
	header := core.Text{Content: label, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)}
	var control core.Node
	// 批量表单的字段名带 []（consumed[]），测试标识里换成连字符，便于按 id 定位。
	testID := "action-field-" + actionFieldTestSuffix.Replace(field.Name)
	switch field.Kind {
	case domain.ActionFieldSelect:
		options := make([]ui.Option[string], 0, len(field.Options))
		for _, option := range field.Options {
			options = append(options, ui.Option[string]{Value: option.Value, Label: option.Label})
		}
		placeholder := strings.TrimSpace(field.Placeholder)
		if placeholder == "" {
			placeholder = "请选择"
		}
		control = ui.Select[string]{
			Options: options, TestID: testID, Placeholder: placeholder,
			Value:    func() string { return c.values.Get().single[field.Name] },
			OnChange: func(value string) { c.setSingle(field.Name, value) },
			Disabled: func() bool { return field.ReadOnly },
		}
	case domain.ActionFieldMultiSelect:
		control = c.choiceGroup(cx, field, testID)
	case domain.ActionFieldCheckbox:
		control = c.choiceGroup(cx, field, testID)
	case domain.ActionFieldRadio:
		control = c.radioGroup(cx, field, testID)
	case domain.ActionFieldDate:
		control = c.dateControl(field, testID)
	case domain.ActionFieldTextarea:
		textarea := ui.Input{
			TestID: testID, Multiline: true, Readonly: field.ReadOnly,
			Placeholder: field.Placeholder,
			Value:       func() string { return c.values.Get().single[field.Name] },
			OnChange:    func(text string) { c.setSingle(field.Name, text) },
			Style:       core.Style{MinHeight: core.Pt(72)},
		}
		// 备注框里粘贴截图：文字照常进输入框，图片接成附件（表单带附件栏时）。
		if !field.ReadOnly && c.allowsAttachments() {
			textarea.OnPaste = func(paste core.PasteEvent) { attachPasted(c.attachments, c.formErr.Set, paste) }
		}
		control = textarea
	default:
		control = ui.Input{
			TestID: testID, Readonly: field.ReadOnly,
			Placeholder: field.Placeholder,
			Value:       func() string { return c.values.Get().single[field.Name] },
			OnChange:    func(text string) { c.setSingle(field.Name, text) },
		}
	}
	return core.View{TestID: "action-field-row-" + field.Name, Style: core.Style{Gap: 4}, Children: []core.Node{header, control}}
}

// dateControl 是日期字段的控件。它是一个 Dynamic，但节点在表单打开期间只建
// 一次：渲染函数里每次新建的 Dynamic 闭包都不一样，会被当成新的组件整块
// 重建，里面的输入框打一个字就丢焦点。它只在「值是不是纯日期」变了时才重算
// （清空、按日期填对），文本框里打字、在日历里选日期都不重建控件。
func (c *itemActionController) dateControl(field domain.ActionField, testID string) core.Node {
	if node, ok := c.dateControls[field.Name]; ok {
		return node
	}
	node := core.Dynamic(func(cx *core.Scope) core.Node {
		shape := core.NewMemoFunc(cx, func() string {
			if _, dateOnly := parseActionDate(strings.TrimSpace(c.values.Get().single[field.Name])); dateOnly {
				return "date"
			}
			return "text"
		}, func(a, b string) bool { return a == b })
		return core.View{Children: []core.Node{c.dateField(field, testID, shape.Get() == "date")}}
	})
	if c.dateControls == nil {
		c.dateControls = map[string]core.Node{}
	}
	c.dateControls[field.Name] = node
	return node
}

// dateField 是日期字段的控件本身：值是「YYYY-MM-DD」或还空着时用日期选择器
// （禅道新建页的日期控件提交的就是这个格式），右边的叉清空；预填值带着时间
// （2026-12-06 02:49）时还是文本框，换成选日期会丢掉时间。
func (c *itemActionController) dateField(field domain.ActionField, testID string, dateOnly bool) core.Node {
	if !dateOnly {
		return ui.Input{
			TestID: testID, Readonly: field.ReadOnly, Placeholder: field.Placeholder,
			Value:    func() string { return c.values.Get().single[field.Name] },
			OnChange: func(text string) { c.setSingle(field.Name, text) },
		}
	}
	placeholder := field.Placeholder
	if placeholder == "" {
		placeholder = "选择日期"
	}
	return ui.DatePicker{
		TestID: testID, Placeholder: placeholder, Cleanable: true,
		Value: func() base.DateValue {
			day, _ := parseActionDate(strings.TrimSpace(c.values.Get().single[field.Name]))
			return day
		},
		Disabled: func() bool { return field.ReadOnly },
		OnChange: func(next base.DateValue) {
			if !next.IsSet() {
				c.setSingle(field.Name, "")
				return
			}
			// 日历给的日期本身就是那天（不带时区换算），按原样写成年月日。
			c.setSingle(field.Name, next.Start.Format(domain.DateLayout))
		},
		Style: core.Style{Width: core.Pt(200)},
	}
}

// parseActionDate 把日期字段的当前值读成选择器的值。dateOnly 说明它是不
// 是纯日期（空值也算）：带时间的值不走选择器。
func parseActionDate(value string) (base.DateValue, bool) {
	if value == "" {
		return base.DateValue{}, true
	}
	parsed, err := time.Parse(domain.DateLayout, value)
	if err != nil {
		return base.DateValue{}, false
	}
	year, month, day := parsed.Date()
	return base.DateValue{Start: base.NewDate(year, month, day, base.TimeOfDay{})}, true
}

// actionFieldLabelKey 去掉字段名里的 [] 后缀。
func actionFieldLabelKey(name string) string {
	return strings.TrimSuffix(strings.TrimSpace(name), "[]")
}

// needNotReviewChecked 判断表单里有没有勾「无需评审」。
func needNotReviewChecked(values itemActionValues) bool {
	return slices.Contains(values.multi["needNotReview"], "1")
}

// todoDateUndecided 判断禅道待办的表单里有没有勾「日期待定」：新建页的勾选框叫
// switchDate，编辑页也叫 switchDate，指派页叫 future（见禅道通道里的字段表）。
func todoDateUndecided(values itemActionValues) bool {
	for _, name := range []string{"switchDate", "future"} {
		if len(values.multi[name]) > 0 {
			return true
		}
	}
	return false
}

// choiceGroup 渲染多选/复选：每个选项一个勾选框。
func (c *itemActionController) choiceGroup(cx *core.Scope, field domain.ActionField, testID string) core.Node {
	children := make([]core.Node, 0, len(field.Options))
	for index, option := range field.Options {
		option := option
		children = append(children, ui.Checkbox{
			Text: option.Label, TestID: fmt.Sprintf("%s-%d", testID, index),
			Checked: func() bool {
				for _, value := range c.values.Get().multi[field.Name] {
					if value == option.Value {
						return true
					}
				}
				return false
			},
			OnChange: func(checked bool) { c.toggleMulti(field.Name, option.Value, checked) },
			Disabled: func() bool { return field.ReadOnly },
		})
	}
	return core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 12}, Children: children}
}

func (c *itemActionController) radioGroup(cx *core.Scope, field domain.ActionField, testID string) core.Node {
	children := make([]core.Node, 0, len(field.Options))
	for index, option := range field.Options {
		option := option
		children = append(children, ui.Radio{
			Text: option.Label, TestID: fmt.Sprintf("%s-%d", testID, index),
			Checked:  func() bool { return c.values.Get().single[field.Name] == option.Value },
			OnChange: func(bool) { c.setSingle(field.Name, option.Value) },
			Disabled: func() bool { return field.ReadOnly },
		})
	}
	return ui.RadioGroup{TestID: testID, Children: children}
}

// confirmDialog 是旧通道（读不到操作表单）的确认弹窗：写禅道的动作都先
// 经过这里。确认时用最新数据重新核对事项状态；状态已变化则不发请求。
func (c *itemActionController) confirmDialog(cx *core.Scope) core.Node {
	request := func() itemActionRequest { return c.pending.Get() }
	confirm := func() {
		current := request()
		c.pending.Set(itemActionRequest{})
		if current.action.id == "" || c.props.OnRunItemAction == nil {
			return
		}
		key := current.item.Key()
		if c.running.Get() != "" {
			c.feedback.Set(itemActionFeedback{key: key, message: "上一个操作仍在执行，请稍候。"})
			return
		}
		if message := c.staleMessage(current); message != "" {
			c.feedback.Set(itemActionFeedback{key: key, message: message})
			return
		}
		c.running.Set(key)
		c.feedback.Set(itemActionFeedback{key: key, message: "正在执行…"})
		// pagePath 是详情页给出的链接：撤销评审的来源、需求类型这些参数在里面。
		c.props.OnRunItemAction(current.item, current.action.id, nil, current.pagePath, "", func(errorMessage string) {
			c.running.Set("")
			if errorMessage == "" {
				c.feedback.Set(itemActionFeedback{key: key, message: "已提交，正在刷新…"})
				c.bumpReload()
				showFeedback(c.toaster, ui.ToastSuccess, "操作已提交", current.action.label+"成功，正在刷新事项状态")
				return
			}
			c.feedback.Set(itemActionFeedback{key: key, message: errorMessage})
			showFeedback(c.toaster, ui.ToastError, "操作失败", errorMessage)
		})
	}
	return ui.AlertDialog{
		TestID: "item-action-confirm",
		Open:   func() bool { return request().action.id != "" },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				c.pending.Set(itemActionRequest{})
			}
		},
		TitleFunc: func() string {
			if current := request(); current.action.id != "" {
				return fmt.Sprintf("确认%s？", current.action.label)
			}
			return ""
		},
		DescriptionFunc: func() string {
			current := request()
			if current.action.id == "" {
				return ""
			}
			if isDirectAction(current.item.Type, current.action.id) {
				return directActionText(current.item, current.action.id)
			}
			return fmt.Sprintf("将直接在禅道执行「%s %s：%s」，页面预填的工时与解决方案等保持默认。", itemTypeLabel(current.item.Type), current.item.ID, current.item.Title)
		},
		Actions: []ui.AlertAction{
			{Text: "取消", Role: core.AlertCancel, TestID: "cancel-item-action"},
			{Text: "确认", Variant: ui.ButtonPrimary, Default: true, TestID: "confirm-item-action", OnPress: confirm},
		},
		Style: dialogChrome(cx),
	}
}

// baseline 是操作复核用的基线：当前列表里的事项，加上按编号打开的。
func (c *itemActionController) baseline() []domain.Item {
	items := c.props.data().Items
	if c.props.OpenedItems == nil {
		return items
	}
	if opened := c.props.OpenedItems(); len(opened) > 0 {
		return append(slices.Clone(items), opened...)
	}
	return items
}

// inBaseline 判断事项是否仍在当前待办基线里。
func (c *itemActionController) inBaseline(key string) bool {
	for _, item := range c.baseline() {
		if item.Key() == key {
			return true
		}
	}
	return false
}

// staleMessage 返回阻止提交的原因；空串表示当前状态仍匹配。
func (c *itemActionController) staleMessage(request itemActionRequest) string {
	if request.action.id == domain.ActionCreate {
		// 新建不对应已有的事项，没有基线可复核；范围对不对由禅道的新建页说了算。
		return ""
	}
	for _, item := range c.baseline() {
		if item.Key() != request.item.Key() {
			continue
		}
		if item.Status != request.item.Status {
			return "事项状态已变化，请刷新后重新选择操作。"
		}
		return ""
	}
	return "事项已不在当前列表中，可能已完成或被移除，请刷新后重试。"
}
