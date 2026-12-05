package zentao

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"chandao/zentaotray/internal/application"
	"chandao/zentaotray/internal/domain"
)

func TestServiceLoginDetectsEditionOnce(t *testing.T) {
	emptyTasks := readAssignedFixture(t, "assigned_tasks_empty_enterprise.html")
	tests := []struct {
		name              string
		edition           string
		enterpriseBody    string
		enterpriseAltBody string
		standardBody      string
		wantEdition       string
		wantEnterprise    int32
		wantStandard      int32
	}{
		{name: "auto enterprise", edition: EditionAuto, enterpriseBody: string(emptyTasks), wantEdition: EditionEnterprise, wantEnterprise: 1},
		// 第一种写法只返回首页壳、第二种能解析出任务页：仍判为企业版。
		{name: "auto enterprise via second path style", edition: EditionAuto, enterpriseBody: enterpriseHomepageShell, enterpriseAltBody: string(emptyTasks), wantEdition: EditionEnterprise, wantEnterprise: 2},
		// 两种写法都认不出任务列表，才轮到普通版的 query 形态。
		{name: "auto standard fallback", edition: EditionAuto, enterpriseBody: enterpriseHomepageShell, standardBody: serviceAssignedPage("task", 0), wantEdition: EditionStandard, wantEnterprise: 2, wantStandard: 1},
		{name: "manual enterprise skips detection", edition: EditionEnterprise, wantEdition: EditionEnterprise},
		{name: "manual standard skips detection", edition: EditionStandard, wantEdition: EditionStandard},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var loginRequests, enterpriseRequests, standardRequests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case isRefreshRandomRequest(r):
					fmt.Fprint(w, "123456")
				case isLoginRequest(r):
					loginRequests.Add(1)
					http.SetCookie(w, &http.Cookie{Name: "zentaosid", Value: "test-session", Path: "/biz/"})
					fmt.Fprint(w, `{"result":"success"}`)
				case isEnterpriseAssignedRequest(r, "task"):
					enterpriseRequests.Add(1)
					if loginRequests.Load() != 1 {
						t.Error("edition detection ran before login completed")
					}
					if cookie, err := r.Cookie("zentaosid"); err != nil || cookie.Value != "test-session" {
						t.Errorf("detection cookie = %v, %v", cookie, err)
					}
					if isEnterpriseAltAssignedRequest(r, "task") {
						fmt.Fprint(w, tt.enterpriseAltBody)
						return
					}
					fmt.Fprint(w, tt.enterpriseBody)
				case isServiceAssignedRequest(r, "task"):
					standardRequests.Add(1)
					if loginRequests.Load() != 1 {
						t.Error("edition detection ran before login completed")
					}
					fmt.Fprint(w, tt.standardBody)
				default:
					t.Errorf("unexpected request: %s", r.URL.RequestURI())
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			client, err := New(server.URL+"/biz/", "test-user", "test-password")
			if err != nil {
				t.Fatal(err)
			}
			client.Edition = tt.edition
			service := NewService(client)
			if err := service.Login(context.Background()); err != nil {
				t.Fatalf("Service.Login: %v", err)
			}
			if err := client.DetectEdition(context.Background()); err != nil {
				t.Fatalf("repeated DetectEdition: %v", err)
			}
			if client.Edition != tt.wantEdition || loginRequests.Load() != 1 ||
				enterpriseRequests.Load() != tt.wantEnterprise || standardRequests.Load() != tt.wantStandard {
				t.Fatalf("edition = %q, login/enterprise/standard requests = %d/%d/%d", client.Edition, loginRequests.Load(), enterpriseRequests.Load(), standardRequests.Load())
			}
		})
	}
}

func TestServiceFetchAssignedPageUsesEnterpriseURL(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		want := "/biz/my-task-assignedTo-0-id_desc-0-10-1.html"
		if r.URL.RequestURI() != want {
			t.Errorf("request = %q, want %q", r.URL.RequestURI(), want)
		}
		fmt.Fprint(w, serviceAssignedPage("task", 1, serviceTestItem{ID: "101", Title: "企业版任务", Status: "wait"}))
	}))
	defer server.Close()
	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	client.Edition = EditionEnterprise
	items, total, err := NewService(client).fetchAssignedPage(context.Background(), domain.ItemTask, 1, 10, "id_desc")
	if err != nil || total != 1 || len(items) != 1 {
		t.Fatalf("fetchAssignedPage = %#v, %d, %v", items, total, err)
	}
}

func TestServiceFetchAssignedPageIncludesFinishedAndReturnsTotal(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("recPerPage"); got != "10" {
			t.Errorf("recPerPage = %q, want 10", got)
		}
		fmt.Fprint(w, serviceAssignedPage("task", 25, serviceTestItems(1, 10, "done")...))
	}))
	defer server.Close()
	client, err := New(server.URL+"/biz/", "tester", "secret")
	if err != nil {
		t.Fatal(err)
	}
	items, total, err := NewService(client).fetchAssignedPage(context.Background(), domain.ItemTask, 1, 10, "id_desc")
	if err != nil {
		t.Fatal(err)
	}
	if total != 25 || len(items) != 10 || items[0].Status != "done" {
		t.Fatalf("items = %#v, total = %d", items, total)
	}
}

