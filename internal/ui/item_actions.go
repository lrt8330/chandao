package ui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"chandao/zentaotray/internal/domain"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// itemActionDef 是一条禅道生命周期操作：id 对应禅道的操作方法名。
type itemActionDef struct {
	id, label string
}

// actionHasForm 判断该动作在提交前需要用户在禅道表单里确认字段。目前只有
// 任务的「开始」（含暂停后的「继续」）：禅道会要求指派给、实际开始、
// 总计消耗、预计剩余与备注。
func actionHasForm(action string) bool { return action == "start" }

// itemActionsFor 返回事项在当前状态下可用的操作，与禅道页面上的操作
// 按钮一一对应。
func itemActionsFor(item domain.Item) []itemActionDef {
	status := strings.ToLower(strings.TrimSpace(item.Status))
	switch item.Type {
	case domain.ItemTask:
		switch status {
		case "wait":
			return []itemActionDef{{"start", "开始"}, {"cancel", "取消"}}
		case "doing":
			return []itemActionDef{{"finish", "完成"}, {"pause", "暂停"}, {"cancel", "取消"}}
		case "pause":
			return []itemActionDef{{"start", "继续"}, {"cancel", "取消"}}
		case "done", "cancel", "canceled", "cancelled":
			return []itemActionDef{{"close", "关闭"}}
		}
	case domain.ItemBug:
		switch status {
		case "active":
			return []itemActionDef{{"resolve", "解决"}, {"close", "关闭"}}
		case "resolved":
			return []itemActionDef{{"activate", "激活"}, {"close", "关闭"}}
		case "closed":
			return []itemActionDef{{"activate", "激活"}}
		}
	case domain.ItemStory:
		// 需求的操作（变更/关闭）暂不开放，保持只读。
	}
	return nil
}

// itemActionRequest 是待确认的一次操作。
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

// itemActionController 承载操作按钮与确认弹窗的共享状态：按钮把请求
// 放进 pending，弹窗确认后经 OnRunItemAction 执行，结果落在 feedback。
type itemActionController struct {
	props    WorkbenchProps
	selected func() domain.Item
	pending  *core.Signal[itemActionRequest]
	feedback *core.Signal[itemActionFeedback]
	// running 记录正在执行的事项；同一事项在完成前不接受重复提交。
	running *core.Signal[string]
	toaster *ui.Toaster
	// 「开始」表单的编辑值：与禅道开始弹窗的字段一一对应。
	formLoading    *core.Signal[bool]
	formAssignedTo *core.Signal[string]
	formRealStart  *core.Signal[string]
	formConsumed   *core.Signal[string]
	formLeft       *core.Signal[string]
	formComment    *core.Signal[string]
	formNotice     *core.Signal[string] // 读取表单失败时的提示（不阻止提交）
	formError      *core.Signal[string] // 校验或提交失败的原因
	// formClockOpen 是「实际开始」里展开的时/分/秒面板（hour/minute/second，
	// 空串表示收起）。面板直接展开在弹窗内，不用浮层，避免点选项时误关弹窗。
	formClockOpen *core.Signal[string]
	// formSeq 丢弃过期的表单读取回调，避免旧请求覆盖新弹窗。
	formSeq int
}

