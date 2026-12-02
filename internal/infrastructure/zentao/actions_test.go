package zentao

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"chandao/zentaotray/internal/domain"
)

// startFormPage 是任务开始操作页的夹具：隐藏 token、预填输入、下拉与
// 备注文本域。
const startFormPage = `<!DOCTYPE html>
<html><body>
<form method="post" action="index.php?m=task&f=start&taskID=108" id="startForm">
  <input type="hidden" name="verifyRand" value="token-abc">
  <input type="hidden" name="taskID" value="108">
  <input type="text" name="assignedTo" value="alice">
  <input type="text" name="realStarted" value="2026-11-28 09:00">
  <input type="text" name="consumed" value="0">
  <input type="text" name="left" value="8">
  <select name="afterStart">
    <option value="continue" selected>继续</option>
    <option value="pauseOthers">暂停其他</option>
  </select>
  <textarea name="comment"></textarea>
  <input type="submit" value="确定">
</form>
</body></html>`

// TestClientActionFormRoundTrip 登录后抓取操作表单并提交：隐藏域与预填
// 值回填，overrides 覆盖同名字段。
func TestClientActionFormRoundTrip(t *testing.T) {
	var posted url.Values
	var postedPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/biz/user-refreshRandom.html":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, "123456")
		case isLoginRequest(r):
			http.SetCookie(w, &http.Cookie{Name: "zentaosid", Value: "session", Path: "/biz/"})
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"result":"success","locate":"/biz/"}`)
		case r.Method == http.MethodGet && r.URL.Query().Get("m") == "task" && r.URL.Query().Get("f") == "start":
			if got := r.URL.Query().Get("taskID"); got != "108" {
				t.Errorf("taskID = %q, want 108", got)
			}
			fmt.Fprint(w, startFormPage)
		case r.Method == http.MethodPost && r.URL.Query().Get("m") == "task" && r.URL.Query().Get("f") == "start":
			if err := r.ParseForm(); err != nil {
				t.Errorf("ParseForm: %v", err)
			}
			postedPath = r.URL.RequestURI()
			posted = r.PostForm
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"result":"success","locate":"/biz/index.php?m=my&f=task"}`)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.String())
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client, err := New(server.URL+"/biz/", "tester", "secret")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := client.Login(context.Background()); err != nil {
		t.Fatalf("Login: %v", err)
	}
	form, err := client.FetchActionForm(context.Background(), "task", "start", "108")
	if err != nil {
		t.Fatalf("FetchActionForm: %v", err)
	}
	// 隐藏 token 与预填值都要带上。
	want := map[string]string{
		"verifyRand":  "token-abc",
		"taskID":      "108",
		"realStarted": "2026-11-28 09:00",
		"consumed":    "0",
		"left":        "8",
		"afterStart":  "continue",
		"comment":     "",
	}
	for key, value := range want {
		if got := form.Fields.Get(key); got != value {
			t.Errorf("form[%q] = %q, want %q", key, got, value)
		}
	}
	if !strings.Contains(form.Path, "m=task") || !strings.Contains(form.Path, "taskID=108") {
		t.Fatalf("form path = %q", form.Path)
	}

	if _, err := client.SubmitAction(context.Background(), form, url.Values{"comment": {"开始执行"}}); err != nil {
		t.Fatalf("SubmitAction: %v", err)
	}
	if !strings.Contains(postedPath, "taskID=108") {
		t.Fatalf("posted path = %q", postedPath)
	}
	if got := posted.Get("comment"); got != "开始执行" {
		t.Errorf("posted comment = %q, want override", got)
	}
	if got := posted.Get("verifyRand"); got != "token-abc" {
		t.Errorf("posted verifyRand = %q, want the hidden token", got)
	}
	if got := posted.Get("left"); got != "8" {
		t.Errorf("posted left = %q, want the prefilled value", got)
	}
}

// TestFetchActionFormRejectsUnknownAction 未知对象/动作直接拒绝，不发起请求。
func TestFetchActionFormRejectsUnknownAction(t *testing.T) {
	client, err := New("https://zentao.example.invalid/biz/", "tester", "secret")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := client.FetchActionForm(context.Background(), "task", "delete", "1"); err == nil {
		t.Fatal("delete action must be rejected")
	}
	if _, err := client.FetchActionForm(context.Background(), "user", "start", "1"); err == nil {
		t.Fatal("unknown object type must be rejected")
	}
}

