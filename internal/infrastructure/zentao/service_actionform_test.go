package zentao

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"chandao/zentaotray/internal/domain"
)

const resolveFormPage = `<html><body>
<form method="post" action="index.php?m=bug&f=resolve&bugID=312124">
  <div class="form-group"><label>解决方案</label>
    <select name="resolution"><option value="fixed" selected>已解决</option><option value="wontfix">不予解决</option></select>
  </div>
  <div class="form-group"><label>备注</label><textarea name="comment"></textarea></div>
  <div class="form-group"><label>抄送给</label>
    <label class="checkbox"><input type="checkbox" name="mailto" value="a" checked> 张三</label>
    <label class="checkbox"><input type="checkbox" name="mailto" value="b"> 李四</label>
  </div>
  <input type="hidden" name="uid" value="token-abc">
</form></body></html>`

// FetchActionForm 只读取字段，不提交。
func TestServiceFetchActionForm(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case isRefreshRandomRequest(r):
			fmt.Fprint(w, "123456")
		case isLoginRequest(r):
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"result":"success"}`)
		case r.Method == http.MethodGet:
			fmt.Fprint(w, resolveFormPage)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.String())
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := actionTestClient(t, server.URL)
	if err := client.Login(context.Background()); err != nil {
		t.Fatalf("Login: %v", err)
	}
	form, err := NewService(client).FetchActionForm(context.Background(), domain.ItemBug, "312124", "resolve", "")
	if err != nil {
		t.Fatalf("FetchActionForm: %v", err)
	}
	if len(form.Fields) != 3 {
		t.Fatalf("fields = %d, want 3: %#v", len(form.Fields), form.Fields)
	}
	if form.Fields[0].Name != "resolution" || form.Fields[0].Value != "fixed" {
		t.Fatalf("resolution = %#v", form.Fields[0])
	}
}

// 用户填写的字段覆盖页面默认值；nil 表示取消勾选，字段不随提交发出。
func TestServiceRunItemActionWithFieldsOverrides(t *testing.T) {
	var posted url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case isRefreshRandomRequest(r):
			fmt.Fprint(w, "123456")
		case isLoginRequest(r):
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"result":"success"}`)
		case r.Method == http.MethodGet && r.URL.Query().Get("f") == "resolve":
			fmt.Fprint(w, resolveFormPage)
		case r.Method == http.MethodPost && r.URL.Query().Get("f") == "resolve":
			if err := r.ParseForm(); err != nil {
				t.Errorf("ParseForm: %v", err)
			}
			posted = r.PostForm
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"result":"success"}`)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.String())
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := actionTestClient(t, server.URL)
	if err := client.Login(context.Background()); err != nil {
		t.Fatalf("Login: %v", err)
	}
	err := NewService(client).RunItemActionWithFields(context.Background(), domain.ItemBug, "312124", "resolve", map[string][]string{
		"resolution": {"wontfix"},
		"comment":    {"不会复现"},
		"mailto":     nil,
	}, "", "")
	if err != nil {
		t.Fatalf("RunItemActionWithFields: %v", err)
	}
	if got := posted.Get("resolution"); got != "wontfix" {
		t.Fatalf("posted resolution = %q, want wontfix", got)
	}
	if got := posted.Get("comment"); got != "不会复现" {
		t.Fatalf("posted comment = %q", got)
	}
	if _, exists := posted["mailto"]; exists {
		t.Fatalf("posted mailto = %#v, want field removed", posted["mailto"])
	}
	if got := posted.Get("uid"); got != "token-abc" {
		t.Fatalf("posted uid = %q, want hidden token preserved", got)
	}
}

// 用户在表单里没选解决方案（提交空值）时，仍回退到 fixed/trunk，避免
// 禅道因必填为空拒绝操作。
func TestServiceResolveFillsBlankFields(t *testing.T) {
	var posted url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case isRefreshRandomRequest(r):
			fmt.Fprint(w, "123456")
		case isLoginRequest(r):
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"result":"success"}`)
		case r.Method == http.MethodGet && r.URL.Query().Get("f") == "resolve":
			fmt.Fprint(w, `<form action="index.php?m=bug&f=resolve&bugID=312124">
  <select name="resolution"><option value="" selected></option><option value="fixed">已解决</option></select>
  <select name="resolvedBuild"><option value="" selected></option><option value="trunk">主干</option></select>
  <input type="hidden" name="uid" value="token-abc">
</form>`)
		case r.Method == http.MethodPost && r.URL.Query().Get("f") == "resolve":
			_ = r.ParseForm()
			posted = r.PostForm
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"result":"success"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := actionTestClient(t, server.URL)
	if err := client.Login(context.Background()); err != nil {
		t.Fatalf("Login: %v", err)
	}
	err := NewService(client).RunItemActionWithFields(context.Background(), domain.ItemBug, "312124", "resolve", map[string][]string{
		"resolution":    {""},
		"resolvedBuild": {""},
	}, "", "")
	if err != nil {
		t.Fatalf("RunItemActionWithFields: %v", err)
	}
	if got := posted.Get("resolution"); got != "fixed" {
		t.Fatalf("posted resolution = %q, want fixed", got)
	}
	if got := posted.Get("resolvedBuild"); got != "trunk" {
		t.Fatalf("posted resolvedBuild = %q, want trunk", got)
	}
}

