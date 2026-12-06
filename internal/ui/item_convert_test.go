package ui

import (
	"slices"
	"testing"
	"time"

	"chandao/zentaotray/internal/domain"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// 转化入口跟着事项的状态与详情里的归属走：Bug 转需求只对激活的 Bug，转用例不看
// 状态，读不到所属产品时不给转需求、转用例与复制；需求建任务只对激活的需求；任务
// 只有复制。禅道待办、用例、测试单没有转化的入口。
func TestItemConvertEntriesFollowStatusAndScope(t *testing.T) {
	product := domain.DetailScope{Product: "4", ProductLabel: "调度全链路测试", Branch: "0"}
	execution := domain.DetailScope{Execution: "3", ExecutionLabel: "企业网站第一期"}
	for _, tc := range []struct {
		name  string
		item  domain.Item
		scope domain.DetailScope
		want  []string
		ctx   []domain.CreateContext
	}{
		{"Bug 激活", domain.Item{ID: "312132", Type: domain.ItemBug, Status: "active"}, product,
			[]string{"toStory", "toTask", "toCase", "copy"},
			[]domain.CreateContext{{FromBug: "312132", Branch: "0"}, {FromBug: "312132"}, {FromBug: "312132", Branch: "0"}, {CopyOf: "312132", Branch: "0"}}},
		{"Bug 已解决不能转需求，仍能转用例", domain.Item{ID: "312132", Type: domain.ItemBug, Status: "resolved"}, product,
			[]string{"toTask", "toCase", "copy"},
			[]domain.CreateContext{{FromBug: "312132"}, {FromBug: "312132", Branch: "0"}, {CopyOf: "312132", Branch: "0"}}},
		{"Bug 读不到所属产品", domain.Item{ID: "312132", Type: domain.ItemBug, Status: "active"}, domain.DetailScope{},
			[]string{"toTask"}, nil},
		{"需求 激活", domain.Item{ID: "9", Type: domain.ItemStory, Status: "active"}, product,
			[]string{"createTask", "copy"}, []domain.CreateContext{{FromStory: "9"}, {CopyOf: "9"}}},
		{"需求 评审中不能建任务", domain.Item{ID: "9", Type: domain.ItemStory, Status: "reviewing"}, product,
			[]string{"copy"}, nil},
		{"任务", domain.Item{ID: "28", Type: domain.ItemTask, Status: "doing"}, execution,
			[]string{"copy"}, []domain.CreateContext{{CopyOf: "28"}}},
		{"任务 读不到所属执行", domain.Item{ID: "28", Type: domain.ItemTask, Status: "doing"}, domain.DetailScope{}, nil, nil},
		{"禅道待办", domain.Item{ID: "5", Type: domain.ItemTodo, Status: "wait"}, domain.DetailScope{}, nil, nil},
		{"用例", domain.Item{ID: "5", Type: domain.ItemTestCase, Status: "normal"}, product, nil, nil},
		{"测试单", domain.Item{ID: "2", Type: domain.ItemTestTask, Status: "wait"}, domain.DetailScope{}, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entries := itemConvertEntries(tc.item, domain.ItemDetail{Scope: tc.scope})
			var ids []string
			for _, entry := range entries {
				ids = append(ids, entry.id)
			}
			if !slices.Equal(ids, tc.want) {
				t.Fatalf("entries = %v, want %v", ids, tc.want)
			}
			for index, want := range tc.ctx {
				if entries[index].ctx != want {
					t.Errorf("%s context = %#v, want %#v", entries[index].id, entries[index].ctx, want)
				}
			}
		})
	}
	// 已知范围的入口带着范围：复制建在原产品下，Bug 转需求、转用例建在原产品下；
	// 转任务要用户选执行。
	bug := domain.Item{ID: "312132", Type: domain.ItemBug, Status: "active"}
	entries := itemConvertEntries(bug, domain.ItemDetail{Scope: product})
	if len(entries) != 4 || entries[0].scope != "4" || entries[0].scopeLabel != "调度全链路测试" ||
		entries[0].kind != domain.ItemStory || entries[1].scope != "" || entries[1].kind != domain.ItemTask ||
		entries[2].id != "toCase" || entries[2].scope != "4" || entries[2].scopeLabel != "调度全链路测试" || entries[2].kind != domain.ItemTestCase ||
		entries[3].scope != "4" || entries[3].kind != domain.ItemBug {
		t.Fatalf("entries = %#v", entries)
	}
}