// TestActionRejectsHTTP200BusinessFailure HTTP 200 + 业务失败不能报成功。
func TestActionRejectsHTTP200BusinessFailure(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want error
	}{
		{"json failure", `{"result":"fail","message":"任务状态已变化"}`, ErrActionRejected},
		{"html validation error", `<html><body><div class="alert alert-danger">请填写预计工时</div></body></html>`, ErrActionRejected},
		{"html without success marker", `<html><body><p>请稍候</p></body></html>`, ErrActionOutcomeUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := actionFormServer(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/html")
				fmt.Fprint(w, tc.body)
			})
			client := actionTestClient(t, server.URL)
			form, err := client.FetchActionForm(context.Background(), "task", "start", "108")
			if err != nil {
				t.Fatalf("FetchActionForm: %v", err)
			}
			if _, err := client.SubmitAction(context.Background(), form, nil); !errors.Is(err, tc.want) {
				t.Fatalf("SubmitAction error = %v, want %v", err, tc.want)
			}
		})
	}
}

// TestActionOutcomeUnknownOnTransportFailure 提交途中断开时不能报成功。
func TestActionOutcomeUnknownOnTransportFailure(t *testing.T) {
	server := actionFormServer(t, func(w http.ResponseWriter, r *http.Request) {
		hijack, ok := w.(http.Hijacker)
		if !ok {
			t.Fatal("test server does not support hijacking")
		}
		conn, _, err := hijack.Hijack()
		if err != nil {
			t.Fatalf("hijack: %v", err)
		}
		_ = conn.Close()
	})
	client := actionTestClient(t, server.URL)
	form, err := client.FetchActionForm(context.Background(), "task", "start", "108")
	if err != nil {
		t.Fatalf("FetchActionForm: %v", err)
	}
	if _, err := client.SubmitAction(context.Background(), form, nil); !errors.Is(err, ErrActionOutcomeUnknown) {
		t.Fatalf("SubmitAction error = %v, want ErrActionOutcomeUnknown", err)
	}
}

// TestActionFormUsesBrowserSemantics 无 action 的表单回到当前页，裸 checked/
// selected 与多选都按浏览器语义回填。
func TestActionFormUsesBrowserSemantics(t *testing.T) {
	page := `<!DOCTYPE html><html><body>
<form method="post">
  <input type="hidden" name="taskID" value="108">
  <input type="checkbox" name="mailto" checked>
  <input type="checkbox" name="notify" value="1">
  <select name="solution">
    <option value="fixed">已修复</option>
    <option value="duplicate" selected>重复</option>
  </select>
  <select name="stages" multiple>
    <option value="build" selected>构建</option>
    <option value="test" selected>测试</option>
  </select>
</form>
</body></html>`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case isRefreshRandomRequest(r):
			fmt.Fprint(w, "123456")
		case isLoginRequest(r):
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"result":"success"}`)
		case r.Method == http.MethodGet:
			fmt.Fprint(w, page)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := actionTestClient(t, server.URL)
	if err := client.Login(context.Background()); err != nil {
		t.Fatalf("Login: %v", err)
	}
	form, err := client.FetchActionForm(context.Background(), "task", "start", "108")
	if err != nil {
		t.Fatalf("FetchActionForm: %v", err)
	}
	if !strings.Contains(form.Path, "m=task") || !strings.Contains(form.Path, "f=start") || !strings.Contains(form.Path, "taskID=108") {
		t.Fatalf("path = %q, want the current action page", form.Path)
	}
	if got := form.Fields.Get("mailto"); got != "on" {
		t.Errorf("bare checked checkbox = %q, want on", got)
	}
	if values := form.Fields["notify"]; len(values) != 0 {
		t.Errorf("unchecked checkbox submitted %v", values)
	}
	if got := form.Fields.Get("solution"); got != "duplicate" {
		t.Errorf("selected option = %q, want duplicate", got)
	}
	if values := form.Fields["stages"]; !reflect.DeepEqual(values, []string{"build", "test"}) {
		t.Errorf("multiple select = %v, want both selected", values)
	}
}

func TestActionFormCollectsCustomWidgets(t *testing.T) {
	page := `<!DOCTYPE html><html><body>
<form method="post" action="index.php?m=bug&f=resolve&bugID=312124">
  <div zui-create-picker='{"name":"resolution","defaultValue":"","items":[{"value":"fixed","text":"已解决"}]}'></div>
  <div zui-create-picker='{"name":"assignedTo","defaultValue":"tester"}'></div>
  <div zui-create-datetimepicker='{"name":"resolvedDate","defaultValue":"2026-11-28 20:12:20"}'></div>
  <input type="hidden" name="uid" value="token-abc">
