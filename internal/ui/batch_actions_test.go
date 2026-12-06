package ui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"chandao/zentaotray/internal/domain"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// batchFixtures 是批量操作测试共用的一组回调：单条表单（选项的来源）与提交
// 结果都由测试自己定。
type batchFixtures struct {
	selectedKey *core.Signal[string]

	formFor      func(item domain.Item, action string) domain.ActionForm
	formErrors   []string
	formCalls    int
	loadedItem   domain.Item
	loadedAction string

	outcomes  []BatchOutcome
	runCalls  int
	ranKeys   []string
	ranAction string
	ranParams map[string]string
	// paged 时按页模式装配（「其它」只在按页模式里出现）。
	paged bool
}

func (f *batchFixtures) mount(props *WorkbenchProps) {
	props.SelectedKey = f.selectedKey
	props.OnLoadBatchForm = func(item domain.Item, action string, done func(domain.ActionForm, string)) {
		f.formCalls++
		f.loadedItem, f.loadedAction = item, action
		if len(f.formErrors) > 0 {
			message := f.formErrors[0]
			f.formErrors = f.formErrors[1:]
			done(domain.ActionForm{}, message)
			return
		}
		done(f.formFor(item, action), "")
	}
	props.OnRunBatchAction = func(items []domain.Item, action string, params map[string]string, done func(BatchOutcome)) {
		f.runCalls++
		f.ranKeys, f.ranAction, f.ranParams = nil, action, params
		for _, item := range items {
			f.ranKeys = append(f.ranKeys, item.Key())
		}
		outcome := BatchOutcome{}
		if len(f.outcomes) > 0 {
			outcome, f.outcomes = f.outcomes[0], f.outcomes[1:]
		}
		done(outcome)
	}
	if f.paged {
		props.OnLoadPage = func(_ domain.ItemType, _, _ int, done func([]domain.Item, int, string)) {
			done(props.data().Items, len(props.data().Items), "")
		}
		props.OnLoadAll = func() {}
	}
}

// batchSingleForm 是勾选的第一条事项上该操作的单条表单（22.7 页面解析出来的
// 样子）：批量操作的选项从这里来。
func batchSingleForm(item domain.Item, action string) domain.ActionForm {
	people := []domain.ActionOption{{Value: "productManager", Label: "P:产品经理"}, {Value: "dev2", Label: "D:开发乙"}, {Value: "admin", Label: "A:admin"}}
	switch {
	case action == domain.BatchAssignTo:
		return domain.ActionForm{Action: domain.BatchAssignTo, Fields: []domain.ActionField{
			{Name: "assignedTo", Label: "指派给", Kind: domain.ActionFieldSelect, Value: "productManager", Options: people},
			{Name: "comment", Label: "备注", Kind: domain.ActionFieldTextarea},
		}}
	case item.Type == domain.ItemBug && action == domain.BatchResolve:
		return domain.ActionForm{Action: domain.BatchResolve, Fields: []domain.ActionField{
			{Name: "resolution", Label: "解决方案", Kind: domain.ActionFieldSelect, Required: true, Options: []domain.ActionOption{
				{Value: "bydesign", Label: "设计如此"}, {Value: "duplicate", Label: "重复Bug"}, {Value: "external", Label: "外部原因"},
				{Value: "fixed", Label: "已解决"}, {Value: "notrepro", Label: "无法重现"}, {Value: "postponed", Label: "延期处理"},
				{Value: "willnotfix", Label: "不予解决"},
			}},
			{Name: "resolvedBuild", Label: "解决版本", Kind: domain.ActionFieldSelect, Options: []domain.ActionOption{{Value: "trunk", Label: "主干"}}},
			{Name: "assignedTo", Label: "指派给", Kind: domain.ActionFieldSelect, Value: "productManager", Options: people},
		}}
	case item.Type == domain.ItemStory && action == domain.BatchReview:
		return domain.ActionForm{Action: domain.BatchReview, Fields: []domain.ActionField{
			{Name: "result", Label: "评审结果", Kind: domain.ActionFieldSelect, Required: true, Value: "pass", Options: []domain.ActionOption{
				{Value: "pass", Label: "确认通过"}, {Value: "revert", Label: "撤销变更"}, {Value: "clarify", Label: "有待明确"}, {Value: "reject", Label: "拒绝"},
			}},
			{Name: "assignedTo", Label: "指派给", Kind: domain.ActionFieldSelect, Value: "productManager", Options: people},
		}}
	}
	return domain.ActionForm{Action: action}
}