// Bug 转需求：范围（原产品）已经知道，不选范围直接进表单，标题、提示写明是从
// Bug 转过来、保存后禅道会关闭它；来路与范围原样交给运行时。
func TestConvertBugToStoryOpensFormDirectly(t *testing.T) {
	fixtures, app := newCreateFixtures(t, WorkbenchData{Connected: true, Items: []domain.Item{
		{ID: "312132", Type: domain.ItemBug, Title: "登录报错", Project: "示例项目", Status: "active"},
	}})
	fixtures.detailFor = func(item domain.Item) domain.ItemDetail {
		return domain.ItemDetail{Main: "正文", Title: item.Title, Status: item.Status,
			Scope: domain.DetailScope{Product: "4", ProductLabel: "调度全链路测试", Branch: "0"}}
	}
	app.Press("id:item-list >> text:登录报错")
	app.Settle()
	app.Find("id:item-convert-toStory")
	app.Find("id:item-convert-toTask")
	app.Find("id:item-convert-toCase")
	app.Find("id:item-convert-copy")

	app.Press("id:item-convert-toStory")
	app.WaitFor("id:item-action-form", time.Second)
	if app.Exists("id:item-create") {
		t.Fatal("转需求还要选范围：产品是定的")
	}
	app.Find("id:item-action-form >> text:转需求")
	app.Find("id:item-action-form >> text:建在：调度全链路测试")
	app.Find("id:item-action-form >> text:标题、需求描述从这条 Bug 带过来。保存后禅道会自动关闭这条 Bug，关闭原因是「转为需求」。")
	if app.Exists("id:back-item-action") {
		t.Fatal("范围是定的，不该有「上一步」")
	}
	want := domain.CreateContext{FromBug: "312132", Branch: "0"}
	if fixtures.loadedForm != "story@4" || fixtures.loadedCtx != want {
		t.Fatalf("form %q loaded with context %#v", fixtures.loadedForm, fixtures.loadedCtx)
	}

	app.Type("id:action-field-title", "登录报错背后的需求")
	app.Press("id:action-field-reviewer--0")
	app.Settle()
	app.Press("id:confirm-item-action")
	app.WaitForGone("id:item-action-form", time.Second)
	if fixtures.createCalls != 1 || fixtures.createdKind != domain.ItemStory || fixtures.createdScope != "4" || fixtures.createdCtx != want {
		t.Fatalf("create calls = %d, kind %s, scope %q, context %#v", fixtures.createCalls, fixtures.createdKind, fixtures.createdScope, fixtures.createdCtx)
	}
	app.Find("id:workbench-toasts >> text:已转需求")
}