</form>
</body></html>`
	form, err := ParseActionForm([]byte(page), "bug", "https://zentao.example.invalid/biz/index.php?m=bug&f=resolve&bugID=312124", "https://zentao.example.invalid/biz/")
	if err != nil {
		t.Fatalf("ParseActionForm: %v", err)
	}
	for key, want := range map[string]string{
		"resolution":   "",
		"assignedTo":   "tester",
		"resolvedDate": "2026-11-28 20:12:20",
		"uid":          "token-abc",
	} {
		if got := form.Fields.Get(key); got != want {
			t.Errorf("form[%q] = %q, want %q", key, got, want)
		}
	}
}

// 企业版必须用伪静态操作页；query 形态会返回首页（实测）。普通版/未识别
// 版本沿用 index.php 查询串。
func TestActionPagePathByEdition(t *testing.T) {
	cases := []struct {
		edition string
		want    string
	}{
		{EditionEnterprise, "task-start-108.html"},
		{EditionStandard, "index.php?m=task&f=start&taskID=108"},
		{EditionAuto, "index.php?m=task&f=start&taskID=108"},
	}
	for _, tc := range cases {
		client := &Client{Edition: tc.edition}
		path, err := client.actionPagePath("task", "start", "108")
		if err != nil {
			t.Fatalf("edition %q: %v", tc.edition, err)
		}
		if path != tc.want {
			t.Errorf("edition %q path = %q, want %q", tc.edition, path, tc.want)
		}
	}
}

// 页面脚本里的 kuid 要补成 uid 隐藏字段（禅道提交时由 JS 动态插入）；
// 表单里已有 uid 时保持原值。
func TestParseActionFormAddsKuid(t *testing.T) {
	body := []byte(`<html><body><script>var kuid = 'abc123';</script>
<form method="post">
  <input type="text" name="realStarted" value="2026-12-02 10:00:00">
  <textarea name="comment"></textarea>
</form></body></html>`)
	form, err := ParseActionForm(body, "task", "http://zentao.example.invalid/biz/task-start-108.html", "http://zentao.example.invalid/biz/")
	if err != nil {
		t.Fatalf("ParseActionForm: %v", err)
	}
	if got := form.Fields.Get("uid"); got != "abc123" {
		t.Fatalf("uid = %q, want abc123", got)
	}

	explicit := []byte(`<html><body><script>var kuid = 'generated';</script>
<form method="post"><input type="hidden" name="uid" value="from-form"><input type="text" name="left" value="2"></form></body></html>`)
	form, err = ParseActionForm(explicit, "task", "http://zentao.example.invalid/biz/task-start-108.html", "http://zentao.example.invalid/biz/")
	if err != nil {
		t.Fatalf("ParseActionForm: %v", err)
	}
	if got := form.Fields.Get("uid"); got != "from-form" {
		t.Fatalf("uid = %q, want the form's own value", got)
	}
}

func TestServiceResolveUsesFixedResolutionWhenFormHasNoDefault(t *testing.T) {
	var posted url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case isRefreshRandomRequest(r):
			fmt.Fprint(w, "123456")
		case isLoginRequest(r):
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"result":"success"}`)
		case r.Method == http.MethodGet && r.URL.Query().Get("f") == "resolve":
			fmt.Fprint(w, `<form method="post" action="index.php?m=bug&f=resolve&bugID=312124"><div zui-create-picker='{"name":"resolution","defaultValue":""}'></div><div zui-create-picker='{"name":"resolvedBuild","defaultValue":""}'></div><input type="hidden" name="uid" value="token-abc"></form>`)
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
	if err := NewService(client).RunItemAction(context.Background(), domain.ItemBug, "312124", "resolve", nil); err != nil {
		t.Fatalf("RunItemAction: %v", err)
	}
	if got := posted.Get("resolution"); got != "fixed" {
		t.Fatalf("posted resolution = %q, want fixed", got)
	}
	if got := posted.Get("resolvedBuild"); got != "trunk" {
		t.Fatalf("posted resolvedBuild = %q, want trunk", got)
	}
	if got := posted.Get("uid"); got != "token-abc" {
		t.Fatalf("posted uid = %q, want token-abc", got)
	}
}

