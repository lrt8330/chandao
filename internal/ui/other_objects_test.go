package ui

import (
	"slices"
	"testing"
	"time"

	"chandao/zentaotray/internal/domain"
	"github.com/nsgo-dev/nsgo/core"
)

// createTodoForm 是禅道待办新建页的表单，字段照 22.7 的实际页面（见禅道通道的
// 字段解析）；日期留空，用来验证「日期待定」的规则。
func createTodoForm() domain.ActionForm {
	times := []domain.ActionOption{{Value: "0900", Label: "09:00"}, {Value: "1000", Label: "10:00"}, {Value: "1030", Label: "10:30"}}
	priorities := []domain.ActionOption{{Value: "1", Label: "1"}, {Value: "2", Label: "2"}, {Value: "3", Label: "3"}, {Value: "4", Label: "4"}}
	return domain.ActionForm{
		Action: domain.ActionCreate,
		Fields: []domain.ActionField{
			{Name: "date", Label: "日期", Kind: domain.ActionFieldDate},
			{Name: "switchDate", Label: "日期待定", Kind: domain.ActionFieldCheckbox, Options: []domain.ActionOption{{Value: "on", Label: "待定"}}},
			{Name: "assignedTo", Label: "指派给", Kind: domain.ActionFieldSelect, Value: "productManager", Required: true,
				Options: []domain.ActionOption{{Value: "productManager", Label: "产品经理"}, {Value: "dev2", Label: "开发乙"}}},
			{Name: "private", Label: "私人事务", Kind: domain.ActionFieldCheckbox, Options: []domain.ActionOption{{Value: "on", Label: "私人事务"}}},
			{Name: "name", Label: "待办名称", Kind: domain.ActionFieldText, Required: true},
			{Name: "pri", Label: "优先级", Kind: domain.ActionFieldSelect, Value: "3", Required: true, Options: priorities},
			{Name: "desc", Label: "描述", Kind: domain.ActionFieldTextarea, HTML: true},
			{Name: "begin", Label: "开始时间", Kind: domain.ActionFieldSelect, Value: "1000", Required: true, Options: times},
			{Name: "end", Label: "结束时间", Kind: domain.ActionFieldSelect, Value: "1030", Required: true, Options: times},
			{Name: "switchTime", Label: "时间待定", Kind: domain.ActionFieldCheckbox, Options: []domain.ActionOption{{Value: "on", Label: "待定"}}},
		},
	}
}

// createCaseForm 是用例新建页的表单：产品是范围（只读），标题从 Bug 带过来。
func createCaseForm(scopeID string) domain.ActionForm {
	return domain.ActionForm{
		Action: domain.ActionCreate,
		Fields: []domain.ActionField{
			{Name: "product", Label: "产品", Kind: domain.ActionFieldSelect, Value: scopeID, ReadOnly: true,
				Options: []domain.ActionOption{{Value: scopeID, Label: "调度全链路测试"}}},
			{Name: "title", Label: "标题", Kind: domain.ActionFieldText, Required: true, Value: "登录报错"},
			{Name: "pri", Label: "优先级", Kind: domain.ActionFieldSelect, Value: "3", Required: true,
				Options: []domain.ActionOption{{Value: "3", Label: "3"}}},
			{Name: "precondition", Label: "前置条件", Kind: domain.ActionFieldTextarea},
		},
	}
}

func otherActionIDs(defs []itemActionDef) []string {
	var ids []string
	for _, def := range defs {
		ids = append(ids, def.id)
	}
	return ids
}