// Bug 转任务：执行要用户选。对话框里对象已定（没有类型可选），说明写着从哪条
// Bug 来；表单里的「上一步」回到选执行。来路、范围原样交给运行时。
func TestConvertBugToTaskPicksExecutionFirst(t *testing.T) {
	fixtures, app := newCreateFixtures(t, WorkbenchData{Connected: true, Items: []domain.Item{
		{ID: "312132", Type: domain.ItemBug, Title: "登录报错", Project: "示例项目", Status: "active"},
	}})
	fixtures.detailFor = func(item domain.Item) domain.ItemDetail {
		return domain.ItemDetail{Main: "正文", Title: item.Title, Status: item.Status,
			Scope: domain.DetailScope{Product: "4", ProductLabel: "调度全链路测试"}}
	}
	app.Press("id:item-list >> text:登录报错")
	app.Settle()
	app.Press("id:item-convert-toTask")
	app.WaitFor("id:create-scope", time.Second)
	if app.Exists("id:create-kind-task") {
		t.Fatal("转任务的对象是定的，不该再选类型")
	}
	if len(app.Query("id:item-create >> text:转任务")) == 0 {
		t.Fatal("转任务的对话框标题不对")
	}
	app.Find("id:item-create >> text:从 Bug #312132 转任务：任务建在所选的执行下，保存后这条 Bug 记下转到的任务。")

	app.Press("id:next-item-create")
	app.WaitFor("id:item-action-form", time.Second)
	app.Find("id:item-action-form >> text:转任务")
	app.Find("id:item-action-form >> text:建在：企业管理系统/企业网站第一期")
	app.Find("id:item-action-form >> text:任务名称、指派给从这条 Bug 带过来。保存后这条 Bug 记下转到的任务。")
	if fixtures.loadedForm != "task@3" || fixtures.loadedCtx != (domain.CreateContext{FromBug: "312132"}) {
		t.Fatalf("form %q loaded with context %#v", fixtures.loadedForm, fixtures.loadedCtx)
	}

	// 「上一步」退回去换执行，再进来。
	app.Press("id:back-item-action")
	app.WaitFor("id:item-create", time.Second)
	app.WaitForGone("id:item-action-form", time.Second)
	app.Press("id:next-item-create")
	app.WaitFor("id:item-action-form", time.Second)
	app.Type("id:action-field-name", "修登录报错")
	app.Press("id:confirm-item-action")
	app.WaitForGone("id:item-action-form", time.Second)
	if fixtures.createCalls != 1 || fixtures.createdKind != domain.ItemTask || fixtures.createdScope != "3" ||
		fixtures.createdCtx != (domain.CreateContext{FromBug: "312132"}) {
		t.Fatalf("create calls = %d, kind %s, scope %q, context %#v", fixtures.createCalls, fixtures.createdKind, fixtures.createdScope, fixtures.createdCtx)
	}
	app.Find("id:workbench-toasts >> text:已转任务")
}

// 复制任务：建在原执行下，不选范围；填表期间原任务的状态变了就不提交，提示
// 里说明是哪条事项变了。
func TestConvertCopyTaskChecksTheSourceBeforeSubmitting(t *testing.T) {
	items := []domain.Item{{ID: "28", Type: domain.ItemTask, Title: "旧任务", Project: "示例项目", Status: "doing"}}
	var state *core.Signal[WorkbenchData]
	props := WorkbenchProps{DataFunc: func() WorkbenchData { return state.Get() }}
	fixtures := &createFixtures{
		scopes: map[domain.ItemType][]domain.CreateScope{domain.ItemTask: {{ID: "3", Label: "企业网站第一期"}}},
		formFor: func(kind domain.ItemType, scopeID string) domain.ActionForm {
			return createTaskForm(scopeID)
		},
	}
	fixtures.detailFor = func(item domain.Item) domain.ItemDetail {
		return domain.ItemDetail{Main: "正文", Title: item.Title, Status: item.Status,
			Scope: domain.DetailScope{Execution: "3", ExecutionLabel: "企业网站第一期"}}
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		fixtures.selectedKey = core.NewSignal(cx, "")
		fixtures.focused = core.NewSignal(cx, domain.Item{})
		state = core.NewSignalFunc(cx, WorkbenchData{Connected: true, Items: items}, nil)
		fixtures.mount(&props)
		return Workbench(cx, props)
	}, workbenchTestOptions()...)

	app.Press("id:item-list >> text:旧任务")
	app.Settle()
	if app.Exists("id:item-convert-toStory") || app.Exists("id:item-convert-toTask") {
		t.Fatal("任务只能复制")
	}
	app.Press("id:item-convert-copy")
	app.WaitFor("id:item-action-form", time.Second)
	app.Find("id:item-action-form >> text:复制任务")
	app.Find("id:item-action-form >> text:建在：企业网站第一期")
	if app.Exists("id:item-create") || app.Exists("id:back-item-action") {
		t.Fatal("复制建在原执行下，不选范围，也没有上一步")
	}
	if fixtures.loadedCtx != (domain.CreateContext{CopyOf: "28"}) || fixtures.loadedForm != "task@3" {
		t.Fatalf("form %q loaded with context %#v", fixtures.loadedForm, fixtures.loadedCtx)
	}

	// 填表期间任务被别人完成了：不提交。
	finished := []domain.Item{{ID: "28", Type: domain.ItemTask, Title: "旧任务", Project: "示例项目", Status: "done"}}
	app.Post(func() { state.Set(WorkbenchData{Connected: true, Items: finished}) })
	app.Settle()
	app.Type("id:action-field-name", "旧任务（副本）")
	app.Press("id:confirm-item-action")
	app.Settle()
	app.Find("id:item-action-form-submit-error >> text:任务 #28 的状态已变化，请刷新后从它的详情里重新选择转化。")
	if fixtures.createCalls != 0 {
		t.Fatalf("submitted %d times although the source changed", fixtures.createCalls)
	}

	// 状态没变时照常提交。
	app.Post(func() { state.Set(WorkbenchData{Connected: true, Items: items}) })
	app.Settle()
	app.Press("id:confirm-item-action")
	app.WaitForGone("id:item-action-form", time.Second)
	if fixtures.createCalls != 1 || fixtures.createdCtx != (domain.CreateContext{CopyOf: "28"}) || fixtures.createdScope != "3" {
		t.Fatalf("create calls = %d, context %#v, scope %q", fixtures.createCalls, fixtures.createdCtx, fixtures.createdScope)
	}
	app.Find("id:workbench-toasts >> text:已复制任务")
}