func newBatchFixtures(t *testing.T, data WorkbenchData, configure ...func(*batchFixtures)) (*batchFixtures, *nsgotest.App) {
	t.Helper()
	fixtures := &batchFixtures{formFor: batchSingleForm}
	for _, setup := range configure {
		setup(fixtures)
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		fixtures.selectedKey = core.NewSignal(cx, "")
		props := WorkbenchProps{Data: data}
		fixtures.mount(&props)
		return Workbench(cx, props)
	}, workbenchTestOptions()...)
	return fixtures, app
}

func batchItems() []domain.Item {
	return []domain.Item{
		{ID: "28", Type: domain.ItemTask, Title: "任务甲", Project: "示例项目", Status: "wait"},
		{ID: "29", Type: domain.ItemTask, Title: "任务乙", Project: "示例项目", Status: "doing"},
		{ID: "108", Type: domain.ItemBug, Title: "缺陷", Project: "示例项目", Status: "active"},
	}
}

// choose 在对话框的某个下拉里选一项。
func choose(app *nsgotest.App, field, option string) {
	app.Press("id:batch-param-" + field)
	app.Settle()
	app.Press("role:option " + option)
	app.Settle()
}

// 多选任务后批量指派：工具栏「批量」进入多选模式，行首出现勾选框（勾选不
// 打开详情），表头下面是批量栏；勾了一种类型别的类型不给勾；指派要先选人，
// 选项来自第一条事项的单条表单；提交后带着勾选的事项与参数，提示并清掉勾选。
func TestBatchAssignTasksThroughTheBar(t *testing.T) {
	fixtures, app := newBatchFixtures(t, WorkbenchData{Connected: true, Items: batchItems()})
	app.Find("id:toggle-batch")
	if app.Exists("id:item-check-task-28") || app.Exists("id:batch-bar") {
		t.Fatal("checkboxes show before batch mode")
	}
	app.Press("id:toggle-batch")
	app.Settle()
	app.Find("id:item-check-task-28")
	app.Find("id:batch-bar")
	app.Find("id:batch-bar >> text:勾选要处理的任务，再选操作")
	if app.Exists("id:batch-task-assignTo") {
		t.Fatal("action buttons show before anything is checked")
	}

	app.Press("id:item-check-task-28")
	app.Settle()
	if got := fixtures.selectedKey.Get(); got != "" {
		t.Fatalf("checking a row opened its detail (%q)", got)
	}
	app.Find("id:batch-bar >> text:已选 1 条任务")
	app.Press("id:item-check-task-29")
	app.Settle()
	app.Find("id:batch-bar >> text:已选 2 条任务")
	// 一次只批量处理一类事项：Bug 的勾选框不可用，批量栏上说明原因。
	if app.Enabled("id:item-check-bug-108") {
		t.Fatal("a bug can be checked while tasks are selected")
	}
	app.Find("id:batch-bar >> text:一次只批量处理一类事项")
	for _, id := range []string{"id:batch-task-assignTo", "id:batch-task-close", "id:batch-task-cancel"} {
		app.Find(id)
	}
	if app.Exists("id:batch-bug-resolve") {
		t.Fatal("bug actions show while tasks are selected")
	}

	app.Press("id:batch-task-assignTo")
	app.WaitFor("id:batch-param-assignedTo", time.Second)
	app.Find("id:batch-dialog >> text:批量指派 2 条任务")
	app.Find("id:batch-dialog >> text:禅道会跳过已关闭的任务和未完成的多人任务")
	app.Find("id:batch-items >> text:任务甲")
	app.Find("id:batch-items >> text:任务乙")
	// 选项照勾选的第一条事项的单条表单。
	if fixtures.formCalls != 1 || fixtures.loadedItem.Key() != "task:28" || fixtures.loadedAction != domain.BatchAssignTo {
		t.Fatalf("form loaded %d times, for %s %s", fixtures.formCalls, fixtures.loadedItem.Key(), fixtures.loadedAction)
	}

	// 没选指派给谁：拦在对话框里。
	app.Press("id:confirm-batch")
	app.Settle()
	app.Find("id:batch-submit-error >> text:请选择「指派给」。")
	if fixtures.runCalls != 0 {
		t.Fatalf("submitted %d times without an assignee", fixtures.runCalls)
	}
	choose(app, "assignedTo", "D:开发乙")

	app.Press("id:confirm-batch")
	app.WaitForGone("id:batch-dialog", time.Second)
	if fixtures.runCalls != 1 || fixtures.ranAction != domain.BatchAssignTo ||
		!slices.Equal(fixtures.ranKeys, []string{"task:28", "task:29"}) || fixtures.ranParams["assignedTo"] != "dev2" {
		t.Fatalf("runs = %d, action %q, items %v, params %v", fixtures.runCalls, fixtures.ranAction, fixtures.ranKeys, fixtures.ranParams)
	}
	app.Find("id:workbench-toasts >> text:已批量指派 2 条任务")
	// 提交完清掉勾选，多选模式留着。
	app.Find("id:batch-bar >> text:勾选要处理的任务，再选操作")
	app.Find("id:item-check-task-28")

	// 全选与清除。
	app.Press("id:batch-check-all")
	app.Settle()
	app.Find("id:batch-bar >> text:已选 2 条任务")
	app.Press("id:batch-clear")
	app.Settle()
	app.Find("id:batch-bar >> text:勾选要处理的任务，再选操作")

	// 退出批量：勾选框与批量栏收起。
	app.Press("id:toggle-batch")
	app.Settle()
	if app.Exists("id:item-check-task-28") || app.Exists("id:batch-bar") {
		t.Fatal("batch mode did not exit")
	}
}

