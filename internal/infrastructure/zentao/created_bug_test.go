package zentao

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"chandao/zentaotray/internal/application"
	"chandao/zentaotray/internal/domain"
)

const createdBugPagedPath = "/biz/index.php?m=my&f=contribute&mode=bug&browseType=openedBy&param=0&orderBy=id_desc&recTotal=0&recPerPage=100&pageID="

// 「我创建的 Bug」是 my::contribute 的 Bug 模式（browseType=openedBy）：企业版
// 按位置写成 my-contribute-bug-openedBy-0-id_desc-{总数}-{页大小}-{页码}.html，
// 普通版按名字传参；已解决、已关闭的 Bug 也在列表里。
func TestServiceFetchCreatedBugs(t *testing.T) {
	listPage := dtableAssignedPage(3, 100,
		`{"id":312130,"title":"登录偶发白屏","status":"active","productName":"示例产品"}`,
		`{"id":312129,"title":"导出少一列","status":"resolved","productName":"示例产品"}`,
		`{"id":312128,"title":"旧缺陷","status":"closed","productName":"示例产品"}`,
	)
	for _, tc := range []struct {
		name     string
		edition  string
		wantPath string
	}{
		{"企业版", EditionEnterprise, "/biz/my-contribute-bug-openedBy-0-id_desc-0-100-1.html"},
		{"普通版", EditionStandard, createdBugPagedPath + "1"},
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
			items, err := NewService(client).FetchCreatedBugs(context.Background())
			if err != nil {
				t.Fatalf("FetchCreatedBugs: %v", err)
			}
			if len(items) != 3 || items[0].ID != "312130" || items[0].Type != domain.ItemBug ||
				items[1].Status != "resolved" || items[2].Status != "closed" {
				t.Fatalf("items = %#v", items)
			}
			if len(*requests) != 1 {
				t.Fatalf("requests = %#v, want only %q", *requests, tc.wantPath)
			}
		})
	}
}

// 「我创建的 Bug」也按页读到总数为止：150 条两次请求取完，不只给首页。
func TestServiceFetchCreatedBugsReadsEveryPage(t *testing.T) {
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
	client.Edition = EditionStandard
	items, err := NewService(client).FetchCreatedBugs(context.Background())
	if err != nil {
		t.Fatalf("FetchCreatedBugs: %v", err)
	}
	if len(items) != 150 || items[0].ID != "1" || items[149].ID != "150" {
		t.Fatalf("items = %d (%s … %s), want 150 (1 … 150)", len(items), items[0].ID, items[len(items)-1].ID)
	}
	want := []string{createdBugPagedPath + "1", createdBugPagedPath + "2"}
	if !reflect.DeepEqual(*requests, want) {
		t.Fatalf("requests = %#v, want %#v", *requests, want)
	}
}

