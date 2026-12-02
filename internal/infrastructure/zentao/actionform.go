package zentao

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"chandao/zentaotray/internal/domain"
	"golang.org/x/net/html"
)

// actionFieldLabels 是操作页字段的中文名。禅道 22.x 的表单控件常由
// ZUI picker 渲染，标签可能不在同一个 DOM 分支里，因此已知字段优先用
// 这里的名字，其余再从页面上找 label。
var actionFieldLabels = map[string]string{
	"title":          "标题",
	"type":           "类型",
	"status":         "状态",
	"severity":       "严重程度",
	"pri":            "优先级",
	"product":        "产品",
	"branch":         "分支",
	"module":         "模块",
	"project":        "项目",
	"execution":      "执行",
	"plan":           "计划",
	"story":          "相关需求",
	"task":           "相关任务",
	"case":           "相关用例",
	"assignedTo":     "指派给",
	"openedBy":       "创建者",
	"openedDate":     "创建日期",
	"openedBuild":    "影响版本",
	"resolvedBy":     "解决者",
	"resolvedDate":   "解决日期",
	"resolvedBuild":  "解决版本",
	"resolution":     "解决方案",
	"duplicateBug":   "重复 Bug",
	"duplicateStory": "重复需求",
	"closedBy":       "关闭者",
	"closedDate":     "关闭日期",
	"closedReason":   "关闭原因",
	"activatedDate":  "激活日期",
	"activatedCount": "激活次数",
	"comment":        "备注",
	"workHours":      "本次工时",
	"mailto":         "抄送给",
	"keywords":       "关键词",
	"os":             "操作系统",
	"browser":        "浏览器",
	"steps":          "重现步骤",
	"desc":           "描述",
	"deadline":       "截止日期",
	"estimate":       "预计工时",
	"consumed":       "已消耗",
	"left":           "剩余工时",
	"realStarted":    "实际开始",
	"finishedDate":   "完成日期",
	"canceledReason": "取消原因",
	"feedbackBy":     "反馈者",
	"notifyEmail":    "邮件通知",
	"uid":            "",
}

// ParseActionFields 提取操作页表单里的可编辑字段，保持页面顺序。
func ParseActionFields(body []byte, objectType string) ([]domain.ActionField, error) {
	doc, err := html.Parse(strings.NewReader(string(body)))
	if err != nil {
		return nil, fmt.Errorf("parse HTML: %w", err)
	}
	form := findActionFormNode(doc, objectType)
	if form == nil {
		return nil, ErrActionFormNotFound
	}
	builder := &actionFieldBuilder{index: map[string]int{}}
	walkHTMLElements(form, func(node *html.Node) {
		if node == form {
			return
		}
		builder.visit(node)
	})
	return builder.fields, nil
}

type actionFieldBuilder struct {
	fields []domain.ActionField
	index  map[string]int
}

func (b *actionFieldBuilder) visit(node *html.Node) {
	switch node.Data {
	case "select":
		b.addSelect(node)
	case "textarea":
		b.addTextarea(node)
	case "input":
		b.addInput(node)
	case "div", "span", "button":
		b.addWidgets(node)
	}
}

func (b *actionFieldBuilder) addSelect(node *html.Node) {
	name := strings.TrimSpace(attr(node, "name"))
	if name == "" || skipActionFieldName(name) {
		return
	}
	field := domain.ActionField{
		Name:     name,
		Label:    actionFieldLabel(node, name),
		Kind:     domain.ActionFieldSelect,
		Required: actionFieldRequired(node),
	}
	multiple := hasAttribute(node, "multiple")
	if multiple {
		field.Kind = domain.ActionFieldMultiSelect
	}
	var first string
	walkHTMLElements(node, func(option *html.Node) {
		if option.Data != "option" {
			return
		}
		value, ok := getAttr(option, "value")
		if !ok {
			value = strings.TrimSpace(textContent(option))
		}
		label := strings.TrimSpace(textContent(option))
		if label == "" {
			label = value
		}
		field.Options = append(field.Options, domain.ActionOption{Value: value, Label: label})
		if first == "" {
			first = value
		}
		if hasAttribute(option, "selected") {
			if multiple {
				field.Values = append(field.Values, value)
			} else {
				field.Value = value
			}
		}
	})
	if !multiple && field.Value == "" {
		// 浏览器单选下拉默认提交第一项。
		field.Value = first
	}
	b.add(field)
}