// 批量解决 Bug：解决方案只列禅道批量接口给得出的（「重复 Bug」要别的字段，
// 不列）；选「已解决」才要解决版本，只有一个选项时（主干）直接选上。
func TestBatchResolveAsksForBuildOnlyWhenFixed(t *testing.T) {
	fixtures, app := newBatchFixtures(t, WorkbenchData{Connected: true, Items: []domain.Item{
		{ID: "108", Type: domain.ItemBug, Title: "缺陷甲", Project: "示例项目", Status: "active"},
		{ID: "109", Type: domain.ItemBug, Title: "缺陷乙", Project: "示例项目", Status: "active"},
	}})
	app.Press("id:toggle-batch")
	app.Settle()
	app.Press("id:batch-check-all")
	app.Settle()
	app.Find("id:batch-bar >> text:已选 2 条Bug")
	for _, id := range []string{"id:batch-bug-assignTo", "id:batch-bug-confirm", "id:batch-bug-resolve", "id:batch-bug-close"} {
		app.Find(id)
	}

	app.Press("id:batch-bug-resolve")
	app.WaitFor("id:batch-param-resolution", time.Second)
	app.Find("id:batch-dialog >> text:批量解决 2 条Bug")
	if app.Exists("id:batch-param-resolvedBuild") {
		t.Fatal("the build is asked before the resolution says fixed")
	}
	choose(app, "resolution", "设计如此")
	if app.Exists("id:batch-param-resolvedBuild") {
		t.Fatal("the build is asked for a resolution that is not fixed")
	}
	app.Press("id:confirm-batch")
	app.WaitForGone("id:batch-dialog", time.Second)
	if fixtures.ranParams["resolution"] != "bydesign" || len(fixtures.ranParams) != 1 {
		t.Fatalf("params = %v, want only the resolution", fixtures.ranParams)
	}

	// 「已解决」带解决版本：唯一的主干已选上。
	app.Press("id:batch-check-all")
	app.Settle()
	app.Press("id:batch-bug-resolve")
	app.WaitFor("id:batch-param-resolution", time.Second)
	app.Press("id:batch-param-resolution")
	app.Settle()
	// 批量接口给不出的选项不在清单里。
	for _, option := range []string{"重复Bug"} {
		if app.Exists("role:option " + option) {
			t.Fatalf("option %q is offered, but the batch endpoint cannot take it", option)
		}
	}
	app.Press("role:option 已解决")
	app.Settle()
	app.Find("id:batch-param-resolvedBuild")
	app.Find("id:batch-dialog >> text:主干")
	app.Press("id:confirm-batch")
	app.WaitForGone("id:batch-dialog", time.Second)
	if fixtures.ranParams["resolution"] != "fixed" || fixtures.ranParams["resolvedBuild"] != "trunk" {
		t.Fatalf("params = %v, want fixed with the trunk build", fixtures.ranParams)
	}
}

