package zentao

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"chandao/zentaotray/internal/domain"
)

// dashboardPage22With 按给定的区块拼出一张 22 的地盘页。
func dashboardPage22With(blocks ...string) string {
	return strings.ReplaceAll(dashboardPage22, "BLOCKS", strings.Join(blocks, ","))
}

// blockDashboard22 是 22 地盘页上的一份区块配置：欢迎总览、使用帮助、近期
// 项目、未完成的项目列表。
func blockDashboard22() string {
	return dashboardPage22With(
		dashboardBlock22("16", "welcome", "welcome", 0),
		dashboardBlock22("17", "guide", "guide", 0),
		dashboardBlock22("19", "project", "recentproject", 0),
		dashboardBlock22("20", "project", "project", 0),
	)
}

// listRows22 生成某一类「我的」列表页，共 count 行：任务在进行、Bug 与需求
// 在激活。
func listRows22(kind domain.ItemType, count int) string {
	rows := make([]string, 0, count)
	for index := 1; index <= count; index++ {
		status, label := "active", "激活"
		if kind == domain.ItemTask {
			status, label = "doing", "进行中"
		}
		rows = append(rows, fmt.Sprintf(`{"id":%d,"title":"%s %d","status":"%s","rawStatus":"%s"}`, index, kind, index, label, status))
	}
	return myWorkList22(rows...)
}

// myWorkList22 生成一张「我的」列表页（dtable）：总数与行数一致，只有一页。
func myWorkList22(rows ...string) string {
	return dtableAssignedPage(len(rows), 100, rows...)
}

// 22 的地盘页只有区块配置：欢迎总览与项目列表按配置里的地址各取一次，其余
// 区块不请求；三类数量以「我的」列表的实际条数为准——欢迎总览里的数字取自
// 度量库，实例没跑定时任务时全是 0。
func TestServiceFetchMyDashboardLoadsBlocks(t *testing.T) {
	welcome := welcomeBlock22With(
		welcomeNumber22("task", "任务数", "0", true),
		welcomeNumber22("bug", "BUG数", "0", true),
		welcomeNumber22("story", "研发需求数", "0", true),
	)
	server, requests := myWorkRequests(t, func(w http.ResponseWriter, r *http.Request, page, perPage int) {
		query := r.URL.Query()
		switch {
		case query.Get("m") == "my" && query.Get("f") == "index":
			fmt.Fprint(w, blockDashboard22())
		case query.Get("m") == "block" && query.Get("id") == "16":
			fmt.Fprint(w, welcome)
		case query.Get("m") == "block" && query.Get("id") == "20":
			fmt.Fprint(w, projectListBlock22)
		case query.Get("m") == "my" && query.Get("f") == "work" && query.Get("mode") == "task":
			fmt.Fprint(w, myWorkList22(
				`{"id":101,"title":"分页验证任务 1","status":"进行中","rawStatus":"doing"}`,
				`{"id":102,"title":"分页验证任务 2","status":"未开始","rawStatus":"wait"}`,
			))
		case query.Get("m") == "my" && query.Get("f") == "work" && query.Get("mode") == "bug":
			fmt.Fprint(w, listRows22(domain.ItemBug, 5))
		case query.Get("m") == "my" && query.Get("f") == "work" && query.Get("mode") == "story":
			fmt.Fprint(w, myWorkList22(`{"id":8,"title":"全链路自动调度测试需求","status":"激活","rawStatus":"active"}`))
		default:
			t.Errorf("unexpected request: %s", r.URL.RequestURI())
			http.NotFound(w, r)
		}
	})
	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	client.Edition = EditionStandard

	dashboard, err := NewService(client).FetchMyDashboard(context.Background())
	if err != nil {
		t.Fatalf("FetchMyDashboard: %v", err)
	}
	if dashboard.Date != "2026年12月06日 星期日" || dashboard.Greeting != "产品经理，晚上好" {
		t.Fatalf("welcome = %#v", dashboard)
	}
	if dashboard.TaskCount != 2 || dashboard.BugCount != 5 || dashboard.StoryCount != 1 {
		t.Fatalf("counts = %#v, want the list lengths 2 / 5 / 1", dashboard)
	}
	if len(dashboard.Projects) != 2 || dashboard.Projects[0].Name != "企业管理系统" || dashboard.Projects[0].Owner != "项目经理" {
		t.Fatalf("projects = %#v", dashboard.Projects)
	}
	want := []string{
		"/biz/index.php?m=my&f=index",
		printBlock22("16"),
		printBlock22("20"),
		"/biz/index.php?m=my&f=work&mode=task&browseType=assignedTo&param=0&orderBy=id_desc&recTotal=0&recPerPage=100&pageID=1",
		"/biz/index.php?m=my&f=work&mode=bug&browseType=assignedTo&param=0&orderBy=id_desc&recTotal=0&recPerPage=100&pageID=1",
		"/biz/index.php?m=my&f=work&mode=story&browseType=assignedTo&param=0&orderBy=id_desc&recTotal=0&recPerPage=100&pageID=1",
	}
	if len(*requests) != len(want) {
		t.Fatalf("requests = %#v, want %#v", *requests, want)
	}
	for index := range want {
		if (*requests)[index] != want[index] {
			t.Fatalf("request %d = %q, want %q", index, (*requests)[index], want[index])
		}
	}
}