func newItemActionController(cx *core.Scope, props WorkbenchProps, selected func() domain.Item, toaster *ui.Toaster) *itemActionController {
	c := &itemActionController{
		props:          props,
		selected:       selected,
		pending:        core.NewSignal(cx, itemActionRequest{}),
		feedback:       core.NewSignal(cx, itemActionFeedback{}),
		running:        core.NewSignal(cx, ""),
		toaster:        toaster,
		formLoading:    core.NewSignal(cx, false),
		formAssignedTo: core.NewSignal(cx, ""),
		formRealStart:  core.NewSignal(cx, ""),
		// 工时留空表示「沿用禅道页面预填值」：读取失败时不要把剩余工时
		// 误写成 0。
		formConsumed:  core.NewSignal(cx, ""),
		formLeft:      core.NewSignal(cx, ""),
		formComment:   core.NewSignal(cx, ""),
		formNotice:    core.NewSignal(cx, ""),
		formError:     core.NewSignal(cx, ""),
		formClockOpen: core.NewSignal(cx, ""),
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
	return c
}

// bar 是详情里的操作按钮行；没有可用操作（如需求）时为空视图。
func (c *itemActionController) bar(cx *core.Scope, item func() domain.Item) core.Node {
	// 已离开待办的终态事项不做应用内操作：控制器会按基线拒绝过期写入，
	// 这里直接不给按钮，避免误导。
	if !c.inBaseline(item().Key()) {
		return core.View{}
	}
	defs := itemActionsFor(item())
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
				c.feedback.Set(itemActionFeedback{})
				request := itemActionRequest{item: item(), action: def}
				c.pending.Set(request)
				if actionHasForm(def.id) {
					c.beginForm(request)
				}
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

// confirmDialog 是简单操作的确认弹窗（「开始」走 startFormDialog）。写禅道
// 的动作都先经过这里或开始表单。确认时用最新数据重新核对事项状态；状态
// 已变化则不发请求，避免提交过期的写操作。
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
		c.props.OnRunItemAction(current.item, current.action.id, nil, func(errorMessage string) {
			c.running.Set("")
			if errorMessage == "" {
				c.feedback.Set(itemActionFeedback{key: key, message: "已提交，正在刷新…"})
				showFeedback(c.toaster, ui.ToastSuccess, "操作已提交", current.action.label+"成功，正在刷新事项状态")
				return
			}
			c.feedback.Set(itemActionFeedback{key: key, message: errorMessage})
			showFeedback(c.toaster, ui.ToastError, "操作失败", errorMessage)
		})
	}
	return ui.AlertDialog{
		TestID: "item-action-confirm",
		Open:   func() bool { return request().action.id != "" && !actionHasForm(request().action.id) },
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

// startFormChrome 是「开始」表单弹窗的尺寸：字段较多，比默认对话框宽，
// 窄窗口自动让位给弹窗边距。
func startFormChrome(cx *core.Scope) core.Style {
	window := cx.Env().Window()
	width := min(core.Points(560), max(core.Points(320), window.Width-80))
	return dialogChrome(cx).Merge(core.Style{Width: core.Pt(width)})
}

// beginForm 以禅道操作页的预填值重置「开始」表单，并向后台读取该页字段
// （指派给、实际开始、工时、备注）。读取失败时保留本地默认值，仍可提交。
func (c *itemActionController) beginForm(request itemActionRequest) {
	c.formSeq++
	seq := c.formSeq
	c.formNotice.Set("")
	c.formError.Set("")
	c.formClockOpen.Set("")
	c.formAssignedTo.Set("")
	c.formRealStart.Set(time.Now().Format("2006-01-02 15:04:05"))
	// 工时留空：读取失败时提交不会覆盖禅道页面上的预填值。
	c.formConsumed.Set("")
	c.formLeft.Set("")
	c.formComment.Set("")
	if c.props.OnLoadItemActionFields == nil {
		c.formLoading.Set(false)
		return
	}
	c.formLoading.Set(true)
	c.props.OnLoadItemActionFields(request.item, request.action.id, func(fields map[string]string, errorMessage string) {
		current := c.pending.Get()
		if seq != c.formSeq || current.action.id != request.action.id || current.item.Key() != request.item.Key() {
			return
		}
		c.formLoading.Set(false)
		if errorMessage != "" {
			c.formNotice.Set("读取禅道表单失败，已用本地默认值：" + errorMessage)
			return
		}
		setFieldIfPresent(fields, "assignedTo", c.formAssignedTo)
		setFieldIfPresent(fields, "realStarted", c.formRealStart)
		setFieldIfPresent(fields, "consumed", c.formConsumed)
		setFieldIfPresent(fields, "left", c.formLeft)
		setFieldIfPresent(fields, "comment", c.formComment)
	})
}

// setFieldIfPresent 只在页面确实带该字段时回填，避免把不存在的字段清空。
func setFieldIfPresent(fields map[string]string, name string, signal *core.Signal[string]) {
	if value, ok := fields[name]; ok {
		signal.Set(value)
	}
}

// startFormDialog 是「开始」操作的表单弹窗：字段与禅道开始弹窗一致——指派给、
// 实际开始、总计消耗、预计剩余、备注，提交后由网关按同名字段写回禅道。
func (c *itemActionController) startFormDialog(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	labelStyle := ui.TypeLabel.Merge(core.Style{Width: core.Pt(72), FlexShrink: 0, Margin: core.Edges{Top: 6}})
	label := func(text string) core.Node {
		return core.Text{Content: text, Style: labelStyle, StyleFunc: ui.Colored(colors.Muted)}
	}
	row := func(text string, control core.Node) core.Node {
		return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: 12}, Children: []core.Node{label(text), control}}
	}
	input := func(testID, placeholder string, signal *core.Signal[string]) ui.Input {
		return ui.Input{
			TestID: testID, Placeholder: placeholder, Value: signal.Get, OnChange: signal.Set,
			Disabled: c.formLoading.Get,
			Style:    core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)},
		}
	}
	hoursRow := func(text, testID string, signal *core.Signal[string]) core.Node {
		return row(text, core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}, Children: []core.Node{
			input(testID, "0", signal),
			core.Text{Content: "小时", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
		}})
	}
	message := func(content func() string, danger bool) core.Node {
		return core.Show{When: func() bool { return content() != "" }, Then: func(*core.Scope) core.Node {
			style := ui.Colored(colors.Muted)
			if danger {
				style = ui.Colored(colors.Danger)
			}
			return core.Text{ContentFunc: content, Style: ui.TypeCaption, StyleFunc: style}
		}}
	}
	return ui.Dialog{
		TestID: "item-action-start-form",
		Open:   func() bool { return actionHasForm(c.pending.Get().action.id) },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				c.pending.Set(itemActionRequest{})
			}
		},
		Label: "开始任务",
		// 表单里的日期/时间弹层可能伸出弹窗边界；点在外面不应把整张表单
		// 关掉、丢掉已填内容，关闭交给「取消」和 Esc。
		NoCloseOnBackdropPress: true,
		TitleFunc: func() string {
			current := c.pending.Get()
			if current.action.id == "" {
				return "开始任务"
			}
			return current.action.label + itemTypeLabel(current.item.Type)
		},
		DescriptionFunc: func() string {
			current := c.pending.Get()
			if current.item.ID == "" {
				return ""
			}
			return fmt.Sprintf("#%s %s", current.item.ID, current.item.Title)
		},
		Children: []core.Node{
			row("指派给", input("start-assigned-to", "留空保持当前指派", c.formAssignedTo)),
			row("实际开始", core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)},
				Children: []core.Node{
					ui.DatePicker{
						TestID:      "start-real-date",
						Placeholder: "选择日期",
						Disabled:    c.formLoading.Get,
						Value: func() base.DateValue {
							day, _ := realStartedParts(c.formRealStart.Get())
							return day
						},
						OnChange: func(value base.DateValue) {
							if !value.IsSet() {
								return
							}
							_, clock := realStartedParts(c.formRealStart.Get())
							c.formRealStart.Set(formatRealStarted(value.Start, clock))
						},
						Style: core.Style{Width: core.Pt(140), FlexShrink: 1},
					},
					c.clockTrigger(cx, "时", "hour"),
					core.Text{Content: ":", Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)},
					c.clockTrigger(cx, "分", "minute"),
					core.Text{Content: ":", Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)},
					c.clockTrigger(cx, "秒", "second"),
				},
			}),
			c.clockList(cx),
			hoursRow("总计消耗", "start-consumed", c.formConsumed),
			hoursRow("预计剩余", "start-left", c.formLeft),
			row("备注", ui.Input{
				TestID: "start-comment", Placeholder: "备注（可选）", Multiline: true,
				Value: c.formComment.Get, OnChange: c.formComment.Set,
				Disabled: c.formLoading.Get,
				Style:    core.Style{Height: core.Pt(120), FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)},
			}),
			core.Show{When: c.formLoading.Get, Then: func(*core.Scope) core.Node {
				return core.Text{Content: "正在读取禅道表单…", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)}
			}},
			message(c.formNotice.Get, false),
			message(c.formError.Get, true),
		},
		Footer: []core.Node{
			ui.Button{Text: "取消", TestID: "cancel-item-action-form", Variant: ui.ButtonOutline, OnPress: func() {
				c.pending.Set(itemActionRequest{})
			}},
			ui.Button{
				TextFunc: func() string {
					if label := c.pending.Get().action.label; label != "" {
						return label
					}
					return "开始"
				},
				TestID: "confirm-item-action-form", Variant: ui.ButtonPrimary,
				Disabled: func() bool { return c.formLoading.Get() || c.running.Get() != "" },
				Busy:     func() bool { return c.running.Get() != "" },
				OnPress:  c.submitForm,
			},
		},
		Style: startFormChrome(cx),
	}
}