// 批量评审需求：结果只列禅道批量接口有的（单条表单里的「撤销变更」不列）；
// 选「拒绝」才要原因；不在评审中的需求提交前提醒会被跳过。
func TestBatchReviewRejectAsksForReason(t *testing.T) {
	fixtures, app := newBatchFixtures(t, WorkbenchData{Connected: true, Items: []domain.Item{
		{ID: "9", Type: domain.ItemStory, Title: "需求甲", Project: "示例项目", Status: "reviewing"},
		{ID: "12", Type: domain.ItemStory, Title: "需求乙", Project: "示例项目", Status: "active"},
	}})
	app.Press("id:toggle-batch")
	app.Settle()
	app.Press("id:batch-check-all")
	app.Settle()
	app.Find("id:batch-bar >> text:已选 2 条需求")
	app.Find("id:batch-story-assignTo")
	app.Find("id:batch-story-review")

	app.Press("id:batch-story-review")
	app.WaitFor("id:batch-param-result", time.Second)
	app.Find("id:batch-dialog >> text:批量评审 2 条需求")
	app.Find("id:batch-skip-hint")
	if got := skippedHint([]domain.Item{{ID: "12"}}); got != "#12 的状态不符合这个操作的要求，禅道会跳过。" {
		t.Fatalf("skip hint = %q", got)
	}
	if app.Exists("id:batch-param-reason") {
		t.Fatal("the reason is asked before the result says reject")
	}
	app.Press("id:batch-param-result")
	app.Settle()
	if app.Exists("role:option 撤销变更") {
		t.Fatal("revert is offered, but the batch endpoint cannot take it")
	}
	app.Press("role:option 拒绝")
	app.Settle()
	app.Find("id:batch-param-reason")

	app.Press("id:confirm-batch")
	app.Settle()
	app.Find("id:batch-submit-error >> text:请选择「拒绝原因」。")
	if fixtures.runCalls != 0 {
		t.Fatalf("submitted %d times without a reason", fixtures.runCalls)
	}
	choose(app, "reason", "延期")
	app.Press("id:confirm-batch")
	app.WaitForGone("id:batch-dialog", time.Second)
	if fixtures.ranParams["result"] != "reject" || fixtures.ranParams["reason"] != "postponed" || len(fixtures.ranParams) != 2 {
		t.Fatalf("params = %v, want reject with a reason", fixtures.ranParams)
	}
}

// 不要参数的操作（关闭、取消、确认）不读单条表单，直接确认。
func TestBatchCloseNeedsNoForm(t *testing.T) {
	fixtures, app := newBatchFixtures(t, WorkbenchData{Connected: true, Items: batchItems()})
	app.Press("id:toggle-batch")
	app.Settle()
	app.Press("id:item-check-task-29")
	app.Settle()
	app.Press("id:batch-task-close")
	app.Find("id:batch-dialog >> text:批量关闭 1 条任务")
	if app.Exists("id:batch-form-loading") {
		t.Fatal("a form is being loaded for an action without parameters")
	}
	if !app.Enabled("id:confirm-batch") {
		t.Fatal("confirm is disabled for an action without parameters")
	}
	app.Press("id:confirm-batch")
	app.WaitForGone("id:batch-dialog", time.Second)
	if fixtures.formCalls != 0 || fixtures.runCalls != 1 || fixtures.ranAction != domain.BatchClose ||
		!slices.Equal(fixtures.ranKeys, []string{"task:29"}) || len(fixtures.ranParams) != 0 {
		t.Fatalf("form loads = %d, runs = %d (%s %v %v)", fixtures.formCalls, fixtures.runCalls, fixtures.ranAction, fixtures.ranKeys, fixtures.ranParams)
	}
}

