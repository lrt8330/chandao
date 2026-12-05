package ui

import (
	"fmt"
	"slices"
	"strings"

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
// （如 Bug 是否已确认），只有详情页操作栏里读到了该操作的链接才提供。
type itemActionRule struct {
	def      itemActionDef
	statuses []string
	linkOnly bool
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
			// 任务指派的地址带执行编号，只有详情页里的链接拼得对。
			{def: itemActionDef{id: "assignTo", label: "指派"}, linkOnly: true},
			in("start", "开始", "wait"),
			any("recordWorkhour", "记录工时"),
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
			in("close", "关闭", "active", "resolved"),
			in("activate", "激活", "resolved", "closed"),
			in("edit", "编辑", "active", "resolved"),
		}
	case domain.ItemStory:
		return []itemActionRule{
			in("change", "变更", "active"),
			in("submitReview", "提交评审", "draft", "changing"),
			in("review", "评审", "reviewing"),
			in("assignTo", "指派", "draft", "reviewing", "changing", "active"),
			in("close", "关闭", "draft", "reviewing", "changing", "active"),
			in("activate", "激活", "closed"),
			in("edit", "编辑", "draft", "reviewing", "changing", "active"),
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
		if _, linked := links[rule.def.id]; linked {
			available = append(available, rule.def)
			continue
		}
		if rule.linkOnly || rule.statuses != nil && !slices.Contains(rule.statuses, status) {
			continue
		}
		available = append(available, rule.def)
	}
	return available
}

// itemActionRequest 是待确认的一次操作（旧的无表单通道）。
type itemActionRequest struct {
	item   domain.Item
	action itemActionDef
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
	reload  *core.Signal[int]
	toaster *ui.Toaster
}

func newItemActionController(cx *core.Scope, props WorkbenchProps, selected func() domain.Item, toaster *ui.Toaster, reload *core.Signal[int]) *itemActionController {
	c := &itemActionController{
		props:    props,
		selected: selected,
		pending:  core.NewSignal(cx, itemActionRequest{}),
		form:     core.NewSignalFunc(cx, itemActionFormState{}, nil),
		values:   core.NewSignalFunc(cx, itemActionValues{}, nil),
		formErr:  core.NewSignal(cx, ""),
		feedback: core.NewSignal(cx, itemActionFeedback{}),
		running:  core.NewSignal(cx, ""),
		reload:   reload,
		toaster:  toaster,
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
	// 表单打开期间事项状态变了，同样关掉表单。
	cx.Effect(func() {
		current := c.form.Get()
		if current.action.id == "" {
			return
		}
		if c.staleMessage(itemActionRequest{item: current.item, action: current.action}) != "" ||
			c.selected().Key() != current.item.Key() {
			c.closeForm()
		}
	})
	return c
}

// bar 是详情里的操作按钮行；没有可用操作（如需求）时为空视图。detail 是
// 当前事项的详情，操作栏里的链接随它到位；离线或读取失败时为空。
func (c *itemActionController) bar(cx *core.Scope, item func() domain.Item, detail func() domain.ItemDetail) core.Node {
	// 已离开待办的终态事项不做应用内操作：控制器会按基线拒绝过期写入，
	// 这里直接不给按钮，避免误导。
	if !c.inBaseline(item().Key()) {
		return core.View{}
	}
	defs := itemActionsFor(item(), actionLinks(detail))
	if len(defs) == 0 {
		return core.View{}
	}
	colors := ui.ColorsOf(cx)
	children := make([]core.Node, 0, len(defs)+1)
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
	children = append(children, core.Dynamic(func(cx *core.Scope) core.Node {
		feedback := c.feedback.Get()
		if feedback.key != "" && feedback.key == item().Key() && feedback.message != "" {
			return core.Text{Content: feedback.message, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Danger)}
		}
		return core.View{}
	}))
	return core.View{
		TestID: "item-actions",
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Wrap: core.Wrap},
		Children: append([]core.Node{
			core.Text{Content: "禅道操作", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
		}, children...),
	}
}

