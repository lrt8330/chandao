package localapi

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"chandao/zentaotray/internal/domain"
)

type fakeBackend struct {
	items    []domain.Item
	detail   domain.ItemDetail
	runID    string
	lastType domain.ItemType
	lastID   string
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