// 禅道待办、用例、测试单的操作目录。请求即执行的四个待办操作，以及要权限才有的
// 测试单操作、要评审人身份才有的用例评审，都只认详情页里的链接；其余按状态给。
// 详情还没读出来（离线快照）时只剩按状态给的那几个。
func TestOtherObjectActionCatalog(t *testing.T) {
	for _, tc := range []struct {
		name   string
		item   domain.Item
		links  map[string]string
		want   []string
		labels []string
	}{
		{"待办 未开始，带工具条链接", domain.Item{ID: "5", Type: domain.ItemTodo, Status: "wait"},
			map[string]string{"start": "index.php?m=todo&f=start&todoID=5", "edit": "index.php?m=todo&f=edit&todoID=5", "finish": "index.php?m=todo&f=finish&todoID=5"},
			[]string{"start", "finish", "assignTo", "edit"}, nil},
		{"待办 未开始，详情没读出来", domain.Item{ID: "5", Type: domain.ItemTodo, Status: "wait"},
			nil, []string{"assignTo", "edit"}, nil},
		// 私人事务禅道不给指派（todo::isClickable），标记来自地盘列表的行。
		{"待办 私人事务 未开始，带工具条链接", domain.Item{ID: "11", Type: domain.ItemTodo, Status: "wait", Private: true},
			map[string]string{"start": "index.php?m=todo&f=start&todoID=11", "edit": "index.php?m=todo&f=edit&todoID=11", "finish": "index.php?m=todo&f=finish&todoID=11"},
			[]string{"start", "finish", "edit"}, nil},
		{"待办 私人事务 进行中，详情没读出来", domain.Item{ID: "11", Type: domain.ItemTodo, Status: "doing", Private: true},
			nil, []string{"edit"}, nil},
		{"待办 已完成，带工具条链接", domain.Item{ID: "7", Type: domain.ItemTodo, Status: "done"},
			map[string]string{"activate": "index.php?m=todo&f=activate&todoID=7", "close": "index.php?m=todo&f=close&todoID=7", "edit": "index.php?m=todo&f=edit&todoID=7"},
			[]string{"activate", "close", "edit"}, nil},
		{"待办 已关闭：只剩激活与编辑", domain.Item{ID: "8", Type: domain.ItemTodo, Status: "closed"},
			map[string]string{"activate": "index.php?m=todo&f=activate&todoID=8", "edit": "index.php?m=todo&f=edit&todoID=8"},
			[]string{"activate", "edit"}, nil},
		{"测试单 没有权限（工具条里没有链接）", domain.Item{ID: "2", Type: domain.ItemTestTask, Status: "wait"},
			map[string]string{"edit": "index.php?m=testtask&f=edit&taskID=2"}, []string{"edit"}, nil},
		{"测试单 有权限", domain.Item{ID: "2", Type: domain.ItemTestTask, Status: "wait"},
			map[string]string{"start": "index.php?m=testtask&f=start&taskID=2", "block": "index.php?m=testtask&f=block&taskID=2",
				"close": "index.php?m=testtask&f=close&taskID=2", "edit": "index.php?m=testtask&f=edit&taskID=2"},
			[]string{"start", "block", "close", "edit"}, nil},
		{"用例 待评审且我是评审人", domain.Item{ID: "6", Type: domain.ItemTestCase, Status: "wait"},
			map[string]string{"review": "index.php?m=testcase&f=review&caseID=6", "edit": "index.php?m=testcase&f=edit&caseID=6"},
			[]string{"review", "edit"}, nil},
		{"用例 正常", domain.Item{ID: "5", Type: domain.ItemTestCase, Status: "normal"},
			map[string]string{"edit": "index.php?m=testcase&f=edit&caseID=5"}, []string{"edit"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defs := itemActionsFor(tc.item, tc.links)
			if got := otherActionIDs(defs); !slices.Equal(got, tc.want) {
				t.Fatalf("actions = %v, want %v", got, tc.want)
			}
		})
	}
	// 任务、测试单同名的开始 / 关闭是表单，只有禅道待办的是请求即执行。
	for _, tc := range []struct {
		kind   domain.ItemType
		action string
		want   bool
	}{
		{domain.ItemTodo, "start", true}, {domain.ItemTodo, "finish", true}, {domain.ItemTodo, "activate", true}, {domain.ItemTodo, "close", true},
		{domain.ItemTodo, "assignTo", false}, {domain.ItemTodo, "edit", false},
		{domain.ItemTask, "start", false}, {domain.ItemTask, "close", false},
		{domain.ItemTestTask, "start", false}, {domain.ItemTestTask, "close", false},
		{domain.ItemTestCase, "review", false},
	} {
		if got := isDirectAction(tc.kind, tc.action); got != tc.want {
			t.Errorf("isDirectAction(%s, %s) = %v, want %v", tc.kind, tc.action, got, tc.want)
		}
	}
	todo := domain.Item{ID: "5", Type: domain.ItemTodo, Status: "wait"}
	for action, want := range map[string]string{
		"start":    "将直接在禅道把这条待办标为「进行中」。",
		"finish":   "将直接在禅道把这条待办标为「已完成」。",
		"close":    "将直接在禅道关闭这条待办（已完成 → 已关闭）。",
		"activate": "将直接在禅道激活这条待办：回到「未开始」。",
	} {
		if got := directActionText(todo, action); got != want {
			t.Errorf("%s text = %q, want %q", action, got, want)
		}
	}
	// 任务上的「开始」不是请求即执行的，说明文字不冒充待办的。
	if got := directActionText(domain.Item{ID: "28", Type: domain.ItemTask, Title: "旧任务"}, "start"); got != "将直接在禅道执行「任务 28：旧任务」。" {
		t.Errorf("task start text = %q", got)
	}
	// 类型名：禅道的待办与应用自己的待办列表分得开。
	for kind, want := range map[domain.ItemType]string{
		domain.ItemTask: "任务", domain.ItemBug: "Bug", domain.ItemStory: "需求",
		domain.ItemTodo: "禅道待办", domain.ItemTestCase: "用例", domain.ItemTestTask: "测试单",
	} {
		if got := itemTypeLabel(kind); got != want {
			t.Errorf("label(%s) = %q, want %q", kind, got, want)
		}
	}
	// 搜索框里按编号打开也认这三类。
	for _, query := range []string{"todo:5", "testcase:5", "testtask:2"} {
		if _, ok := itemReferenceOf(query, itemFilterAll); !ok {
			t.Errorf("%q is not recognised as an item reference", query)
		}
	}
	if _, ok := itemReferenceOf("case:5", itemFilterAll); ok {
		t.Error("an unknown kind opened by id")
	}
}

