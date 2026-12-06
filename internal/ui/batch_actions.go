package ui

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"chandao/zentaotray/internal/domain"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// batchController 列表里多选同类事项后的批量操作：工具栏上点「批量」进入多选
// 模式，每行前面出现勾选框，表头下面多出一条批量栏（已选几条 + 这种对象的
// 批量操作）。要参数的操作（指派给谁、解决方案、评审结果）先读勾选的第一条
// 事项上对应的单条表单，选项照它给的来——禅道的批量接口没有自己的表单页。
// 一次只处理一种对象：禅道的批量接口按对象分开。
type batchController struct {
	props   WorkbenchProps
	toaster *ui.Toaster
	// items 返回列表当前显示的事项（不含分组头）。
	items func() []domain.Item
	// active 是多选模式；checked 是勾选的事项键，按勾选的先后。
	active  *core.Signal[bool]
	checked *core.Signal[[]string]
	// state 是批量对话框的状态，指针换了就算变了。
	state *core.Signal[*batchDialogState]
	// listedKeys 是仍在指派基线里的事项：「本轮变化」里已离开待办的终态事项
	// 不在其中，它们的状态没法复核，不给勾。
	listedKeys *core.Memo[map[string]struct{}]
	// values 是对话框里选的参数值，只在界面线程读写；改完 bump 一下 state
	// 让控件重读。
	values map[string]string
	// request 让过期的表单读取作废（关掉再开、换了操作之后才回来的那份）。
	request uint64
}

// batchDialogState 是批量对话框的一次状态。
type batchDialogState struct {
	// action 是对话框里的操作（domain.Batch*），空表示对话框没开。
	action string
	// loading 时还在读单条表单（选项），errMessage 是读失败的原因。
	loading    bool
	errMessage string
	// fields 是单条表单里的字段，参数的选项从这里来。
	fields []domain.ActionField
	// submitErr 是提交被拒的原因；running 表示正在提交。
	submitErr string
	running   bool
}

func newBatchController(cx *core.Scope, props WorkbenchProps, toaster *ui.Toaster, items func() []domain.Item) *batchController {
	c := &batchController{
		props: props, toaster: toaster, items: items, values: map[string]string{},
		active:  core.NewSignal(cx, false),
		checked: core.NewSignalFunc(cx, []string(nil), func(a, b []string) bool { return slices.Equal(a, b) }),
		state:   core.NewSignal(cx, &batchDialogState{}),
	}
	c.listedKeys = core.NewMemoFunc(cx, func() map[string]struct{} {
		data := props.data()
		keys := make(map[string]struct{}, len(data.Items)+len(data.AllItems))
		for _, item := range data.Items {
			keys[item.Key()] = struct{}{}
		}
		for _, item := range data.AllItems {
			keys[item.Key()] = struct{}{}
		}
		return keys
	}, func(a, b map[string]struct{}) bool { return maps.Equal(a, b) })
	return c
}

// available 表示列表能不能多选：已登录、这个禅道不是只读的，并且运行时配了
// 批量的两个回调。只读的禅道不给入口，与详情里的禅道操作一致。
func (c *batchController) available() bool {
	data := c.props.data()
	return !data.NeedsLogin && !data.ReadOnly && c.props.OnLoadBatchForm != nil && c.props.OnRunBatchAction != nil
}

// selected 返回勾选的事项，按勾选的先后；事项按列表当前的样子取——提交时
// 控制器按状态复核，这里给的就是刷新后的状态。列表里已经没有的（刷新后离开
// 待办的）自然不在其中。
func (c *batchController) selected() []domain.Item {
	checked := c.checked.Get()
	if len(checked) == 0 {
		return nil
	}
	current := make(map[string]domain.Item, len(c.items()))
	for _, item := range c.items() {
		current[item.Key()] = item
	}
	selected := make([]domain.Item, 0, len(checked))
	for _, key := range checked {
		if item, ok := current[key]; ok {
			selected = append(selected, item)
		}
	}
	return selected
}

