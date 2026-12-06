package zentao

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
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
	"plan":           "所属计划",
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
	"notifyEmail":    "通知邮箱",
	"uid":            "",
	// 需求的评审、变更与 22.7 的指派、记录工时表单用到的字段。
	"reviewer":      "评审人",
	"reviewedBy":    "评审人",
	"reviewedDate":  "评审时间",
	"reviewResult":  "评审结果",
	"reviewComment": "评审意见",
	"needNotReview": "无需评审",
	"storyType":     "需求类型",
	"spec":          "需求描述",
	"verify":        "验收标准",
	"source":        "来源",
	"sourceNote":    "来源备注",
	"category":      "类别",
	"stage":         "所处阶段",
	"parent":        "父需求",
	"afterStart":    "开始后",
	"date":          "日期",
	"dates":         "日期",
	"work":          "工作内容",
	// 22.7 实机页面（2026-12-06，普通版）里出现、名字取自禅道语言文件的字段。
	"result":          "评审结果",
	"estStarted":      "预计开始",
	"team":            "团队",
	"teamEstimate":    "团队预计工时",
	"currentConsumed": "本次消耗",
	"progress":        "进度",
	"grade":           "需求层级",
	"multiple":        "多人任务",
	"mode":            "任务模式",
}

// actionFieldLabelsByObject 是同一个字段名在不同对象上叫法不同的名字，优先于
// actionFieldLabels：任务的 parent 是父任务，需求的 parent 是父需求。禅道待办的
// 几个「待定」勾选框在页面上都叫「待定」，这里按各自管的那一项区分（22.7：
// 新建页是 switchDate / switchTime，编辑页是 switchDate / dateSwitcher，指派页
// 是 future / lblDisableDate）。
var actionFieldLabelsByObject = map[string]map[string]string{
	"task":  {"parent": "父任务", "name": "任务名称", "desc": "任务描述"},
	"story": {"parent": "父需求"},
	"bug":   {"parent": "父需求"},
	"todo": {
		"name": "待办名称", "desc": "描述", "private": "私人事务", "type": "类型",
		"begin": "开始时间", "end": "结束时间",
		"switchDate": "日期待定", "future": "日期待定",
		"switchTime": "时间待定", "dateSwitcher": "时间待定", "lblDisableDate": "时间待定",
	},
	"testcase": {
		"precondition": "前置条件", "auto": "自动化用例", "stage": "所处阶段",
		"module": "所属模块", "scene": "所属场景",
	},
	"testtask": {
		"name": "测试单名称", "owner": "负责人", "members": "参与人员", "build": "提测构建",
		"begin": "计划开始", "end": "计划完成",
	},
}

// actionFieldLabelKey 去掉批量表单字段的 [] 后缀（consumed[]、reviewer[]），
// 标签按字段名本身查。
func actionFieldLabelKey(name string) string {
	return strings.TrimSuffix(strings.TrimSpace(name), "[]")
}

// ParseActionFields 提取操作页表单里的可编辑字段，保持页面顺序。
func ParseActionFields(body []byte, objectType string) ([]domain.ActionField, error) {
	fields, _, err := parseActionFields(body, objectType)
	return fields, err
}

// parseActionFields 同 ParseActionFields，一并返回表单里带状态的提交按钮
// （见 collectSubmits）。
func parseActionFields(body []byte, objectType string) ([]domain.ActionField, []domain.ActionSubmit, error) {
	form, err := parseActionFormFields(body, objectType)
	if err != nil {
		return nil, nil, err
	}
	return form.Fields, form.Submits, nil
}

// parseActionFormFields 把操作页解析成给界面用的表单描述：字段、带状态的
// 提交按钮，以及表单带不带附件栏。
func parseActionFormFields(body []byte, objectType string) (domain.ActionForm, error) {
	doc, err := html.Parse(strings.NewReader(string(body)))
	if err != nil {
		return domain.ActionForm{}, fmt.Errorf("parse HTML: %w", err)
	}
	form := findActionFormNode(doc, objectType)
	if form == nil {
		return domain.ActionForm{}, ErrActionFormNotFound
	}
	fields, submits := actionFieldsOf(form, objectType)
	return domain.ActionForm{Fields: fields, Submits: submits, Attachments: hasAttachmentField(form)}, nil
}