// submitForm 校验表单并提交；失败时保留弹窗与已填内容，方便直接重试。
func (c *itemActionController) submitForm() {
	current := c.pending.Get()
	if current.action.id == "" || c.props.OnRunItemAction == nil {
		return
	}
	c.formClockOpen.Set("")
	fields, message := c.formFields()
	if message != "" {
		c.formError.Set(message)
		return
	}
	key := current.item.Key()
	if c.running.Get() != "" {
		c.formError.Set("上一个操作仍在执行，请稍候。")
		return
	}
	if message := c.staleMessage(current); message != "" {
		c.pending.Set(itemActionRequest{})
		c.feedback.Set(itemActionFeedback{key: key, message: message})
		return
	}
	c.formError.Set("")
	c.running.Set(key)
	c.feedback.Set(itemActionFeedback{key: key, message: "正在执行…"})
	c.props.OnRunItemAction(current.item, current.action.id, fields, func(errorMessage string) {
		c.running.Set("")
		if errorMessage == "" {
			c.pending.Set(itemActionRequest{})
			c.feedback.Set(itemActionFeedback{key: key, message: "已提交，正在刷新…"})
			showFeedback(c.toaster, ui.ToastSuccess, "操作已提交", current.action.label+"成功，正在刷新事项状态")
			return
		}
		c.formError.Set(errorMessage)
		c.feedback.Set(itemActionFeedback{key: key, message: errorMessage})
		showFeedback(c.toaster, ui.ToastError, "操作失败", errorMessage)
	})
}