// kind 是这次批量的对象：勾选的第一条的类型；没勾时为空。
func (c *batchController) kind() domain.ItemType { return itemKind(c.selected()) }

// itemKind 是这批事项的对象：按第一条算。
func itemKind(items []domain.Item) domain.ItemType {
	if len(items) > 0 {
		return items[0].Type
	}
	return ""
}

// canCheck 表示这条事项现在能不能勾：一次只处理一种对象，勾了一种别的类型
// 不给勾；不在指派基线里的也不给勾。
func (c *batchController) canCheck(item domain.Item) bool {
	if _, listed := c.listedKeys.Get()[item.Key()]; !listed {
		return false
	}
	kind := c.kind()
	return kind == "" || item.Type == kind
}

func (c *batchController) isChecked(key string) bool {
	return slices.Contains(c.checked.Get(), key)
}

// toggle 勾上或去掉一条。
func (c *batchController) toggle(item domain.Item, checked bool) {
	if checked && !c.canCheck(item) {
		return
	}
	keys := slices.DeleteFunc(slices.Clone(c.checked.Get()), func(key string) bool { return key == item.Key() })
	if checked {
		keys = append(keys, item.Key())
	}
	c.checked.Set(keys)
}

// checkAll 勾上当前对象的全部事项（没勾过时是列表第一条的类型）；取消勾选
// 时清空。
func (c *batchController) checkAll(checked bool) {
	if !checked {
		c.checked.Set(nil)
		return
	}
	c.checked.Set(c.kindKeys(c.kind()))
}

// kindKeys 是某种对象在列表里能勾的事项：没勾过时取第一条的类型。
func (c *batchController) kindKeys(kind domain.ItemType) []string {
	var keys []string
	for _, item := range c.items() {
		if !c.canCheck(item) || kind != "" && item.Type != kind {
			continue
		}
		kind = item.Type
		keys = append(keys, item.Key())
	}
	return keys
}

// allChecked 表示当前对象能勾的都勾了；some 表示勾了一部分（半选）。
func (c *batchController) allChecked() (all, some bool) {
	keys := c.kindKeys(c.kind())
	checked := 0
	for _, key := range keys {
		if c.isChecked(key) {
			checked++
		}
	}
	return len(keys) > 0 && checked == len(keys), checked > 0 && checked < len(keys)
}

// exit 离开多选模式，勾选一并清掉。
func (c *batchController) exit() {
	c.close()
	c.checked.Set(nil)
	c.active.Set(false)
}

func (c *batchController) update(fn func(*batchDialogState)) {
	c.state.Update(func(current *batchDialogState) *batchDialogState {
		next := *current
		fn(&next)
		return &next
	})
}

func (c *batchController) close() {
	c.request++
	c.state.Set(&batchDialogState{})
}

// open 打开某个批量操作的对话框。要参数的操作先读单条表单。
func (c *batchController) open(action domain.BatchAction) {
	selected := c.selected()
	if len(selected) == 0 || c.props.OnRunBatchAction == nil {
		return
	}
	c.values = map[string]string{}
	c.close()
	c.update(func(state *batchDialogState) { state.action = action.ID })
	if !batchNeedsForm(selected[0].Type, action.ID) {
		return
	}
	c.loadForm(selected[0], action.ID)
}

// loadForm 读勾选的第一条事项上该操作的单条表单，参数的选项从里面来。只有
// 一个选项的参数（如解决版本只有「主干」）直接选上。
func (c *batchController) loadForm(item domain.Item, action string) {
	if c.props.OnLoadBatchForm == nil {
		return
	}
	c.request++
	request := c.request
	c.update(func(state *batchDialogState) { state.loading, state.errMessage = true, "" })
	c.props.OnLoadBatchForm(item, action, func(form domain.ActionForm, errMessage string) {
		if request != c.request {
			return
		}
		if errMessage != "" {
			c.update(func(state *batchDialogState) { state.loading, state.errMessage = false, errMessage })
			return
		}
		for _, param := range batchParams(item.Type, action) {
			c.pickDefault(item.Type, form.Fields, param)
		}
		c.update(func(state *batchDialogState) { state.loading, state.fields = false, form.Fields })
	})
}