// open 先读取操作页字段；通道不支持表单时退回原来的确认框。pagePath 是
// 详情页操作栏里该操作的链接，禅道已经把执行、需求类型等参数拼在里面。
func (c *itemActionController) open(item domain.Item, def itemActionDef, pagePath string) {
	c.formRequest++
	request := c.formRequest
	c.feedback.Set(itemActionFeedback{})
	c.formErr.Set("")
	if c.props.OnLoadItemActionForm == nil {
		c.pending.Set(itemActionRequest{item: item, action: def})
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

// formDialog 渲染操作表单：字段来自禅道操作页，未修改的保持页面默认值。
func (c *itemActionController) formDialog(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	state := func() itemActionFormState { return c.form.Get() }
	close := func() { c.closeForm() }
	submit := func(fields map[string][]string) {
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
		c.props.OnRunItemAction(current.item, current.action.id, fields, current.pagePath, func(errorMessage string) {
			c.running.Set("")
			if errorMessage == "" {
				c.closeForm()
				c.feedback.Set(itemActionFeedback{key: key, message: "已提交，正在刷新…"})
				c.bumpReload()
				showFeedback(c.toaster, ui.ToastSuccess, "操作已提交", current.action.label+"成功，正在刷新事项状态")
				return
			}
			c.formErr.Set(errorMessage)
			showFeedback(c.toaster, ui.ToastError, "操作失败", errorMessage)
		})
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
			return fmt.Sprintf("%s %s #%s", current.action.label, itemTypeLabel(current.item.Type), current.item.ID)
		},
		DescriptionFunc: func() string {
			current := state()
			if current.action.id == "" {
				return ""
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
								OnPress: func() { submit(nil) }},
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
							core.Text{Content: "请核对预填内容与必填项，提交时沿用未修改字段的当前值。", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
						},
					})
					if len(current.form.Fields) == 0 {
						children = append(children, core.Text{Content: "该操作没有可填字段，将按禅道页面默认值执行。",
							Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)})
					}
					for _, field := range current.form.Fields {
						children = append(children, c.fieldNode(cx, field))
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
			core.Dynamic(func(cx *core.Scope) core.Node {
				current := state()
				return ui.Button{
					Text: "提交", TestID: "confirm-item-action", Variant: ui.ButtonPrimary,
					Busy:      func() bool { return c.running.Get() == current.item.Key() },
					BusyLabel: "提交中…",
					Disabled: func() bool {
						return current.loading || current.errMessage != "" || c.running.Get() != ""
					},
					OnPress: func() {
						current := state()
						fields, message := c.overrides(current.form, c.values.Get())
						if message != "" {
							c.formErr.Set(message)
							return
						}
						submit(fields)
					},
				}
			}),
		},
	}
}

// overrides 把表单当前值转成提交字段；必填项为空时返回给用户看的提示。
func (c *itemActionController) overrides(form domain.ActionForm, values itemActionValues) (map[string][]string, string) {
	fields := make(map[string][]string, len(form.Fields))
	for _, field := range form.Fields {
		switch field.Kind {
		case domain.ActionFieldMultiSelect, domain.ActionFieldCheckbox:
			list := values.multi[field.Name]
			if field.Required && len(list) == 0 {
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
	case domain.ActionFieldTextarea:
		control = ui.Input{
			TestID: testID, Multiline: true, Readonly: field.ReadOnly,
			Placeholder: field.Placeholder,
			Value:       func() string { return c.values.Get().single[field.Name] },
			OnChange:    func(text string) { c.setSingle(field.Name, text) },
			Style:       core.Style{MinHeight: core.Pt(72)},
		}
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
		c.props.OnRunItemAction(current.item, current.action.id, nil, "", func(errorMessage string) {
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
			if current := request(); current.action.id != "" {
				return fmt.Sprintf("将直接在禅道执行「%s %s：%s」，页面预填的工时与解决方案等保持默认。", itemTypeLabel(current.item.Type), current.item.ID, current.item.Title)
			}
			return ""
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