func TestServiceAggregatesAllTaskAndBugPages(t *testing.T) {
	var mu sync.Mutex
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pageID := r.URL.Query().Get("pageID")
		if got := r.URL.Query().Get("recPerPage"); got != "100" {
			t.Errorf("recPerPage = %q, want 100", got)
		}
		mu.Lock()
		requests = append(requests, r.URL.RequestURI())
		mu.Unlock()

		switch {
		case isServiceAssignedRequest(r, "task"):
			firstPage := serviceTestItems(1, 100, "done")
			firstPage[99] = serviceTestItem{ID: "100", Title: "第一页任务", Status: "wait"}
			if pageID == "1" {
				fmt.Fprint(w, serviceAssignedPage("task", 101, firstPage...))
				return
			}
			if pageID == "2" {
				fmt.Fprint(w, serviceAssignedPage("task", 101, serviceTestItem{ID: "101", Title: "第二页任务", Status: "doing"}))
				return
			}
		case isServiceAssignedRequest(r, "bug"):
			firstPage := serviceTestItems(1, 100, "resolved")
			firstPage[99] = serviceTestItem{ID: "100", Title: "第一页缺陷", Status: "active"}
			if pageID == "1" {
				fmt.Fprint(w, serviceAssignedPage("bug", 101, firstPage...))
				return
			}
			if pageID == "2" {
				fmt.Fprint(w, serviceAssignedPage("bug", 101, serviceTestItem{ID: "101", Title: "第二页缺陷", Status: "active"}))
				return
			}
		case isServiceAssignedRequest(r, "story"):
			fmt.Fprint(w, serviceAssignedPage("story", 0))
			return
		}
		t.Errorf("unexpected request: %s", r.URL.String())
		http.NotFound(w, r)
	}))
	defer server.Close()

	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	items, err := NewService(client).FetchAssignedItems(context.Background())
	if err != nil {
		t.Fatalf("FetchAssignedItems: %v", err)
	}
	var keys []string
	for _, item := range items {
		keys = append(keys, item.Key())
	}
	wantKeys := []string{"bug:100", "bug:101", "task:100", "task:101"}
	if !reflect.DeepEqual(keys, wantKeys) {
		t.Fatalf("item keys = %v, want %v", keys, wantKeys)
	}
	mu.Lock()
	defer mu.Unlock()
	wantRequests := []string{
		"/biz/index.php?m=my&f=task&browseType=assignedTo&param=0&orderBy=id_desc&recTotal=0&recPerPage=100&pageID=1",
		"/biz/index.php?m=my&f=task&browseType=assignedTo&param=0&orderBy=id_desc&recTotal=0&recPerPage=100&pageID=2",
		"/biz/index.php?m=my&f=bug&browseType=assignedTo&param=0&orderBy=id_desc&recTotal=0&recPerPage=100&pageID=1",
		"/biz/index.php?m=my&f=bug&browseType=assignedTo&param=0&orderBy=id_desc&recTotal=0&recPerPage=100&pageID=2",
		"/biz/index.php?m=my&f=story&browseType=assignedTo&param=0&orderBy=id_desc&recTotal=0&recPerPage=100&pageID=1",
	}
	if !reflect.DeepEqual(requests, wantRequests) {
		t.Fatalf("requests = %v, want %v", requests, wantRequests)
	}
}

func TestServiceRejectsIncompletePageWithConstantRecTotal(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if got := r.URL.Query().Get("recPerPage"); got != "100" {
			t.Errorf("recPerPage = %q, want 100", got)
		}
		switch {
		case isServiceAssignedRequest(r, "task"):
			switch r.URL.Query().Get("pageID") {
			case "1":
				fmt.Fprint(w, serviceAssignedPage("task", 2, serviceTestItem{ID: "101", Title: "第一页任务", Status: "wait"}))
				return
			case "2":
				fmt.Fprint(w, serviceAssignedPage("task", 2, serviceTestItem{ID: "102", Title: "第二页任务", Status: "doing"}))
				return
			}
		case isServiceAssignedRequest(r, "bug"):
			fmt.Fprint(w, serviceAssignedPage("bug", 0))
			return
		case isServiceAssignedRequest(r, "story"):
			fmt.Fprint(w, serviceAssignedPage("story", 0))
			return
		}
		t.Errorf("unexpected request after the complete second page: %s", r.URL.String())
		http.NotFound(w, r)
	}))
	defer server.Close()

	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	items, err := NewService(client).FetchAssignedItems(context.Background())
	if items != nil {
		t.Fatalf("items = %#v, want nil for an incomplete page", items)
	}
	if !errors.Is(err, ErrIncompletePage) || !strings.Contains(err.Error(), "page 1 expected 2 rows, got 1") {
		t.Fatalf("error = %v, want an explicit incomplete-page error", err)
	}
	if got := requests.Load(); got != 1 {
		t.Errorf("requests = %d, want 1 because page 1 is incomplete", got)
	}
}