// 新建禅道待办：没有范围可选，对话框里选了「禅道待办」后不读范围清单，直接
// 下一步进表单。日期不填时要勾「日期待定」，否则拦在表单里。
func TestCreateTodoSkipsTheScopeStep(t *testing.T) {
	fixtures, app := newCreateFixtures(t, WorkbenchData{Connected: true, Items: testItems()})
	fixtures.formFor = func(kind domain.ItemType, scopeID string) domain.ActionForm {
		if kind == domain.ItemTodo {
			return createTodoForm()
		}
		return createTaskForm(scopeID)
	}

	app.Press("id:open-item-create")
	app.Settle()
	app.Find("id:item-create")
	app.Press("id:create-kind-todo")
	app.Settle()
	app.Find("id:create-scope-none")
	app.Find("id:item-create >> text:记在你的禅道待办里，不属于任何产品或执行。")
	if app.Exists("id:create-scope") || app.Exists("id:create-scope-loading") {
		t.Fatal("creating a todo still asks for a scope")
	}
	if !app.Enabled("id:next-item-create") {
		t.Fatal("下一步 is disabled for a todo")
	}

	app.Press("id:next-item-create")
	app.WaitFor("id:item-action-form", time.Second)
	app.WaitForGone("id:item-create", time.Second)
	// 没有范围：不会去读范围清单，表单按「待办 + 空范围」读。
	if fixtures.loadedForm != "todo@" {
		t.Fatalf("form loaded for %q", fixtures.loadedForm)
	}
	app.Find("id:item-action-form >> text:新建禅道待办")
	app.Find("id:item-action-form >> text:记在你的禅道待办里，不属于任何产品或执行。")
	if app.Exists("id:item-action-form >> text:建在：") {
		t.Fatal("the todo form claims it is created inside a scope")
	}
	// 上一步还在：退回去换对象。
	app.Find("id:back-item-action")

	// 表单按字段顺序校验：日期空着又没勾待定，先拦下日期。
	app.Press("id:confirm-item-action")
	app.Settle()
	app.Find("id:item-action-form-submit-error >> text:请给「日期」选一天，或者勾上「日期待定」。")
	// 勾上「日期待定」，名称没填还是拦住。
	app.Press("id:action-field-switchDate-0")
	app.Settle()
	app.Press("id:confirm-item-action")
	app.Settle()
	app.Find("id:item-action-form-submit-error >> text:请填写「待办名称」。")
	if fixtures.createCalls != 0 {
		t.Fatalf("submitted %d times without a name", fixtures.createCalls)
	}

	// 填了名称就能提交。
	app.Type("id:action-field-name", "整理周报")
	app.Press("id:confirm-item-action")
	app.WaitForGone("id:item-action-form", time.Second)
	if fixtures.createCalls != 1 || fixtures.createdKind != domain.ItemTodo || fixtures.createdScope != "" {
		t.Fatalf("create calls = %d, kind %s, scope %q", fixtures.createCalls, fixtures.createdKind, fixtures.createdScope)
	}
	fields := fixtures.createdField
	for key, want := range map[string]string{"name": "整理周报", "assignedTo": "productManager", "pri": "3", "begin": "1000", "end": "1030"} {
		if values := fields[key]; len(values) != 1 || values[0] != want {
			t.Errorf("%s = %#v, want %q", key, values, want)
		}
	}
	if values := fields["switchDate"]; !slices.Equal(values, []string{"on"}) {
		t.Errorf("switchDate = %#v, want it checked", values)
	}
	if values := fields["private"]; len(values) != 0 {
		t.Errorf("private = %#v, want it left out (unchecked)", values)
	}
	app.Find("id:workbench-toasts >> text:已新建禅道待办")
	app.Find("id:workbench-toasts >> text:禅道待办 #33 新事项")
}

