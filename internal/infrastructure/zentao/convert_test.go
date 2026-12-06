package zentao

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"chandao/zentaotray/internal/application"
	"chandao/zentaotray/internal/domain"
)

// 来路要与要建的对象对得上：任务可以从 Bug、需求来或复制任务，需求可以从
// Bug 来或复制需求，Bug 只能复制；一次只能带一条来路。
func TestCreateContextValidFor(t *testing.T) {
	for _, tc := range []struct {
		kind domain.ItemType
		ctx  domain.CreateContext
		ok   bool
	}{
		{domain.ItemTask, domain.CreateContext{}, true},
		{domain.ItemTask, domain.CreateContext{FromBug: "312132"}, true},
		{domain.ItemTask, domain.CreateContext{FromStory: "9"}, true},
		{domain.ItemTask, domain.CreateContext{CopyOf: "28"}, true},
		{domain.ItemStory, domain.CreateContext{FromBug: "312132", Branch: "2"}, true},
		{domain.ItemStory, domain.CreateContext{CopyOf: "9"}, true},
		{domain.ItemBug, domain.CreateContext{CopyOf: "312132"}, true},
		{domain.ItemStory, domain.CreateContext{FromStory: "9"}, false},
		{domain.ItemBug, domain.CreateContext{FromBug: "312132"}, false},
		{domain.ItemBug, domain.CreateContext{FromStory: "9"}, false},
		{domain.ItemTask, domain.CreateContext{FromBug: "312132", FromStory: "9"}, false},
		{domain.ItemTask, domain.CreateContext{FromBug: "312132", CopyOf: "28"}, false},
		{domain.ItemTask, domain.CreateContext{FromStory: "9", CopyOf: "28"}, false},
		{"case", domain.CreateContext{}, false},
	} {
		if got := tc.ctx.ValidFor(tc.kind); got != tc.ok {
			t.Errorf("CreateContext%+v.ValidFor(%s) = %v, want %v", tc.ctx, tc.kind, got, tc.ok)
		}
	}
	if !(domain.CreateContext{}).IsZero() || !(domain.CreateContext{Branch: "2"}).IsZero() {
		t.Fatal("IsZero 只看来路事项，不看分支")
	}
	kind, id, ok := (domain.CreateContext{CopyOf: "28"}).Source(domain.ItemTask)
	if !ok || kind != domain.ItemTask || id != "28" {
		t.Fatalf("copy source = %s %q %v", kind, id, ok)
	}
	if _, _, ok := (domain.CreateContext{}).Source(domain.ItemTask); ok {
		t.Fatal("普通新建没有来路")
	}
}