// hasAttachmentField 判断表单里有没有附件栏：22.7 是 zui-create-fileSelector
// 组件（提交名 files[]），旧版是名为 files[] 的文件框。完成、解决、变更、
// 编辑这些表单都带，提交时可以一并上传附件。
func hasAttachmentField(form *html.Node) bool {
	if form == nil {
		return false
	}
	found := false
	walkHTMLElements(form, func(node *html.Node) {
		if found {
			return
		}
		if node.Data == "input" && strings.EqualFold(attr(node, "type"), "file") && strings.HasPrefix(strings.TrimSpace(attr(node, "name")), "files") {
			found = true
			return
		}
		// HTML 解析器把属性名统一成小写，按名字比对时不分大小写。
		for _, attribute := range node.Attr {
			if strings.EqualFold(attribute.Key, "zui-create-fileSelector") && strings.HasPrefix(fileSelectorName(attribute.Val), "files") {
				found = true
			}
		}
	})
	return found
}

// widgetNamePattern 从组件配置（zui-create-* 属性的值）里取 name 属性。配置是
// JS 对象字面量而不是严格 JSON：附件栏的 onAdd、fileActions 等带着整个函数体
// （"onAdd":function(file){…}），整体解析会失败，只能按文本取。
var widgetNamePattern = regexp.MustCompile(`"name"\s*:\s*"((?:[^"\\]|\\.)*)"`)

// fileSelectorName 返回组件的提交名（如 files[]）；取不到时为空。
func fileSelectorName(config string) string {
	for _, match := range widgetNamePattern.FindAllStringSubmatch(config, -1) {
		// 值里的转义（\" 之类）按 JSON 字符串的写法还原。
		var name string
		if json.Unmarshal([]byte(`"`+match[1]+`"`), &name) != nil {
			name = match[1]
		}
		if name != "" {
			return name
		}
	}
	return ""
}

func actionFieldsOf(form *html.Node, objectType string) ([]domain.ActionField, []domain.ActionSubmit) {
	builder := &actionFieldBuilder{index: map[string]int{}, objectType: objectType, batch: isBatchForm(form)}
	walkHTMLElements(form, func(node *html.Node) {
		if node == form {
			return
		}
		builder.visit(node)
	})
	return builder.fields, collectSubmits(form)
}

type actionFieldBuilder struct {
	fields []domain.ActionField
	index  map[string]int
	// group 是当前控件所在分组的名字（禅道标在 form-group 的 group 属性上），
	// 新加的字段都记上它。
	group      string
	objectType string
	// batch 标出批量表单：字段名带 []，与浏览器提交的一致（见 batchFieldName）。
	batch bool
}

// fieldName 规范字段名：去掉首尾空白，批量表单的字段名加 []。
func (b *actionFieldBuilder) fieldName(raw string) string {
	return batchFieldName(strings.TrimSpace(raw), b.batch)
}

// label 取字段的中文名：同一字段在不同对象上叫法不同的（任务的 parent 是父
// 任务）先按对象查，其余走 actionFieldLabel。
func (b *actionFieldBuilder) label(node *html.Node, name string) string {
	if label := actionFieldLabelsByObject[b.objectType][actionFieldLabelKey(name)]; label != "" {
		return label
	}
	return actionFieldLabel(node, name)
}

// lifecycleGroupSuffix 是禅道给「由谁创建、何时关闭」这类只读信息标的分组
// 名的后缀（任务的一生 / Bug的一生 / 需求的一生）。这些值由生命周期操作
// 决定，表单里只作展示，这里不摆成可填项；预填值照常随表单提交。
const lifecycleGroupSuffix = "的一生"

func (b *actionFieldBuilder) visit(node *html.Node) {
	if hiddenActionNode(node) {
		return
	}
	b.group = actionFieldGroup(node)
	switch node.Data {
	case "select":
		b.addSelect(node)
	case "textarea":
		b.addTextarea(node)
	case "input":
		b.addInput(node)
	case "zen-editor":
		b.addEditor(node)
	case "div", "span", "button":
		b.addWidgets(node)
	}
}

// hiddenActionNode 判断控件是否在 .hidden 容器里（uid、联系人选择器等）。
func hiddenActionNode(node *html.Node) bool {
	for current := node; current != nil; current = current.Parent {
		if current.Type != html.ElementNode {
			continue
		}
		if hasClass(current, "hidden") || hasClass(current, "is-hidden") {
			return true
		}
		if style := strings.ToLower(attr(current, "style")); strings.Contains(style, "display:none") ||
			strings.Contains(style, "display: none") {
			return true
		}
		if current.Data == "form" {
			break
		}
	}
	return false
}