// Bug 转用例：范围（原产品）已经知道，不选范围直接进表单；来路、范围原样交给
// 运行时，表单里带着从 Bug 带过来的标题。
func TestConvertBugToCaseOpensFormDirectly(t *testing.T) {
	fixtures, app := newCreateFixtures(t, WorkbenchData{Connected: true, Items: []domain.Item{
		{ID: "312132", Type: domain.ItemBug, Title: "登录报错", Project: "示例项目", Status: "active"},
	}})
	fixtures.formFor = func(kind domain.ItemType, scopeID string) domain.ActionForm {
		if kind == domain.ItemTestCase {
			return createCaseForm(scopeID)
		}
		return createTaskForm(scopeID)
	}
	fixtures.detailFor = func(item domain.Item) domain.ItemDetail {
		return domain.ItemDetail{Main: "正文", Title: item.Title, Status: item.Status,
			Scope: domain.DetailScope{Product: "4", ProductLabel: "调度全链路测试", Branch: "0"}}
	}
	app.Press("id:item-list >> text:登录报错")
	app.Settle()
	app.Press("id:item-convert-toCase")
	app.WaitFor("id:item-action-form", time.Second)
	if app.Exists("id:item-create") {
		t.Fatal("转用例还要选范围：产品是定的")
	}
	app.Find("id:item-action-form >> text:转用例")
	app.Find("id:item-action-form >> text:建在：调度全链路测试")
	app.Find("id:item-action-form >> text:标题从这条 Bug 带过来。保存后用例的「相关 Bug」里有这条 Bug，Bug 本身不变；用例步骤不在这里填，保存后到禅道里补。")
	if app.Exists("id:back-item-action") {
		t.Fatal("范围是定的，不该有「上一步」")
	}
	want := domain.CreateContext{FromBug: "312132", Branch: "0"}
	if fixtures.loadedForm != "testcase@4" || fixtures.loadedCtx != want {
		t.Fatalf("form %q loaded with context %#v", fixtures.loadedForm, fixtures.loadedCtx)
	}
	// 产品是范围：表单里只读。
	if app.Enabled("id:action-field-product") {
		t.Fatal("the product can be changed inside the form")
	}

	// 标题已经从 Bug 带过来，不改也能提交。
	app.Type("id:action-field-precondition", "已登录")
	app.Press("id:confirm-item-action")
	app.WaitForGone("id:item-action-form", time.Second)
	if fixtures.createCalls != 1 || fixtures.createdKind != domain.ItemTestCase || fixtures.createdScope != "4" || fixtures.createdCtx != want {
		t.Fatalf("create calls = %d, kind %s, scope %q, context %#v", fixtures.createCalls, fixtures.createdKind, fixtures.createdScope, fixtures.createdCtx)
	}
	if values := fixtures.createdField["title"]; len(values) != 1 || values[0] != "登录报错" {
		t.Errorf("title = %#v, want the bug's title", values)
	}
	app.Find("id:workbench-toasts >> text:已转用例")
}

