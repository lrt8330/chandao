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
	// Group 是禅道给字段标的分组（页面 form-group 上的 group 属性，如「基本
	// 信息」「工时信息」）；同一组的字段排在一起，空串表示页面没有分组。
	Group string
	// HTML 标出富文本编辑器（禅道的 zen-editor：任务描述、重现步骤、需求
	// 描述……）：Value 是 HTML。用户填的是纯文字时，提交前由禅道通道转成
	// HTML，换行才留得住；已经是 HTML 的原样提交。
	HTML bool
}

// ActionSubmit 是操作页上的一个提交按钮。
type ActionSubmit struct {
	// Label 是按钮上的文字，如「保存」「保存暂不提交」。
	Label string
	// Status 是按钮上的 data-status。禅道的页面脚本按点中的按钮改写提交的
	// 状态字段：需求的「保存」是 active，「存为草稿 / 保存暂不提交」是 draft。
	Status string
}

// ActionForm 是一次操作的字段清单（打开对话框时抓取）。
type ActionForm struct {
	// Action 是禅道的操作方法名，如 resolve、close。
	Action string
	Fields []ActionField
	// Submits 是操作页上带状态的提交按钮，按页面顺序，第一个是主按钮。
	// 为空表示页面只有一个普通提交按钮，照常提交。
	Submits []ActionSubmit
	// Attachments 表示操作页带附件栏（禅道的 files[]）：完成、解决、变更这类
	// 操作提交时可以一并上传附件，与备注同一套数量和大小上限。
	Attachments bool
}