// 带来路时参数按新建方法的形参顺序给全（22.7 实机抓下来的地址）：任务的 Bug
// 编号排第 7 个，需求的排第 6 个，前面一个都不能省。
func TestCreatePathsWithContext(t *testing.T) {
	for _, tc := range []struct {
		edition string
		kind    domain.ItemType
		scope   string
		ctx     domain.CreateContext
		want    string
	}{
		{EditionStandard, domain.ItemTask, "3", domain.CreateContext{FromStory: "9"},
			"index.php?m=task&f=create&executionID=3&storyID=9&moduleID=0&taskID=0&todoID=0&cardPosition=&bugID=0"},
		{EditionStandard, domain.ItemTask, "3", domain.CreateContext{FromBug: "312132"},
			"index.php?m=task&f=create&executionID=3&storyID=0&moduleID=0&taskID=0&todoID=0&cardPosition=&bugID=312132"},
		{EditionStandard, domain.ItemTask, "3", domain.CreateContext{CopyOf: "28"},
			"index.php?m=task&f=create&executionID=3&storyID=0&moduleID=0&taskID=28&todoID=0&cardPosition=&bugID=0"},
		{EditionStandard, domain.ItemStory, "4", domain.CreateContext{FromBug: "312132"},
			"index.php?m=story&f=create&productID=4&branch=0&moduleID=0&storyID=0&objectID=0&bugID=312132&planID=0&todoID=0&extra=&storyType=story"},
		{EditionStandard, domain.ItemStory, "4", domain.CreateContext{FromBug: "312132", Branch: "2"},
			"index.php?m=story&f=create&productID=4&branch=2&moduleID=0&storyID=0&objectID=0&bugID=312132&planID=0&todoID=0&extra=&storyType=story"},
		{EditionStandard, domain.ItemStory, "4", domain.CreateContext{CopyOf: "9"},
			"index.php?m=story&f=create&productID=4&branch=0&moduleID=0&storyID=9&objectID=0&bugID=0&planID=0&todoID=0&extra=&storyType=story"},
		{EditionStandard, domain.ItemBug, "4", domain.CreateContext{CopyOf: "312132"},
			"index.php?m=bug&f=create&productID=4&branch=0&extras=bugID%3D312132%2CprojectID%3D0%2CexecutionID%3D0%2CallBuilds%3Don"},
		// 企业版按禅道 createLink 的规则拼（未在企业版实例上实测）。
		{EditionEnterprise, domain.ItemTask, "3", domain.CreateContext{FromBug: "5"},
			"task-create-3-0-0-0-0--5.html"},
		{EditionEnterprise, domain.ItemStory, "4", domain.CreateContext{CopyOf: "9"},
			"story-create-4-0-0-9-0-0-0-0--story.html"},
	} {
		got, err := createPagePath(tc.edition, tc.kind, tc.scope, tc.ctx)
		if err != nil || got != tc.want {
			t.Errorf("createPagePath(%s, %s, %s, %+v) = %q, %v; want %q", tc.edition, tc.kind, tc.scope, tc.ctx, got, err, tc.want)
		}
	}
	for _, bad := range []struct {
		kind domain.ItemType
		ctx  domain.CreateContext
	}{
		{domain.ItemStory, domain.CreateContext{FromStory: "9"}},
		{domain.ItemBug, domain.CreateContext{FromBug: "312132"}},
		{domain.ItemTask, domain.CreateContext{FromBug: "312132", CopyOf: "28"}},
	} {
		if _, err := createPagePath(EditionStandard, bad.kind, "3", bad.ctx); !errors.Is(err, ErrCreateScope) {
			t.Errorf("createPagePath(%s, %+v) = %v, want ErrCreateScope", bad.kind, bad.ctx, err)
		}
	}
	// 不是正整数的来路编号按 0（不带）处理，不把乱值拼进地址。
	got, err := createPagePath(EditionStandard, domain.ItemTask, "3", domain.CreateContext{FromBug: "312132 OR 1=1"})
	if err != nil || !strings.HasSuffix(got, "&cardPosition=&bugID=0") {
		t.Errorf("createPagePath with an invalid source id = %q, %v", got, err)
	}
}

// 读带来路的新建页、提交新建表单，请求的都是带全参数的那个地址；提交时带 JSON
// 视图类型。
func TestCreateWithContextUsesTheContextPage(t *testing.T) {
	_, service, requests := newCreateServer(t, func(w http.ResponseWriter, _ *http.Request) {
		jsonResponse(w, `{"result":"success","id":"13"}`)
	})
	ctx := context.Background()
	createCtx := domain.CreateContext{FromBug: "312132"}
	if _, err := service.FetchCreateForm(ctx, domain.ItemStory, "4", createCtx); err != nil {
		t.Fatalf("FetchCreateForm: %v", err)
	}
	id, err := service.CreateItem(ctx, domain.ItemStory, "4", createCtx,
		map[string][]string{"title": {"从 Bug 转来的需求"}, "reviewer[]": {"productManager"}}, nil, "")
	if err != nil || id != "13" {
		t.Fatalf("CreateItem = %q, %v", id, err)
	}
	page := "GET /biz/index.php?m=story&f=create&productID=4&branch=0&moduleID=0&storyID=0&objectID=0&bugID=312132&planID=0&todoID=0&extra=&storyType=story"
	want := []string{page, page,
		"POST /biz/index.php?m=story&f=create&productID=4&branch=0&moduleID=0&storyID=0&objectID=0&bugID=312132&planID=0&todoID=0&extra=&storyType=story&t=json"}
	if !reflect.DeepEqual(*requests, want) {
		t.Fatalf("requests = %#v, want %#v", *requests, want)
	}
}