// formFields 校验并收集表单提交值；空字段不覆盖禅道页面的预填值。
func (c *itemActionController) formFields() (map[string]string, string) {
	fields := make(map[string]string, 5)
	if assignedTo := strings.TrimSpace(c.formAssignedTo.Get()); assignedTo != "" {
		fields["assignedTo"] = assignedTo
	}
	if realStarted := strings.TrimSpace(c.formRealStart.Get()); realStarted != "" {
		if !validRealStarted(realStarted) {
			return nil, "实际开始需填写为 2026-12-02 09:40:24 这样的日期时间。"
		}
		fields["realStarted"] = realStarted
	}
	for _, field := range []struct {
		name   string
		label  string
		signal *core.Signal[string]
	}{
		{"consumed", "总计消耗", c.formConsumed},
		{"left", "预计剩余", c.formLeft},
	} {
		value := strings.TrimSpace(field.signal.Get())
		if value == "" {
			continue
		}
		number, err := strconv.ParseFloat(value, 64)
		if err != nil || number < 0 {
			return nil, field.label + "请填写不小于 0 的数字。"
		}
		fields[field.name] = value
	}
	if comment := strings.TrimSpace(c.formComment.Get()); comment != "" {
		fields["comment"] = comment
	}
	return fields, ""
}

// realStartedParts 把「YYYY-MM-DD HH:MM:SS」拆成日期与时刻，供日历与时间
// 选择器各自编辑。DateValue 以 UTC 承载日期，这里只搬分量、不做时区换算。
func realStartedParts(raw string) (base.DateValue, base.TimeOfDay) {
	raw = strings.TrimSpace(raw)
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02"} {
		parsed, err := time.ParseInLocation(layout, raw, time.Local)
		if err != nil {
			continue
		}
		day := base.DateValue{Start: base.NewDate(parsed.Year(), parsed.Month(), parsed.Day(), base.TimeOfDay{})}
		clock := base.TimeOfDay{Hour: parsed.Hour(), Minute: parsed.Minute(), Second: parsed.Second()}
		return day, clock
	}
	return base.DateValue{}, base.TimeOfDay{}
}