// pickDefault 给只有一个选项的参数选上那个选项（解决版本只有「主干」时不用
// 再选）。
func (c *batchController) pickDefault(kind domain.ItemType, fields []domain.ActionField, param batchParam) {
	if c.values[param.name] != "" {
		return
	}
	if options := batchOptions(kind, fields, param); len(options) == 1 {
		c.values[param.name] = options[0].Value
	}
}

// params 是这次提交要带的参数（只含对话框上现在要选的）；missing 是第一个
// 没选的参数的名字，都选了时为空。
func (c *batchController) params(kind domain.ItemType, action string) (params map[string]string, missing string) {
	params = map[string]string{}
	for _, param := range batchParams(kind, action) {
		if param.dependsOn != "" && c.values[param.dependsOn] != param.when {
			continue
		}
		value := strings.TrimSpace(c.values[param.name])
		if value == "" {
			if missing == "" {
				missing = param.label
			}
			continue
		}
		params[param.name] = value
	}
	return params, missing
}

// submit 提交批量操作。全部处理了就清掉勾选；禅道跳过了一部分也关闭对话框，
// 勾选留着（跳过的那些按刷新后的状态可以接着处理）；别的失败留在对话框里
// 说明原因。
func (c *batchController) submit() {
	state := *c.state.Get()
	items := c.selected()
	if state.action == "" || state.running || len(items) == 0 {
		return
	}
	kind := items[0].Type
	params, missing := c.params(kind, state.action)
	if missing != "" {
		c.update(func(state *batchDialogState) { state.submitErr = "请选择「" + missing + "」。" })
		return
	}
	label := batchActionLabel(kind, state.action)
	c.update(func(state *batchDialogState) { state.submitErr, state.running = "", true })
	c.props.OnRunBatchAction(items, state.action, params, func(outcome BatchOutcome) {
		if outcome.Message == "" || outcome.Skipped {
			c.close()
		} else {
			c.update(func(state *batchDialogState) { state.submitErr, state.running = outcome.Message, false })
		}
		switch {
		case outcome.Message == "":
			c.checked.Set(nil)
			showFeedback(c.toaster, ui.ToastSuccess, fmt.Sprintf("已批量%s %d 条%s", label, len(items), itemTypeLabel(kind)), "禅道已处理，列表正在刷新")
		case outcome.Skipped:
			showFeedback(c.toaster, ui.ToastWarning, fmt.Sprintf("批量%s完成，禅道没有处理全部", label), outcome.Message)
		default:
			showFeedback(c.toaster, ui.ToastError, fmt.Sprintf("批量%s失败", label), outcome.Message)
		}
	})
}

// ---- 列表上的入口 ----

// button 是工具栏上的「批量 / 退出批量」。
func (c *batchController) button() core.Node {
	return ui.Button{
		TextFunc: func() string {
			if c.active.Get() {
				return "退出批量"
			}
			return "批量"
		}, TestID: "toggle-batch", Variant: ui.ButtonOutline, Icon: lucide.ListChecks,
		OnPress: func() {
			if c.active.Get() {
				c.exit()
				return
			}
			c.active.Set(true)
		},
	}
}

// checkAllBox 是表头上的全选框：勾上当前对象的全部事项。
func (c *batchController) checkAllBox(cx *core.Scope) core.Node {
	return ui.Checkbox{
		TestID: "batch-check-all", Label: "全选",
		Checked:       func() bool { all, _ := c.allChecked(); return all },
		Indeterminate: func() bool { _, some := c.allChecked(); return some },
		OnChange:      c.checkAll,
	}
}

// rowCheck 是列表行前面的勾选框。
func (c *batchController) rowCheck(item domain.Item) core.Node {
	return ui.Checkbox{
		TestID: batchTestID(item.Key()), Label: "选择 " + itemTypeLabel(item.Type) + " #" + item.ID + " " + item.Title,
		Hint: "一次只批量处理一类事项，也只能处理还在待办里的",
		// 能不能勾随勾选变（先勾了任务，别的类型就不给勾了）：每次渲染时算。
		Checked:  func() bool { return c.isChecked(item.Key()) },
		Disabled: func() bool { return !c.canCheck(item) },
		OnChange: func(checked bool) { c.toggle(item, checked) },
	}
}

