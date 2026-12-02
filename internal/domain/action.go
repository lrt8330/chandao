package domain

// 操作表单字段类型。禅道操作页里的控件按浏览器提交语义归类，界面据此
// 选择下拉、文本域或勾选控件。
const (
	ActionFieldText        = "text"
	ActionFieldTextarea    = "textarea"
	ActionFieldNumber      = "number"
	ActionFieldDate        = "date"
	ActionFieldSelect      = "select"
	ActionFieldMultiSelect = "multiselect"
	ActionFieldCheckbox    = "checkbox"
	ActionFieldRadio       = "radio"
)

// ActionOption 是下拉/单选里的一个选项。
type ActionOption struct {
	Value string
	Label string
}

// ActionField 是禅道操作页上的一个可编辑字段。Value/Values 是页面预填值，
// 用户没有改动时按原样提交，等价于在禅道弹窗里直接点确定。
type ActionField struct {
	Name        string
	Label       string
	Kind        string
	Value       string
	Values      []string
	Options     []ActionOption
	Required    bool
	ReadOnly    bool
	Placeholder string
}

// ActionForm 是一次操作的字段清单（打开对话框时抓取）。
type ActionForm struct {
	// Action 是禅道的操作方法名，如 resolve、close。
	Action string
	Fields []ActionField
}
