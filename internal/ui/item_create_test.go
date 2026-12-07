package ui

import (
	"strings"
	"testing"
	"time"

	"chandao/zentaotray/internal/domain"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// createTaskForm 是新建任务的表单（22.7 新建页解析出来的样子）：执行只读，
// 任务名称必填，截止日期是日期，任务描述是富文本。
func createTaskForm(scopeID string) domain.ActionForm {
	return domain.ActionForm{
		Action: domain.ActionCreate,
		Fields: []domain.ActionField{
			{Name: "execution", Label: "执行", Kind: domain.ActionFieldSelect, Value: scopeID, ReadOnly: true,
				Options: []domain.ActionOption{{Value: scopeID, Label: "企业网站第一期"}}},
			{Name: "name", Label: "任务名称", Kind: domain.ActionFieldText, Required: true},
			{Name: "assignedTo", Label: "指派给", Kind: domain.ActionFieldSelect,
				Options: []domain.ActionOption{{Value: "productManager", Label: "产品经理"}, {Value: "dev2", Label: "开发乙"}}},
			{Name: "deadline", Label: "截止日期", Kind: domain.ActionFieldDate, Placeholder: "截止日期"},
			{Name: "desc", Label: "任务描述", Kind: domain.ActionFieldTextarea, HTML: true, Placeholder: "可以在编辑器直接贴图。"},
		},
	}
}

// createStoryForm 是新建需求的表单：带「保存」「存为草稿」两个提交按钮。
func createStoryForm(scopeID string) domain.ActionForm {
	return domain.ActionForm{
		Action: domain.ActionCreate,
		Fields: []domain.ActionField{
			{Name: "product", Label: "产品", Kind: domain.ActionFieldSelect, Value: scopeID, ReadOnly: true,
				Options: []domain.ActionOption{{Value: scopeID, Label: "调度全链路测试"}}},
			{Name: "title", Label: "标题", Kind: domain.ActionFieldText, Required: true},
			{Name: "reviewer[]", Label: "评审人", Kind: domain.ActionFieldMultiSelect, Required: true,
				Options: []domain.ActionOption{{Value: "productManager", Label: "产品经理"}}},
		},
		Submits: []domain.ActionSubmit{{Label: "保存", Status: "active"}, {Label: "存为草稿", Status: "draft"}},
	}
}

// createFixtures 是「新建」测试共用的一组回调：范围清单、新建页表单与提交结果
// 都由测试自己定。
type createFixtures struct {
	selectedKey *core.Signal[string]
	focused     *core.Signal[domain.Item]

	scopes      map[domain.ItemType][]domain.CreateScope
	scopeErrors []string
	loadedForm  string
	loadedCtx   domain.CreateContext
	formFor     func(kind domain.ItemType, scopeID string) domain.ActionForm
	// detailFor 给某条事项的详情（来路相关的测试用它带出所属执行 / 产品、
	// 操作链接）；没有时详情只有标题与状态。
	detailFor func(item domain.Item) domain.ItemDetail

	createErrors []string
	createCalls  int
	createdKind  domain.ItemType
	createdScope string
	createdCtx   domain.CreateContext
	createdField map[string][]string
	createdFiles int
	createdClick string
}

func (f *createFixtures) mount(props *WorkbenchProps) {
	props.SelectedKey = f.selectedKey
	props.FocusItem = f.focused.Get
	props.OnLoadItemDetail = func(item domain.Item, done func(domain.ItemDetail, string)) {
		if f.detailFor != nil {
			done(f.detailFor(item), "")
			return
		}
		done(domain.ItemDetail{Main: "正文", Title: item.Title, Status: item.Status}, "")
	}
	props.OnLoadCreateScopes = func(kind domain.ItemType, done func([]domain.CreateScope, string)) {
		if len(f.scopeErrors) > 0 {
			message := f.scopeErrors[0]
			f.scopeErrors = f.scopeErrors[1:]
			done(nil, message)
			return
		}
		done(f.scopes[kind], "")
	}
	props.OnLoadCreateForm = func(kind domain.ItemType, scopeID string, createCtx domain.CreateContext, done func(domain.ActionForm, string)) {
		f.loadedForm = string(kind) + "@" + scopeID
		f.loadedCtx = createCtx
		done(f.formFor(kind, scopeID), "")
	}
	props.OnCreateItem = func(kind domain.ItemType, scopeID string, createCtx domain.CreateContext, fields map[string][]string, files []core.File, button string, done func(domain.Item, string)) {
		f.createCalls++
		f.createdKind, f.createdScope, f.createdCtx = kind, scopeID, createCtx
		f.createdField, f.createdFiles, f.createdClick = fields, len(files), button
		if len(f.createErrors) > 0 {
			message := f.createErrors[0]
			f.createErrors = f.createErrors[1:]
			done(domain.Item{}, message)
			return
		}
		// 运行时的收尾：登记为打开的事项、选中它，详情随即打开。
		item := domain.Item{ID: "33", Type: kind, Title: "新事项", Status: "wait"}
		f.focused.Set(item)
		f.selectedKey.Set(item.Key())
		done(item, "")
	}
}

func newCreateFixtures(t *testing.T, data WorkbenchData) (*createFixtures, *nsgotest.App) {
	t.Helper()
	fixtures := &createFixtures{
		scopes: map[domain.ItemType][]domain.CreateScope{
			domain.ItemTask:  {{ID: "3", Label: "企业管理系统/企业网站第一期"}, {ID: "4", Label: "另一套系统/第二期"}},
			domain.ItemBug:   {{ID: "4", Label: "调度全链路测试", Note: "压测"}},
			domain.ItemStory: {{ID: "4", Label: "调度全链路测试", Note: "压测"}},
		},
		formFor: func(kind domain.ItemType, scopeID string) domain.ActionForm {
			if kind == domain.ItemStory {
				return createStoryForm(scopeID)
			}
			return createTaskForm(scopeID)
		},
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		fixtures.selectedKey = core.NewSignal(cx, "")
		fixtures.focused = core.NewSignal(cx, domain.Item{})
		props := WorkbenchProps{Data: data}
		fixtures.mount(&props)
		return Workbench(cx, props)
	}, workbenchTestOptions()...)
	return fixtures, app
}