// 表单 action 自己带着来路参数时（22.7 的新建页就是这样）按浏览器的做法提交
// 到表单 action；action 不带时提交回带全参数的新建页地址。
func TestCreateSubmitTargetFollowsTheContext(t *testing.T) {
	for _, tc := range []struct {
		formPath, pagePath string
		kind               domain.ItemType
		ctx                domain.CreateContext
		want               string
	}{
		{"index.php?m=story&f=create&productID=4&branch=0&moduleID=0&storyID=0&objectID=0&bugID=312132", "page", domain.ItemStory,
			domain.CreateContext{FromBug: "312132"},
			"index.php?m=story&f=create&productID=4&branch=0&moduleID=0&storyID=0&objectID=0&bugID=312132"},
		{"index.php?m=story&f=create&productID=4", "index.php?m=story&f=create&productID=4&branch=0&moduleID=0&storyID=0&objectID=0&bugID=312132", domain.ItemStory,
			domain.CreateContext{FromBug: "312132"},
			"index.php?m=story&f=create&productID=4&branch=0&moduleID=0&storyID=0&objectID=0&bugID=312132"},
		{"index.php?m=story&f=create&productID=4&branch=0&moduleID=0&storyID=9", "page", domain.ItemStory,
			domain.CreateContext{CopyOf: "9"}, "index.php?m=story&f=create&productID=4&branch=0&moduleID=0&storyID=9"},
		{"story-create-4-0-0-9-0-0-0-0--story.html", "page", domain.ItemStory,
			domain.CreateContext{CopyOf: "9"}, "story-create-4-0-0-9-0-0-0-0--story.html"},
		// 复制任务的 action 带着原任务关联的需求（storyID=9），只要被复制的编号（第 4 个）在就行。
		{"index.php?m=task&f=create&executionID=3&storyID=9&moduleID=0&taskID=28&todoID=0&cardPosition=&bugID=0", "page", domain.ItemTask,
			domain.CreateContext{CopyOf: "28"}, "index.php?m=task&f=create&executionID=3&storyID=9&moduleID=0&taskID=28&todoID=0&cardPosition=&bugID=0"},
		// 从需求建任务：第 2 个参数是需求编号，action 上的故事编号不能冒充来路。
		{"index.php?m=task&f=create&executionID=3&storyID=0&moduleID=0&taskID=0&todoID=0&cardPosition=&bugID=0", "page", domain.ItemTask,
			domain.CreateContext{FromStory: "9"}, "page"},
		{"index.php?m=task&f=create&executionID=3&storyID=9&moduleID=0&taskID=0&todoID=0&cardPosition=&bugID=0", "page", domain.ItemTask,
			domain.CreateContext{FromStory: "9"}, "index.php?m=task&f=create&executionID=3&storyID=9&moduleID=0&taskID=0&todoID=0&cardPosition=&bugID=0"},
		{"index.php?m=bug&f=create&productID=4&branch=0&extras=bugID%3D312132%2CprojectID%3D0%2CexecutionID%3D0%2CallBuilds%3Don", "page", domain.ItemBug,
			domain.CreateContext{CopyOf: "312132"},
			"index.php?m=bug&f=create&productID=4&branch=0&extras=bugID%3D312132%2CprojectID%3D0%2CexecutionID%3D0%2CallBuilds%3Don"},
		{"bug-create-4-0-bugID=312132,projectID=0,executionID=0,allBuilds=on.html", "page", domain.ItemBug,
			domain.CreateContext{CopyOf: "312132"}, "bug-create-4-0-bugID=312132,projectID=0,executionID=0,allBuilds=on.html"},
		// Bug 编号对不上（action 指向别的 Bug）时不信 action。
		{"index.php?m=story&f=create&productID=4&branch=0&moduleID=0&storyID=0&objectID=0&bugID=2", "page", domain.ItemStory,
			domain.CreateContext{FromBug: "312132"}, "page"},
		// 普通新建照旧提交到表单 action。
		{"index.php?m=task&f=create&executionID=3", "page", domain.ItemTask, domain.CreateContext{},
			"index.php?m=task&f=create&executionID=3"},
	} {
		if got := createSubmitTarget(tc.formPath, tc.pagePath, tc.kind, tc.ctx); got != tc.want {
			t.Errorf("createSubmitTarget(%q, %q, %s, %+v) = %q, want %q", tc.formPath, tc.pagePath, tc.kind, tc.ctx, got, tc.want)
		}
	}
}

