package zentao

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"chandao/zentaotray/internal/domain"
)

// fakeZentao 同时提供网页与 API 端点，用于验证通道选择与回退。
type fakeZentao struct {
	mu sync.Mutex

	disableToken  bool
	disableLists  bool
	wrongAccount  bool
	ascendingEdit bool
	noActionRoute bool
	actionStatus  int
	actionBody    string
	tokenCalls    int
	apiActions    []string
	webActions    []string
}

func (f *fakeZentao) handler(t *testing.T) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case isRefreshRandomRequest(r):
			fmt.Fprint(w, "123456")
			return
		case isLoginRequest(r):
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"result":"success"}`)
			return
		}
		if r.URL.Path == "/biz/api.php/v1/tokens" && r.Method == http.MethodPost {
			f.tokenCalls++
			if f.disableToken {
				http.Error(w, `{"result":"fail","message":"api disabled"}`, http.StatusForbidden)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"token":"test-token"}`)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/biz/api.php/v1/") {
			f.serveAPI(t, w, r)
			return
		}
		f.serveWeb(t, w, r)
	})
}

func (f *fakeZentao) serveAPI(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()
	if f.disableLists {
		http.NotFound(w, r)
		return
	}
	if r.Header.Get("Token") == "" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/biz/api.php/v1/"), "/")
	plural := parts[0]
	if len(parts) == 3 && r.Method == http.MethodGet { // 动作路由探活：GET 不应写数据
		if f.noActionRoute || parts[0] != "tasks" || parts[2] != "start" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if len(parts) == 3 && r.Method == http.MethodPost {
		f.apiActions = append(f.apiActions, parts[0]+":"+parts[2])
		status := f.actionStatus
		if status == 0 {
			status = http.StatusOK
		}
		body := f.actionBody
		if body == "" {
			body = `{"result":"success"}`
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		fmt.Fprint(w, body)
		return
	}
	if r.Method != http.MethodGet {
		http.NotFound(w, r)
		return
	}
	kind := map[string]string{"tasks": "task", "bugs": "bug", "stories": "story"}[plural]
	if kind == "" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if plural != "tasks" {
		fmt.Fprint(w, `{"data":[]}`)
		return
	}
	fmt.Fprint(w, fmt.Sprintf(`{"data":{"tasks":[%s]}}`, f.taskJSON()))
}

func (f *fakeZentao) taskJSON() string {
	assigned := "alice"
	if f.wrongAccount {
		assigned = "bob"
	}
	first, second := "2026-11-28 10:00:00", "2026-11-28 09:00:00"
	if f.ascendingEdit {
		first, second = second, first
	}
	return fmt.Sprintf(
		`{"id":1,"title":"API 任务","status":"wait","lastEditedDate":%q,"assignedTo":%q,"projectName":"Web"},`+
			`{"id":2,"title":"已完成任务","status":"done","lastEditedDate":%q,"assignedTo":%q,"projectName":"Web"}`,
		first, assigned, second, assigned)
}

func (f *fakeZentao) serveWeb(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()
	kind := r.URL.Query().Get("f")
	if r.URL.Query().Get("m") == "my" {
		fmt.Fprint(w, serviceAssignedPage(kind, 1, serviceTestItem{"9", "网页任务", "wait"}))
		return
	}
	if r.URL.Query().Get("m") == "task" && r.URL.Query().Get("f") == "start" && r.URL.Query().Get("taskID") != "" {
		if r.Method == http.MethodGet {
			fmt.Fprint(w, startFormPage)
			return
		}
		f.webActions = append(f.webActions, "task:start")
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"result":"success"}`)
		return
	}
	t.Errorf("unexpected request: %s %s", r.Method, r.URL.String())
	http.NotFound(w, r)
}

func startAPIGateway(t *testing.T, fake *fakeZentao) *Gateway {
	t.Helper()
	server := httptest.NewServer(fake.handler(t))
	t.Cleanup(server.Close)
	client, err := New(server.URL+"/biz/", "alice", "secret")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	gateway := OpenGateway(client)
	if err := gateway.Login(context.Background()); err != nil {
		t.Fatalf("Login: %v", err)
	}
	return gateway
}

// API 可用时读写都走 API，已完结事项在全量里被过滤、在增量里保留。
func TestGatewayPrefersAPIForReadsAndActions(t *testing.T) {
	fake := &fakeZentao{}
	gateway := startAPIGateway(t, fake)
	if gateway.Mode() != ModeAPI {
		t.Fatalf("mode = %q, want api", gateway.Mode())
	}
	items, err := gateway.FetchAssignedItems(context.Background())
	if err != nil {
		t.Fatalf("FetchAssignedItems: %v", err)
	}
	if len(items) != 1 || items[0].Title != "API 任务" || items[0].URL == "" {
		t.Fatalf("items = %#v, want only the unfinished API task", items)
	}
	updated, err := gateway.FetchAssignedItemsUpdatedSince(context.Background(), time.Unix(1, 0))
	if err != nil {
		t.Fatalf("updated: %v", err)
	}
	if len(updated) != 2 {
		t.Fatalf("incremental items = %d, want finished item included", len(updated))
	}
	if err := gateway.RunItemAction(context.Background(), domain.ItemTask, "1", "start"); err != nil {
		t.Fatalf("RunItemAction: %v", err)
	}
	if len(fake.apiActions) != 1 || len(fake.webActions) != 0 {
		t.Fatalf("api actions = %v, web actions = %v", fake.apiActions, fake.webActions)
	}
}

// token 被禁用时整体回退网页：模式为 web，同步走 HTML 列表。
func TestGatewayFallsBackWhenTokenDisabled(t *testing.T) {
	fake := &fakeZentao{disableToken: true}
	gateway := startAPIGateway(t, fake)
	if gateway.Mode() != ModeWeb {
		t.Fatalf("mode = %q, want web", gateway.Mode())
	}
	items, err := gateway.FetchAssignedItems(context.Background())
	if err != nil {
		t.Fatalf("FetchAssignedItems: %v", err)
	}
	if len(items) != 1 || items[0].Title != "网页任务" {
		t.Fatalf("items = %#v, want the web snapshot", items)
	}
}

// 列表不接受排序 / 返回别人的指派：都不能用于增量，必须回退网页。
func TestGatewayFallsBackWhenAPIListsUnusable(t *testing.T) {
	for _, tc := range []struct {
		name string
		fake *fakeZentao
	}{
		{"lists missing", &fakeZentao{disableLists: true}},
		{"not sorted", &fakeZentao{ascendingEdit: true}},
		{"other assignee", &fakeZentao{wrongAccount: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gateway := startAPIGateway(t, tc.fake)
			if gateway.Mode() != ModeWeb {
				t.Fatalf("mode = %q, want web", gateway.Mode())
			}
		})
	}
}

// API 可用但动作路由缺失：该动作退回网页表单，读同步仍走 API。
func TestGatewayFallsBackToWebActionWhenRouteMissing(t *testing.T) {
	fake := &fakeZentao{noActionRoute: true}
	gateway := startAPIGateway(t, fake)
	if gateway.Mode() != ModeAPI {
		t.Fatalf("mode = %q, want api", gateway.Mode())
	}
	if err := gateway.RunItemAction(context.Background(), domain.ItemTask, "1", "start"); err != nil {
		t.Fatalf("RunItemAction: %v", err)
	}
	if len(fake.webActions) != 1 || len(fake.apiActions) != 0 {
		t.Fatalf("web actions = %v, api actions = %v", fake.webActions, fake.apiActions)
	}
}

// API 明确拒绝与结果未知必须区分，且拒绝不得再走网页重试。
func TestGatewayAPIRejectionDoesNotFallBack(t *testing.T) {
	fake := &fakeZentao{actionStatus: http.StatusBadRequest, actionBody: `{"result":"fail","message":"状态不允许"}`}
	gateway := startAPIGateway(t, fake)
	err := gateway.RunItemAction(context.Background(), domain.ItemTask, "1", "start")
	if !errors.Is(err, ErrActionRejected) {
		t.Fatalf("error = %v, want ErrActionRejected", err)
	}
	if len(fake.webActions) != 0 {
		t.Fatalf("rejected action was retried through the web form: %v", fake.webActions)
	}
}

// token 过期时自动续期一次并重放请求。
func TestAPIRefreshesExpiredTokenOnce(t *testing.T) {
	var mu sync.Mutex
	tokens := 0
	expired := true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/biz/api.php/v1/tokens":
			mu.Lock()
			tokens++
			mu.Unlock()
			fmt.Fprint(w, `{"token":"fresh"}`)
		case r.URL.Path == "/biz/api.php/v1/tasks":
			mu.Lock()
			first := expired
			expired = false
			mu.Unlock()
			if first {
				http.Error(w, "expired", http.StatusUnauthorized)
				return
			}
			fmt.Fprint(w, `{"data":[{"id":"1","title":"任务","status":"wait","lastEditedDate":"2026-11-28 10:00:00","assignedTo":"alice"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client, err := New(server.URL+"/biz/", "alice", "secret")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	api := newAPIClient(client)
	items, err := api.fetchPages(context.Background(), domain.ItemTask, apiEndpoint{path: "api.php/v1/tasks", order: apiOrderKey}, nil, 1)
	if err != nil || len(items) != 1 {
		t.Fatalf("fetchPages = %v, %v", items, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if tokens != 2 {
		t.Fatalf("token exchanges = %d, want 2", tokens)
	}
}
