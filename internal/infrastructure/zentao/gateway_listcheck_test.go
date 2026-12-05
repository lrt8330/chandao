package zentao

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// 全量取数优先走 API；按产品扫描的接口一条都匹配不上当前账号、而网页列表里
// 有记录时，要改用网页全量——否则「按类型筛选看得见、全部列表和搜索里没有」。
// （扫描结果非空时不必复核：TestGatewayUsesZentao22AssignedAPIs 已覆盖。）
func TestGatewayFullFetchCrossChecksEmptyAPIScanWithWeb(t *testing.T) {
	var webBugPages atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case isRefreshRandomRequest(r):
			fmt.Fprint(w, "123456")
		case isLoginRequest(r):
			fmt.Fprint(w, `{"result":"success"}`)
		case r.URL.Path == "/biz/api.php/v1/tokens":
			fmt.Fprint(w, `{"token":"test-token"}`)
		case r.URL.Path == "/biz/api.php/v1/products":
			fmt.Fprint(w, `{"products":[{"id":1,"name":"Web","totalBugs":5,"totalStories":0}]}`)
		case r.URL.Path == "/biz/api.php/v1/projects":
			fmt.Fprint(w, `{"projects":[]}`)
		case r.URL.Path == "/biz/api.php/v1/bugs":
			// 产品下的 Bug 都不是 alice 的：扫描结果为空。
			fmt.Fprint(w, `{"bugs":[{"id":31,"title":"他人的 Bug","status":"active","lastEditedDate":"2026-12-04 10:00:00","assignedTo":"bob"}]}`)
		case r.URL.Path == "/biz/api.php/v1/stories":
			fmt.Fprint(w, `{"stories":[]}`)
		case strings.HasPrefix(r.URL.Path, "/biz/api.php/"):
			http.NotFound(w, r)
		case isEnterpriseAssignedRequest(r, "bug"):
			webBugPages.Add(1)
			fmt.Fprint(w, serviceAssignedPage("bug", 1, serviceTestItem{"312124", "登录超时", "active"}))
		case isEnterpriseAssignedRequest(r, "story"):
			fmt.Fprint(w, serviceAssignedPage("story", 0))
		case isEnterpriseAssignedRequest(r, "task"):
			fmt.Fprint(w, serviceAssignedPage("task", 0))
		default:
			t.Errorf("unexpected request: %s", r.URL.String())
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	// 手动指定企业版，登录时只探测 API 通道。
	client, err := New(server.URL+"/biz/", "alice", "secret")
	if err != nil {
		t.Fatal(err)
	}
	client.Edition = EditionEnterprise
	gateway := OpenGateway(client)
	if err := gateway.Login(context.Background()); err != nil {
		t.Fatalf("Login: %v", err)
	}
	items, err := gateway.FetchAssignedItems(context.Background())
	if err != nil {
		t.Fatalf("FetchAssignedItems: %v", err)
	}
	if len(items) != 1 || items[0].Key() != "bug:312124" {
		t.Fatalf("items = %#v, want the web bug only", items)
	}
	// 一次复核（每页 1 条）+ 全量抓取的第一页。
	if webBugPages.Load() != 2 {
		t.Fatalf("web bug pages = %d, want 2", webBugPages.Load())
	}
}