// bar 是表头下面的批量栏：已选几条、这种对象的批量操作、清除。
func (c *batchController) bar(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	selected := c.selected()
	kind := c.kind()
	children := []core.Node{core.Text{TestID: "batch-count", ContentFunc: func() string {
		if len(selected) == 0 {
			return "勾选要处理的" + itemTypeLabel(c.firstKind()) + "，再选操作"
		}
		return fmt.Sprintf("已选 %d 条%s", len(selected), itemTypeLabel(kind))
	}, MaxLines: 1, Style: ui.TypeLabel.Merge(core.Style{FontSize: 12}), StyleFunc: ui.Colored(colors.Text)}}
	for _, action := range domain.BatchActions(kind) {
		children = append(children, ui.Button{
			Text: action.Label, TestID: "batch-" + string(kind) + "-" + action.ID, Variant: ui.ButtonOutline, Size: ui.SizeSmall,
			OnPress: func() { c.open(action) },
		})
	}
	children = append(children, core.View{Style: core.Style{FlexGrow: 1}})
	if kind != "" {
		for _, item := range c.items() {
			if item.Type != kind && !c.isChecked(item.Key()) {
				children = append(children, core.Text{Content: "一次只批量处理一类事项", TestID: "batch-kind-note", MaxLines: 1,
					Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)})
				break
			}
		}
	}
	if len(selected) > 0 {
		children = append(children, ui.Button{Text: "清除", TestID: "batch-clear", Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { c.checked.Set(nil) }})
	}
	return core.View{
		TestID: "batch-bar",
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, ColumnGap: 8, RowGap: 6, Wrap: core.Wrap, FlexShrink: 0, Padding: core.Symmetric(6, 18)},
		StyleFunc: func() core.Style {
			return core.Style{Background: ui.Alpha(colors.Accent(), 0.06), BorderColor: colors.Line(), Borders: core.Edges{Bottom: 1}}
		},
		Children: children,
	}
}

// firstKind 是列表里第一条能勾的事项的类型（多选模式刚打开、还没勾时用）。
func (c *batchController) firstKind() domain.ItemType {
	for _, item := range c.items() {
		if c.canCheck(item) {
			return item.Type
		}
	}
	return domain.ItemTask
}

// ---- 对话框 ----

// dialog 是批量操作的确认框：说明禅道那边的规则、列出要处理的事项；要参数的
// 操作（指派给谁、解决方案、评审结果）在这里选。
func (c *batchController) dialog(cx *core.Scope) core.Node {
	state := func() *batchDialogState { return c.state.Get() }
	// heading 是「指派 3 条任务」：确认按钮上的字；加上「批量」是对话框标题。
	heading := func(prefix string) string {
		selected := c.selected()
		return fmt.Sprintf("%s%s %d 条%s", prefix, batchActionLabel(itemKind(selected), state().action), len(selected), itemTypeLabel(itemKind(selected)))
	}
	return ui.Dialog{
		TestID: "batch-dialog",
		TitleFunc: func() string {
			if state().action == "" {
				return ""
			}
			return heading("批量")
		},
		DescriptionFunc: func() string {
			current := state()
			if current.action == "" {
				return ""
			}
			return batchTip(itemKind(c.selected()), current.action)
		},
		Open: func() bool { return state().action != "" },
		OnOpenChange: func(shown bool, _ base.Reason) {
			if !shown {
				c.close()
			}
		},
		StyleFunc: func() core.Style { return settingsDialogChrome(cx) },
		Children: []core.Node{
			ui.ScrollView{Style: ui.FillRest, ContentStyle: core.Style{Gap: 12, Padding: core.Edges{Right: 4}}, Children: []core.Node{
				core.Dynamic(func(cx *core.Scope) core.Node { return c.dialogBody(cx) }),
				core.Dynamic(func(cx *core.Scope) core.Node { return batchItemList(cx, c.selected()) }),
			}},
		},
		Footer: []core.Node{
			ui.Button{Text: "取消", TestID: "cancel-batch", Variant: ui.ButtonGhost, OnPress: func() { c.close() }},
			ui.Button{
				TextFunc: func() string {
					if state().action == "" {
						return ""
					}
					return heading("")
				}, TestID: "confirm-batch", Variant: ui.ButtonPrimary,
				Busy:      func() bool { return state().running },
				BusyLabel: "正在提交",
				Disabled: func() bool {
					current := state()
					return current.running || current.loading || current.errMessage != "" || len(c.selected()) == 0
				},
				OnPress: c.submit,
			},
		},
	}
}