// 普通新建里选「用例」：范围是产品，与需求、Bug 共用产品清单。
func TestCreateCasePicksAProduct(t *testing.T) {
	fixtures, app := newCreateFixtures(t, WorkbenchData{Connected: true, Items: testItems()})
	fixtures.scopes[domain.ItemTestCase] = []domain.CreateScope{{ID: "4", Label: "调度全链路测试"}}
	fixtures.formFor = func(kind domain.ItemType, scopeID string) domain.ActionForm {
		if kind == domain.ItemTestCase {
			return createCaseForm(scopeID)
		}
		return createTaskForm(scopeID)
	}
	app.Press("id:open-item-create")
	app.Settle()
	app.Press("id:create-kind-testcase")
	app.Settle()
	app.WaitFor("id:create-scope", time.Second)
	app.Find("id:item-create >> text:调度全链路测试")
	app.Find("id:item-create >> text:用例建在所选的产品下。所属模块、相关需求这些候选跟着产品走，换产品要回到这一步。")
	app.Press("id:next-item-create")
	app.WaitFor("id:item-action-form", time.Second)
	if fixtures.loadedForm != "testcase@4" || !fixtures.loadedCtx.IsZero() {
		t.Fatalf("form %q loaded with context %#v", fixtures.loadedForm, fixtures.loadedCtx)
	}
	app.Find("id:item-action-form >> text:新建用例")
	app.Find("id:item-action-form >> text:用例步骤不在这里填：保存后到禅道里补。")
	app.Press("id:confirm-item-action")
	app.WaitForGone("id:item-action-form", time.Second)
	if fixtures.createdKind != domain.ItemTestCase || fixtures.createdScope != "4" {
		t.Fatalf("kind %s, scope %q", fixtures.createdKind, fixtures.createdScope)
	}
	app.Find("id:workbench-toasts >> text:已新建用例")
}