// 富文本编辑器的预填内容要进提交用的原始表单：禅道把内容放在 zen-editor 的
// initial-content 里，页面脚本提交时才写进表单控件。编辑页、复制页的描述就在
// 那里，不收的话只改别的字段提交会把描述清空（22.7 实机：复制出来的任务描述
// 是空的）。
func TestRawFormCarriesTheEditorContent(t *testing.T) {
	copyPage := strings.Replace(taskCreatePage22, `<zen-editor name="desc" placeholder="可以在编辑器直接贴图。"></zen-editor>`,
		`<zen-editor name="desc" placeholder="可以在编辑器直接贴图。" initial-content="&lt;p&gt;原任务的描述&lt;/p&gt;&lt;p&gt;第二段&lt;/p&gt;"></zen-editor>`, 1)
	var posted []url.Values
	mux := http.NewServeMux()
	mux.HandleFunc("/biz/index.php", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			if err := r.ParseForm(); err != nil {
				t.Errorf("ParseForm: %v", err)
			}
			posted = append(posted, r.PostForm)
			jsonResponse(w, `{"result":"success","id":"43"}`)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch r.URL.Query().Get("m") + "." + r.URL.Query().Get("f") {
		case "task.create":
			io.WriteString(w, copyPage)
		case "task.edit":
			io.WriteString(w, editPageWithEditors)
		default:
			t.Errorf("unexpected GET %s", r.URL.RequestURI())
			http.NotFound(w, r)
		}
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	service := NewService(client)
	ctx := context.Background()

	// 复制任务只改名称：描述按页面里预填的 HTML 原样提交。
	if _, err := service.CreateItem(ctx, domain.ItemTask, "3", domain.CreateContext{CopyOf: "28"}, map[string][]string{"name": {"副本"}}, nil, ""); err != nil {
		t.Fatalf("copy task: %v", err)
	}
	// 编辑页只改工时：描述也原样带着。
	if err := service.RunItemActionWithFields(ctx, domain.ItemTask, "28", "edit", map[string][]string{"estimate": {"3"}}, "", ""); err != nil {
		t.Fatalf("edit: %v", err)
	}
	want := []string{"<p>原任务的描述</p><p>第二段</p>", "<p>禅道助手实机回归自动创建，可忽略。</p>"}
	if len(posted) != 2 {
		t.Fatalf("posted %d forms", len(posted))
	}
	for index, wantDesc := range want {
		if got := posted[index].Get("desc"); got != wantDesc {
			t.Errorf("form %d desc = %q, want %q", index, got, wantDesc)
		}
	}
	if got := posted[1].Get("estimate"); got != "3" {
		t.Errorf("estimate = %q, want 3", got)
	}
	// 给界面看的字段里描述是 HTML 字段、按多行文字显示（提交时留给页面里的
	// 原文）。
	form, err := service.FetchCreateForm(ctx, domain.ItemTask, "3", domain.CreateContext{})
	if err != nil {
		t.Fatal(err)
	}
	shown := false
	for _, field := range form.Fields {
		if field.Name != "desc" {
			continue
		}
		shown = true
		if !field.HTML || !strings.Contains(field.Value, "原任务的描述") || !strings.Contains(field.Value, "第二段") {
			t.Errorf("desc shown to the UI = %+v", field)
		}
	}
	if !shown {
		t.Error("the desc field is missing from the form shown to the UI")
	}
}

// 新建页的表单 action 带着来路参数时，提交到表单 action（与浏览器相同）。
func TestCreateSubmitsToTheFormActionWhenItCarriesTheContext(t *testing.T) {
	var requests []string
	mux := http.NewServeMux()
	mux.HandleFunc("/biz/index.php", func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.RequestURI())
		if r.Method == http.MethodPost {
			jsonResponse(w, `{"result":"success","id":"13"}`)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, strings.Replace(storyCreatePage22, "f=create&amp;productID=4",
			"f=create&amp;productID=4&amp;branch=0&amp;moduleID=0&amp;storyID=0&amp;objectID=0&amp;bugID=312132", 1))
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	id, err := NewService(client).CreateItem(context.Background(), domain.ItemStory, "4", domain.CreateContext{FromBug: "312132"},
		map[string][]string{"title": {"从 Bug 转来的需求"}}, nil, "")
	if err != nil || id != "13" {
		t.Fatalf("CreateItem = %q, %v", id, err)
	}
	want := "POST /biz/index.php?m=story&f=create&productID=4&branch=0&moduleID=0&storyID=0&objectID=0&bugID=312132&t=json"
	if len(requests) != 2 || requests[1] != want {
		t.Fatalf("requests = %#v, want the second to be %s", requests, want)
	}
}

// directActionServer 模拟请求即执行的链接操作，照禅道 22.7 的写法：撤销评审要
// confirm=yes 才执行（confirm=no 只回确认脚本），确认研发需求变动没有 confirm、
// 请求即执行；只对 AJAX 请求回 JSON，普通 GET 回一个光秃秃的 success
// （control::send）。请求连同意标着 AJAX 头的标记一起记在 got 里。
func directActionServer(t *testing.T, reply func(w http.ResponseWriter, r *http.Request)) (*Service, *[]string) {
	t.Helper()
	var got []string
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		ajax := "plain"
		if r.Header.Get("X-Requested-With") == "XMLHttpRequest" {
			ajax = "ajax"
		}
		got = append(got, r.Method+" "+r.URL.RequestURI()+" "+ajax)
		if reply != nil {
			reply(w, r)
			return
		}
		done := r.URL.Query().Get("confirm") == "yes" || strings.Contains(r.URL.Path, "-yes-") ||
			strings.EqualFold(r.URL.Query().Get("f"), "confirmStoryChange") || strings.Contains(strings.ToLower(r.URL.Path), "-confirmstorychange-")
		if !done {
			if ajax == "ajax" {
				jsonResponse(w, `{"result":"fail","callback":"zui.Modal.confirm({message:'您确定要撤回评审吗？'}).then((res) => {if(res) $.get(link)})"}`)
			} else {
				io.WriteString(w, "<script>zui.Modal.confirm({message:'您确定要撤回评审吗？'})</script>")
			}
			return
		}
		if ajax == "ajax" {
			jsonResponse(w, `{"result":"success","message":"保存成功","load":true,"closeModal":true}`)
			return
		}
		io.WriteString(w, "success")
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	return NewService(client), &got
}

// 撤销评审：详情页的链接带着 confirm=no（禅道对它只回确认脚本），执行前换成
// confirm=yes，其余参数与顺序原样；没有链接时按 recall 的形参补全；伪静态
// 地址改第 4 段。按 AJAX 请求（禅道才回 JSON 的结果），整个过程只发这一个
// 请求，不去读什么表单。
func TestRunItemActionRecallConfirmsOnTheLink(t *testing.T) {
	service, got := directActionServer(t, nil)
	ctx := context.Background()
	for _, tc := range []struct{ link, want string }{
		{"index.php?m=story&f=recall&storyID=10&from=view&confirm=no&storyType=story",
			"GET /biz/index.php?m=story&f=recall&storyID=10&from=view&confirm=yes&storyType=story ajax"},
		{"", "GET /biz/index.php?m=story&f=recall&storyID=10&from=view&confirm=yes&storyType=story ajax"},
		{"index.php?m=requirement&f=recall&storyID=10&from=view&confirm=no&storyType=requirement",
			"GET /biz/index.php?m=requirement&f=recall&storyID=10&from=view&confirm=yes&storyType=requirement ajax"},
		{"story-recall-10-view-no-story.html", "GET /biz/story-recall-10-view-yes-story.html ajax"},
	} {
		*got = nil
		if err := service.RunItemActionWithFields(ctx, domain.ItemStory, "10", "recall", nil, tc.link, ""); err != nil {
			t.Fatalf("RunItemAction(recall, %q): %v", tc.link, err)
		}
		if len(*got) != 1 || (*got)[0] != tc.want {
			t.Fatalf("recall with link %q sent %#v, want [%s]", tc.link, *got, tc.want)
		}
	}
	// 确认研发需求变动不带 confirm：链接原样请求。
	*got = nil
	if err := service.RunItemActionWithFields(ctx, domain.ItemTask, "28", "confirmStoryChange", nil, "index.php?m=task&f=confirmStoryChange&taskID=28", ""); err != nil {
		t.Fatalf("RunItemAction(confirmStoryChange): %v", err)
	}
	if len(*got) != 1 || (*got)[0] != "GET /biz/index.php?m=task&f=confirmStoryChange&taskID=28 ajax" {
		t.Fatalf("confirmStoryChange sent %#v", *got)
	}
}

// 直连操作的结果判定与表单提交相同：禅道拒绝带着原话，登录页是会话失效，判
// 不定的响应是结果未知；非 AJAX 的成功响应只有一个 success（22.7 实机）。
func TestRunDirectActionClassifiesTheReply(t *testing.T) {
	for _, tc := range []struct {
		name, reply string
		want        error
	}{
		{"禅道拒绝", `{"result":"fail","message":"抱歉，您访问的对象不存在！"}`, ErrActionRejected},
		{"结果未知", `{"callback":"zui.Modal.confirm({message:'您确定要撤回评审吗？'})"}`, ErrActionOutcomeUnknown},
		{"非 AJAX 的成功只有一个 success", "success", nil},
		{"跳转脚本判不出结果", "<script>alert('保存成功');location.href='/biz/index.php?m=task&f=view&taskID=28';</script>", ErrActionOutcomeUnknown},
	} {
		service, _ := directActionServer(t, func(w http.ResponseWriter, _ *http.Request) { jsonResponse(w, tc.reply) })
		err := service.RunItemActionWithFields(context.Background(), domain.ItemStory, "10", "recall", nil, "", "")
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", tc.name, err, tc.want)
		}
	}
	service, _ := directActionServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, `<html><body><form id="loginform"><input name="account"><input name="password"></form></body></html>`)
	})
	if err := service.RunItemActionWithFields(context.Background(), domain.ItemStory, "10", "recall", nil, "", ""); !errors.Is(err, application.ErrSessionExpired) {
		t.Errorf("login page: err = %v, want ErrSessionExpired", err)
	}
}