// 带分页参数的路径换不来列表（返回首页）时，退回不带参数的首页：只给服务端
// 默认的一页，但不报错；之后的读取直接走首页，不再试分页路径。
func TestServiceFetchCreatedBugsFallsBackToBarePage(t *testing.T) {
	var listRequests atomic.Int32
	server, requests := myWorkRequests(t, func(w http.ResponseWriter, r *http.Request, page, perPage int) {
		switch {
		case r.URL.Query().Has("browseType"):
			// 路由不认参数时落到的首页：没有列表，也没有登录表单。
			fmt.Fprint(w, `<html><body><div id="mainMenu"><a href="/biz/my-index.html">我的地盘</a></div></body></html>`)
		case r.URL.Path == "/biz/index.php" && r.URL.Query().Get("f") == "contribute" && r.URL.Query().Get("mode") == "bug":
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
	client.Edition = EditionStandard
	service := NewService(client)
	items, err := service.FetchCreatedBugs(context.Background())
	if err != nil {
		t.Fatalf("FetchCreatedBugs: %v", err)
	}
	// 首页只有 20 行、总数 21：已经读出的 20 条照常返回。
	if len(items) != 20 || items[0].ID != "1" {
		t.Fatalf("items = %d, want the first page of 20", len(items))
	}
	want := []string{createdBugPagedPath + "1", "/biz/index.php?m=my&f=contribute&mode=bug"}
	if !reflect.DeepEqual(*requests, want) {
		t.Fatalf("requests = %#v, want %#v", *requests, want)
	}
	before := len(*requests)
	if _, err := service.FetchCreatedBugs(context.Background()); err != nil {
		t.Fatalf("second FetchCreatedBugs: %v", err)
	}
	if got := len(*requests) - before; got != 1 || listRequests.Load() != 2 {
		t.Fatalf("second read made %d requests (list page fetched %d times), want 1 bare page", got, listRequests.Load())
	}
}

// 会话失效不是「这条路径换不来列表」：不退回首页，照常报错。解析失败会再试
// 一次不带参数的首页（与「我的」列表一样：企业版参数错位的写法解析出来的
// 也是结构错误），两条路径都解析不了才报解析失败，不把结构问题吞成空列表。
func TestServiceFetchCreatedBugsKeepsRealFailures(t *testing.T) {
	for _, tc := range []struct {
		name         string
		body         string
		wantEr       error
		wantRequests int
	}{
		{"会话失效", `<form id="loginform"><input name="account"><input name="password"></form>`, application.ErrSessionExpired, 1},
		{"解析失败", `<div zui-create-dtable="{&quot;data&quot;:[{&quot;title&quot;:&quot;没有编号的行&quot;}],&quot;recTotal&quot;:1,&quot;recPerPage&quot;:20}"></div>`, ErrParse, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, requests := myWorkRequests(t, func(w http.ResponseWriter, r *http.Request, page, perPage int) {
				fmt.Fprint(w, tc.body)
			})
			client, err := New(server.URL+"/biz/", "test-user", "test-password")
			if err != nil {
				t.Fatal(err)
			}
			client.Edition = EditionStandard
			items, err := NewService(client).FetchCreatedBugs(context.Background())
			if err == nil || !errors.Is(err, tc.wantEr) {
				t.Fatalf("FetchCreatedBugs = %#v, %v, want %v", items, err, tc.wantEr)
			}
			if len(*requests) != tc.wantRequests {
				t.Fatalf("requests = %#v, want %d: a real failure must not be swallowed by the fallback", *requests, tc.wantRequests)
			}
		})
	}
}

// 不带参数的首页：普通版/开源版走 my&f=contribute&mode=bug（没有伪静态路由），
// 企业版走 my-contribute-bug.html；第一条路径落到的页面不像列表时换下一条。
func TestFetchCreatedBugPageUsesEditionRoute(t *testing.T) {
	var paths []string
	homepage := `<html><body><main>首页</main></body></html>`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.RequestURI())
		switch r.URL.RequestURI() {
		case "/biz/index.php?m=my&f=contribute&mode=bug", "/biz/my-contribute-bug.html":
			fmt.Fprint(w, `<div zui-create-dtable="{}"></div>`)
		default:
			fmt.Fprint(w, homepage)
		}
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
		{EditionStandard, []string{"/biz/index.php?m=my&f=contribute&mode=bug"}},
		{EditionEnterprise, []string{"/biz/my-contribute-bug.html"}},
	} {
		paths = nil
		client.Edition = tc.edition
		body, err := client.FetchCreatedBugPage(context.Background())
		if err != nil {
			t.Fatalf("FetchCreatedBugPage(%s): %v", tc.edition, err)
		}
		if !looksLikeMyWorkPage(body) || !reflect.DeepEqual(paths, tc.want) {
			t.Fatalf("%s: paths = %#v, want %#v", tc.edition, paths, tc.want)
		}
	}
}

// 「我创建的 Bug」的伪静态写法与指派列表、「我的」列表分开记：服务端认的是
// 没有 $param 的写法时，之后先试它，别的列表不受影响。
func TestClientCreatedBugPageCandidates(t *testing.T) {
	client, err := New("https://zentao.example.invalid/biz/", "tester", "secret")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	client.Edition = EditionStandard
	if got := client.createdBugPageCandidates(2, 100); len(got) != 1 || got[0].path != "index.php?"+strings.TrimPrefix(createdBugPagedPath, "/biz/index.php?")+"2" {
		t.Fatalf("standard candidates = %#v", got)
	}

	client.Edition = EditionEnterprise
	candidates := client.createdBugPageCandidates(2, 100)
	if len(candidates) != 2 || candidates[0].path != "my-contribute-bug-openedBy-0-id_desc-0-100-2.html" || candidates[0].style != assignedPathWithParam ||
		candidates[1].path != "my-contribute-bug-openedBy-id_desc-0-100-2.html" || candidates[1].style != assignedPathWithoutParam {
		t.Fatalf("enterprise candidates = %#v", candidates)
	}
	client.preferAssignedPathStyle(createdBugStyleKey, assignedPathWithoutParam)
	if got := client.createdBugPageCandidates(1, 100); got[0].style != assignedPathWithoutParam {
		t.Fatalf("candidates after preference = %#v", got)
	}
	if got := client.assignedPageCandidates("bug", "id_desc", 1, 100); got[0].style != assignedPathWithParam {
		t.Fatalf("assigned candidates = %#v", got[0])
	}
	if got := client.myWorkPageCandidates(domain.ItemBug, 1, 100); got[0].style != assignedPathWithParam || got[0].path != "my-work-bug-assignedTo-0-id_desc-0-100-1.html" {
		t.Fatalf("my-work candidates were led astray by the created-bug preference: %#v", got[0])
	}
}