const assignFormPage = `<html><body>
<form method="post" action="/biz/index.php?m=task&amp;f=assignTo&amp;execution=57&amp;taskID=108">
  <div class="form-group"><label>指派给</label>
    <select name="assignedTo"><option value="dev" selected>开发</option><option value="tester">测试</option></select>
  </div>
  <div class="form-group"><label>备注</label><textarea name="comment"></textarea></div>
  <input type="hidden" name="uid" value="token-abc">
</form></body></html>`

// 任务指派的地址带执行编号（task-assignTo-{执行}-{任务}），只有详情页里的
// 链接拼得对：读取表单和提交都走这条链接；对不上的链接直接拒绝、不发请求。
func TestServiceActionFormUsesDetailPageLink(t *testing.T) {
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case isRefreshRandomRequest(r):
			fmt.Fprint(w, "123456")
		case isLoginRequest(r):
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"result":"success"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/biz/task-assignTo-57-108.html":
			requests = append(requests, "GET "+r.URL.Path)
			fmt.Fprint(w, assignFormPage)
		case r.Method == http.MethodPost && r.URL.Query().Get("f") == "assignTo":
			_ = r.ParseForm()
			requests = append(requests, "POST "+r.URL.RequestURI()+" assignedTo="+r.PostForm.Get("assignedTo"))
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"result":"success"}`)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.String())
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := actionTestClient(t, server.URL)
	client.Edition = EditionEnterprise
	if err := client.Login(context.Background()); err != nil {
		t.Fatalf("Login: %v", err)
	}
	service := NewService(client)
	link := "task-assignTo-57-108.html"
	form, err := service.FetchActionForm(context.Background(), domain.ItemTask, "108", "assignTo", link)
	if err != nil {
		t.Fatalf("FetchActionForm: %v", err)
	}
	if len(form.Fields) != 2 || form.Fields[0].Name != "assignedTo" || form.Fields[0].Value != "dev" {
		t.Fatalf("fields = %#v", form.Fields)
	}
	// 指到别的任务、或与操作对不上的链接都不发请求。
	for _, bad := range []struct{ action, link string }{
		{"assignTo", "task-assignTo-57-109.html"},
		{"start", "task-assignTo-57-108.html"},
		{"assignTo", "https://evil.example/biz/task-assignTo-57-108.html"},
	} {
		if _, err := service.FetchActionForm(context.Background(), domain.ItemTask, "108", bad.action, bad.link); err == nil {
			t.Fatalf("FetchActionForm(%s, %q) accepted a mismatched link", bad.action, bad.link)
		}
	}
	if len(requests) != 1 {
		t.Fatalf("requests after rejected links = %#v", requests)
	}
	err = service.RunItemActionWithFields(context.Background(), domain.ItemTask, "108", "assignTo", map[string][]string{
		"assignedTo": {"tester"},
	}, link, "")
	if err != nil {
		t.Fatalf("RunItemActionWithFields: %v", err)
	}
	// 读取表单一次，提交前再读一次带隐藏域的表单。
	want := []string{
		"GET /biz/task-assignTo-57-108.html",
		"GET /biz/task-assignTo-57-108.html",
		"POST /biz/index.php?m=task&f=assignTo&execution=57&taskID=108 assignedTo=tester",
	}
	if len(requests) != len(want) || requests[2] != want[2] {
		t.Fatalf("requests = %#v, want %#v", requests, want)
	}
}

// storyChangePage 按禅道 22.7 需求变更页的结构精简：隐藏的 status 预填需求
// 当前的状态，评审人是多选控件，两个提交按钮各带 data-status。
const storyChangePage = `<html><body>
<form method="post" action="/biz/index.php?m=story&amp;f=change&amp;storyID=9">
  <div class="form-group required" data-name="reviewer"><label>评审人</label>
    <div zui-create zui-create-picker='{"multiple":true,"name":"reviewer","items":[{"text":"产品经理","value":"productManager"},{"text":"项目经理","value":"projectManager"}],"emptyValue":"","defaultValue":[]}'></div>
  </div>
  <div class="form-group" data-name="spec"><label>需求描述</label><textarea name="spec">旧描述</textarea></div>
  <div class="form-group" data-name="comment"><label>备注</label><textarea name="comment"></textarea></div>
  <input class="form-control hidden" type="text" name="status" value="active" id="status" />
  <div class="toolbar form-actions form-group no-label">
    <button class="toolbar-item primary btn" data-status="active" type="submit"><span class="text">保存</span></button>
    <button class="toolbar-item secondary btn" data-status="draft" type="submit"><span class="text">保存暂不提交</span></button>
  </div>