// 请求即执行的操作不能当表单去读；只读模式下一个请求都不发。
func TestDirectActionsAreNeverFetchedAndRefuseWhenReadOnly(t *testing.T) {
	service, got := directActionServer(t, nil)
	ctx := context.Background()
	// 请求即执行的操作按对象分：需求的撤销评审、任务的确认需求变动、禅道待办的
	// 开始 / 完成 / 关闭 / 激活（任务自己的开始是表单页，不在其中）。
	for _, probe := range []struct {
		kind   domain.ItemType
		action string
	}{
		{domain.ItemStory, "recall"}, {domain.ItemStory, "Recall"}, {domain.ItemTask, "confirmStoryChange"},
		{domain.ItemTodo, "start"}, {domain.ItemTodo, "finish"}, {domain.ItemTodo, "close"}, {domain.ItemTodo, "activate"},
	} {
		if _, err := service.FetchActionForm(ctx, probe.kind, "10", probe.action, ""); !errors.Is(err, ErrActionExecutesOnOpen) {
			t.Errorf("FetchActionForm(%s %s) = %v, want ErrActionExecutesOnOpen", probe.kind, probe.action, err)
		}
		if _, err := service.client.fetchActionPage(ctx, string(probe.kind), probe.action, "10", ""); !errors.Is(err, ErrActionExecutesOnOpen) {
			t.Errorf("fetchActionPage(%s %s) = %v, want ErrActionExecutesOnOpen", probe.kind, probe.action, err)
		}
	}
	if isDirectAction("task", "start") || isDirectAction("task", "close") || isDirectAction("testtask", "start") {
		t.Fatal("a form action of tasks / testtasks was treated as direct")
	}
	if len(*got) != 0 {
		t.Fatalf("fetching a direct action sent requests: %#v", *got)
	}

	service.client.SetReadOnly(true)
	if err := service.RunItemActionWithFields(ctx, domain.ItemStory, "10", "recall", nil, "index.php?m=story&f=recall&storyID=10&from=view&confirm=no&storyType=story", ""); !errors.Is(err, ErrReadOnly) {
		t.Errorf("read-only recall = %v, want ErrReadOnly", err)
	}
	if err := service.RunItemActionWithFields(ctx, domain.ItemTask, "28", "confirmStoryChange", nil, "index.php?m=task&f=confirmStoryChange&taskID=28", ""); !errors.Is(err, ErrReadOnly) {
		t.Errorf("read-only confirmStoryChange = %v, want ErrReadOnly", err)
	}
	if err := service.RunItemActionWithFields(ctx, domain.ItemTask, "28", "start", nil, "", ""); !errors.Is(err, ErrReadOnly) {
		t.Errorf("read-only start = %v, want ErrReadOnly", err)
	}
	if len(*got) != 0 {
		t.Fatalf("read-only mode sent requests: %#v", *got)
	}
	// 通道层也认得出不带 confirm 的「确认研发需求变动」是写请求。
	for _, path := range []string{
		"index.php?m=task&f=confirmStoryChange&taskID=28",
		"index.php?m=bug&f=confirmstorychange&bugID=312132",
		"task-confirmStoryChange-28.html",
		"story-recall-10-view-yes-story.html?confirm=yes",
	} {
		if service.client.readAllowed(http.MethodGet, path) {
			t.Errorf("readAllowed(GET %s) = true, want false", path)
		}
	}
}

