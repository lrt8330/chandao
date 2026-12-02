package zentao

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"chandao/zentaotray/internal/application"
	"chandao/zentaotray/internal/domain"
)

// fakeZentao 同时提供网页与 API 端点，用于验证通道选择与回退。
type fakeZentao struct {
	mu sync.Mutex

	disableToken      bool
	disableLists      bool
	forceV22API       bool
	emptyTaskAPI      bool
	hugeCatalog       bool
	wrongAccount      bool
	ascendingEdit     bool
	noActionRoute     bool
	actionProbeStatus int
	actionStatus      int
	actionBody        string
	tokenCalls        int
	apiActions        []string
	webActions        []string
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
	if !f.forceV22API && len(parts) == 2 && plural == "my" {
		plural = parts[1]
	}
	if len(parts) == 3 && r.Method == http.MethodGet { // 动作路由探活：GET 不应写数据
		if f.noActionRoute || parts[0] != "tasks" || parts[2] != "start" {
			http.NotFound(w, r)
			return
		}
		status := f.actionProbeStatus
		if status == 0 {
			status = http.StatusMethodNotAllowed
		}
		w.WriteHeader(status)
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
	if f.forceV22API {
		switch {
		case r.URL.Path == "/biz/api.php/v1/products":
			w.Header().Set("Content-Type", "application/json")
			if f.hugeCatalog {
				fmt.Fprint(w, `{"products":[{"id":1,"name":"Web","totalBugs":20001,"totalStories":0}]}`)
			} else {
				fmt.Fprint(w, `{"products":[{"id":1,"name":"Web"},{"id":2,"name":"Mobile"}]}`)
			}
			return
		case r.URL.Path == "/biz/api.php/v1/projects":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"projects":[{"id":1,"name":"Web"}]}`)
			return
		case plural == "tasks" && r.URL.Query().Get("search") == "1":
			w.Header().Set("Content-Type", "application/json")
			if f.emptyTaskAPI {
				fmt.Fprint(w, `{"tasks":[]}`)
				return
			}
			fmt.Fprint(w, fmt.Sprintf(`{"tasks":[%s]}`, f.taskJSON()))
			return
		case plural == "bugs" && len(parts) == 1:
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Query().Get("product") == "1" {
				fmt.Fprint(w, `{"bugs":[{"id":3,"title":"API Bug","status":"active","lastEditedDate":"2026-11-28 10:00:00","assignedTo":"alice","productName":"Web"},{"id":4,"title":"他人的 Bug","status":"active","lastEditedDate":"2026-11-28 09:00:00","assignedTo":"bob","productName":"Web"}]}`)
			} else {
				fmt.Fprint(w, `{"bugs":[]}`)
			}
			return
		case plural == "stories" && len(parts) == 1:
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Query().Get("product") == "1" {
				fmt.Fprint(w, `{"stories":[{"id":5,"product":1,"title":"API 需求","status":"active","lastEditedDate":"2026-11-28 10:00:00","assignedTo":"alice"},{"id":6,"title":"未指派需求","status":"active","lastEditedDate":"2026-11-28 09:00:00","assignedTo":null,"productName":"Web"}]}`)
			} else {
				fmt.Fprint(w, `{"stories":[]}`)
			}
			return
		default:
			http.NotFound(w, r)
			return
		}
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
		fmt.Fprint(w, `{"total":0,"data":[]}`)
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
		`{"id":1,"project":1,"title":"API 任务","status":"wait","lastEditedDate":%q,"assignedTo":%q},`+
			`{"id":2,"project":1,"title":"已完成任务","status":"done","lastEditedDate":%q,"assignedTo":%q}`,
		first, assigned, second, assigned)
}

func (f *fakeZentao) serveWeb(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()
	kind := r.URL.Query().Get("f")
	if isEnterpriseAssignedRequest(r, "task") {
		fmt.Fprint(w, enterpriseHomepageShell)
		return
	}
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
	if gateway.Mode() != ModeHybrid {
		t.Fatalf("mode = %q, want hybrid", gateway.Mode())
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

func TestGatewayUsesZentao22AssignedAPIs(t *testing.T) {
	fake := &fakeZentao{forceV22API: true}
	gateway := startAPIGateway(t, fake)
	if gateway.Mode() != ModeHybrid {
		t.Fatalf("mode = %q, want hybrid", gateway.Mode())
	}
	items, err := gateway.FetchAssignedItems(context.Background())
	if err != nil {
		t.Fatalf("FetchAssignedItems: %v", err)
	}
	keys := make([]string, 0, len(items))
	for _, item := range items {
		keys = append(keys, item.Key())
	}
	want := []string{"bug:3", "story:5", "task:1"}
	if strings.Join(keys, ",") != strings.Join(want, ",") {
		t.Fatalf("item keys = %v, want %v", keys, want)
	}
	for _, item := range items {
		if item.Project != "Web" {
			t.Fatalf("%s project = %q, want Web", item.Key(), item.Project)
		}
	}
}

func TestPageAcrossTypesFetchesOnlyIntersectingTypePages(t *testing.T) {
	totals := map[domain.ItemType]int{domain.ItemBug: 2, domain.ItemStory: 3, domain.ItemTask: 20}
	var calls []string
	fetch := func(kind domain.ItemType, page, size int) (application.ItemPage, error) {
		calls = append(calls, string(kind)+":"+strconv.Itoa(page)+":"+strconv.Itoa(size))
		start := (page - 1) * size
		end := min(start+size, totals[kind])
		items := make([]domain.Item, 0, end-start)
		for index := start; index < end; index++ {
			id := strconv.Itoa(index + 1)
			items = append(items, domain.Item{ID: id, Type: kind, Title: id, Status: "wait"})
		}
		return application.ItemPage{Items: items, Total: totals[kind], Page: page, PageSize: size}, nil
	}
	first, err := pageAcrossTypes(totals, 1, 10, fetch)
	if err != nil {
		t.Fatal(err)
	}
	var firstKeys []string
	for _, item := range first.Items {
		firstKeys = append(firstKeys, item.Key())
	}
	wantFirst := []string{"bug:1", "bug:2", "story:1", "story:2", "story:3", "task:1", "task:2", "task:3", "task:4", "task:5"}
	if !reflect.DeepEqual(firstKeys, wantFirst) {
		t.Fatalf("first page keys = %v, want %v", firstKeys, wantFirst)
	}
	calls = nil
	second, err := pageAcrossTypes(totals, 2, 10, fetch)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Items) != 10 || second.Items[0].Key() != "task:6" || second.Items[9].Key() != "task:15" {
		t.Fatalf("second page = %#v", second.Items)
	}
	if !reflect.DeepEqual(calls, []string{"task:1:10", "task:2:10"}) {
		t.Fatalf("second page fetches = %v, want task pages 1 and 2", calls)
	}
	calls = nil
	third, err := pageAcrossTypes(totals, 3, 10, fetch)
	if err != nil {
		t.Fatal(err)
	}
	if len(third.Items) != 5 || third.Items[0].Key() != "task:16" || third.Items[4].Key() != "task:20" {
		t.Fatalf("third page = %#v", third.Items)
	}
	if !reflect.DeepEqual(calls, []string{"task:2:10"}) {
		t.Fatalf("third page fetches = %v, want only task:2:10", calls)
	}
	calls = nil
	smallTotals := map[domain.ItemType]int{domain.ItemBug: 2, domain.ItemTask: 3}
	fetchSmall := func(kind domain.ItemType, page, size int) (application.ItemPage, error) {
		calls = append(calls, string(kind)+":"+strconv.Itoa(page)+":"+strconv.Itoa(size))
		items := make([]domain.Item, smallTotals[kind])
		for index := range items {
			id := strconv.Itoa(index + 1)
			items[index] = domain.Item{ID: id, Type: kind, Title: id, Status: "wait"}
		}
		return application.ItemPage{Items: items, Total: smallTotals[kind], Page: page, PageSize: size}, nil
	}
	withoutStories, err := pageAcrossTypes(smallTotals, 1, 10, fetchSmall)
	if err != nil {
		t.Fatal(err)
	}
	if len(withoutStories.Items) != 5 || !reflect.DeepEqual(calls, []string{"bug:1:10", "task:1:10"}) {
		t.Fatalf("zero-total type page = %#v, calls %v", withoutStories, calls)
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
		name     string
		fake     *fakeZentao
		wantMode string
	}{
		{"lists missing", &fakeZentao{disableLists: true}, ModeWeb},
		{"not sorted", &fakeZentao{ascendingEdit: true}, ModeHybrid},
		{"other assignee", &fakeZentao{wrongAccount: true}, ModeHybrid},
		{"catalog too large", &fakeZentao{forceV22API: true, hugeCatalog: true}, ModeHybrid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gateway := startAPIGateway(t, tc.fake)
			if gateway.Mode() != tc.wantMode {
				t.Fatalf("mode = %q, want %q", gateway.Mode(), tc.wantMode)
			}
		})
	}
}

// API 可用但动作路由缺失或并非 POST-only：该动作退回网页表单，读同步仍走 API。
func TestGatewayFallsBackToWebActionWhenRouteMissing(t *testing.T) {
	for _, tc := range []struct {
		name string
		fake *fakeZentao
	}{
		{name: "missing", fake: &fakeZentao{noActionRoute: true}},
		{name: "not post only", fake: &fakeZentao{actionProbeStatus: http.StatusOK}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gateway := startAPIGateway(t, tc.fake)
			if gateway.Mode() != ModeHybrid {
				t.Fatalf("mode = %q, want hybrid", gateway.Mode())
			}
			if err := gateway.RunItemAction(context.Background(), domain.ItemTask, "1", "start"); err != nil {
				t.Fatalf("RunItemAction: %v", err)
			}
			if len(tc.fake.webActions) != 1 || len(tc.fake.apiActions) != 0 {
				t.Fatalf("web actions = %v, api actions = %v", tc.fake.webActions, tc.fake.apiActions)
			}
		})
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

// A supported category uses its probed route for every read, even when it is
// the only usable API. A malformed response after login falls back locally.
func TestGatewayIndependentAssignedRoutes(t *testing.T) {
	for _, apiKind := range assignedKinds {
		t.Run(string(apiKind), func(t *testing.T) {
			ctx := context.Background()
			fake := &fakeZentao{disableLists: true}
			base := fake.handler(t)
			var broken atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/biz/"+apiCandidatePaths(apiKind)[1] {
					base.ServeHTTP(w, r)
					return
				}
				if broken.Load() {
					fmt.Fprint(w, `{"total":0,"data":[{"id":1,"title":"wrong user","status":"active","assignedTo":"bob"}]}`)
					return
				}
				if r.URL.Query().Get("assignedTo") != "alice" {
					t.Error("missing assignedTo filter")
				}
				fmt.Fprint(w, `{"total":"1","data":[{"id":31,"title":"API record","status":"active","lastEditedDate":"2026-11-30 08:30:00"}]}`)
			}))
			defer server.Close()
			client, err := New(server.URL+"/biz/", "alice", "secret")
			if err != nil {
				t.Fatal(err)
			}
			g := OpenGateway(client)
			if err := g.Login(ctx); err != nil {
				t.Fatal(err)
			}
			if g.Mode() != ModeHybrid || !g.endpoint(apiKind).paged {
				t.Fatalf("missing partial capability for %s", apiKind)
			}
			recent, err := g.FetchRecentItems(ctx, 10)
			if err != nil || recent.Totals[apiKind] != 1 || len(recent.Items) != 3 {
				t.Fatalf("recent=%+v err=%v", recent, err)
			}
			for _, row := range recent.Items {
				if (row.Type == apiKind) != (row.ID == "31") {
					t.Fatalf("wrong route: %+v", row)
				}
			}
			for _, fetch := range []func() ([]domain.Item, error){
				func() ([]domain.Item, error) { return g.FetchAssignedItems(ctx) },
				func() ([]domain.Item, error) { return g.FetchAssignedItemsUpdatedSince(ctx, time.Time{}) },
			} {
				rows, err := fetch()
				if err != nil || !slices.ContainsFunc(rows, func(row domain.Item) bool { return row.Key() == string(apiKind)+":31" }) {
					t.Fatalf("scan=%v err=%v", rows, err)
				}
			}
			page, err := g.FetchAssignedPage(ctx, "", 1, 10)
			if err != nil || page.Total != 3 || len(page.Items) != 3 {
				t.Fatalf("combined page=%+v err=%v", page, err)
			}
			broken.Store(true)
			page, err = g.FetchAssignedPage(ctx, apiKind, 1, 10)
			if err != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].ID != "9" {
				t.Fatalf("web fallback=%+v err=%v", page, err)
			}
			broken.Store(false)
			page, err = g.FetchAssignedPage(ctx, apiKind, 1, 10)
			if err != nil || len(page.Items) != 1 || page.Items[0].ID != "31" {
				t.Fatalf("API recovery=%+v err=%v", page, err)
			}
		})
	}
}

// 任务 API 首页返回空时用网页复核，避免任务从列表里消失。
func TestGatewayFallsBackToWebWhenTaskAPIIsEmpty(t *testing.T) {
	fake := &fakeZentao{forceV22API: true, emptyTaskAPI: true}
	gateway := startAPIGateway(t, fake)
	result, err := gateway.FetchRecentItems(context.Background(), 10)
	if err != nil {
		t.Fatalf("FetchRecentItems: %v", err)
	}
	if result.Totals[domain.ItemTask] != 1 {
		t.Fatalf("task total = %d, want 1", result.Totals[domain.ItemTask])
	}
	found := false
	for _, item := range result.Items {
		if item.Type == domain.ItemTask && item.ID == "9" {
			found = true
		}
	}
	if !found {
		t.Fatalf("task:9 missing from recent items: %#v", result.Items)
	}
}