// 禅道跳过了一部分：能处理的已经处理了——关闭对话框、说明跳过了哪些，勾选
// 留着（跳过的那些可以接着处理）。别的失败留在对话框里说明原因。
func TestBatchSkippedClosesTheDialogAndKeepsTheSelection(t *testing.T) {
	fixtures, app := newBatchFixtures(t, WorkbenchData{Connected: true, Items: batchItems()})
	fixtures.outcomes = []BatchOutcome{
		{Message: "禅道没有处理全部事项：Bug 108 不是已解决状态，不能关闭，将自动忽略。", Skipped: true},
		{Message: "事项 28、29 的状态已变化，这次没有提交；列表已刷新，请核对后重试。"},
	}
	app.Press("id:toggle-batch")
	app.Settle()
	app.Press("id:item-check-task-28")
	app.Settle()
	app.Press("id:batch-task-close")
	app.Press("id:confirm-batch")
	app.WaitForGone("id:batch-dialog", time.Second)
	app.Find("id:workbench-toasts >> text:批量关闭完成，禅道没有处理全部")
	app.Find("id:workbench-toasts >> text:不是已解决状态，不能关闭")
	app.Find("id:batch-bar >> text:已选 1 条任务")

	// 明确失败：对话框留着，原因在对话框里，可以改了再提交。
	app.Press("id:batch-task-close")
	app.Press("id:confirm-batch")
	app.Settle()
	app.Find("id:batch-dialog")
	app.Find("id:batch-submit-error >> text:这次没有提交")
	app.Find("id:workbench-toasts >> text:批量关闭失败")
	if fixtures.runCalls != 2 {
		t.Fatalf("runs = %d, want 2", fixtures.runCalls)
	}
	app.Press("id:cancel-batch")
	app.WaitForGone("id:batch-dialog", time.Second)
}

// 单条表单读不到：对话框里给出原因与「重试」，读不到之前不能提交。
func TestBatchFormErrorCanBeRetried(t *testing.T) {
	fixtures, app := newBatchFixtures(t, WorkbenchData{Connected: true, Items: batchItems()})
	fixtures.formErrors = []string{"请先登录禅道账号。"}
	app.Press("id:toggle-batch")
	app.Settle()
	app.Press("id:item-check-task-28")
	app.Settle()
	app.Press("id:batch-task-assignTo")
	app.Find("id:batch-form-error")
	app.Find("id:batch-form-error-message >> text:请先登录禅道账号。")
	if app.Enabled("id:confirm-batch") {
		t.Fatal("confirm is enabled although the options could not be loaded")
	}
	app.Press("id:retry-batch-form")
	app.WaitFor("id:batch-param-assignedTo", time.Second)
	if fixtures.formCalls != 2 {
		t.Fatalf("form loaded %d times, want 2", fixtures.formCalls)
	}
}

// 只读的禅道、或运行时没配批量回调：工具栏上没有「批量」。
func TestBatchNeedsWriteAccessAndCallbacks(t *testing.T) {
	data := WorkbenchData{Connected: true, ReadOnly: true, Items: batchItems()}
	_, app := newBatchFixtures(t, data)
	if app.Exists("id:toggle-batch") {
		t.Fatal("batch is offered for a read-only instance")
	}
	app = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return Workbench(cx, WorkbenchProps{Data: WorkbenchData{Connected: true, Items: batchItems()}})
	}, workbenchTestOptions()...)
	if app.Exists("id:toggle-batch") {
		t.Fatal("batch is offered without the runtime callbacks")
	}
}

// 「其它」里的记录不在指派基线里，状态复核不了：进这个范围就离开多选模式。
func TestBatchExitsOnOtherRecords(t *testing.T) {
	_, app := newBatchFixtures(t, WorkbenchData{Connected: true, Items: batchItems(), LocalItems: batchItems()}, func(f *batchFixtures) { f.paged = true })
	app.Press("id:toggle-batch")
	app.Settle()
	app.Find("id:item-check-task-28")
	app.Press("id:nav-others")
	app.Settle()
	if app.Exists("id:item-check-task-28") || app.Exists("id:toggle-batch") {
		t.Fatal("batch mode is still on inside 其它")
	}
}

// 「本轮变化」里已离开待办的终态事项状态复核不了，不给勾。
func TestBatchSkipsItemsThatLeftTheAssignedList(t *testing.T) {
	items := batchItems()
	_, app := newBatchFixtures(t, WorkbenchData{Connected: true, Items: items[:2], Changes: []domain.Change{
		{Item: items[2], Kind: domain.ChangeStatus},
	}})
	app.Press("id:toggle-batch")
	app.Settle()
	app.Press("id:nav-changes")
	app.Settle()
	app.WaitFor("id:item-check-bug-108", time.Second)
	if app.Enabled("id:item-check-bug-108") {
		t.Fatal("a record that left the assigned list can be checked")
	}
}