// 新建任务：工具栏「新建」→ 选执行（默认第一个，可以换）→ 禅道新建页的表单 →
// 必填项没填时拦在表单里 → 保存后运行时拿到对象、范围与字段，新事项被选中，
// 提示「已新建」。
func TestCreateTaskThroughTheDialog(t *testing.T) {
	fixtures, app := newCreateFixtures(t, WorkbenchData{Connected: true, Items: []domain.Item{
		{ID: "28", Type: domain.ItemTask, Title: "旧任务", Project: "示例项目", Status: "doing"},
	}})
	app.Find("id:open-item-create")
	app.Press("id:open-item-create")
	app.Settle()
	app.Find("id:item-create")
	// 默认是任务；范围默认选第一个，「下一步」直接可点。
	if !app.Find("id:create-kind-task").Props.Selected {
		t.Fatal("task is not the default kind")
	}
	app.WaitFor("id:create-scope", time.Second)
	app.Find("id:item-create >> text:企业管理系统/企业网站第一期")
	if !app.Enabled("id:next-item-create") {
		t.Fatal("下一步 is disabled although a scope is chosen")
	}

	// 换一个执行。
	app.Press("id:create-scope")
	app.Settle()
	app.Press("role:option 另一套系统/第二期")
	app.Settle()
	app.Find("id:item-create >> text:另一套系统/第二期")

	// 下一步：关掉范围对话框，打开禅道新建页的表单。
	app.Press("id:next-item-create")
	app.WaitFor("id:item-action-form", time.Second)
	app.WaitForGone("id:item-create", time.Second)
	if fixtures.loadedForm != "task@4" {
		t.Fatalf("form loaded for %q, want the chosen execution", fixtures.loadedForm)
	}
	app.Find("id:item-action-form >> text:新建任务")
	app.Find("id:item-action-form >> text:建在：另一套系统/第二期")
	app.Find("id:item-action-form >> text:带 * 的是必填项；没改的字段按禅道新建页的默认值提交。")
	// 范围字段只读：换执行要回到上一步。
	if app.Enabled("id:action-field-execution") {
		t.Fatal("the execution can be changed inside the form")
	}

	// 必填的任务名称没填：拦在表单里，不去提交。
	app.Press("id:confirm-item-action")
	app.Settle()
	app.Find("id:item-action-form-submit-error >> text:请填写「任务名称」。")
	if fixtures.createCalls != 0 {
		t.Fatalf("submitted %d times without a name", fixtures.createCalls)
	}

	app.Type("id:action-field-name", "新任务")
	app.Press("id:action-field-assignedTo")
	app.Settle()
	app.Press("role:option 开发乙")
	app.Settle()
	// 截止日期用日期选择器选：点开是当月，按当月 15 号（格子里一定有的那天），
	// 选完字段里显示的就是要提交的日期。
	day := pickActionDate(app)
	app.Type("id:action-field-desc", "描述内容")
	app.Press("id:confirm-item-action")
	app.WaitForGone("id:item-action-form", time.Second)

	if fixtures.createCalls != 1 || fixtures.createdKind != domain.ItemTask || fixtures.createdScope != "4" || fixtures.createdClick != "" || fixtures.createdFiles != 0 {
		t.Fatalf("create calls = %d, kind %s, scope %q, button %q, files %d", fixtures.createCalls, fixtures.createdKind, fixtures.createdScope, fixtures.createdClick, fixtures.createdFiles)
	}
	fields := fixtures.createdField
	for key, want := range map[string]string{"name": "新任务", "execution": "4", "assignedTo": "dev2", "deadline": day, "desc": "描述内容"} {
		if values := fields[key]; len(values) != 1 || values[0] != want {
			t.Errorf("%s = %#v, want %q", key, values, want)
		}
	}
	// 运行时选中了新事项；界面提示已新建。
	if got := fixtures.selectedKey.Get(); got != "task:33" {
		t.Fatalf("selected = %q, want the new task", got)
	}
	app.Find("id:workbench-toasts >> text:已新建")
	app.Find("id:workbench-toasts >> text:任务 #33 新事项")
	if app.Exists("text:操作已提交") {
		t.Fatal("creating reported itself as an action on an existing item")
	}
}

