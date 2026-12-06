package zentao

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"

	"chandao/zentaotray/internal/domain"
)

// readWriteServer 记下收到的请求：reads 是读取与登录，writes 是登录以外的
// POST。
func readWriteServer(t *testing.T) (*Client, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	var reads, writes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		switch {
		case r.Method == http.MethodGet:
			reads.Add(1)
			fmt.Fprint(w, `<html><body>页面</body></html>`)
		case r.URL.Path == "/biz/user-login.html", query.Get("m") == "user" && query.Get("f") == "login":
			reads.Add(1)
			fmt.Fprint(w, `{"status":"success"}`)
		default:
			writes.Add(1)
			fmt.Fprint(w, `{"result":"success"}`)
		}
	}))
	t.Cleanup(server.Close)
	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	return client, &reads, &writes
}

// 只读模式下读取照常，登录照常（要换会话）；登录以外的 POST 与禅道
// 「confirm=yes」的直接执行链接在发出前就被拦下，服务器一个都没收到。
func TestClientReadOnlyBlocksWrites(t *testing.T) {
	client, reads, writes := readWriteServer(t)
	ctx := context.Background()
	form := url.Values{"comment": {"实机回归"}}
	client.SetReadOnly(true)

	get := func(path string) error {
		_, err := client.request(ctx, http.MethodGet, path, nil, "")
		return err
	}
	for _, path := range []string{
		"index.php?m=my&f=work&mode=task",
		"index.php?m=task&f=view&taskID=28",
		"index.php?m=story&f=recall&storyID=9&confirm=no",
	} {
		if err := get(path); err != nil {
			t.Fatalf("GET %s: %v, want reads to pass in read-only mode", path, err)
		}
	}
	for _, path := range []string{
		"index.php?m=story&f=recall&storyID=9&confirm=yes",
		"index.php?m=bug&f=delete&bugID=312132&confirm=YES",
	} {
		if err := get(path); !errors.Is(err, ErrReadOnly) {
			t.Fatalf("GET %s = %v, want ErrReadOnly: a confirm=yes link writes", path, err)
		}
	}
	for _, path := range []string{"user-login.html", legacyLoginPath} {
		if _, err := client.request(ctx, http.MethodPost, path, form, "application/x-www-form-urlencoded"); err != nil {
			t.Fatalf("POST %s: %v, want login to pass in read-only mode", path, err)
		}
	}
	for _, path := range []string{
		"index.php?m=task&f=start&taskID=28",
		"index.php?m=action&f=comment&objectType=task&objectID=28",
		"task-start-28.html",
	} {
		if _, err := client.request(ctx, http.MethodPost, path, form, "application/x-www-form-urlencoded"); !errors.Is(err, ErrReadOnly) {
			t.Fatalf("POST %s = %v, want ErrReadOnly", path, err)
		}
	}
	if got := writes.Load(); got != 0 {
		t.Fatalf("server received %d writes in read-only mode, want 0", got)
	}
	if got := reads.Load(); got != 5 {
		t.Fatalf("server received %d reads, want 3 pages + 2 logins", got)
	}

	// 提交操作表单被拦下时报的是只读，不是「可能已执行、结果未知」。
	_, err := client.SubmitAction(ctx, &ActionForm{Path: "index.php?m=task&f=start&taskID=28"}, form)
	if !errors.Is(err, ErrReadOnly) || errors.Is(err, ErrActionOutcomeUnknown) {
		t.Fatalf("SubmitAction = %v, want ErrReadOnly without ErrActionOutcomeUnknown", err)
	}

	// 关掉只读就恢复：同一个请求发得出去。
	client.SetReadOnly(false)
	if _, err := client.request(ctx, http.MethodPost, "index.php?m=task&f=start&taskID=28", form, "application/x-www-form-urlencoded"); err != nil {
		t.Fatalf("POST after read-only was turned off: %v", err)
	}
	if got := writes.Load(); got != 1 {
		t.Fatalf("server received %d writes after read-only was turned off, want 1", got)
	}
}

// 只读是客户端上的开关：API 与网页两条通道共用，API 的写请求同样拦下，
// 换 token 照常。
func TestAPIReadOnlyBlocksActionsButKeepsToken(t *testing.T) {
	var tokens, actions atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/biz/api.php/v1/tokens":
			tokens.Add(1)
			fmt.Fprint(w, `{"token":"t"}`)
		default:
			actions.Add(1)
			fmt.Fprint(w, `{"result":"success"}`)
		}
	}))
	t.Cleanup(server.Close)
	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	api := newAPIClient(client)
	client.SetReadOnly(true)
	ctx := context.Background()

	if err := api.exchangeToken(ctx); err != nil {
		t.Fatalf("exchangeToken in read-only mode: %v", err)
	}
	if _, _, err := api.raw(ctx, http.MethodPost, apiActionPath(domain.ItemTask, "28", "start"), nil, []byte("{}"), true); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("API action = %v, want ErrReadOnly", err)
	}
	if err := api.runAction(ctx, domain.ItemTask, "28", "start"); !errors.Is(err, ErrReadOnly) || errors.Is(err, ErrActionOutcomeUnknown) {
		t.Fatalf("runAction = %v, want ErrReadOnly without ErrActionOutcomeUnknown", err)
	}
	if tokens.Load() != 1 || actions.Load() != 0 {
		t.Fatalf("server saw %d token exchanges and %d actions, want 1 and 0", tokens.Load(), actions.Load())
	}
}

// 网关层面的写操作（界面与 CLI 自动处理走的两条路）在只读时都直接拒绝，
// 一个请求都不发；读取照常。
func TestGatewayReadOnlyRejectsEveryWrite(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		fmt.Fprint(w, `<html><body><div id="mainMenu"></div></body></html>`)
	}))
	t.Cleanup(server.Close)
	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	gateway := OpenGateway(client)
	gateway.SetReadOnly(true)
	ctx := context.Background()

	if !gateway.ReadOnly() {
		t.Fatal("gateway reports writable after SetReadOnly(true)")
	}
	steps := []struct {
		name string
		run  func() error
	}{
		{"操作", func() error { return gateway.RunItemAction(ctx, domain.ItemTask, "28", "start") }},
		{"带字段的操作", func() error {
			return gateway.RunItemActionWithFields(ctx, domain.ItemTask, "28", "start", map[string][]string{"comment": {"x"}}, "", "")
		}},
		{"备注", func() error { return gateway.AddComment(ctx, domain.ItemTask, "28", "实机回归") }},
		{"带附件的备注", func() error {
			return gateway.AddCommentWithFiles(ctx, domain.ItemTask, "28", "", []domain.UploadFile{{Name: "a.txt", Content: []byte("a")}})
		}},
	}
	for _, step := range steps {
		if err := step.run(); !errors.Is(err, ErrReadOnly) {
			t.Errorf("%s in read-only mode = %v, want ErrReadOnly", step.name, err)
		}
	}
	if requests.Load() != 0 {
		t.Fatalf("server received %d requests in read-only mode, want 0", requests.Load())
	}
	gateway.SetReadOnly(false)
	if gateway.ReadOnly() {
		t.Fatal("gateway still reports read-only after SetReadOnly(false)")
	}
}
