package zentao

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"chandao/zentaotray/internal/domain"
)

// assignedTaskView 是「我指派的任务」：地盘「贡献 → 任务」的 assignedBy 浏览方式。
var assignedTaskView = domain.MyListView{Source: domain.MyListContribute, Kind: domain.ItemTask, BrowseType: "assignedBy"}

const assignedTaskPagedPath = "/biz/index.php?m=my&f=contribute&mode=task&browseType=assignedBy&param=0&orderBy=id_desc&recTotal=0&recPerPage=100&pageID="

// assignedTaskRows 造 count 条任务行，编号从 first 开始，状态轮换。
func assignedTaskRows(first, count int) string {
	statuses := []string{"doing", "done", "cancel", "closed", "wait"}
	var records []string
	for index := 0; index < count; index++ {
		id := first + index
		status := statuses[id%len(statuses)]
		records = append(records, fmt.Sprintf(`{"id":%d,"name":"我指派的任务 %d","status":%q,"rawStatus":%q,"projectName":"示例项目","lastEditedDate":"2026-12-06 10:00:00"}`, id, id, status, status))
	}
	return strings.Join(records, ",")
}

// 地盘的任意一张列表都按「栏目 + 类型 + 浏览方式」拼地址：普通版按名字走查询
// 串，企业版按位置写成 my-{栏目}-{类型}-{浏览方式}-0-id_desc-{总数}-{页大小}-
// {页码}.html；按页读到总数为止（150 条两次请求），已完结的事项照常保留。
func TestServiceFetchMyListViewReadsEveryPage(t *testing.T) {
	for _, tc := range []struct {
		name, edition, prefix, suffix string
	}{
		{"普通版", EditionStandard, assignedTaskPagedPath, ""},
		{"企业版", EditionEnterprise, "/biz/my-contribute-task-assignedBy-0-id_desc-0-100-", ".html"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, requests := myWorkRequests(t, func(w http.ResponseWriter, r *http.Request, page, perPage int) {
				number := strings.TrimSuffix(strings.TrimPrefix(r.URL.RequestURI(), tc.prefix), tc.suffix)
				if number != "1" && number != "2" {
					t.Errorf("unexpected request: %s", r.URL.RequestURI())
					http.NotFound(w, r)
					return
				}
				current, _ := strconv.Atoi(number)
				// 伪静态地址的页码不在查询串里：页面自己记着当前是第几页。
				marker := fmt.Sprintf(`<div data-page="%d"></div>`, current)
				if current == 1 {
					fmt.Fprint(w, marker+dtableAssignedPage(150, 100, assignedTaskRows(1, 100)))
					return
				}
				fmt.Fprint(w, marker+dtableAssignedPage(150, 100, assignedTaskRows(101, 50)))
			})
			client, err := New(server.URL+"/biz/", "test-user", "test-password")
			if err != nil {
				t.Fatal(err)
			}
			client.Edition = tc.edition
			items, err := NewService(client).FetchMyListView(context.Background(), assignedTaskView)
			if err != nil {
				t.Fatalf("FetchMyListView: %v", err)
			}
			if len(items) != 150 || items[0].ID != "1" || items[149].ID != "150" {
				t.Fatalf("items = %d (%s … %s), want 150 (1 … 150)", len(items), items[0].ID, items[len(items)-1].ID)
			}
			// 「贡献」的列表里有已完结的事项：已完成、已取消、已关闭的都在。
			seen := map[string]bool{}
			for _, item := range items {
				seen[item.Status] = true
			}
			for _, status := range []string{"doing", "done", "cancel", "closed", "wait"} {
				if !seen[status] {
					t.Errorf("finished items were dropped: no %q row in %#v", status, seen)
				}
			}
			want := []string{tc.prefix + "1" + tc.suffix, tc.prefix + "2" + tc.suffix}
			if !reflect.DeepEqual(*requests, want) {
				t.Fatalf("requests = %#v, want %#v", *requests, want)
			}
		})
	}
}