func (b *actionFieldBuilder) addTextarea(node *html.Node) {
	name := strings.TrimSpace(attr(node, "name"))
	if name == "" || skipActionFieldName(name) {
		return
	}
	b.add(domain.ActionField{
		Name:        name,
		Label:       actionFieldLabel(node, name),
		Kind:        domain.ActionFieldTextarea,
		Value:       textContent(node),
		Required:    actionFieldRequired(node),
		ReadOnly:    hasAttribute(node, "readonly") || hasAttribute(node, "disabled"),
		Placeholder: attr(node, "placeholder"),
	})
}

func (b *actionFieldBuilder) addInput(node *html.Node) {
	name := strings.TrimSpace(attr(node, "name"))
	if name == "" || skipActionFieldName(name) {
		return
	}
	inputType := strings.ToLower(strings.TrimSpace(attr(node, "type")))
	switch inputType {
	case "hidden", "submit", "reset", "button", "image", "file":
		return
	case "checkbox", "radio":
		b.addChoice(node, name, inputType)
		return
	}
	kind := domain.ActionFieldText
	switch inputType {
	case "number", "range":
		kind = domain.ActionFieldNumber
	case "date", "datetime", "datetime-local", "time":
		kind = domain.ActionFieldDate
	}
	b.add(domain.ActionField{
		Name:        name,
		Label:       actionFieldLabel(node, name),
		Kind:        kind,
		Value:       attr(node, "value"),
		Required:    actionFieldRequired(node),
		ReadOnly:    hasAttribute(node, "readonly") || hasAttribute(node, "disabled"),
		Placeholder: attr(node, "placeholder"),
	})
}

// addChoice 把同名的单选/复选控件合并成一个字段：每个控件是一个选项，
// 勾选状态决定当前值。页面上的选项文字通常在控件后面或外层 label 里。
func (b *actionFieldBuilder) addChoice(node *html.Node, name, inputType string) {
	value, ok := getAttr(node, "value")
	if !ok {
		value = "on"
	}
	label := strings.TrimSpace(attr(node, "title"))
	if label == "" {
		label = choiceText(node)
	}
	if label == "" {
		label = value
	}
	kind := domain.ActionFieldRadio
	if inputType == "checkbox" {
		kind = domain.ActionFieldCheckbox
	}
	checked := hasAttribute(node, "checked")
	if index, exists := b.index[name]; exists {
		field := &b.fields[index]
		field.Options = append(field.Options, domain.ActionOption{Value: value, Label: label})
		if checked {
			if field.Kind == domain.ActionFieldCheckbox {
				field.Values = append(field.Values, value)
			} else {
				field.Value = value
			}
		}
		return
	}
	field := domain.ActionField{
		Name:     name,
		Label:    actionFieldLabel(node, name),
		Kind:     kind,
		Required: actionFieldRequired(node),
	}
	field.Options = append(field.Options, domain.ActionOption{Value: value, Label: label})
	if checked {
		if kind == domain.ActionFieldCheckbox {
			field.Values = append(field.Values, value)
		} else {
			field.Value = value
		}
	}
	b.add(field)
}

// addWidgets 处理 ZUI picker：这类控件不在 form 字段里，配置写在属性上。
func (b *actionFieldBuilder) addWidgets(node *html.Node) {
	for _, attribute := range node.Attr {
		switch strings.ToLower(attribute.Key) {
		case "zui-create-picker":
			b.addPicker(node, attribute.Val)
		case "zui-create-datetimepicker", "zui-create-datepicker", "zui-create-timepicker":
			b.addDateWidget(node, attribute.Val)
		}
	}
}

type actionPickerConfig struct {
	Name         string          `json:"name"`
	DefaultValue json.RawMessage `json:"defaultValue"`
	Items        []struct {
		Value string `json:"value"`
		Text  string `json:"text"`
		Label string `json:"label"`
	} `json:"items"`
	Multiple    bool   `json:"multiple"`
	Required    bool   `json:"required"`
	Placeholder string `json:"placeholder"`
	Readonly    bool   `json:"readonly"`
}