// 「我的」页的禅道待办、用例、测试单页签：各读地盘里对应的那张列表，范围照禅道
// 地盘的页签给，默认范围是每一类的第一个；日期一列的叫法跟着对象变。
func TestMyDashboardOtherObjectTabs(t *testing.T) {
	var loaded []domain.MyListView
	load := func(view domain.MyListView, done func([]domain.Item, string)) {
		loaded = append(loaded, view)
		done([]domain.Item{{ID: "5", Type: view.Kind, Title: "列表 " + view.Key(), Status: "wait"}}, "")
	}
	app := startMyDashboard(t, load, nil, myListViews{})
	// 概览默认落在任务页签。
	if len(loaded) != 1 || loaded[0].Key() != "work/task/assignedTo" {
		t.Fatalf("loaded = %v, want the assigned tasks", loaded)
	}

	app.Press("id:my-tab-todo")
	app.Settle()
	app.Find("text:列表 todo/todo/undone")
	if len(loaded) != 2 || loaded[1] != (domain.MyListView{Source: domain.MyListTodo, Kind: domain.ItemTodo, BrowseType: "undone"}) {
		t.Fatalf("loaded = %v, want the unfinished todos", loaded)
	}
	for _, scope := range []struct{ id, label string }{
		{"undone", "未完成"}, {"all", "指派给我"}, {"today", "今日"}, {"thisWeek", "本周"}, {"thisMonth", "本月"}, {"future", "待定"},
	} {
		app.Find("id:my-scope-" + scope.id + " >> text:" + scope.label)
	}
	if !app.Find("id:my-scope-undone").Props.Selected {
		t.Fatal("the todo tab does not default to the unfinished scope")
	}
	if app.Exists("id:my-scope-assignedTo") {
		t.Fatal("todos offer the assignedTo scope")
	}
	app.Press("id:my-scope-today")
	app.Settle()
	app.Find("text:列表 todo/todo/today")
	if len(loaded) != 3 || loaded[2].BrowseType != "today" || loaded[2].Source != domain.MyListTodo {
		t.Fatalf("loaded = %v, want today's todos", loaded)
	}

	app.Press("id:my-tab-testcase")
	app.Settle()
	app.Find("text:列表 work/testcase/assigntome")
	if len(loaded) != 4 || loaded[3] != (domain.MyListView{Source: domain.MyListWork, Kind: domain.ItemTestCase, BrowseType: "assigntome"}) {
		t.Fatalf("loaded = %v, want the cases assigned to me", loaded)
	}
	app.Press("id:my-scope-openedbyme")
	app.Settle()
	app.Find("text:列表 contribute/testcase/openedbyme")
	app.Find("id:my-scope-openedbyme >> text:我创建的")

	app.Press("id:my-tab-testtask")
	app.Settle()
	app.Find("text:列表 work/testtask/wait")
	if !app.Find("id:my-scope-wait").Props.Selected {
		t.Fatal("the testtask tab does not default to the ones I take part in")
	}
	app.Press("id:my-scope-done")
	app.Settle()
	if len(loaded) != 7 || loaded[6] != (domain.MyListView{Source: domain.MyListContribute, Kind: domain.ItemTestTask, BrowseType: "done"}) {
		t.Fatalf("loaded = %v, want the finished test tasks", loaded)
	}

	// 没配读取回调时这三类页签都不出现。
	without := startMyDashboard(t, nil, nil, myListViews{})
	for _, id := range []string{"my-tab-todo", "my-tab-testcase", "my-tab-testtask"} {
		if without.Exists("id:" + id) {
			t.Fatalf("the %s tab is offered without a loader", id)
		}
	}
}

