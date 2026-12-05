package zentao

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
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
	}, "")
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
	}, "")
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
	}, link)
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