// 需求列表在服务端只渲染 20 行（recPerPage=100 不生效，任务/Bug 正常）：
// 全量抓取必须按实测行数重翻，否则会按 100 行一格跳过第 21-100 行。
func TestServiceRepagesWithServerPageSizeWhenFewerRowsRendered(t *testing.T) {
	const total = 120
	const serverPageSize = 20
	var mu sync.Mutex
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		pageID, err := strconv.Atoi(query.Get("pageID"))
		if err != nil || pageID <= 0 {
			t.Errorf("pageID = %q", query.Get("pageID"))
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		if query.Get("f") == "story" {
			requests = append(requests, query.Get("recPerPage")+"@"+query.Get("pageID"))
		}
		mu.Unlock()
		switch {
		case isServiceAssignedRequest(r, "story"):
			// 服务端固定每页 20 行，recPerPage 要 100 也不给。
			first := (pageID-1)*serverPageSize + 1
			items := make([]serviceTestItem, 0, serverPageSize)
			for id := first; id < first+serverPageSize && id <= total; id++ {
				items = append(items, serviceTestItem{ID: strconv.Itoa(id), Title: "需求" + strconv.Itoa(id), Status: "active"})
			}
			fmt.Fprint(w, serviceAssignedPage("story", total, items...))
			return
		case isServiceAssignedRequest(r, "task"):
			fmt.Fprint(w, serviceAssignedPage("task", 0))
			return
		case isServiceAssignedRequest(r, "bug"):
			fmt.Fprint(w, serviceAssignedPage("bug", 0))
			return
		}
		t.Errorf("unexpected request: %s", r.URL.String())
		http.NotFound(w, r)
	}))

	defer server.Close()

	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	items, err := NewService(client).FetchAssignedItems(context.Background())
	if err != nil {
		t.Fatalf("FetchAssignedItems: %v", err)
	}
	if len(items) != total {
		t.Fatalf("collected %d items, want %d", len(items), total)
	}
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		seen[item.ID] = true
	}
	for id := 1; id <= total; id++ {
		if !seen[strconv.Itoa(id)] {
			t.Fatalf("story %d missing: rows 21-100 would be skipped by a 100-row stride", id)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	want := []string{"100@1"}
	for pageID := 1; pageID <= total/serverPageSize; pageID++ {
		want = append(want, fmt.Sprintf("%d@%d", serverPageSize, pageID))
	}
	if !reflect.DeepEqual(requests, want) {
		t.Fatalf("requests = %v, want %v", requests, want)
	}
}

func TestServiceDiscardsPartialSnapshotOnLaterFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case isServiceAssignedRequest(r, "task"):
			fmt.Fprint(w, serviceAssignedPage("task", 1, serviceTestItem{ID: "101", Title: "完整任务", Status: "wait"}))
		case isServiceAssignedRequest(r, "bug"):
			if r.URL.Query().Get("pageID") == "1" {
				firstPage := serviceTestItems(1, 100, "resolved")
				firstPage[99] = serviceTestItem{ID: "100", Title: "部分缺陷", Status: "active"}
				fmt.Fprint(w, serviceAssignedPage("bug", 101, firstPage...))
				return
			}
			http.Error(w, "failure", http.StatusInternalServerError)
		default:
			t.Errorf("unexpected request: %s", r.URL.String())
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	items, err := NewService(client).FetchAssignedItems(context.Background())
	if items != nil {
		t.Fatalf("items = %#v, want nil after a later page fails", items)
	}
	if err == nil || !strings.Contains(err.Error(), "HTTP status 500") {
		t.Fatalf("error = %v, want the later page failure", err)
	}
}

func TestServiceStopsAfterMaximumPageCount(t *testing.T) {
	var taskRequests atomic.Int32
	var bugRequests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isServiceAssignedRequest(r, "task") {
			taskRequests.Add(1)
			fmt.Fprint(w, serviceAssignedPage("task", maxServicePages*serviceRecPerPage+1, serviceTestItems(1, serviceRecPerPage, "wait")...))
			return
		}
		if isServiceAssignedRequest(r, "bug") {
			bugRequests.Add(1)
			fmt.Fprint(w, serviceAssignedPage("bug", 0))
			return
		}
		t.Errorf("unexpected request: %s", r.URL.String())
		http.NotFound(w, r)
	}))
	defer server.Close()

	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	items, err := NewService(client).FetchAssignedItems(context.Background())
	if items != nil {
		t.Fatalf("items = %#v, want nil when the page guard is reached", items)
	}
	if !errors.Is(err, ErrPageLimitExceeded) {
		t.Fatalf("error = %v, want an explicit page-budget limit error", err)
	}
	if got := taskRequests.Load(); got != maxServicePages {
		t.Errorf("task requests = %d, want %d", got, maxServicePages)
	}
	if got := bugRequests.Load(); got != 0 {
		t.Errorf("bug requests = %d, want 0", got)
	}
}

func TestFetchPagesRejectsOversizedSnapshot(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "page")
	}))
	defer server.Close()
	client, err := New(server.URL+"/biz/", "tester", "secret")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	service := NewService(client)
	parse := func([]byte, string) ([]domain.Item, error) {
		return make([]domain.Item, maxServiceItems+1), nil
	}
	if _, err := service.fetchPages(context.Background(), domain.ItemTask, parse); !errors.Is(err, ErrSnapshotTooLarge) {
		t.Fatalf("fetchPages() error = %v, want ErrSnapshotTooLarge", err)
	}
}