// 没改动的富文本不重发：预填的描述（复制、转需求带过来的）由禅道通道按页面里
// 的 HTML 原样提交，排版与图片才留得住；改过了才把文字发过去。
func TestCreateLeavesUntouchedRichTextToThePage(t *testing.T) {
	fixtures, app := newCreateFixtures(t, WorkbenchData{Connected: true, Items: testItems()})
	fixtures.formFor = func(kind domain.ItemType, scopeID string) domain.ActionForm {
		form := createTaskForm(scopeID)
		for index := range form.Fields {
			if form.Fields[index].Name == "desc" {
				form.Fields[index].Value = "第一段\n\n第二段"
			}
		}
		return form
	}
	app.Press("id:open-item-create")
	app.Settle()
	app.WaitFor("id:create-scope", time.Second)
	app.Press("id:next-item-create")
	app.WaitFor("id:item-action-form", time.Second)
	app.Type("id:action-field-name", "复制出来的任务")
	app.Press("id:confirm-item-action")
	app.WaitForGone("id:item-action-form", time.Second)
	if _, sent := fixtures.createdField["desc"]; sent || fixtures.createCalls != 1 {
		t.Fatalf("untouched rich text was resent: %#v (calls %d)", fixtures.createdField["desc"], fixtures.createCalls)
	}

	// 改了描述才发：发的是界面里的文字，由禅道通道转成 HTML。
	app.Press("id:open-item-create")
	app.Settle()
	app.WaitFor("id:create-scope", time.Second)
	app.Press("id:next-item-create")
	app.WaitFor("id:item-action-form", time.Second)
	app.Type("id:action-field-name", "改过描述的任务")
	// 先清空再输入：Type 是接着现有内容往后打字的。
	app.Clear("id:action-field-desc")
	app.Type("id:action-field-desc", "重新写的描述")
	app.Press("id:confirm-item-action")
	app.WaitForGone("id:item-action-form", time.Second)
	if values := fixtures.createdField["desc"]; len(values) != 1 || values[0] != "重新写的描述" {
		t.Fatalf("edited rich text = %#v", values)
	}
}