// 欢迎总览区块在却解析不了：照常报解析失败，不悄悄吞掉，也不再往下读列表。
func TestServiceFetchMyDashboardReportsBrokenBlock(t *testing.T) {
	server, requests := myWorkRequests(t, func(w http.ResponseWriter, r *http.Request, page, perPage int) {
		if r.URL.Query().Get("m") == "my" {
			fmt.Fprint(w, blockDashboard22())
			return
		}
		fmt.Fprint(w, `<html><body><main>不是欢迎总览</main></body></html>`)
	})
	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	client.Edition = EditionStandard
	dashboard, err := NewService(client).FetchMyDashboard(context.Background())
	if err == nil || !errors.Is(err, ErrUnexpectedStructure) {
		t.Fatalf("FetchMyDashboard = %#v, %v, want a parse failure", dashboard, err)
	}
	if len(*requests) != 2 {
		t.Fatalf("requests = %#v, want the dashboard page and the welcome block only", *requests)
	}
}

// 欢迎总览或项目列表在禅道里被隐藏、删掉：对应的内容为空，不算错误，数量
// 仍从列表来；隐藏的区块不请求。
func TestServiceFetchMyDashboardWithoutOptionalBlocks(t *testing.T) {
	server, requests := myWorkRequests(t, func(w http.ResponseWriter, r *http.Request, page, perPage int) {
		query := r.URL.Query()
		switch {
		case query.Get("m") == "my" && query.Get("f") == "index":
			fmt.Fprint(w, dashboardPage22With(
				dashboardBlock22("16", "welcome", "welcome", 1),
				dashboardBlock22("17", "guide", "guide", 0),
			))
		case query.Get("m") == "my" && query.Get("f") == "work":
			fmt.Fprint(w, listRows22(domain.ItemType(r.URL.Query().Get("mode")), 3))
		default:
			t.Errorf("unexpected request: %s", r.URL.RequestURI())
			http.NotFound(w, r)
		}
	})
	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	client.Edition = EditionStandard
	dashboard, err := NewService(client).FetchMyDashboard(context.Background())
	if err != nil {
		t.Fatalf("FetchMyDashboard: %v", err)
	}
	if dashboard.Greeting != "" || dashboard.Date != "" || dashboard.Projects != nil {
		t.Fatalf("dashboard = %#v, want no greeting, date or projects", dashboard)
	}
	if dashboard.TaskCount != 3 || dashboard.BugCount != 3 || dashboard.StoryCount != 3 {
		t.Fatalf("counts = %#v, want 3 from the lists", dashboard)
	}
	if len(*requests) != 4 {
		t.Fatalf("requests = %#v, want the dashboard page and three lists", *requests)
	}
}

// 区块配置里的地址不在 BaseURL 目录下时不请求（会话不能发到别处），这一块
// 当作没有。
func TestServiceFetchMyDashboardIgnoresForeignBlockAddress(t *testing.T) {
	foreign := strings.ReplaceAll(dashboardBlock22("16", "welcome", "welcome", 0), "/biz/", "/other/")
	server, requests := myWorkRequests(t, func(w http.ResponseWriter, r *http.Request, page, perPage int) {
		if r.URL.Query().Get("m") == "my" && r.URL.Query().Get("f") == "index" {
			fmt.Fprint(w, dashboardPage22With(foreign))
			return
		}
		fmt.Fprint(w, listRows22(domain.ItemType(r.URL.Query().Get("mode")), 1))
	})
	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	client.Edition = EditionStandard
	dashboard, err := NewService(client).FetchMyDashboard(context.Background())
	if err != nil {
		t.Fatalf("FetchMyDashboard: %v", err)
	}
	if dashboard.Greeting != "" || dashboard.TaskCount != 1 || dashboard.BugCount != 1 || dashboard.StoryCount != 1 {
		t.Fatalf("dashboard = %#v, want the foreign block skipped and counts from the lists", dashboard)
	}
	for _, request := range *requests {
		if strings.Contains(request, "printBlock") {
			t.Fatalf("a block outside BaseURL was requested: %s", request)
		}
	}
}