func TestServiceIgnoresIdenticalDuplicateItems(t *testing.T) {
	item := serviceTestItem{ID: "101", Title: "重复出现的相同任务", Status: "wait"}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case isServiceAssignedRequest(r, "task"):
			firstPage := serviceTestItems(1, 100, "resolved")
			firstPage[99] = item
			fmt.Fprint(w, serviceAssignedPage("task", 101, firstPage...))
		case isServiceAssignedRequest(r, "bug"):
			fmt.Fprint(w, serviceAssignedPage("bug", 0))
		case isServiceAssignedRequest(r, "story"):
			fmt.Fprint(w, serviceAssignedPage("story", 0))
		default:
			t.Errorf("unexpected request: %s", r.URL.String())
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	items, err := NewService(client).FetchAssignedItems(context.Background())
	if err != nil {
		t.Fatalf("FetchAssignedItems: %v", err)
	}
	if len(items) != 1 || items[0].Key() != "task:101" {
		t.Fatalf("items = %#v, want one identical task", items)
	}
}

func TestServiceRejectsConflictingDuplicateItems(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isServiceAssignedRequest(r, "bug") {
			fmt.Fprint(w, serviceAssignedPage("bug", 0))
			return
		}
		if isServiceAssignedRequest(r, "story") {
			fmt.Fprint(w, serviceAssignedPage("story", 0))
			return
		}
		if !isServiceAssignedRequest(r, "task") {
			t.Errorf("unexpected request: %s", r.URL.String())
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("pageID") == "1" {
			firstPage := serviceTestItems(1, 100, "resolved")
			firstPage[99] = serviceTestItem{ID: "101", Title: "任务版本一", Status: "wait"}
			fmt.Fprint(w, serviceAssignedPage("task", 101, firstPage...))
			return
		}
		firstPage := serviceTestItems(1, 100, "resolved")
		firstPage[99] = serviceTestItem{ID: "101", Title: "任务版本二", Status: "doing"}
		fmt.Fprint(w, serviceAssignedPage("task", 101, firstPage...))
	}))
	defer server.Close()

	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	items, err := NewService(client).FetchAssignedItems(context.Background())
	if items != nil {
		t.Fatalf("items = %#v, want nil for conflicting duplicates", items)
	}
	if !errors.Is(err, ErrConflictingDuplicate) || !strings.Contains(err.Error(), "task:101") {
		t.Fatalf("error = %v, want a clear task:101 conflict", err)
	}
}

func TestServiceMapsSessionExpiryAndDiscardsTasks(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case isServiceAssignedRequest(r, "task"):
			fmt.Fprint(w, serviceAssignedPage("task", 1, serviceTestItem{ID: "101", Title: "已获取任务", Status: "wait"}))
		case isServiceAssignedRequest(r, "bug"):
			fmt.Fprint(w, `<html><form method="post"><input name="account"><input type="password" name="password"></form></html>`)
		default:
			t.Errorf("unexpected request: %s", r.URL.String())
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	items, err := NewService(client).FetchAssignedItems(context.Background())
	if items != nil {
		t.Fatalf("items = %#v, want nil on session expiry", items)
	}
	if !errors.Is(err, application.ErrSessionExpired) {
		t.Fatalf("error = %v, want application.ErrSessionExpired", err)
	}
}

// Exercise the real HTTP gateway through the controller, including save/cursor semantics.
func TestRefreshPreservesBaselineOnIncompleteStory(t *testing.T) {
	var incomplete atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		kind := r.URL.Query().Get("f")
		switch {
		case isRefreshRandomRequest(r):
			fmt.Fprint(w, "12")
		case isLoginRequest(r):
			fmt.Fprint(w, `{"result":"success"}`)
		case isEnterpriseAssignedRequest(r, "task"):
			fmt.Fprint(w, enterpriseHomepageShell)
		case kind == "story" && incomplete.Load():
			fmt.Fprint(w, serviceAssignedPage(kind, 2))
		case kind == "story":
			fmt.Fprint(w, serviceAssignedPage(kind, 1, serviceTestItem{"1", "需求", "active"}))
		default:
			fmt.Fprint(w, serviceAssignedPage(kind, 0))
		}
	}))
	defer server.Close()
	client, err := New(server.URL+"/biz/", "tester", "secret")
	if err != nil {
		t.Fatal(err)
	}
	store := &loadTestStore{snapshot: application.DefaultSnapshot()}
	controller, err := application.NewController(context.Background(), NewService(client), store, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := controller.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	baseline := store.current()
	if len(baseline.Items) != 1 {
		t.Fatalf("baseline missing story: %v", baseline.Items)
	}
	incomplete.Store(true)
	if _, err := controller.Refresh(context.Background()); !errors.Is(err, ErrIncompletePage) {
		t.Fatalf("incremental error = %v", err)
	}
	if store.saves != 1 || !reflect.DeepEqual(baseline, controller.CurrentSnapshot()) || !reflect.DeepEqual(baseline, store.current()) {
		t.Fatal("incomplete refresh changed baseline or cursor")
	}
	items, err := NewService(client).FetchAssignedItems(context.Background())
	if items != nil || !errors.Is(err, ErrIncompletePage) {
		t.Fatalf("incomplete full snapshot = %v, %v", items, err)
	}
}

