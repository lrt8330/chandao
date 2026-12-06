package mcpserver

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"chandao/zentaotray/internal/domain"
	"chandao/zentaotray/internal/infrastructure/localapi"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type fakeBackend struct{}

func (fakeBackend) AssignedItems(ctx context.Context, itemType, project string) ([]domain.Item, error) {
	return []domain.Item{
		{ID: "108", Type: domain.ItemTask, Title: "登录超时", Project: "Web 平台", Status: "doing", UpdatedAt: "2026-11-30 09:00:00", URL: "http://x/task-view-108.html"},
	}, nil
}

func (fakeBackend) ItemDetail(ctx context.Context, itemType domain.ItemType, id string) (domain.ItemDetail, error) {
	return domain.ItemDetail{
		Main: "详情正文", Side: "负责人 张三", History: []string{"11-30 创建"},
		Attachments: []domain.DetailAttachment{{Name: "log.txt", Size: "1KB", URL: "http://x/log"}},
	}, nil
}

func (fakeBackend) ReportResult(ctx context.Context, itemType domain.ItemType, id, analysis, completion, result string) (string, error) {
	return "20261130-120000", nil
}

func (fakeBackend) MyList(_ context.Context, view domain.MyListView) ([]domain.Item, error) {
	return []domain.Item{
		{ID: "5", Type: domain.ItemTodo, Title: "整理周报", Project: "禅道待办", Status: "wait", Deadline: "2026-12-06", Pri: 3, Private: true},
	}, nil
}

// connectInMemory 起本机 API + MCP 服务，用 SDK 的内存传输做端到端调用。
func connectInMemory(t *testing.T) *mcp.ClientSession {
	t.Helper()
	dir := t.TempDir()
	api, err := localapi.Start(dir, fakeBackend{})
	if err != nil {
		t.Fatalf("localapi.Start: %v", err)
	}
	t.Cleanup(api.Close)

	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	server := New(dir)
	go func() { _ = server.Run(context.Background(), serverTransport) }()

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0"}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func callTool(t *testing.T, session *mcp.ClientSession, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("CallTool(%s): %v", name, err)
	}
	return result
}

func structured(t *testing.T, result *mcp.CallToolResult) map[string]any {
	t.Helper()
	raw, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatalf("marshal structured content: %v", err)
	}
	var value map[string]any
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatalf("unmarshal structured content: %v", err)
	}
	return value
}

func TestListAssignedTool(t *testing.T) {
	session := connectInMemory(t)
	value := structured(t, callTool(t, session, "zentao_list_assigned", map[string]any{"type": "task"}))
	if value["count"].(float64) != 1 {
		t.Fatalf("count = %v", value["count"])
	}
	items := value["items"].([]any)
	first := items[0].(map[string]any)
	if first["id"] != "108" || first["title"] != "登录超时" {
		t.Fatalf("item = %v", first)
	}
}

// 「我的」页的地盘列表：范围留空时答复里写明读的是哪一份；不认识的类型、不在
// 清单里的范围都报错，错误里列出合法的范围。
func TestListMyItemsTool(t *testing.T) {
	session := connectInMemory(t)
	value := structured(t, callTool(t, session, "zentao_list_my_items", map[string]any{"type": "todo"}))
	if value["type"] != "todo" || value["scope"] != "undone" || value["label"] != "未完成" || value["count"].(float64) != 1 {
		t.Fatalf("list = %v", value)
	}
	first := value["items"].([]any)[0].(map[string]any)
	if first["id"] != "5" || first["deadline"] != "2026-12-06" || first["pri"].(float64) != 3 || first["private"] != true {
		t.Fatalf("item = %v", first)
	}
	if result := callTool(t, session, "zentao_list_my_items", map[string]any{"type": "todo", "scope": "nope"}); !result.IsError {
		t.Fatal("a made-up scope was accepted")
	}
	if result := callTool(t, session, "zentao_list_my_items", map[string]any{"type": "ticket"}); !result.IsError {
		t.Fatal("an unknown type was accepted")
	}
}

func TestGetItemTool(t *testing.T) {
	session := connectInMemory(t)
	value := structured(t, callTool(t, session, "zentao_get_item", map[string]any{"type": "bug", "id": "77"}))
	if value["main"] != "详情正文" || value["side"] != "负责人 张三" {
		t.Fatalf("detail = %v", value)
	}
	// 禅道待办、用例、测试单也能读详情。
	for _, kind := range []string{"todo", "testcase", "testtask"} {
		value := structured(t, callTool(t, session, "zentao_get_item", map[string]any{"type": kind, "id": "5"}))
		if value["type"] != kind {
			t.Fatalf("detail of a %s = %v", kind, value)
		}
	}
	// 指派列表的快照里只有任务 / 需求 / Bug。
	if result := callTool(t, session, "zentao_list_assigned", map[string]any{"type": "todo"}); !result.IsError {
		t.Fatal("list_assigned accepted a type that is never in the snapshot")
	}
}

func TestReportTool(t *testing.T) {
	session := connectInMemory(t)
	value := structured(t, callTool(t, session, "zentao_report_result", map[string]any{
		"type": "task", "id": "108", "analysis": "根因", "completion": "完全解决", "result": "## 问题分析\n根因",
	}))
	if value["runId"] != "20261130-120000" {
		t.Fatalf("report = %v", value)
	}
}

func TestToolsRejectBadInputAndMissingApp(t *testing.T) {
	session := connectInMemory(t)
	if result := callTool(t, session, "zentao_get_item", map[string]any{"type": "epic", "id": "1"}); !result.IsError {
		t.Fatal("unknown type accepted")
	}
	// 数据目录里没有发现文件：工具报“未运行”错误。
	dir := t.TempDir()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	server := New(dir)
	go func() { _ = server.Run(context.Background(), serverTransport) }()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0"}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	offline, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer offline.Close()
	if result := callTool(t, offline, "zentao_list_assigned", map[string]any{}); !result.IsError {
		t.Fatal("missing local api did not surface an error")
	}
}