// addEditor 处理 zen-editor 富文本：内容在 initial-content 里，按文本域
// 回填，提交时原样带回 HTML。
func (b *actionFieldBuilder) addEditor(node *html.Node) {
	name := b.fieldName(attr(node, "name"))
	if name == "" || skipActionFieldName(name) {
		return
	}
	b.add(domain.ActionField{
		Name:        name,
		Label:       b.label(node, name),
		Kind:        domain.ActionFieldTextarea,
		Value:       attr(node, "initial-content"),
		Required:    actionFieldRequired(node),
		Placeholder: attr(node, "placeholder"),
		HTML:        true,
	})
}

func (b *actionFieldBuilder) addSelect(node *html.Node) {
	name := b.fieldName(attr(node, "name"))
	if name == "" || skipActionFieldName(name) {
		return
	}
	field := domain.ActionField{
		Name:     name,
		Label:    b.label(node, name),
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
		if value == "" && label == "" {
			// 页面用空选项表示「未选择」，界面上由 placeholder 承担。
			return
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
	name := b.fieldName(attr(node, "name"))
	if name == "" || skipActionFieldName(name) {
		return
	}
	b.add(domain.ActionField{
		Name:        name,
		Label:       b.label(node, name),
		Kind:        domain.ActionFieldTextarea,
		Value:       textContent(node),
		Required:    actionFieldRequired(node),
		ReadOnly:    hasAttribute(node, "readonly") || hasAttribute(node, "disabled"),
		Placeholder: attr(node, "placeholder"),
	})
}

func (b *actionFieldBuilder) addInput(node *html.Node) {
	name := b.fieldName(attr(node, "name"))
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
		Label:       b.label(node, name),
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
		if !hasActionOption(field.Options, value) {
			field.Options = append(field.Options, domain.ActionOption{Value: value, Label: label})
		}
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
		Label:    b.label(node, name),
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

// addWidgets 处理 ZUI 控件：这类控件不在 form 字段里，配置写在属性上。
// 除通用 picker 外，还有 severityPicker、priPicker、datePicker 等变体。
func (b *actionFieldBuilder) addWidgets(node *html.Node) {
	for _, attribute := range node.Attr {
		key := strings.ToLower(attribute.Key)
		if !strings.HasPrefix(key, "zui-create-") {
			continue
		}
		widget := strings.TrimPrefix(key, "zui-create-")
		if !strings.HasSuffix(widget, "picker") {
			continue
		}
		if strings.Contains(widget, "date") || strings.Contains(widget, "time") {
			b.addDateWidget(node, attribute.Val)
			continue
		}
		b.addPicker(node, attribute.Val)
	}
}

type actionPickerConfig struct {
	Name         string          `json:"name"`
	DefaultValue json.RawMessage `json:"defaultValue"`
	Items        json.RawMessage `json:"items"`
	Multiple     bool            `json:"multiple"`
	Required     bool            `json:"required"`
	Placeholder  string          `json:"placeholder"`
	Readonly     bool            `json:"readonly"`
	Disabled     bool            `json:"disabled"`
}

func (b *actionFieldBuilder) addPicker(node *html.Node, raw string) {
	var config actionPickerConfig
	if json.Unmarshal([]byte(raw), &config) != nil || strings.TrimSpace(config.Name) == "" {
		return
	}
	// 多选的值是一组，提交的名字带 []（见 multipleFieldName）。
	name := multipleFieldName(b.fieldName(config.Name), config.Multiple)
	if skipActionFieldName(name) {
		return
	}
	field := domain.ActionField{
		Name:        name,
		Label:       b.label(node, name),
		Kind:        domain.ActionFieldSelect,
		Required:    config.Required || actionFieldRequired(node),
		ReadOnly:    config.Readonly || config.Disabled,
		Placeholder: config.Placeholder,
	}
	field.Options = pickerOptions(config.Items)
	values := pickerValues(config.DefaultValue)
	if config.Multiple {
		field.Kind = domain.ActionFieldMultiSelect
		field.Values = values
	} else if len(values) > 0 {
		field.Value = values[0]
	}
	if len(field.Options) == 0 {
		// 选项由脚本在浏览器里异步加载、页面里没有候选（如 Bug 的所属执行）：
		// 先补常见取值。仍为空就不摆成手填框——这里填不出正确的编号，保持预填
		// 值提交即可；必填而预填为空时留一行只读说明，免得用户不知道卡在哪。
		field.Options = fallbackActionOptions(name)
		if len(field.Options) == 0 {
			// 预填值：单选看 value 是否为空（页面给空串时也是一组 [""]）。
			filled := len(field.Values) > 0 && !(len(field.Values) == 1 && field.Values[0] == "")
			if config.Multiple {
				filled = len(values) > 0 && !(len(values) == 1 && values[0] == "")
			} else {
				filled = len(values) > 0 && values[0] != ""
			}
			if !field.Required || filled {
				return
			}
			field.Kind = domain.ActionFieldText
			field.ReadOnly = true
			field.Placeholder = "候选项由禅道网页加载，请到网页上选择"
			b.add(field)
			return
		}
	}
	b.add(field)
}

// pickerOptions 兼容 ZUI picker 的几种候选写法：对象数组、字符串数组、
// 值到文字的映射；items 是远端地址时不返回候选。
func pickerOptions(raw json.RawMessage) []domain.ActionOption {
	if len(raw) == 0 {
		return nil
	}
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return nil
	}
	switch value := value.(type) {
	case []any:
		options := make([]domain.ActionOption, 0, len(value))
		for _, item := range value {
			switch item := item.(type) {
			case string:
				if item == "" {
					continue
				}
				options = append(options, domain.ActionOption{Value: item, Label: item})
			case map[string]any:
				optionValue := scalarText(item["value"])
				label := pickerLabel(item)
				if label == "" {
					label = optionValue
				}
				if optionValue == "" && label == "" {
					continue
				}
				options = append(options, domain.ActionOption{Value: optionValue, Label: label})
			}
		}
		return options
	case map[string]any:
		keys := make([]string, 0, len(value))
		for key := range value {
			keys = append(keys, key)
		}
		sort.Slice(keys, func(i, j int) bool {
			left, leftErr := strconv.Atoi(keys[i])
			right, rightErr := strconv.Atoi(keys[j])
			if leftErr == nil && rightErr == nil {
				return left < right
			}
			return keys[i] < keys[j]
		})
		options := make([]domain.ActionOption, 0, len(keys))
		for _, key := range keys {
			label := scalarText(value[key])
			if label == "" {
				label = key
			}
			options = append(options, domain.ActionOption{Value: key, Label: label})
		}
		return options
	}
	return nil
}

// pickerLabel 取候选项显示的文字。text 通常是字符串；需求这类候选的 text 是
// {html: "<span …>SR</span> 8:标题"} 这样的对象，纯文字在 hint 里。都没有时
// 退回 label，最后把 html 里的标记去掉。
func pickerLabel(item map[string]any) string {
	for _, key := range []string{"text", "label"} {
		switch text := item[key].(type) {
		case string:
			if strings.TrimSpace(text) != "" {
				return strings.TrimSpace(text)
			}
		case map[string]any:
			if plain := strings.TrimSpace(scalarText(text["text"])); plain != "" {
				return plain
			}
			if markup := strings.TrimSpace(scalarText(text["html"])); markup != "" {
				return stripMarkup(markup)
			}
		}
	}
	if hint := strings.TrimSpace(scalarText(item["hint"])); hint != "" {
		return hint
	}
	return ""
}

// stripMarkup 去掉 <…> 里的标签并还原实体，只要可见的文字。
func stripMarkup(markup string) string {
	var builder strings.Builder
	inside := false
	for _, symbol := range html.UnescapeString(markup) {
		switch symbol {
		case '<':
			inside = true
		case '>':
			inside = false
		default:
			if !inside {
				builder.WriteRune(symbol)
			}
		}
	}
	return strings.Join(strings.Fields(builder.String()), " ")
}

func scalarText(value any) string {
	switch value := value.(type) {
	case nil:
		return ""
	case string:
		return value
	case float64:
		return strconv.FormatFloat(value, 'f', -1, 64)
	}
	return fmt.Sprint(value)
}

// fallbackActionOptions 是页面没给出候选时仍应能选的常见值，避免用户
// 对着空下拉或被迫手写 fixed/willnotfix 这类内部值。
func fallbackActionOptions(name string) []domain.ActionOption {
	switch name {
	case "resolution":
		return []domain.ActionOption{
			{Value: "fixed", Label: "已解决"},
			{Value: "willnotfix", Label: "不予解决"},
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
	name := b.fieldName(config.Name)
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
		Label:       b.label(node, name),
		Kind:        domain.ActionFieldDate,
		Value:       value,
		Required:    config.Required || actionFieldRequired(node),
		ReadOnly:    config.Readonly || config.Disabled,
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
	if field.Name == "" || skipActionField(field.Name, b.group) {
		return
	}
	if skipActionFieldFor(b.objectType, actionFieldLabelKey(field.Name)) {
		return
	}
	if index, exists := b.index[field.Name]; exists {
		// 同名控件已存在（例如隐藏 input 与 picker 同时出现）：保留先出现的。
		_ = index
		return
	}
	field.Group = b.group
	// 「重复 Bug / 重复需求」只在解决方案（关闭原因）是「重复」时才校验，页面
	// 却一律标成必填：照搬会挡住普通的解决、关闭。这里不当必填，留空提交；
	// 原因为「重复」而没填时禅道会拒绝，原因显示在表单里。
	if field.Name == "duplicateBug" || field.Name == "duplicateStory" {
		field.Required = false
	}
	// 任务模式只在多人任务时有意义：编辑单人任务时页面不给默认值，照页面标成
	// 必填会挡住普通的编辑。留空提交等于不改。
	if field.Name == "mode" && strings.TrimSpace(field.Value) == "" {
		field.Required = false
	}
	// 用例的「自动化」是默认不勾的勾选框，禅道却把它所在的行标成必填（22.7
	// 实机）：照搬会让人必须勾上才提交得了。禅道对没勾的按「否」处理。
	if b.objectType == "testcase" && field.Name == "auto" && field.Kind == domain.ActionFieldCheckbox {
		field.Required = false
	}
	// 待办编辑页的「私人事务」勾选框没写 value（新建页是 on），禅道只认 on：勾
	// 了却提交空值，待办不会变成私人事务。
	if b.objectType == "todo" && field.Name == "private" && field.Kind == domain.ActionFieldCheckbox && len(field.Options) == 1 && field.Options[0].Value == "" {
		field.Options[0].Value = "on"
		for index, value := range field.Values {
			if value == "" {
				field.Values[index] = "on"
			}
		}
	}
	b.index[field.Name] = len(b.fields)
	b.fields = append(b.fields, field)
}

// skipActionFieldFor 判断某个对象的这个字段该不该摆成可填项（按对象约定的
// 那一部分，通用的见 skipActionField）：
//
//   - 禅道待办的 type：选了 Bug、任务、需求这类之后，页面会再让选关联的对象
//     （由页面脚本按类型加载），这里没有那一步。应用里建的、改的待办一律是
//     「自定义」：新建时通道按 custom 提交，编辑时带着页面预填的值。
//   - 禅道待办的 cycle（周期）：勾上之后要填周期的配置（哪天、提前几天），
//     那些控件在静态页面里是空白的隐藏域。
func skipActionFieldFor(objectType, name string) bool {
	if objectType != "todo" {
		return false
	}
	switch name {
	case "type", "cycle":
		return true
	}
	return false
}

// skipActionField 判断字段该不该摆成可填项。状态由生命周期操作（开始、解决、
// 关闭……）决定，不在表单里直接改；「任务的一生」这类分组是禅道只作展示的
// 只读信息。跳过的字段不出现在字段清单里，预填值仍随表单原样提交。
func skipActionField(name, group string) bool {
	if actionFieldLabelKey(name) == "status" {
		return true
	}
	return strings.HasSuffix(strings.TrimSpace(group), lifecycleGroupSuffix)
}

// actionFieldGroup 取控件所在分组的名字：禅道标在 form-group 的 group 属性上
// （基本信息、工时信息、项目/研发需求/任务……），没有分组的旧页面返回空串。
func actionFieldGroup(node *html.Node) string {
	for current := node.Parent; current != nil; current = current.Parent {
		if current.Data == "form" {
			break
		}
		if hasClass(current, "form-group") {
			return strings.TrimSpace(attr(current, "group"))
		}
	}
	return ""
}

func hasActionOption(options []domain.ActionOption, value string) bool {
	for _, option := range options {
		if option.Value == value {
			return true
		}
	}
	return false
}

func skipActionFieldName(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "uid", "token", "onlybody", "zentaosid", "case",
		// 新建版本相关的字段只在勾选「创建」时生效，静态表单里隐藏，
		// 否则空白的必填项会挡住普通的解决操作。
		"buildname", "buildexecution", "createbuild",
		// 联系人选择器是「抄送给」的隐藏辅助控件。
		"contactlist", "color",
		// 新建页上只管页面怎么跳、怎么显示的控件，不是事项的数据：保存后
		// 回哪个列表（after）、模块下拉是否列全（isShowAllModule）、把需求
		// 描述抄进任务（copyButton）、版本与指派人下拉是否列全（allBuilds、
		// allUsers）、编辑页的模块下拉（showAllModule）。禅道给其中几个标了
		// 必填，照搬会挡住提交；页面预填值仍随表单原样提交。（这里比对的是
		// 小写后的名字。）
		"after", "isshowallmodule", "showallmodule", "copybutton", "allbuilds", "allusers":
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
	key := actionFieldLabelKey(name)
	if label := actionFieldLabels[key]; label != "" {
		return label
	}
	for _, attribute := range []string{"aria-label", "placeholder", "title"} {
		if value := strings.TrimSpace(attr(node, attribute)); value != "" {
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
	return key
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