// 新建需求：表单带「保存」「存为草稿」两个按钮，点哪个就把哪个状态带给运行
// 时；评审人是必填的多选。列表正按 Bug 筛选时，「新建」预选 Bug。
func TestCreateStoryOffersSaveAndDraft(t *testing.T) {
	fixtures, app := newCreateFixtures(t, WorkbenchData{Connected: true, Items: testItems()})

	// 列表按 Bug 筛选：预选 Bug。
	app.Press("id:filter-bug")
	app.Settle()
	app.Press("id:open-item-create")
	app.Settle()
	app.WaitFor("id:create-scope", time.Second)
	if !app.Find("id:create-kind-bug").Props.Selected {
		t.Fatal("the list's type filter did not preselect the kind")
	}

	// 换成需求：范围换成产品，重新读清单。
	app.Press("id:create-kind-story")
	app.Settle()
	app.Find("id:item-create >> text:调度全链路测试（压测）")
	app.Press("id:next-item-create")
	app.WaitFor("id:item-action-form", time.Second)
	if fixtures.loadedForm != "story@4" {
		t.Fatalf("form loaded for %q", fixtures.loadedForm)
	}
	app.Find("id:item-action-form >> text:新建需求")
	app.Find("id:confirm-item-action >> text:保存")
	app.Find("id:confirm-item-action-draft >> text:存为草稿")

	// 评审人没选：拦在表单里。
	app.Type("id:action-field-title", "新需求")
	app.Press("id:confirm-item-action-draft")
	app.Settle()
	app.Find("text:请选择「评审人」。")
	if fixtures.createCalls != 0 {
		t.Fatal("submitted without a reviewer")
	}
	// 勾上评审人（多选的勾选框按选项的序号排），再点「存为草稿」。
	app.Press("id:action-field-reviewer--0")
	app.Settle()
	app.Press("id:confirm-item-action-draft")
	app.WaitForGone("id:item-action-form", time.Second)
	if fixtures.createdClick != "draft" || fixtures.createdKind != domain.ItemStory || fixtures.createdScope != "4" {
		t.Fatalf("button %q, kind %s, scope %q", fixtures.createdClick, fixtures.createdKind, fixtures.createdScope)
	}
	if values := fixtures.createdField["reviewer[]"]; len(values) != 1 || values[0] != "productManager" {
		t.Fatalf("reviewer = %#v", values)
	}
}

