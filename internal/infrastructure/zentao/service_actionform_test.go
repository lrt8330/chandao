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
	form, err := NewService(client).FetchActionForm(context.Background(), domain.ItemBug, "312124", "resolve")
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
	})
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
	})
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