// 用户需求（需求类型 requirement）的操作链接走 requirement 模块：原样收下。
// 列表行操作模板里的链接带 {id} 占位，不是本事项的，不收。
func TestActionLinksKeepTheRequirementModule(t *testing.T) {
	base, err := url.Parse("https://zentao.example/biz/")
	if err != nil {
		t.Fatal(err)
	}
	body := []byte(`<div id="mainContent"><div class="detail-main"><div class="article">正文</div>
	<a href="/biz/index.php?m=requirement&amp;f=recall&amp;storyID=2340&amp;from=view&amp;confirm=no&amp;storyType=requirement">撤回</a>
	<a href="/biz/requirement-close-2340--requirement.html">关闭</a>
	<a href="/biz/story-review-2340-product-requirement.html">评审</a>
	</div></div>`)
	links := parseActionLinks(body, base, "story", "2340")
	want := map[string]string{
		"recall": "index.php?m=requirement&f=recall&storyID=2340&from=view&confirm=no&storyType=requirement",
		"close":  "requirement-close-2340--requirement.html",
		"review": "story-review-2340-product-requirement.html",
	}
	if !reflect.DeepEqual(links, want) {
		t.Fatalf("links = %#v, want %#v", links, want)
	}
	// 别的对象的模块仍不认。
	if links := parseActionLinks([]byte(`<a href="/biz/index.php?m=task&f=start&amp;taskID=2340">开始</a>`), base, "story", "2340"); links != nil {
		t.Fatalf("a task link on a story = %#v", links)
	}
	// 任务详情里子任务表的操作模板：编号是占位符，不是这条任务的。
	template := []byte(`{"url":"\/biz\/index.php?m=task&f=confirmStoryChange&taskID={id}","data-app":"my"}`)
	if links := parseActionLinks(template, base, "task", "28"); links != nil {
		t.Fatalf("row-action template counted as this task's link: %#v", links)
	}
	// 工具栏上真正的链接（需求变更后的「确认」）才收。
	toolbar := []byte(`<a class="btn primary ajax-submit" href="/biz/index.php?m=task&f=confirmStoryChange&taskID=28">确认</a>`)
	if links := parseActionLinks(toolbar, base, "task", "28"); !reflect.DeepEqual(links, map[string]string{
		"confirmStoryChange": "index.php?m=task&f=confirmStoryChange&taskID=28",
	}) {
		t.Fatalf("links = %#v", links)
	}
}