// 「上一步」回到选范围，之前选的还在；提交失败时表单留着并显示禅道的原因，
// 改完可以再提交。
func TestCreateGoesBackAndKeepsTheFormAfterFailure(t *testing.T) {
	fixtures, app := newCreateFixtures(t, WorkbenchData{Connected: true, Items: testItems()})
	fixtures.createErrors = []string{"禅道未接受此操作：『任务名称』不能为空。"}

	app.Press("id:open-item-create")
	app.Settle()
	app.WaitFor("id:create-scope", time.Second)
	app.Press("id:create-scope")
	app.Settle()
	app.Press("role:option 另一套系统/第二期")
	app.Settle()
	app.Press("id:next-item-create")
	app.WaitFor("id:item-action-form", time.Second)

	app.Press("id:back-item-action")
	app.WaitFor("id:item-create", time.Second)
	app.WaitForGone("id:item-action-form", time.Second)
	app.Find("id:item-create >> text:另一套系统/第二期")
	if fixtures.createCalls != 0 {
		t.Fatal("going back submitted the form")
	}

	app.Press("id:next-item-create")
	app.WaitFor("id:item-action-form", time.Second)
	app.Type("id:action-field-name", "新任务")
	app.Press("id:confirm-item-action")
	app.Settle()
	app.Find("id:item-action-form-submit-error >> text:禅道未接受此操作：『任务名称』不能为空。")
	app.Find("id:workbench-toasts >> text:新建任务失败")
	if !app.Exists("id:item-action-form") {
		t.Fatal("the form closed after a failed create")
	}
	// 再点一次成功：表单关掉，新事项选中。
	app.Press("id:confirm-item-action")
	app.WaitForGone("id:item-action-form", time.Second)
	if fixtures.createCalls != 2 || fixtures.selectedKey.Get() != "task:33" {
		t.Fatalf("create calls = %d, selected %q", fixtures.createCalls, fixtures.selectedKey.Get())
	}
}

// 日期字段：预填值带着时间时还是文本框（选日期会丢掉时间），填得不像日期就
// 拦在表单里；按 2026-12-31 填对了才提交。
func TestActionFormValidatesTypedDates(t *testing.T) {
	fixtures, app := newCreateFixtures(t, WorkbenchData{Connected: true, Items: testItems()})
	fixtures.formFor = func(kind domain.ItemType, scopeID string) domain.ActionForm {
		form := createTaskForm(scopeID)
		for index := range form.Fields {
			if form.Fields[index].Name == "deadline" {
				form.Fields[index].Value = "2026-12-06 02:49"
			}
		}
		return form
	}
	app.Press("id:open-item-create")
	app.Settle()
	app.WaitFor("id:create-scope", time.Second)
	app.Press("id:next-item-create")
	app.WaitFor("id:item-action-form", time.Second)
	app.Type("id:action-field-name", "新任务")
	// 文本框里改得不像日期：拦在表单里。
	app.Type("id:action-field-deadline", " 改天")
	app.Press("id:confirm-item-action")
	app.Settle()
	app.Find("text:「截止日期」请按 2026-12-31 的格式填写。")
	if fixtures.createCalls != 0 {
		t.Fatalf("submitted a date of the wrong shape")
	}
	// 清空后换成日期选择器；按选择器选的日期原样提交。
	app.Clear("id:action-field-deadline")
	day := pickActionDate(app)
	app.Press("id:confirm-item-action")
	app.WaitForGone("id:item-action-form", time.Second)
	if values := fixtures.createdField["deadline"]; len(values) != 1 || values[0] != day {
		t.Fatalf("deadline = %#v, want %q", values, day)
	}
}