func TestRefreshFallsBackWhenStoryIncrementExceedsBudget(t *testing.T) {
	var deltaPages, fullPages, taskPageRequests atomic.Int32
	page := serviceAssignedPage("story", (incrementalPageBudget+1)*serviceRecPerPage, serviceTestItems(1, serviceRecPerPage, "active")...)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		kind := r.URL.Query().Get("f")
		switch {
		case isRefreshRandomRequest(r):
			fmt.Fprint(w, "12")
		case isLoginRequest(r):
			fmt.Fprint(w, `{"result":"success"}`)
		case isEnterpriseAssignedRequest(r, "task"):
			fmt.Fprint(w, enterpriseHomepageShell)
		case r.URL.Query().Get("orderBy") == "id_desc":
			if kind == "task" && taskPageRequests.Add(1) == 1 {
				fmt.Fprint(w, serviceAssignedPage(kind, 0))
				return
			}
			fullPages.Add(1)
			fmt.Fprint(w, serviceAssignedPage(kind, 0))
		case kind == "story":
			deltaPages.Add(1)
			fmt.Fprint(w, page)
		default:
			fmt.Fprint(w, serviceAssignedPage(kind, 0))
		}
	}))
	defer server.Close()
	client, err := New(server.URL+"/biz/", "tester", "secret")
	if err != nil {
		t.Fatal(err)
	}
	base := application.DefaultSnapshot()
	base.Initialized, base.LastSuccess = true, time.Unix(100, 0)
	store := &loadTestStore{snapshot: base}
	controller, err := application.NewController(context.Background(), NewService(client), store, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = controller.Refresh(context.Background())
	if err != nil || deltaPages.Load() != incrementalPageBudget || fullPages.Load() != 3 || store.saves != 1 || len(store.current().Items) != 0 {
		t.Fatalf("refresh: %v; delta/full pages %d/%d, saves %d", err, deltaPages.Load(), fullPages.Load(), store.saves)
	}
}

// isEnterpriseAssignedRequest 匹配企业版伪静态指派列表路径。禅道按位置读取
// 路径参数（/biz/my-task-assignedTo-0-id_desc-0-100-1.html），不能带 key= 前缀；
// 企业版必须走伪静态形态：query 形态会让服务端丢掉 recPerPage。
func isEnterpriseAssignedRequest(r *http.Request, method string) bool {
	return strings.HasPrefix(r.URL.Path, "/biz/my-"+method+"-assignedTo-") &&
		strings.HasSuffix(r.URL.Path, ".html")
}

// isEnterpriseAltAssignedRequest 匹配不带 $param 位的另一种企业版写法
// （/biz/my-task-assignedTo-id_desc-0-100-1.html）。
func isEnterpriseAltAssignedRequest(r *http.Request, method string) bool {
	return strings.HasPrefix(r.URL.Path, "/biz/my-"+method+"-assignedTo-id_desc-")
}

func isServiceAssignedRequest(r *http.Request, method string) bool {
	return r.URL.Path == "/biz/index.php" &&
		r.URL.Query().Get("m") == "my" &&
		r.URL.Query().Get("f") == method &&
		r.URL.Query().Get("browseType") == "assignedTo"
}

type serviceTestItem struct {
	ID     string
	Title  string
	Status string
}

func serviceTestItems(firstID, count int, status string) []serviceTestItem {
	items := make([]serviceTestItem, count)
	for index := range items {
		id := fmt.Sprint(firstID + index)
		items[index] = serviceTestItem{ID: id, Title: "列表项 " + id, Status: status}
	}
	return items
}

func serviceAssignedPage(itemType string, total int, items ...serviceTestItem) string {
	tableID := "tasktable"
	switch itemType {
	case "bug":
		tableID = "bugList"
	case "story":
		tableID = "storyList"
	}
	var body string
	for _, item := range items {
		body += fmt.Sprintf(`<tr data-id="%s"><td class="c-name"><a href="/biz/%s-view-%s.html">%s</a></td><td class="c-status">%s</td><td class="c-project">示例项目</td><td class="c-lastEditedDate">2026-11-27</td></tr>`,
			item.ID, itemType, item.ID, item.Title, item.Status)
	}
	return fmt.Sprintf(`<input id="recTotal" value="%d"><input id="recPerPage" value="100"><table id="%s"><tbody>%s</tbody></table>`, total, tableID, body)
}