// 撤销评审是请求即执行的链接操作：点了先确认，确认后把详情页给的链接原样交给
// 运行时；绝不去读「表单」——那个地址一被请求就执行了。评审中与变更中的说明
// 不同（禅道 22.7：评审中撤回回到草稿，变更中撤回回退到变更前）。
func TestRecallStoryConfirmsThenRunsTheLink(t *testing.T) {
	for _, tc := range []struct {
		name, status, text string
	}{
		{"评审中", "reviewing", "将直接在禅道撤销这条需求的评审：需求回到「草稿」，可以改完再提交评审。"},
		{"变更中", "changing", "将直接在禅道撤销这条需求的变更：内容回退到变更前的版本，状态回到「激活」。"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var gotAction, gotPath string
			formLoads, runs := 0, 0
			props := WorkbenchProps{Data: WorkbenchData{Connected: true, Items: []domain.Item{
				{ID: "2340", Type: domain.ItemStory, Title: "登录流程改版", Project: "示例产品", Status: tc.status},
			}}}
			props.OnLoadItemDetail = func(_ domain.Item, done func(domain.ItemDetail, string)) {
				done(domain.ItemDetail{Main: "正文", ActionLinks: map[string]string{
					"recall": "story-recall-2340-view-no-story.html",
				}}, "")
			}
			props.OnLoadItemActionForm = func(_ domain.Item, _ string, _ string, done func(domain.ActionForm, string)) {
				formLoads++
				done(domain.ActionForm{Action: "recall"}, "")
			}
			props.OnRunItemAction = func(_ domain.Item, action string, _ map[string][]string, pagePath string, _ string, done func(string)) {
				runs++
				gotAction, gotPath = action, pagePath
				done("")
			}
			app := startWorkbench(t, props)

			app.Press("id:item-list >> text:登录流程改版")
			app.Settle()
			// 变更中的需求禅道叫「撤销变更」，评审中的叫「撤销评审」。
			label := "撤销评审"
			if tc.status == "changing" {
				label = "撤销变更"
			}
			app.Find("id:item-action-recall >> text:" + label)
			app.Press("id:item-action-recall")
			app.Settle()
			app.Find("id:item-action-confirm >> text:" + tc.text)
			if formLoads != 0 || app.Exists("id:item-action-form") {
				t.Fatalf("recall loaded a form %d times: that request executes the action", formLoads)
			}

			// 取消不执行。
			app.Press("id:cancel-item-action")
			app.Settle()
			if runs != 0 {
				t.Fatal("cancel ran the action")
			}
			app.Press("id:item-action-recall")
			app.Settle()
			app.Press("id:confirm-item-action")
			app.Settle()
			if runs != 1 || gotAction != "recall" || gotPath != "story-recall-2340-view-no-story.html" {
				t.Fatalf("runs = %d, action %q, path %q", runs, gotAction, gotPath)
			}
			if formLoads != 0 {
				t.Fatalf("recall loaded a form %d times after confirming", formLoads)
			}
		})
	}
}

// 确认研发需求变动同样是请求即执行的链接操作，链接来自任务详情。
func TestConfirmStoryChangeConfirmsThenRunsTheLink(t *testing.T) {
	var gotAction, gotPath string
	props := WorkbenchProps{Data: WorkbenchData{Connected: true, Items: []domain.Item{
		{ID: "28", Type: domain.ItemTask, Title: "需求变了的任务", Project: "示例项目", Status: "doing"},
	}}}
	props.OnLoadItemDetail = func(_ domain.Item, done func(domain.ItemDetail, string)) {
		done(domain.ItemDetail{Main: "正文", ActionLinks: map[string]string{
			"confirmStoryChange": "index.php?m=task&f=confirmStoryChange&taskID=28",
		}}, "")
	}
	props.OnLoadItemActionForm = func(_ domain.Item, _ string, _ string, done func(domain.ActionForm, string)) {
		t.Error("confirmStoryChange must never be fetched as a form")
		done(domain.ActionForm{}, "")
	}
	props.OnRunItemAction = func(_ domain.Item, action string, _ map[string][]string, pagePath string, _ string, done func(string)) {
		gotAction, gotPath = action, pagePath
		done("")
	}
	app := startWorkbench(t, props)

	app.Press("id:item-list >> text:需求变了的任务")
	app.Settle()
	app.Press("id:item-action-confirmStoryChange")
	app.Settle()
	app.Find("id:item-action-confirm >> text:将直接在禅道确认研发需求的变动：任务记下需求的最新版本，「需求已变更」的提示随之消失。")
	app.Press("id:confirm-item-action")
	app.Settle()
	if gotAction != "confirmStoryChange" || gotPath != "index.php?m=task&f=confirmStoryChange&taskID=28" {
		t.Fatalf("action %q, path %q", gotAction, gotPath)
	}
	app.WaitForGone("id:item-action-confirm", time.Second)
}