// 详情页的归属：任务详情里「所属执行」、需求与 Bug 详情里「所属产品」的链接，
// 认的是链接指向的对象，不看字段名；Bug 的分支取页面脚本里的常量。
func TestParseItemDetailReadsTheScope(t *testing.T) {
	const side = `<div class="detail-side"><div class="datalist-item"><div class="datalist-item-label" title="%s"><span class="text">%s</span></div><div class="datalist-item-content"><a href="%s" title="调度全链路测试">调度全链路测试</a></div></div></div>`
	for _, tc := range []struct {
		name     string
		itemType domain.ItemType
		body     string
		want     domain.DetailScope
	}{
		{
			name: "任务的所属执行", itemType: domain.ItemTask,
			body: `<div id="mainContent"><div class="detail-main"><div class="article">正文</div></div><div class="detail-side"><div class="datalist-item"><div class="datalist-item-label"><span class="text">Execution</span></div><div class="datalist-item-content"><a href="/biz/index.php?m=execution&amp;f=view&amp;executionID=3" title="企业网站第一期">企业网站第一期</a></div></div></div></div>`,
			want: domain.DetailScope{Execution: "3", ExecutionLabel: "企业网站第一期"},
		},
		{
			name: "需求的所属产品", itemType: domain.ItemStory,
			body: `<div id="mainContent"><div class="detail-main"><div class="article">正文</div></div>` + fmt.Sprintf(side, "所属产品", "所属产品", "/biz/product-view-4.html") + `</div>`,
			want: domain.DetailScope{Product: "4", ProductLabel: "调度全链路测试"},
		},
		{
			name: "Bug 的所属产品与分支", itemType: domain.ItemBug,
			body: `<div id="mainContent"><div class="detail-main"><div class="article">正文</div></div>` + fmt.Sprintf(side, "所属产品", "所属产品", "/biz/index.php?m=product&amp;f=view&amp;productID=4") + `</div><script>const productID = 4; const branchID = 2; const branchID = $branch.val();</script>`,
			want: domain.DetailScope{Product: "4", ProductLabel: "调度全链路测试", Branch: "2"},
		},
		{
			name: "Bug 所在产品没有分支", itemType: domain.ItemBug,
			body: `<div id="mainContent"><div class="detail-main"><div class="article">正文</div></div>` + fmt.Sprintf(side, "所属产品", "所属产品", "/biz/index.php?m=product&amp;f=view&amp;productID=4") + `</div><script>const branchID = $branch.val();</script>`,
			want: domain.DetailScope{Product: "4", ProductLabel: "调度全链路测试"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			detail, err := ParseItemDetail([]byte(tc.body), "https://zentao.example/biz/index.php?m="+string(tc.itemType)+"&f=view&"+string(tc.itemType)+"ID=28", tc.itemType, "28")
			if err != nil {
				t.Fatal(err)
			}
			if detail.Scope != tc.want {
				t.Fatalf("scope = %#v, want %#v", detail.Scope, tc.want)
			}
		})
	}
}