// TestServiceMapsActionSessionExpiryForController 操作页返回登录页时必须
// 映射为应用层会话过期，控制器才会重登录并重试。
func TestServiceMapsActionSessionExpiryForController(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isRefreshRandomRequest(r) {
			fmt.Fprint(w, "123456")
			return
		}
		if isLoginRequest(r) {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"result":"success"}`)
			return
		}
		fmt.Fprint(w, `<html><body><form id="loginForm" action="/biz/user-login.html" method="post"><input name="account"><input name="password"></form></body></html>`)
	}))
	defer server.Close()
	client, err := New(server.URL+"/biz/", "tester", "secret")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	err = NewService(client).RunItemAction(context.Background(), domain.ItemTask, "108", "start")
	if !errors.Is(err, application.ErrSessionExpired) {
		t.Fatalf("RunItemAction error = %v, want application session expiry", err)
	}
}

// 企业版伪静态路径有两种写法：第一种只拿到服务端出错后的空页（参数错位时
// 服务端把 "0" 当排序字段）就换第二种；成功后记住，之后该类别直接用第二种。
func TestServiceEnterpriseFallsBackToSecondPathStyle(t *testing.T) {
	var mu sync.Mutex
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.URL.Path)
		mu.Unlock()
		if isEnterpriseAltAssignedRequest(r, "bug") {
			fmt.Fprint(w, serviceAssignedPage("bug", 1, serviceTestItem{"312124", "登录超时", "active"}))
			return
		}
		if !isEnterpriseAssignedRequest(r, "bug") {
			t.Errorf("unexpected request: %s", r.URL.String())
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	client.Edition = EditionEnterprise
	service := NewService(client)
	for round := 0; round < 2; round++ {
		items, total, err := service.fetchAssignedPage(context.Background(), domain.ItemBug, 1, 10, "id_desc")
		if err != nil || total != 1 || len(items) != 1 || items[0].ID != "312124" {
			t.Fatalf("round %d: fetchAssignedPage = %#v, %d, %v", round, items, total, err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	want := []string{
		"/biz/my-bug-assignedTo-0-id_desc-0-10-1.html",
		"/biz/my-bug-assignedTo-id_desc-0-10-1.html",
		"/biz/my-bug-assignedTo-id_desc-0-10-1.html",
	}
	if !reflect.DeepEqual(requests, want) {
		t.Fatalf("requests = %v, want %v", requests, want)
	}
}

// 两种写法都给不出结构正确的页面时如实报错，不能当成「该类没有事项」。
func TestServiceEnterpriseReportsWhenNoPathStyleWorks(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "")
	}))
	defer server.Close()
	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	client.Edition = EditionEnterprise
	items, total, err := NewService(client).fetchAssignedPage(context.Background(), domain.ItemBug, 1, 10, "id_desc")
	if items != nil || total != 0 || !errors.Is(err, ErrUnexpectedStructure) {
		t.Fatalf("fetchAssignedPage = %#v, %d, %v, want a structure error", items, total, err)
	}
}

// 行数不足是正常页面（服务端页大小不同）的信号，不是写法不匹配：不能因此
// 去换另一种写法，交给调用方按页大小重翻。
func TestServiceEnterpriseKeepsIncompletePageOffStyleFallback(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if !isEnterpriseAssignedRequest(r, "story") || isEnterpriseAltAssignedRequest(r, "story") {
			t.Errorf("unexpected request: %s", r.URL.String())
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, serviceAssignedPage("story", 100, serviceTestItems(1, 20, "active")...))
	}))
	defer server.Close()
	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	client.Edition = EditionEnterprise
	_, _, err = NewService(client).fetchAssignedPage(context.Background(), domain.ItemStory, 1, 100, "id_desc")
	if !errors.Is(err, ErrIncompletePage) {
		t.Fatalf("fetchAssignedPage error = %v, want ErrIncompletePage", err)
	}
	if requests.Load() != 1 {
		t.Fatalf("requests = %d, want 1 (no second path style)", requests.Load())
	}
}

// 会话失效与写法无关：不能靠换写法重试，直接报会话过期让上层重新登录。
func TestServiceEnterpriseSessionExpirySkipsOtherPathStyle(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		fmt.Fprint(w, legacyLoginRedirect)
	}))
	defer server.Close()
	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	client.Edition = EditionEnterprise
	_, _, err = NewService(client).fetchAssignedPage(context.Background(), domain.ItemBug, 1, 10, "id_desc")
	if !errors.Is(err, application.ErrSessionExpired) {
		t.Fatalf("fetchAssignedPage error = %v, want ErrSessionExpired", err)
	}
	if requests.Load() != 1 {
		t.Fatalf("requests = %d, want 1 (no retry on session expiry)", requests.Load())
	}
}

// 「我的」列表解析失败要带上解析标记：界面才会提示「解析失败」，而不是把它
// 兜底成「网络连接异常」。
func TestServiceMyWorkParseFailureIsClassifiedAsParseFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<div zui-create-dtable="{&quot;data&quot;:[{&quot;title&quot;:&quot;没有编号的行&quot;}],&quot;recTotal&quot;:1,&quot;recPerPage&quot;:20}"></div>`)
	}))
	defer server.Close()
	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	items, err := NewService(client).FetchMyWorkItems(context.Background(), domain.ItemBug)
	if err == nil || !errors.Is(err, ErrParse) || !errors.Is(err, ErrUnexpectedStructure) {
		t.Fatalf("FetchMyWorkItems = %#v, %v, want a parse failure", items, err)
	}
}

// 「待我评审」是 my::story 的 reviewBy 浏览方式：企业版按位置写成
// my-story-reviewBy-0-id_desc-{总数}-{页大小}-{页码}.html，普通版按名字传参。
func TestServiceFetchReviewItems(t *testing.T) {
	listPage := `<div zui-create-dtable="{&quot;data&quot;:[{&quot;id&quot;:2340,&quot;title&quot;:&quot;待我评审的需求&quot;,&quot;status&quot;:&quot;评审中&quot;,&quot;rawStatus&quot;:&quot;reviewing&quot;,&quot;productName&quot;:&quot;示例产品&quot;}],&quot;recTotal&quot;:1,&quot;recPerPage&quot;:100}"></div>`
	for _, tc := range []struct {
		name     string
		edition  string
		wantPath string
	}{
		{"企业版", EditionEnterprise, "/biz/my-story-reviewBy-0-id_desc-0-100-1.html"},
		{"普通版", EditionStandard, "/biz/index.php?m=my&f=story&browseType=reviewBy&param=0&orderBy=id_desc&recTotal=0&recPerPage=100&pageID=1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, requests := myWorkRequests(t, func(w http.ResponseWriter, r *http.Request, page, perPage int) {
				if r.URL.RequestURI() != tc.wantPath {
					t.Errorf("unexpected request: %s", r.URL.RequestURI())
					http.NotFound(w, r)
					return
				}
				fmt.Fprint(w, listPage)
			})
			client, err := New(server.URL+"/biz/", "test-user", "test-password")
			if err != nil {
				t.Fatal(err)
			}
			client.Edition = tc.edition
			items, err := NewService(client).FetchReviewItems(context.Background())
			if err != nil {
				t.Fatalf("FetchReviewItems: %v", err)
			}
			if len(items) != 1 || items[0].ID != "2340" || items[0].Status != "reviewing" || items[0].Type != domain.ItemStory {
				t.Fatalf("items = %#v", items)
			}
			if len(*requests) != 1 {
				t.Fatalf("requests = %#v, want only %q", *requests, tc.wantPath)
			}
		})
	}
}