// 「我的」页里禅道待办的详情：开始、完成是请求即执行的操作，只认详情页工具条里
// 的链接，点了先确认、绝不去读表单；指派与编辑按状态给。操作成功后列表重读，
// 选中的那条换成最新状态，按钮跟着变。
func TestMyDashboardTodoDetailRunsDirectActions(t *testing.T) {
	todo := domain.Item{ID: "5", Type: domain.ItemTodo, Title: "整理周报", Project: "禅道待办", Status: "wait"}
	var status string
	var loads, formLoads, runs int
	var gotAction, gotPath string
	views := myListViews{
		Load: func(view domain.MyListView, done func([]domain.Item, string)) {
			if view.Source != domain.MyListTodo {
				done(nil, "")
				return
			}
			loads++
			current := todo
			current.Status = status
			done([]domain.Item{current}, "")
		},
		LoadActionForm: func(_ domain.Item, action, pagePath string, done func(domain.ActionForm, string)) {
			formLoads++
			gotAction, gotPath = action, pagePath
			done(domain.ActionForm{Action: action, Fields: []domain.ActionField{
				{Name: "assignedTo", Label: "指派给", Kind: domain.ActionFieldSelect, Value: "dev2", Required: true,
					Options: []domain.ActionOption{{Value: "productManager", Label: "产品经理"}, {Value: "dev2", Label: "开发乙"}}},
			}}, "")
		},
		RunAction: func(_ domain.Item, action string, _ map[string][]string, pagePath string, _ string, done func(string)) {
			runs++
			gotAction, gotPath = action, pagePath
			status = "doing"
			done("")
		},
		AddComment: func(domain.Item, string, []core.File, func(string)) {},
	}
	loadDetail := func(item domain.Item, done func(domain.ItemDetail, string)) {
		links := map[string]string{"edit": "index.php?m=todo&f=edit&todoID=" + item.ID, "finish": "index.php?m=todo&f=finish&todoID=" + item.ID}
		if status == "wait" {
			links["start"] = "index.php?m=todo&f=start&todoID=" + item.ID
		}
		done(domain.ItemDetail{Main: "周五下班前整理完", ActionLinks: links}, "")
	}
	app := startMyDashboard(t, views.Load, loadDetail, views)
	status = "wait"
	app.Press("id:my-tab-todo")
	app.Settle()
	app.Press("id:my-dashboard-table >> text:整理周报")
	app.Settle()
	app.Find("id:item-detail")
	if got := app.Find("id:detail-main").Text; got != "周五下班前整理完" {
		t.Fatalf("detail main = %q", got)
	}
	if app.Exists("id:my-item-detail") {
		t.Fatal("a todo opened from the my page showed the read-only detail")
	}
	for _, id := range []string{"start", "finish", "assignTo", "edit"} {
		app.Find("id:item-action-" + id)
	}
	app.Find("id:add-item-comment")
	for _, id := range []string{"activate", "close"} {
		if app.Exists("id:item-action-" + id) {
			t.Fatalf("an unfinished todo offers %q", id)
		}
	}

	app.Press("id:item-action-start")
	app.Settle()
	app.Find("id:item-action-confirm >> text:将直接在禅道把这条待办标为「进行中」。")
	if formLoads != 0 || app.Exists("id:item-action-form") {
		t.Fatalf("start loaded a form %d times: that request executes the action", formLoads)
	}
	// 取消不执行。
	app.Press("id:cancel-item-action")
	app.Settle()
	if runs != 0 {
		t.Fatal("cancel ran the action")
	}
	app.Press("id:item-action-start")
	app.Settle()
	app.Press("id:confirm-item-action")
	app.Settle()
	if runs != 1 || gotAction != "start" || gotPath != "index.php?m=todo&f=start&todoID=5" {
		t.Fatalf("runs = %d, action %q, path %q", runs, gotAction, gotPath)
	}
	if formLoads != 0 {
		t.Fatalf("start loaded a form %d times after confirming", formLoads)
	}
	app.WaitForGone("id:item-action-confirm", time.Second)
	if loads != 2 {
		t.Fatalf("list loads = %d, want 2 (initial + after the action)", loads)
	}
	// 重读后是进行中：开始没有了，指派、完成、编辑还在。
	if app.Exists("id:item-action-start") {
		t.Fatal("start is still offered after the todo began")
	}
	app.Find("id:item-action-finish")
	app.Find("id:item-action-assignTo")

	// 指派是表单：按状态给的（页面上没有指派的链接），地址由通道拼。
	app.Press("id:item-action-assignTo")
	app.Settle()
	if formLoads != 1 || gotPath != "" {
		t.Fatalf("assign form loads = %d, page path %q", formLoads, gotPath)
	}
	app.Press("id:confirm-item-action")
	app.Settle()
	if gotAction != "assignTo" || gotPath != "" {
		t.Fatalf("assign ran with action %q, path %q", gotAction, gotPath)
	}
}