// 「需要我确认的 Bug」：禅道没有对应的浏览方式，读的是待处理的 Bug（地址同
// 「指派给我」），再只留 confirmed=0 的那些。
func TestServiceFetchMyListViewKeepsUnconfirmedBugsOnly(t *testing.T) {
	listPage := dtableAssignedPage(3, 100,
		`{"id":312133,"title":"别人报来的","status":"active","productName":"示例产品","confirmed":0}`,
		`{"id":312132,"title":"自己报的","status":"active","productName":"示例产品","confirmed":1}`,
		`{"id":312131,"title":"行里没写确认状态","status":"active","productName":"示例产品"}`,
	)
	server, requests := myWorkRequests(t, func(w http.ResponseWriter, r *http.Request, page, perPage int) {
		if r.URL.RequestURI() != "/biz/index.php?m=my&f=work&mode=bug&browseType=assignedTo&param=0&orderBy=id_desc&recTotal=0&recPerPage=100&pageID=1" {
			t.Errorf("unexpected request: %s", r.URL.RequestURI())
			http.NotFound(w, r)
		}
		fmt.Fprint(w, listPage)
	})
	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	client.Edition = EditionStandard
	service := NewService(client)

	all, err := service.FetchMyListView(context.Background(), domain.MyListView{Source: domain.MyListWork, Kind: domain.ItemBug, BrowseType: "assignedTo"})
	if err != nil {
		t.Fatalf("FetchMyListView: %v", err)
	}
	if len(all) != 3 || !all[0].Unconfirmed || all[1].Unconfirmed || all[2].Unconfirmed {
		t.Fatalf("assigned bugs = %#v, want only the first flagged unconfirmed", all)
	}
	unconfirmed, err := service.FetchMyListView(context.Background(), domain.MyListView{Source: domain.MyListWork, Kind: domain.ItemBug, BrowseType: "assignedTo", Unconfirmed: true})
	if err != nil {
		t.Fatalf("FetchMyListView: %v", err)
	}
	if len(unconfirmed) != 1 || unconfirmed[0].ID != "312133" {
		t.Fatalf("unconfirmed bugs = %#v, want only #312133", unconfirmed)
	}
	if len(*requests) != 2 {
		t.Fatalf("requests = %#v, want one per view", *requests)
	}
}

// 列表行里的截止日期原样带出来（「已延期」按它数）；没填的几种写法——空值、
// 空串、禅道的零日期——都是空串，不会被当成早就过期。
func TestParseMyWorkTasksKeepsDeadline(t *testing.T) {
	page := dtableAssignedPage(3, 100,
		`{"id":28,"title":"填了截止日期","status":"进行中","rawStatus":"doing","deadline":"2026-12-05"}`,
		`{"id":29,"title":"没填","status":"进行中","rawStatus":"doing","deadline":null}`,
		`{"id":30,"title":"零日期","status":"未开始","rawStatus":"wait","deadline":"0000-00-00"}`,
	)
	items, err := ParseMyWorkTasks([]byte(page), "http://zentao.example/biz/my-work-task.html")
	if err != nil {
		t.Fatalf("ParseMyWorkTasks: %v", err)
	}
	want := []string{"2026-12-05", "", ""}
	if len(items) != len(want) {
		t.Fatalf("items = %#v, want %d", items, len(want))
	}
	for index, item := range items {
		if item.Deadline != want[index] {
			t.Fatalf("items[%d].Deadline = %q, want %q", index, item.Deadline, want[index])
		}
	}
}

// 已有的列表（我创建的 Bug）走原来的读取：地址、退回首页这些行为不变。
func TestServiceFetchMyListViewDelegatesToCreatedBugs(t *testing.T) {
	server, requests := myWorkRequests(t, func(w http.ResponseWriter, r *http.Request, page, perPage int) {
		if r.URL.RequestURI() != createdBugPagedPath+"1" {
			t.Errorf("unexpected request: %s", r.URL.RequestURI())
			http.NotFound(w, r)
		}
		fmt.Fprint(w, dtableAssignedPage(1, 100, `{"id":312130,"title":"登录偶发白屏","status":"active","productName":"示例产品"}`))
	})
	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	client.Edition = EditionStandard
	items, err := NewService(client).FetchMyListView(context.Background(), domain.MyListView{Source: domain.MyListContribute, Kind: domain.ItemBug, BrowseType: "openedBy"})
	if err != nil || len(items) != 1 || items[0].ID != "312130" {
		t.Fatalf("FetchMyListView = %#v, %v", items, err)
	}
	if len(*requests) != 1 {
		t.Fatalf("requests = %#v, want one", *requests)
	}
}

// 定义不完整的列表（浏览方式里有地址里不能出现的字符、筛选未确认却不是待处理
// 的 Bug）直接拒绝，不发请求：浏览方式是按名字拼进地址的。
func TestServiceFetchMyListViewRejectsInvalidView(t *testing.T) {
	server, requests := myWorkRequests(t, func(w http.ResponseWriter, r *http.Request, page, perPage int) {
		t.Errorf("unexpected request: %s", r.URL.RequestURI())
		http.NotFound(w, r)
	})
	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	client.Edition = EditionStandard
	service := NewService(client)
	for _, view := range []domain.MyListView{
		{Source: domain.MyListContribute, Kind: domain.ItemTask, BrowseType: "assignedBy&x=1"},
		{Source: "elsewhere", Kind: domain.ItemTask, BrowseType: "openedBy"},
		{Source: domain.MyListContribute, Kind: "case", BrowseType: "openedBy"},
		{Source: domain.MyListContribute, Kind: domain.ItemTask, BrowseType: ""},
		{Source: domain.MyListContribute, Kind: domain.ItemBug, BrowseType: "assignedTo", Unconfirmed: true},
		{Source: domain.MyListWork, Kind: domain.ItemTask, BrowseType: "assignedTo", Unconfirmed: true},
	} {
		if _, err := service.FetchMyListView(context.Background(), view); err == nil {
			t.Errorf("FetchMyListView(%#v) was accepted", view)
		}
	}
	if len(*requests) != 0 {
		t.Fatalf("requests = %#v, want none", *requests)
	}
}