func (b *actionFieldBuilder) addPicker(node *html.Node, raw string) {
	var config actionPickerConfig
	if json.Unmarshal([]byte(raw), &config) != nil || strings.TrimSpace(config.Name) == "" {
		return
	}
	name := strings.TrimSpace(config.Name)
	if skipActionFieldName(name) {
		return
	}
	field := domain.ActionField{
		Name:        name,
		Label:       actionFieldLabel(node, name),
		Kind:        domain.ActionFieldSelect,
		Required:    config.Required,
		ReadOnly:    config.Readonly,
		Placeholder: config.Placeholder,
	}
	for _, item := range config.Items {
		label := strings.TrimSpace(item.Text)
		if label == "" {
			label = strings.TrimSpace(item.Label)
		}
		if label == "" {
			label = item.Value
		}
		field.Options = append(field.Options, domain.ActionOption{Value: item.Value, Label: label})
	}
	values := pickerValues(config.DefaultValue)
	if config.Multiple {
		field.Kind = domain.ActionFieldMultiSelect
		field.Values = values
	} else if len(values) > 0 {
		field.Value = values[0]
	}
	if len(field.Options) == 0 {
		// 选项由远端加载或没有候选：先补常见取值，仍为空则退回文本框。
		field.Options = fallbackActionOptions(name)
	}
	if len(field.Options) == 0 {
		field.Kind = domain.ActionFieldText
		field.Values = nil
	}
	b.add(field)
}

// fallbackActionOptions 是页面没给出候选时仍应能选的常见值，避免用户
// 对着空下拉或被迫手写 fixed/wontfix 这类内部值。
func fallbackActionOptions(name string) []domain.ActionOption {
	switch name {
	case "resolution":
		return []domain.ActionOption{
			{Value: "fixed", Label: "已解决"},
			{Value: "wontfix", Label: "不予解决"},
			{Value: "bydesign", Label: "设计如此"},
			{Value: "duplicate", Label: "重复 Bug"},
			{Value: "external", Label: "外部原因"},
			{Value: "notrepro", Label: "无法重现"},
			{Value: "postponed", Label: "延期处理"},
		}
	case "closedReason":
		return []domain.ActionOption{
			{Value: "done", Label: "已完成"},
			{Value: "postponed", Label: "延期处理"},
			{Value: "duplicate", Label: "重复"},
		}
	}
	return nil
}

func (b *actionFieldBuilder) addDateWidget(node *html.Node, raw string) {
	var config actionPickerConfig
	if json.Unmarshal([]byte(raw), &config) != nil || strings.TrimSpace(config.Name) == "" {
		return
	}
	name := strings.TrimSpace(config.Name)
	if skipActionFieldName(name) {
		return
	}
	values := pickerValues(config.DefaultValue)
	value := ""
	if len(values) > 0 {
		value = values[0]
	}
	b.add(domain.ActionField{
		Name:        name,
		Label:       actionFieldLabel(node, name),
		Kind:        domain.ActionFieldDate,
		Value:       value,
		Required:    config.Required,
		ReadOnly:    config.Readonly,
		Placeholder: config.Placeholder,
	})
}

// pickerValues 把 defaultValue 归一成字符串列表（可能是字符串、数字或数组）。
func pickerValues(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return nil
	}
	return pickerValueStrings(value)
}

func pickerValueStrings(value any) []string {
	switch value := value.(type) {
	case nil:
		return nil
	case string:
		return []string{value}
	case float64:
		return []string{strconv.FormatFloat(value, 'f', -1, 64)}
	case bool:
		if value {
			return []string{"1"}
		}
		return nil
	case []any:
		var values []string
		for _, item := range value {
			values = append(values, pickerValueStrings(item)...)
		}
		return values
	}
	return []string{fmt.Sprint(value)}
}

func (b *actionFieldBuilder) add(field domain.ActionField) {
	if field.Name == "" {
		return
	}
	if index, exists := b.index[field.Name]; exists {
		// 同名控件已存在（例如隐藏 input 与 picker 同时出现）：保留先出现的。
		_ = index
		return
	}
	b.index[field.Name] = len(b.fields)
	b.fields = append(b.fields, field)
}

func skipActionFieldName(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "uid", "token", "onlybody", "zentaosid", "case":
		return true
	}
	return false
}

func actionFieldRequired(node *html.Node) bool {
	if hasAttribute(node, "required") || strings.EqualFold(attr(node, "aria-required"), "true") {
		return true
	}
	for current := node.Parent; current != nil; current = current.Parent {
		if current.Data == "form" {
			break
		}
		if hasClass(current, "required") {
			return true
		}
		if current.Data == "label" {
			return false
		}
	}
	return false
}