// 「我的」页上的「新建」：配了新建的三个回调时，能新建的那几类页签上有按钮；
// 禅道待办建成功后列表重读，刚建的那条出现在列表里。测试单、项目页签上没有。
func TestMyDashboardCreatesTodoAndRereadsList(t *testing.T) {
	todo := domain.Item{ID: "5", Type: domain.ItemTodo, Title: "整理周报", Project: "禅道待办", Status: "wait"}
	var loads, creates int
	var createdKind domain.ItemType
	createdScope := "unset"
	views := myListViews{
		Load: func(view domain.MyListView, done func([]domain.Item, string)) {
			if view.Source != domain.MyListTodo {
				done(nil, "")
				return
			}
			loads++
			items := []domain.Item{todo}
			if creates > 0 {
				items = append([]domain.Item{{ID: "9", Type: domain.ItemTodo, Title: "预约会议室", Project: "禅道待办", Status: "wait"}}, items...)
			}
			done(items, "")
		},
		OnLoadCreateScopes: func(kind domain.ItemType, done func([]domain.CreateScope, string)) {
			t.Errorf("scopes were requested for %s: todos have no scope", kind)
			done(nil, "")
		},
		OnLoadCreateForm: func(kind domain.ItemType, _ string, _ domain.CreateContext, done func(domain.ActionForm, string)) {
			if kind != domain.ItemTodo {
				done(createTaskForm("3"), "")
				return
			}
			done(createTodoForm(), "")
		},
		OnCreateItem: func(kind domain.ItemType, scopeID string, _ domain.CreateContext, fields map[string][]string, _ []core.File, _ string, done func(domain.Item, string)) {
			creates++
			createdKind, createdScope = kind, scopeID
			done(domain.Item{ID: "9", Type: kind, Title: fields["name"][0], Status: "wait"}, "")
		},
	}
	// 没配新建的回调：没有「新建」。
	plain := myListViews{Load: views.Load}
	app := startMyDashboard(t, plain.Load, nil, plain)
	app.Press("id:my-tab-todo")
	app.Settle()
	if app.Exists("id:my-create") {
		t.Fatal("「新建」出现了，但没有配新建的回调")
	}

	app = startMyDashboard(t, views.Load, nil, views)
	app.Press("id:my-tab-todo")
	app.Settle()
	app.Find("id:my-create >> text:新建禅道待办")
	app.Press("id:my-tab-testtask")
	app.Settle()
	if app.Exists("id:my-create") {
		t.Fatal("test tasks cannot be created here")
	}
	app.Press("id:my-tab-projects")
	app.Settle()
	if app.Exists("id:my-create") {
		t.Fatal("the projects tab offers creating")
	}
	app.Press("id:my-tab-testcase")
	app.Settle()
	app.Find("id:my-create >> text:新建用例")
	app.Press("id:my-tab-todo")
	app.Settle()
	loads = 0

	app.Press("id:my-create")
	app.Settle()
	app.Find("id:item-create")
	app.Find("id:create-scope-none")
	if app.Exists("id:create-scope") {
		t.Fatal("creating a todo from the my page asks for a scope")
	}
	app.Press("id:next-item-create")
	app.WaitFor("id:item-action-form", time.Second)
	app.Find("id:item-action-form >> text:新建禅道待办")
	app.Type("id:action-field-name", "预约会议室")
	app.Press("id:action-field-switchDate-0")
	app.Settle()
	app.Press("id:confirm-item-action")
	app.WaitForGone("id:item-action-form", time.Second)
	if creates != 1 || createdKind != domain.ItemTodo || createdScope != "" {
		t.Fatalf("creates = %d, kind %s, scope %q", creates, createdKind, createdScope)
	}
	// 建成功后列表重读，新待办排在最前。
	if loads != 1 {
		t.Fatalf("list loads after creating = %d, want 1", loads)
	}
	app.Find("id:my-dashboard-table >> text:预约会议室")
	app.Find("id:my-dashboard-toasts >> text:已新建禅道待办")
}