// dialogBody 是对话框里随状态变的部分：会被跳过的提醒、要选的参数、提交被拒
// 的原因。不要参数的操作只留前后的提醒。
func (c *batchController) dialogBody(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	current := *c.state.Get()
	if current.action == "" {
		return core.View{}
	}
	selected := c.selected()
	kind := itemKind(selected)
	if current.loading {
		return core.Text{Content: "正在读取选项…", TestID: "batch-form-loading", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)}
	}
	if current.errMessage != "" {
		return core.View{TestID: "batch-form-error", Style: core.Style{Gap: 8}, Children: []core.Node{
			settingsError(cx, func() string { return current.errMessage }, "batch-form-error-message"),
			ui.Button{Text: "重试", TestID: "retry-batch-form", Variant: ui.ButtonOutline, OnPress: func() {
				if len(selected) > 0 {
					c.loadForm(selected[0], current.action)
				}
			}},
		}}
	}
	children := []core.Node{}
	if skipped := batchSkipped(kind, current.action, selected); len(skipped) > 0 {
		children = append(children, core.Text{Content: skippedHint(skipped), TestID: "batch-skip-hint", MaxLines: 3,
			Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Warn)})
	}
	params := batchParams(kind, current.action)
	rows := []core.Node{}
	for _, param := range params {
		if param.dependsOn != "" && c.values[param.dependsOn] != param.when {
			continue
		}
		options := batchOptions(kind, current.fields, param)
		choices := make([]ui.Option[string], 0, len(options))
		for _, option := range options {
			choices = append(choices, ui.Option[string]{Value: option.Value, Label: option.Label})
		}
		rows = append(rows, batchRow(param.label, ui.Select[string]{
			Options: choices, TestID: "batch-param-" + param.name, Value: func() string { return c.values[param.name] },
			Placeholder: "选择" + param.label, Searchable: param.name == "assignedTo", SearchPlaceholder: "搜索",
			Invalid: func() bool { return current.submitErr != "" && c.values[param.name] == "" },
			OnChange: func(value string) {
				c.values[param.name] = value
				// 换了解决方案 / 评审结果，跟着出来的那个参数（解决版本、拒绝
				// 原因）重新选。
				for _, next := range params {
					if next.dependsOn == param.name {
						c.values[next.name] = ""
						c.pickDefault(kind, c.state.Get().fields, next)
					}
				}
				c.update(func(state *batchDialogState) { state.submitErr = "" })
			},
		}))
	}
	if len(rows) > 0 {
		children = append(children, settingsGroup(cx, rows))
	}
	if current.submitErr != "" {
		children = append(children, settingsError(cx, func() string { return current.submitErr }, "batch-submit-error"))
	}
	return core.View{TestID: "batch-dialog-body", Style: core.Style{Gap: 12}, Children: children}
}

// batchRow 是对话框里参数的一行：左边标签，右边下拉。
func batchRow(label string, control core.Node) core.Node {
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, ColumnGap: 12, RowGap: 6}, Children: []core.Node{
		core.Text{Content: label, Style: ui.TypeLabel.Merge(core.Style{Width: core.Pt(60), FlexShrink: 0})},
		control,
	}}
}