// clockTrigger 是「时/分/秒」的显示按钮：点开后在弹窗内展开可滚动的数字面板。
func (c *itemActionController) clockTrigger(cx *core.Scope, label, part string) core.Node {
	return ui.Button{
		TextFunc: func() string { return c.clockLabel(part) },
		TestID:   "start-real-" + part,
		Label:    label,
		Variant:  ui.ButtonOutline,
		Disabled: c.formLoading.Get,
		Style:    core.Style{Width: core.Pt(62), Padding: core.Symmetric(0, 6)},
		OnPress: func() {
			if c.formClockOpen.Get() == part {
				c.formClockOpen.Set("")
				return
			}
			c.formClockOpen.Set(part)
		},
	}
}

// clockLabel 返回时/分/秒当前值的两位数字。
func (c *itemActionController) clockLabel(part string) string {
	_, clock := realStartedParts(c.formRealStart.Get())
	switch part {
	case "hour":
		return fmt.Sprintf("%02d", clock.Hour)
	case "minute":
		return fmt.Sprintf("%02d", clock.Minute)
	default:
		return fmt.Sprintf("%02d", clock.Second)
	}
}

// clockList 是展开在弹窗内的时/分/秒数字面板：固定高度、可滚动，选中后立即
// 回写并收起。面板放在弹窗内容里而不是浮层：NSGo 的 Select 浮层在模态弹窗中
// 会被当成点击背景，导致整个弹窗被关掉。
func (c *itemActionController) clockList(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{When: func() bool { return c.formClockOpen.Get() != "" }, Then: func(*core.Scope) core.Node {
		part := c.formClockOpen.Get()
		count, title := 60, "分"
		switch part {
		case "hour":
			count, title = 24, "时"
		case "second":
			count, title = 60, "秒"
		}
		options := make([]core.Node, 0, count)
		for i := 0; i < count; i++ {
			i := i
			value := fmt.Sprintf("%02d", i)
			options = append(options, ui.Button{
				Text: value, TestID: "start-clock-" + part + "-" + value,
				Variant: ui.ButtonGhost,
				Style:   core.Style{Width: core.Pt(40)},
				OnPress: func() {
					c.setClockPart(part, i)
					c.formClockOpen.Set("")
				},
			})
		}
		return core.View{
			TestID: "start-clock-list",
			Style: core.Style{Margin: core.Edges{Left: 84}, BorderWidth: 1, BorderColor: colors.Border(),
				CornerRadius: 8, Padding: core.All(8), Gap: 6},
			Children: []core.Node{
				core.Text{Content: "选择" + title, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
				ui.ScrollView{
					Style:        core.Style{Height: core.Pt(150)},
					ContentStyle: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 4},
					Children:     options,
				},
			},
		}
	}}
}

// setClockPart 把面板里选中的数字写回实际开始的时间部分。
func (c *itemActionController) setClockPart(part string, value int) {
	day, clock := realStartedParts(c.formRealStart.Get())
	if !day.IsSet() {
		return
	}
	switch part {
	case "hour":
		clock.Hour = value
	case "minute":
		clock.Minute = value
	default:
		clock.Second = value
	}
	c.formRealStart.Set(formatRealStarted(day.Start, clock))
}

// formatRealStarted 把日历选中的日期与时间选择器选中的时刻合成禅道提交格式。
func formatRealStarted(day time.Time, clock base.TimeOfDay) string {
	return fmt.Sprintf("%04d-%02d-%02d %02d:%02d:%02d",
		day.Year(), int(day.Month()), day.Day(), clock.Hour, clock.Minute, clock.Second)
}

// validRealStarted 接受禅道常见的日期时间写法（可带秒）；空串由调用方另行
// 处理（不覆盖页面预填值）。
func validRealStarted(value string) bool {
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02"} {
		if _, err := time.ParseInLocation(layout, value, time.Local); err == nil {
			return true
		}
	}
	return false
}

// inBaseline 判断事项是否仍在当前待办基线里。
func (c *itemActionController) inBaseline(key string) bool {
	for _, item := range c.props.data().Items {
		if item.Key() == key {
			return true
		}
	}
	return false
}

// staleMessage 返回阻止提交的原因；空串表示当前状态仍匹配。
func (c *itemActionController) staleMessage(request itemActionRequest) string {
	for _, item := range c.props.data().Items {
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