// TestServiceFetchesActionFields 读取开始操作页的可编辑预填值：指派给、
// 实际开始、总计消耗、预计剩余与备注。
func TestServiceFetchesActionFields(t *testing.T) {
	server := actionFormServer(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("FetchActionFields must not submit: %s %s", r.Method, r.URL)
	})
	defer server.Close()
	client := actionTestClient(t, server.URL)
	if err := client.Login(context.Background()); err != nil {
		t.Fatalf("Login: %v", err)
	}
	fields, err := NewService(client).FetchActionFields(context.Background(), domain.ItemTask, "108", "start")
	if err != nil {
		t.Fatalf("FetchActionFields: %v", err)
	}
	want := map[string]string{
		"assignedTo":  "alice",
		"realStarted": "2026-11-28 09:00",
		"consumed":    "0",
		"left":        "8",
		"comment":     "",
	}
	if !reflect.DeepEqual(fields, want) {
		t.Fatalf("fields = %#v, want %#v", fields, want)
	}
}

// TestServiceSubmitsActionFormFields 用户改过的表单值覆盖页面预填值，隐藏
// token 仍然带上——与在禅道开始弹窗里点「开始」等价。
func TestServiceSubmitsActionFormFields(t *testing.T) {
	var posted url.Values
	server := actionFormServer(t, func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("ParseForm: %v", err)
		}
		posted = r.PostForm
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"result":"success"}`)
	})
	defer server.Close()
	client := actionTestClient(t, server.URL)
	if err := client.Login(context.Background()); err != nil {
		t.Fatalf("Login: %v", err)
	}
	err := NewService(client).RunItemAction(context.Background(), domain.ItemTask, "108", "start", map[string]string{
		"assignedTo":  "bob",
		"realStarted": "2026-12-02 09:40:24",
		"consumed":    "2",
		"left":        "6",
		"comment":     "开始执行",
	})
	if err != nil {
		t.Fatalf("RunItemAction: %v", err)
	}
	for key, value := range map[string]string{
		"assignedTo":  "bob",
		"realStarted": "2026-12-02 09:40:24",
		"consumed":    "2",
		"left":        "6",
		"comment":     "开始执行",
		"verifyRand":  "token-abc",
	} {
		if got := posted.Get(key); got != value {
			t.Errorf("posted %s = %q, want %q", key, got, value)
		}
	}
}

func actionFormServer(t *testing.T, post http.HandlerFunc) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case isRefreshRandomRequest(r):
			fmt.Fprint(w, "123456")
		case isLoginRequest(r):
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"result":"success"}`)
		case r.Method == http.MethodGet:
			fmt.Fprint(w, startFormPage)
		case r.Method == http.MethodPost:
			post(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
}

func actionTestClient(t *testing.T, serverURL string) *Client {
	t.Helper()
	client, err := New(serverURL+"/biz/", "tester", "secret")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return client
}

// 表单把提交目标指向别的站点时必须拒绝，不能带上会话 cookie/token。
func TestActionFormRejectsExternalTarget(t *testing.T) {
	page := `<html><body>
<form method="post" action="https://evil.example/task/start">
  <input type="hidden" name="verifyRand" value="token-abc">
</form>
</body></html>`
	server := actionFormServer(t, func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("external target must not be submitted")
	})
	defer server.Close()
	client := actionTestClient(t, server.URL)
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case isRefreshRandomRequest(r):
			fmt.Fprint(w, "123456")
		case isLoginRequest(r):
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"result":"success"}`)
		default:
			fmt.Fprint(w, page)
		}
	})
	if _, err := client.FetchActionForm(context.Background(), "task", "start", "108"); !errors.Is(err, ErrActionFormTarget) {
		t.Fatalf("FetchActionForm error = %v, want ErrActionFormTarget", err)
	}
}

// ZUI 弹窗/旧页面成功时只返回 reload 脚本，应判定为成功。
func TestActionResultRecognizesReloadScript(t *testing.T) {
	body := []byte(`<html><meta charset='utf-8'/><script>if(parent !== window) parent.location.reload(true);</script></html>`)
	if got := actionResult(body); got != actionSucceeded {
		t.Fatalf("actionResult = %v, want actionSucceeded", got)
	}
	// 带错误标记的页面优先判定为失败。
	failed := []byte(`<div class="alert alert-danger">失败</div><script>parent.location.reload(true)</script>`)
	if got := actionResult(failed); got != actionRejected {
		t.Fatalf("actionResult = %v, want actionRejected", got)
	}
}