</form></body></html>`

const storyChangeLink = "index.php?m=story&f=change&storyID=9"

// storyActionServer 起一个只会变更需求的禅道：GET 返回变更页，POST 记下提交
// 内容并返回成功。posts 收到全部提交，便于断言「没有提交」。
func storyActionServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case isRefreshRandomRequest(r):
			fmt.Fprint(w, "123456")
		case isLoginRequest(r):
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"result":"success"}`)
		case r.Method == http.MethodGet && r.URL.Query().Get("f") == "change":
			fmt.Fprint(w, storyChangePage)
		case r.Method == http.MethodPost && r.URL.Query().Get("f") == "change":
			_ = r.ParseForm()
			storyPosts = append(storyPosts, r.PostForm)
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"result":"success"}`)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.String())
			http.NotFound(w, r)
		}
	}))
}

var storyPosts []url.Values

// 需求变更有两个提交按钮，页面脚本按点中的按钮改写隐藏的 status（见
// submitStatus）。按页面预填的「激活」原样提交时，禅道会清空评审人——变更
// 之后评审被静默跳过。
func TestServiceStoryChangeFollowsClickedSubmit(t *testing.T) {
	cases := []struct {
		name, submit, wantStatus string
		fields                   map[string][]string
	}{
		{"保存：选了评审人，变更进入评审", "", "reviewing", map[string][]string{
			"reviewer[]": {"productManager"}, "spec": {"<p>新描述</p>"}}},
		{"保存暂不提交：停在变更中", "draft", "changing", map[string][]string{
			"reviewer[]": {"productManager"}, "spec": {"<p>新描述</p>"}}},
		{"保存：勾了不需要评审，保持激活", "", "active", map[string][]string{
			"needNotReview": {"1"}, "spec": {"<p>新描述</p>"}}},
		{"保存：评审人没选（占位的空值不算），保持激活", "", "active", map[string][]string{
			"reviewer[]": {""}, "spec": {"<p>新描述</p>"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := storyActionServer(t)
			defer server.Close()
			storyPosts = nil
			client := actionTestClient(t, server.URL)
			if err := client.Login(context.Background()); err != nil {
				t.Fatalf("Login: %v", err)
			}
			err := NewService(client).RunItemActionWithFields(context.Background(), domain.ItemStory, "9", "change", tc.fields, storyChangeLink, tc.submit)
			if err != nil {
				t.Fatalf("RunItemActionWithFields: %v", err)
			}
			if len(storyPosts) != 1 {
				t.Fatalf("posts = %d, want 1", len(storyPosts))
			}
			posted := storyPosts[0]
			if got := posted.Get("status"); got != tc.wantStatus {
				t.Fatalf("posted status = %q, want %q (all fields: %v)", got, tc.wantStatus, posted)
			}
			if tc.wantStatus == "reviewing" && (len(posted["reviewer[]"]) != 1 || posted["reviewer[]"][0] != "productManager") {
				t.Fatalf("posted reviewer = %v, want the selected reviewer kept", posted["reviewer[]"])
			}
		})
	}
}

// 点中的按钮不在页面表单里时不提交：两种按钮提交后的状态不同，猜错等于替
// 用户做了没选的操作。
func TestServiceStoryChangeRejectsUnknownSubmit(t *testing.T) {
	server := storyActionServer(t)
	defer server.Close()
	storyPosts = nil
	client := actionTestClient(t, server.URL)
	if err := client.Login(context.Background()); err != nil {
		t.Fatalf("Login: %v", err)
	}
	err := NewService(client).RunItemActionWithFields(context.Background(), domain.ItemStory, "9", "change",
		map[string][]string{"reviewer[]": {"productManager"}}, storyChangeLink, "later")
	if !errors.Is(err, ErrActionSubmitUnknown) {
		t.Fatalf("error = %v, want ErrActionSubmitUnknown", err)
	}
	if len(storyPosts) != 0 {
		t.Fatalf("posts = %d, want none", len(storyPosts))
	}
}

// 读取表单时把提交按钮一并带给界面，界面照禅道的文字各给一个按钮。
func TestServiceFetchActionFormListsSubmits(t *testing.T) {
	server := storyActionServer(t)
	defer server.Close()
	client := actionTestClient(t, server.URL)
	if err := client.Login(context.Background()); err != nil {
		t.Fatalf("Login: %v", err)
	}
	form, err := NewService(client).FetchActionForm(context.Background(), domain.ItemStory, "9", "change", storyChangeLink)
	if err != nil {
		t.Fatalf("FetchActionForm: %v", err)
	}
	want := []domain.ActionSubmit{{Label: "保存", Status: "active"}, {Label: "保存暂不提交", Status: "draft"}}
	if len(form.Submits) != len(want) || form.Submits[0] != want[0] || form.Submits[1] != want[1] {
		t.Fatalf("submits = %#v, want %#v", form.Submits, want)
	}
	var names []string
	for _, field := range form.Fields {
		names = append(names, field.Name)
	}
	// 状态由点中的按钮决定，不摆成可填项。
	if strings.Join(names, ",") != "reviewer[],spec,comment" {
		t.Fatalf("field names = %v", names)
	}
}