// pickActionDate 点开截止日期的日期选择器，按当月 15 号（格子里一定有的那
// 天），返回字段里显示的日期（YYYY-MM-DD）。
func pickActionDate(app *nsgotest.App) string {
	app.Press("id:action-field-deadline")
	app.Settle()
	app.Press("role:button 15")
	app.Settle()
	// 字段自己的文字在子视图里，读不到；无障碍值写着选中的日期（2026/01/15）。
	day := strings.ReplaceAll(strings.TrimSpace(app.Find("id:action-field-deadline").Props.Value.Text), "/", "-")
	if len(day) != len(domain.DateLayout) {
		panic("picking a date left " + day + " in the field")
	}
	return day
}

// 「新建」入口：只读的禅道、没登录、运行时没配新建的回调时都不给。范围清单
// 读不到时给出原因，可以重试；一个范围都没有时提示并禁掉「下一步」。
func TestCreateEntryAndScopeFailures(t *testing.T) {
	start := func(t *testing.T, mutate func(*WorkbenchData, *createFixtures, *WorkbenchProps)) (*createFixtures, *nsgotest.App) {
		t.Helper()
		data := WorkbenchData{Connected: true, Items: testItems()}
		fixtures := &createFixtures{
			scopes:  map[domain.ItemType][]domain.CreateScope{domain.ItemTask: {{ID: "3", Label: "企业网站第一期"}}},
			formFor: func(kind domain.ItemType, scopeID string) domain.ActionForm { return createTaskForm(scopeID) },
		}
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			fixtures.selectedKey = core.NewSignal(cx, "")
			fixtures.focused = core.NewSignal(cx, domain.Item{})
			props := WorkbenchProps{}
			fixtures.mount(&props)
			if mutate != nil {
				mutate(&data, fixtures, &props)
			}
			props.Data = data
			return Workbench(cx, props)
		}, workbenchTestOptions()...)
		return fixtures, app
	}
	t.Run("只读时不给入口", func(t *testing.T) {
		_, app := start(t, func(data *WorkbenchData, _ *createFixtures, _ *WorkbenchProps) { data.ReadOnly = true })
		if app.Exists("id:open-item-create") {
			t.Fatal("read-only instance offers creating")
		}
	})
	t.Run("没登录时不给入口", func(t *testing.T) {
		_, app := start(t, func(data *WorkbenchData, _ *createFixtures, _ *WorkbenchProps) { data.NeedsLogin = true })
		if app.Exists("id:open-item-create") {
			t.Fatal("logged-out workbench offers creating")
		}
	})
	t.Run("运行时没配新建时不给入口", func(t *testing.T) {
		_, app := start(t, func(data *WorkbenchData, _ *createFixtures, props *WorkbenchProps) { props.OnCreateItem = nil })
		if app.Exists("id:open-item-create") {
			t.Fatal("workbench without a create callback offers creating")
		}
	})
	t.Run("范围读不到可以重试，没有范围就建不了", func(t *testing.T) {
		fixtures, app := start(t, func(_ *WorkbenchData, fixtures *createFixtures, _ *WorkbenchProps) {
			fixtures.scopeErrors = []string{"网络连接异常或禅道暂时不可用，请稍后重试。"}
			fixtures.scopes[domain.ItemTask] = nil
		})
		app.Press("id:open-item-create")
		app.Settle()
		app.Find("id:create-scope-error >> text:网络连接异常或禅道暂时不可用，请稍后重试。")
		app.Press("id:retry-item-create")
		app.Settle()
		app.Find("id:create-scope-empty")
		if app.Enabled("id:next-item-create") {
			t.Fatal("下一步 is enabled without a scope")
		}
		_ = fixtures
	})
}