// 旧版把欢迎总览与项目列表直接写在地盘页里：一次请求就够，不取区块，也不
// 重读列表。
func TestServiceFetchMyDashboardInlinePage(t *testing.T) {
	server, requests := myWorkRequests(t, func(w http.ResponseWriter, r *http.Request, page, perPage int) {
		fmt.Fprint(w, inlineDashboardPage)
	})
	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	client.Edition = EditionStandard
	dashboard, err := NewService(client).FetchMyDashboard(context.Background())
	if err != nil {
		t.Fatalf("FetchMyDashboard: %v", err)
	}
	if dashboard.TaskCount != 1 || dashboard.BugCount != 0 || dashboard.StoryCount != 2 || len(dashboard.Projects) != 1 {
		t.Fatalf("dashboard = %#v", dashboard)
	}
	if len(*requests) != 1 || (*requests)[0] != "/biz/index.php?m=my&f=index" {
		t.Fatalf("requests = %#v, want the dashboard page only", *requests)
	}
}

// 普通版/开源版没有 my 这条路由，裸写会落到站点首页：地盘页要走
// index.php?m=my&f=index，并且只认带区块配置（或欢迎总览）的页面。企业版
// 先走原来的写法。
func TestFetchMyDashboardUsesEditionRoute(t *testing.T) {
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.RequestURI())
		if r.URL.RequestURI() == "/biz/index.php?m=my&f=index" {
			fmt.Fprint(w, blockDashboard22())
			return
		}
		// 路由不存在时服务端返回的是站点首页。
		fmt.Fprint(w, `<html><body><main>首页</main></body></html>`)
	}))
	defer server.Close()
	client, err := New(server.URL+"/biz/", "tester", "secret")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	for _, tc := range []struct {
		edition string
		want    []string
	}{
		{EditionStandard, []string{"/biz/index.php?m=my&f=index"}},
		{EditionEnterprise, []string{"/biz/my", "/biz/my.html", "/biz/index.php?m=my&f=index"}},
	} {
		paths = nil
		client.Edition = tc.edition
		body, err := client.FetchMyDashboard(context.Background())
		if err != nil {
			t.Fatalf("FetchMyDashboard(%s): %v", tc.edition, err)
		}
		if !looksLikeMyDashboard(body) {
			t.Fatalf("FetchMyDashboard(%s) returned a page that is not the dashboard", tc.edition)
		}
		if strings.Join(paths, " ") != strings.Join(tc.want, " ") {
			t.Fatalf("%s paths = %#v, want %#v", tc.edition, paths, tc.want)
		}
	}
	// 没有一个候选地址可用时报错。
	empty := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer empty.Close()
	client.BaseURL = empty.URL + "/biz/"
	if _, err := client.FetchMyDashboard(context.Background()); err == nil {
		t.Fatal("FetchMyDashboard succeeded although every candidate path failed")
	}
}

// 区块地址换算成相对 BaseURL 的路径：站点绝对路径要去掉目录前缀，已经是
// 相对路径的原样用，别的目录、别的站点一律不请求。
func TestDashboardBlockPathStaysUnderBaseURL(t *testing.T) {
	client, err := New("http://zentao.example.invalid/biz/", "tester", "secret")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	for _, tc := range []struct {
		fetch string
		want  string
		ok    bool
	}{
		{"/biz/index.php?m=block&f=printBlock&id=16", "index.php?m=block&f=printBlock&id=16", true},
		{"index.php?m=block&f=printBlock&id=16", "index.php?m=block&f=printBlock&id=16", true},
		{"/other/index.php?m=block&f=printBlock&id=16", "", false},
		{"http://other.example.invalid/biz/index.php?m=block", "", false},
		{"", "", false},
	} {
		got, ok := client.dashboardBlockPath(tc.fetch)
		if got != tc.want || ok != tc.ok {
			t.Errorf("dashboardBlockPath(%q) = %q, %v, want %q, %v", tc.fetch, got, ok, tc.want, tc.ok)
		}
	}
}