// 参数表与禅道 22.7 各批量方法的形参一致。
func TestBatchParamsAndOptions(t *testing.T) {
	cases := []struct {
		kind   domain.ItemType
		action string
		names  []string
	}{
		{domain.ItemTask, domain.BatchAssignTo, []string{"assignedTo"}},
		{domain.ItemTask, domain.BatchClose, nil},
		{domain.ItemTask, domain.BatchCancel, nil},
		{domain.ItemBug, domain.BatchAssignTo, []string{"assignedTo"}},
		{domain.ItemBug, domain.BatchConfirm, nil},
		{domain.ItemBug, domain.BatchResolve, []string{"resolution", "resolvedBuild"}},
		{domain.ItemBug, domain.BatchClose, nil},
		{domain.ItemStory, domain.BatchAssignTo, []string{"assignedTo"}},
		{domain.ItemStory, domain.BatchReview, []string{"result", "reason"}},
	}
	for _, tc := range cases {
		var names []string
		for _, param := range batchParams(tc.kind, tc.action) {
			names = append(names, param.name)
		}
		if strings.Join(names, ",") != strings.Join(tc.names, ",") {
			t.Errorf("%s %s params = %v, want %v", tc.kind, tc.action, names, tc.names)
		}
		if batchNeedsForm(tc.kind, tc.action) != (len(tc.names) > 0) {
			t.Errorf("%s %s needs form = %v", tc.kind, tc.action, batchNeedsForm(tc.kind, tc.action))
		}
	}
	// 批量接口给不出的选项被筛掉，标签照禅道页面给的；表单里没有这个字段时
	// 没有选项。
	form := batchSingleForm(domain.Item{Type: domain.ItemBug}, domain.BatchResolve)
	var values []string
	for _, option := range batchOptions(domain.ItemBug, form.Fields, batchParam{name: "resolution"}) {
		values = append(values, option.Value+"="+option.Label)
	}
	if want := "bydesign=设计如此,external=外部原因,fixed=已解决,notrepro=无法重现,postponed=延期处理,willnotfix=不予解决"; strings.Join(values, ",") != want {
		t.Errorf("resolutions = %s, want %s", strings.Join(values, ","), want)
	}
	if options := batchOptions(domain.ItemBug, nil, batchParam{name: "assignedTo"}); len(options) != 0 {
		t.Errorf("options without a form = %v", options)
	}
	if options := batchOptions(domain.ItemStory, nil, batchParam{name: "reason"}); len(options) != 5 || options[0].Value != "done" {
		t.Errorf("reject reasons = %v", options)
	}
}

// 会被跳过的判断与禅道各批量方法的规则一致。
func TestBatchSkipsByStatus(t *testing.T) {
	cases := []struct {
		kind    domain.ItemType
		action  string
		status  string
		skipped bool
	}{
		{domain.ItemTask, domain.BatchAssignTo, "closed", true},
		{domain.ItemTask, domain.BatchAssignTo, "wait", false},
		{domain.ItemBug, domain.BatchAssignTo, "closed", true},
		{domain.ItemStory, domain.BatchAssignTo, "closed", true},
		{domain.ItemTask, domain.BatchClose, "closed", true},
		{domain.ItemTask, domain.BatchClose, "wait", false},
		{domain.ItemTask, domain.BatchCancel, "wait", false},
		{domain.ItemTask, domain.BatchCancel, "done", true},
		{domain.ItemBug, domain.BatchResolve, "active", false},
		{domain.ItemBug, domain.BatchResolve, "resolved", true},
		{domain.ItemBug, domain.BatchClose, "resolved", false},
		{domain.ItemBug, domain.BatchClose, "active", true},
		{domain.ItemStory, domain.BatchReview, "reviewing", false},
		{domain.ItemStory, domain.BatchReview, "active", true},
		{domain.ItemBug, domain.BatchConfirm, "active", false},
	}
	for _, tc := range cases {
		if got := batchSkips(tc.kind, tc.action, tc.status); got != tc.skipped {
			t.Errorf("%s %s %q skipped = %v, want %v", tc.kind, tc.action, tc.status, got, tc.skipped)
		}
	}
}