// actionFieldLabel 依次尝试已知字段名、控件自身提示、label[for] 与最近的
// 表单行标签；都没有时退回字段名，至少让用户知道在改哪个字段。
func actionFieldLabel(node *html.Node, name string) string {
	if label := actionFieldLabels[name]; label != "" {
		return label
	}
	for _, key := range []string{"aria-label", "placeholder", "title"} {
		if value := strings.TrimSpace(attr(node, key)); value != "" {
			return value
		}
	}
	if id := strings.TrimSpace(attr(node, "id")); id != "" {
		if label := labelFor(node, id); label != "" {
			return label
		}
	}
	for current := node.Parent; current != nil; current = current.Parent {
		if current.Data == "form" {
			break
		}
		if hasClass(current, "form-group") || hasClass(current, "form-row") || hasClass(current, "control-group") || current.Data == "tr" {
			if label := firstLabelIn(current); label != "" {
				return label
			}
		}
	}
	return name
}

// firstLabelIn 取表单行里的第一个标签文字；表格布局里退回表头单元格。
func firstLabelIn(container *html.Node) string {
	label := ""
	walkHTMLElements(container, func(node *html.Node) {
		if label != "" {
			return
		}
		if node.Data == "label" || node.Data == "th" {
			label = cleanFieldLabel(textContent(node))
		}
	})
	return label
}

func labelFor(node *html.Node, id string) string {
	root := node
	for root.Parent != nil {
		root = root.Parent
	}
	label := ""
	walkHTMLElements(root, func(candidate *html.Node) {
		if label != "" || candidate.Data != "label" {
			return
		}
		if strings.EqualFold(strings.TrimSpace(attr(candidate, "for")), id) {
			label = cleanFieldLabel(textContent(candidate))
		}
	})
	return label
}

func cleanFieldLabel(value string) string {
	value = strings.TrimSpace(value)
	value = strings.TrimSuffix(value, "：")
	value = strings.TrimSuffix(value, ":")
	value = strings.TrimSuffix(value, "*")
	return strings.TrimSpace(value)
}

// choiceText 取单选/复选控件旁边的文字：外层 label、后继文本或同级 label。
func choiceText(node *html.Node) string {
	for current := node.Parent; current != nil; current = current.Parent {
		if current.Data == "form" {
			break
		}
		if current.Data == "label" {
			return cleanFieldLabel(textContent(current))
		}
		if hasClass(current, "checkbox") || hasClass(current, "radio") {
			return cleanFieldLabel(textContent(current))
		}
	}
	for sibling := node.NextSibling; sibling != nil; sibling = sibling.NextSibling {
		if sibling.Type == html.TextNode {
			if text := strings.TrimSpace(sibling.Data); text != "" {
				return cleanFieldLabel(text)
			}
		}
		if sibling.Type == html.ElementNode && sibling.Data == "label" {
			return cleanFieldLabel(textContent(sibling))
		}
	}
	return ""
}

// findActionFormNode 找出 action 属性含对象类型的表单（与 parseActionForm
// 的判定一致），供字段解析使用。
func findActionFormNode(doc *html.Node, objectType string) *html.Node {
	var found *html.Node
	walkHTMLElements(doc, func(node *html.Node) {
		if found != nil || node.Data != "form" {
			return
		}
		actionAttr := strings.ToLower(attr(node, "action"))
		if actionAttr != "" && !strings.Contains(actionAttr, objectType) {
			return
		}
		fields := make(map[string]struct{})
		walkHTMLElements(node, func(control *html.Node) {
			if control == node {
				return
			}
			switch control.Data {
			case "input", "select", "textarea":
				if name := strings.TrimSpace(attr(control, "name")); name != "" {
					fields[name] = struct{}{}
				}
			}
			for _, attribute := range control.Attr {
				if !strings.EqualFold(attribute.Key, "zui-create-picker") {
					continue
				}
				var config actionPickerConfig
				if json.Unmarshal([]byte(attribute.Val), &config) == nil && strings.TrimSpace(config.Name) != "" {
					fields[config.Name] = struct{}{}
				}
			}
		})
		if len(fields) == 0 {
			return
		}
		found = node
	})
	return found
}