// batchItemList 列出要处理的事项与状态，提交前核对。最多列 batchListLimit 条。
func batchItemList(cx *core.Scope, items []domain.Item) core.Node {
	colors := ui.ColorsOf(cx)
	rows := make([]core.Node, 0, min(len(items), batchListLimit)+1)
	for _, item := range items[:min(len(items), batchListLimit)] {
		rows = append(rows, core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, ColumnGap: 8, RowGap: 4, Wrap: core.Wrap}, Children: []core.Node{
			core.Text{Content: "#" + item.ID, MaxLines: 1, Style: ui.TypeCaption.Merge(core.Style{FontFamily: Mono}), StyleFunc: ui.Colored(colors.Muted)},
			core.Text{Content: item.Title, MaxLines: 1, Style: ui.TypeCaption.Merge(core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}),
				StyleFunc: ui.Colored(colors.Text)},
			statusBadge(cx, func() string { return item.Status }),
		}})
	}
	if len(items) > batchListLimit {
		rows = append(rows, core.Text{Content: fmt.Sprintf("…还有 %d 条", len(items)-batchListLimit), MaxLines: 1, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)})
	}
	return core.View{TestID: "batch-items", Style: core.Style{Direction: core.Column, Gap: 4}, Children: rows}
}

const batchListLimit = 30

// batchTestID 把事项的键（task:28）写成测试标识里能用的样子（task-28）。
func batchTestID(key string) string { return "item-check-" + strings.ReplaceAll(key, ":", "-") }

// ---- 规则（取自禅道 22.7 各批量方法的源码，并在本机测试实例上实测）----

// batchParam 是批量操作要用户选的一个参数。
type batchParam struct {
	// name 是提交给禅道的参数名，label 是对话框里的名字。
	name, label string
	// dependsOn / when：只在 values[dependsOn] 等于 when 时才要这个参数
	// （解决版本只在「已解决」时要，拒绝原因只在「拒绝」时要）。
	dependsOn, when string
}

// batchParams 按顺序列出某种对象的某个批量操作要选的参数；不要参数的返回空。
func batchParams(kind domain.ItemType, action string) []batchParam {
	switch {
	case action == domain.BatchAssignTo:
		return []batchParam{{name: "assignedTo", label: "指派给"}}
	case kind == domain.ItemBug && action == domain.BatchResolve:
		return []batchParam{
			{name: "resolution", label: "解决方案"},
			{name: "resolvedBuild", label: "解决版本", dependsOn: "resolution", when: "fixed"},
		}
	case kind == domain.ItemStory && action == domain.BatchReview:
		return []batchParam{
			{name: "result", label: "评审结果"},
			{name: "reason", label: "拒绝原因", dependsOn: "result", when: "reject"},
		}
	}
	return nil
}

// batchNeedsForm 表示这个操作的选项要从单条表单里读。
func batchNeedsForm(kind domain.ItemType, action string) bool {
	return len(batchParams(kind, action)) > 0
}

// batchResolutions 是批量解决给得出的解决方案：禅道的批量解决只带解决方案与
// 解决版本，「重复 Bug」「转为需求」还要别的字段，不在这里。
var batchResolutions = []string{"bydesign", "external", "fixed", "notrepro", "postponed", "willnotfix"}

// batchReviewResults 是批量评审给得出的评审结果（单条评审表单里的「撤销变更」
// 批量接口没有）。
var batchReviewResults = []string{"pass", "clarify", "reject"}

// batchRejectReasons 是批量拒绝的原因，与禅道列表页批量栏给的一致。
var batchRejectReasons = []domain.ActionOption{
	{Value: "done", Label: "已完成"}, {Value: "postponed", Label: "延期"}, {Value: "willnotdo", Label: "不做"},
	{Value: "cancel", Label: "已取消"}, {Value: "bydesign", Label: "设计如此"},
}