// myWorkBugTable 生成「我的 Bug」列表页：企业版真实结构没有状态列，总数与
// 页大小写在隐藏域里。
func myWorkBugTable(firstID, rows, total, perPage int) string {
	var body strings.Builder
	for index := 0; index < rows; index++ {
		id := firstID + index
		fmt.Fprintf(&body, `<tr><td class="c-id">%d</td><td><a href="/biz/bug-view-%d.html">Bug %d</a></td><td class="c-product">示例产品</td></tr>`, id, id, id)
	}
	fmt.Fprintf(&body, `<input id="recTotal" value="%d"><input id="recPerPage" value="%d">`, total, perPage)
	return `<table id="bugList"><thead><tr><th class="c-id">ID</th><th>Bug标题</th><th class="c-product">所属产品</th></tr></thead><tbody>` +
		body.String() + `</tbody></table>`
}

func myWorkRequests(t *testing.T, handler func(http.ResponseWriter, *http.Request, int, int)) (*httptest.Server, *[]string) {
	t.Helper()
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.URL.RequestURI())
		query := r.URL.Query()
		page, _ := strconv.Atoi(query.Get("pageID"))
		perPage, _ := strconv.Atoi(query.Get("recPerPage"))
		handler(w, r, page, perPage)
	}))
	t.Cleanup(server.Close)
	return server, &requests
}

// 「我的」列表按页读到总数为止：请求 100 行一页，服务端照办时 150 条两次
// 请求取完，而不是只给首页的 20 条。
func TestServiceMyWorkItemsReadEveryPage(t *testing.T) {
	server, requests := myWorkRequests(t, func(w http.ResponseWriter, r *http.Request, page, perPage int) {
		switch {
		case page == 1 && perPage == 100:
			fmt.Fprint(w, myWorkBugTable(1, 100, 150, 100))
		case page == 2 && perPage == 100:
			fmt.Fprint(w, myWorkBugTable(101, 50, 150, 100))
		default:
			t.Errorf("unexpected request: %s", r.URL.RequestURI())
			http.NotFound(w, r)
		}
	})
	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	items, err := NewService(client).FetchMyWorkItems(context.Background(), domain.ItemBug)
	if err != nil {
		t.Fatalf("FetchMyWorkItems: %v", err)
	}
	if len(items) != 150 || items[0].ID != "1" || items[149].ID != "150" {
		t.Fatalf("items = %d (%s … %s), want 150 (1 … 150)", len(items), items[0].ID, items[len(items)-1].ID)
	}
	if items[0].Status != "active" {
		t.Fatalf("status = %q, want inferred active", items[0].Status)
	}
	want := []string{
		"/biz/index.php?m=my&f=work&mode=bug&browseType=assignedTo&param=0&orderBy=id_desc&recTotal=0&recPerPage=100&pageID=1",
		"/biz/index.php?m=my&f=work&mode=bug&browseType=assignedTo&param=0&orderBy=id_desc&recTotal=0&recPerPage=100&pageID=2",
	}
	if !reflect.DeepEqual(*requests, want) {
		t.Fatalf("requests = %#v, want %#v", *requests, want)
	}
}

// 服务端不按请求的 100 行、仍按自己的 20 行一页渲染时，按实测页大小从头重翻：
// 总数 21 条的最后一页也拿得到，不会因为「首页只给 20 行」而报错或漏掉。
func TestServiceMyWorkItemsAdaptsToServerPageSize(t *testing.T) {
	server, requests := myWorkRequests(t, func(w http.ResponseWriter, r *http.Request, page, perPage int) {
		switch {
		case page == 1:
			fmt.Fprint(w, myWorkBugTable(1, 20, 21, 20))
		case page == 2 && perPage == 20:
			fmt.Fprint(w, myWorkBugTable(21, 1, 21, 20))
		default:
			t.Errorf("unexpected request: %s", r.URL.RequestURI())
			http.NotFound(w, r)
		}
	})
	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	items, err := NewService(client).FetchMyWorkItems(context.Background(), domain.ItemBug)
	if err != nil {
		t.Fatalf("FetchMyWorkItems: %v", err)
	}
	if len(items) != 21 || items[20].ID != "21" {
		t.Fatalf("items = %d, want 21 ending with #21", len(items))
	}
	want := []string{"recPerPage=100&pageID=1", "recPerPage=20&pageID=1", "recPerPage=20&pageID=2"}
	if len(*requests) != len(want) {
		t.Fatalf("requests = %#v, want %#v", *requests, want)
	}
	for index, suffix := range want {
		if !strings.HasSuffix((*requests)[index], suffix) {
			t.Fatalf("request %d = %q, want it to end with %q", index, (*requests)[index], suffix)
		}
	}
}

