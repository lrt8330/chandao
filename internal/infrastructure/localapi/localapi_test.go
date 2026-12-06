package localapi

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"chandao/zentaotray/internal/domain"
)

type fakeBackend struct {
	items    []domain.Item
	detail   domain.ItemDetail
	runID    string
	lastType domain.ItemType
	lastID   string
	list     []domain.Item
	lastView domain.MyListView
}

func (f *fakeBackend) AssignedItems(ctx context.Context, itemType, project string) ([]domain.Item, error) {
	return f.items, nil
}

func (f *fakeBackend) ItemDetail(ctx context.Context, itemType domain.ItemType, id string) (domain.ItemDetail, error) {
	f.lastType, f.lastID = itemType, id
	if id == "404" {
		return domain.ItemDetail{}, errors.New("not found")
	}
	return f.detail, nil
}

func (f *fakeBackend) MyList(_ context.Context, view domain.MyListView) ([]domain.Item, error) {
	f.lastView = view
	return f.list, nil
}

func (f *fakeBackend) ReportResult(ctx context.Context, itemType domain.ItemType, id, analysis, completion, result string) (string, error) {
	f.lastType, f.lastID = itemType, id
	return f.runID, nil
}

func startTestAPI(t *testing.T, backend Backend) (*Client, string) {
	t.Helper()
	dir := t.TempDir()
	server, err := Start(dir, backend)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(server.Close)
	client, err := ClientFromDir(dir)
	if err != nil {
		t.Fatalf("ClientFromDir: %v", err)
	}
	return client, dir
}

func TestLocalAPIItemsAndAuth(t *testing.T) {
	backend := &fakeBackend{items: []domain.Item{{ID: "108", Type: domain.ItemTask, Title: "任务"}}}
	client, dir := startTestAPI(t, backend)
	items, err := client.Items(context.Background(), "task", "Web")
	if err != nil || len(items) != 1 || items[0].ID != "108" {
		t.Fatalf("items = %v, %v", items, err)
	}
	// 无 token 拒绝。
	bad := &Client{BaseURL: client.BaseURL, Token: "wrong", HTTP: client.HTTP}
	if _, err := bad.Items(context.Background(), "", ""); err == nil {
		t.Fatal("wrong token accepted")
	}
	// 发现文件在关闭前存在，Close 后删除。
	if _, err := os.Stat(filepath.Join(dir, EndpointFile)); err != nil {
		t.Fatal("endpoint file missing")
	}
}

func TestLocalAPIDetailAndReport(t *testing.T) {
	backend := &fakeBackend{detail: domain.ItemDetail{Main: "正文"}, runID: "20261130-120000"}
	client, _ := startTestAPI(t, backend)
	detail, err := client.Detail(context.Background(), domain.ItemBug, "77")
	if err != nil || detail.Main != "正文" || backend.lastType != domain.ItemBug {
		t.Fatalf("detail = %v, %v", detail, err)
	}
	runID, err := client.Report(context.Background(), domain.ItemTask, "108", "分析", "完全解决", "## 问题分析\n结论")
	if err != nil || runID != "20261130-120000" {
		t.Fatalf("report = %q, %v", runID, err)
	}
}

func TestLocalAPIRejectsUnknownType(t *testing.T) {
	backend := &fakeBackend{}
	client, _ := startTestAPI(t, backend)
	if _, err := client.Detail(context.Background(), "epic", "1"); err == nil {
		t.Fatal("unknown type accepted")
	}
}

// 「我的」页的地盘列表：范围留空用默认范围，名字不分大小写；不认识的范围（或
// 别的类型的范围）连同合法的名字一起拒绝。六类事项的类型都认。
func TestLocalAPIMyList(t *testing.T) {
	backend := &fakeBackend{list: []domain.Item{{ID: "5", Type: domain.ItemTodo, Title: "整理周报", Status: "wait"}}}
	client, _ := startTestAPI(t, backend)
	list, err := client.MyList(context.Background(), "todo", "")
	if err != nil || list.Type != "todo" || list.Scope != "undone" || list.Label != "未完成" || list.Count != 1 || len(list.Items) != 1 {
		t.Fatalf("default list = %+v, %v", list, err)
	}
	if want := (domain.MyListView{Source: domain.MyListTodo, Kind: domain.ItemTodo, BrowseType: "undone"}); backend.lastView != want {
		t.Fatalf("view = %#v, want %#v", backend.lastView, want)
	}
	if list, err = client.MyList(context.Background(), "BUG", "Unconfirmed"); err != nil || list.Scope != "unconfirmed" || !backend.lastView.Unconfirmed {
		t.Fatalf("unconfirmed bugs = %+v, %v (view %#v)", list, err, backend.lastView)
	}
	if _, err := client.MyList(context.Background(), "todo", "../../x"); err == nil || !strings.Contains(err.Error(), "undone") {
		t.Fatalf("a made-up scope was accepted: %v", err)
	}
	if _, err := client.MyList(context.Background(), "task", "assigntome"); err == nil {
		t.Fatal("a scope of another type was accepted")
	}
	if _, err := client.MyList(context.Background(), "ticket", ""); err == nil {
		t.Fatal("an unknown type was accepted")
	}
	if detail, err := client.Detail(context.Background(), "testcase", "5"); err != nil || detail.Main != "" || backend.lastType != domain.ItemTestCase || backend.lastID != "5" {
		t.Fatalf("detail of a case = %+v, %v (type %s id %s)", detail, err, backend.lastType, backend.lastID)
	}
}

func TestClientFromDirMissingEndpoint(t *testing.T) {
	if _, err := ClientFromDir(t.TempDir()); err == nil || !contains(err.Error(), "禅道助手未运行") {
		t.Fatalf("missing endpoint error = %v", err)
	}
}

func TestEndpointFileContent(t *testing.T) {
	_, dir := startTestAPI(t, &fakeBackend{})
	data, err := os.ReadFile(filepath.Join(dir, EndpointFile))
	if err != nil {
		t.Fatal(err)
	}
	var endpoint Endpoint
	if err := json.Unmarshal(data, &endpoint); err != nil || endpoint.Token == "" || endpoint.PID == 0 {
		t.Fatalf("endpoint = %+v, %v", endpoint, err)
	}
}

func contains(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || indexOf(s, substr) >= 0)
}

func indexOf(s, substr string) int {
	for i := 0; i+len(substr) <= len(s); i++ {
		if s[i:i+len(substr)] == substr {
			return i
		}
	}
	return -1
}