// batchOptions 返回某个参数在单条表单里的选项，按禅道批量接口能接受的筛过
// （标签是禅道页面给的）；拒绝原因单条表单里没有，用固定的那张表。
func batchOptions(kind domain.ItemType, fields []domain.ActionField, param batchParam) []domain.ActionOption {
	var allowed []string
	name := param.name
	switch name {
	case "reason":
		return slices.Clone(batchRejectReasons)
	case "resolution":
		allowed = batchResolutions
	case "result":
		allowed = batchReviewResults
	}
	for _, field := range fields {
		if field.Name != name {
			continue
		}
		options := make([]domain.ActionOption, 0, len(field.Options))
		for _, option := range field.Options {
			if allowed == nil || slices.Contains(allowed, option.Value) {
				options = append(options, option)
			}
		}
		return options
	}
	return nil
}

// batchActionLabel 是操作在按钮上的文字。
func batchActionLabel(kind domain.ItemType, action string) string {
	for _, candidate := range domain.BatchActions(kind) {
		if candidate.ID == action {
			return candidate.Label
		}
	}
	return action
}

// batchTip 说明这个批量操作在禅道那边的规则。
func batchTip(kind domain.ItemType, action string) string {
	switch {
	case kind == domain.ItemTask && action == domain.BatchAssignTo:
		return "指派给所选的人。禅道会跳过已关闭的任务和未完成的多人任务。"
	case kind == domain.ItemTask && action == domain.BatchClose:
		return "所选任务全部关闭，未完成的也不例外。"
	case kind == domain.ItemTask && action == domain.BatchCancel:
		return "只取消未完成的任务，已完成、已取消、已关闭的不变。"
	case kind == domain.ItemBug && action == domain.BatchAssignTo:
		return "指派给所选的人。禅道会跳过已关闭的 Bug。"
	case kind == domain.ItemBug && action == domain.BatchConfirm:
		return "所选 Bug 确认为真实问题并指派给自己；已经确认过的不变。"
	case kind == domain.ItemBug && action == domain.BatchResolve:
		return "按所选方案解决，解决后指派给创建人。禅道只处理激活状态的 Bug，其余的跳过。"
	case kind == domain.ItemBug && action == domain.BatchClose:
		return "只关闭已解决的 Bug，其余的不变。"
	case kind == domain.ItemStory && action == domain.BatchAssignTo:
		return "指派给所选的人。禅道会跳过已关闭的需求。"
	case kind == domain.ItemStory && action == domain.BatchReview:
		return "只评审评审中的需求，其余的跳过；不是我评审的也跳过。确认通过后需求变为激活；有待明确则退回草稿，变更过的退回变更中；拒绝则需求关闭。变更过的需求（版本大于 1）不能拒绝。"
	}
	return ""
}

// batchSkipped 返回所选事项里禅道会跳过的（状态不对的），提交前提醒。
func batchSkipped(kind domain.ItemType, action string, items []domain.Item) []domain.Item {
	skipped := []domain.Item{}
	for _, item := range items {
		if batchSkips(kind, action, item.Status) {
			skipped = append(skipped, item)
		}
	}
	return skipped
}

// batchSkips 按禅道各批量方法的规则判断这个状态的事项会不会被跳过。
func batchSkips(kind domain.ItemType, action, status string) bool {
	finished := slices.Contains([]string{"done", "cancel", "closed"}, status)
	switch {
	case action == domain.BatchAssignTo:
		// 任务、Bug、需求的批量指派都跳过已关闭的。
		return status == "closed"
	case kind == domain.ItemTask && action == domain.BatchClose:
		return status == "closed"
	case kind == domain.ItemTask && action == domain.BatchCancel:
		return finished
	case kind == domain.ItemBug && action == domain.BatchResolve:
		return status != "active"
	case kind == domain.ItemBug && action == domain.BatchClose:
		return status != "resolved"
	case kind == domain.ItemStory && action == domain.BatchReview:
		return status != "reviewing"
	}
	return false
}

// skippedHint 把会被跳过的事项列出来，好让人先把它们去掉。
func skippedHint(skipped []domain.Item) string {
	ids := make([]string, 0, len(skipped))
	for _, item := range skipped {
		ids = append(ids, "#"+item.ID)
	}
	return strings.Join(ids, "、") + " 的状态不符合这个操作的要求，禅道会跳过。"
}