// 带分页参数的路径换不来列表（服务端不认这种写法、返回首页）时，退回不带
// 参数的首页：只给服务端默认的一页，但不报错；之后的读取直接走首页。
func TestServiceMyWorkItemsFallsBackToBarePage(t *testing.T) {
	var listRequests atomic.Int32
	server, requests := myWorkRequests(t, func(w http.ResponseWriter, r *http.Request, page, perPage int) {
		switch {
		case r.URL.Query().Has("browseType"):
			// 路由不认参数时落到的首页：没有列表，也没有登录表单。
			fmt.Fprint(w, `<html><body><div id="mainMenu"><a href="/biz/my-index.html">我的地盘</a></div></body></html>`)
		case r.URL.Path == "/biz/index.php" && r.URL.Query().Get("mode") == "bug":
			listRequests.Add(1)
			fmt.Fprint(w, myWorkBugTable(1, 20, 21, 20))
		default:
			t.Errorf("unexpected request: %s", r.URL.RequestURI())
			http.NotFound(w, r)
		}
	})
	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	service := NewService(client)
	items, err := service.FetchMyWorkItems(context.Background(), domain.ItemBug)
	if err != nil {
		t.Fatalf("FetchMyWorkItems: %v", err)
	}
	if len(items) != 20 || items[0].ID != "1" {
		t.Fatalf("items = %d, want the first page of 20", len(items))
	}
	before := len(*requests)
	if _, err := service.FetchMyWorkItems(context.Background(), domain.ItemBug); err != nil {
		t.Fatalf("second FetchMyWorkItems: %v", err)
	}
	// 第二次不再试分页路径：一次首页请求。
	if got := len(*requests) - before; got != 1 || listRequests.Load() != 2 {
		t.Fatalf("second read made %d requests (list page fetched %d times), want 1 bare page", got, listRequests.Load())
	}
}

// 企业版「我的」列表按位置传参：my-work-{类别}-assignedTo-0-id_desc-{总数}-
// {页大小}-{页码}.html。写法与指派列表分开记，互不影响。
func TestClientMyWorkPageCandidates(t *testing.T) {
	client, err := New("https://zentao.example.invalid/biz/", "tester", "secret")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	standard, _ := New("https://zentao.example.invalid/biz/", "tester", "secret")
	standard.Edition = EditionStandard
	if got := standard.myWorkPageCandidates(domain.ItemTask, 2, 100); len(got) != 1 || got[0].path != "index.php?m=my&f=work&mode=task&browseType=assignedTo&param=0&orderBy=id_desc&recTotal=0&recPerPage=100&pageID=2" {
		t.Fatalf("standard candidates = %#v", got)
	}

	client.Edition = EditionEnterprise
	candidates := client.myWorkPageCandidates(domain.ItemTask, 2, 100)
	if len(candidates) != 2 || candidates[0].path != "my-work-task-assignedTo-0-id_desc-0-100-2.html" || candidates[0].style != assignedPathWithParam ||
		candidates[1].path != "my-work-task-assignedTo-id_desc-0-100-2.html" || candidates[1].style != assignedPathWithoutParam {
		t.Fatalf("enterprise candidates = %#v", candidates)
	}
	// 服务端认的是没有 $param 的写法：之后先试它。
	client.preferAssignedPathStyle(myWorkStyleKey(domain.ItemTask), assignedPathWithoutParam)
	if got := client.myWorkPageCandidates(domain.ItemTask, 1, 100); got[0].style != assignedPathWithoutParam {
		t.Fatalf("candidates after preference = %#v", got)
	}
	// 指派列表（my-task-…）的写法没有被「我的」列表带偏。
	if got := client.assignedPageCandidates("task", "id_desc", 1, 100); got[0].style != assignedPathWithParam {
		t.Fatalf("assigned candidates = %#v", got[0])
	}
}

// 企业版的「我的」列表：分页路径解析成功后直接用，不再多发请求；总数随
// 之后的请求带上。
func TestServiceMyWorkItemsUsesEnterprisePagedPath(t *testing.T) {
	server, requests := myWorkRequests(t, func(w http.ResponseWriter, r *http.Request, page, perPage int) {
		if r.URL.Path != "/biz/my-work-story-assignedTo-0-id_desc-0-100-1.html" {
			t.Errorf("unexpected request: %s", r.URL.RequestURI())
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `<div zui-create-dtable="{&quot;data&quot;:[{&quot;id&quot;:9,&quot;title&quot;:&quot;评审中的需求&quot;,&quot;status&quot;:&quot;reviewing&quot;}],&quot;recTotal&quot;:1,&quot;recPerPage&quot;:100}"></div>`)
	})
	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	client.Edition = EditionEnterprise
	items, err := NewService(client).FetchMyWorkItems(context.Background(), domain.ItemStory)
	if err != nil {
		t.Fatalf("FetchMyWorkItems: %v", err)
	}
	if len(items) != 1 || items[0].ID != "9" || items[0].Status != "reviewing" {
		t.Fatalf("items = %#v", items)
	}
	if len(*requests) != 1 {
		t.Fatalf("requests = %#v, want the paged path only", *requests)
	}
}
