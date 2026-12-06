package main

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"chandao/zentaotray/internal/application"
	"chandao/zentaotray/internal/domain"
	"chandao/zentaotray/internal/infrastructure/storage"
	"chandao/zentaotray/internal/ui"
)

// MCP 经本机 API 读「我的」页的地盘列表：现读禅道，读完记为控制器的基线；
// 读失败时给外部进程的是归类后的文案，内部错误只记在日志里；没登录时说明
// 原因。
func TestRuntimeMyListReadsAndRegistersBaseline(t *testing.T) {
	todo := domain.Item{ID: "5", Type: domain.ItemTodo, Title: "整理周报", Status: "wait"}
	view := domain.MyListView{Source: domain.MyListTodo, Kind: domain.ItemTodo, BrowseType: "undone"}
	gateway := &createdBugGateway{}
	app, runtime, _, _ := startBaseURLRuntime(t, ui.WorkbenchData{
		BaseURL: "http://zentao.example/biz/", Account: "alice", Connected: true, Items: testRuntimeItems(),
		PollSeconds: 90, PopupSeconds: 12, NotificationsEnabled: false, StartupLaunch: true,
	}, t.TempDir())
	controller, err := application.NewController(context.Background(), gateway,
		storage.FileSnapshotStore{Path: filepath.Join(t.TempDir(), "state.json")}, silentNotifier{})
	if err != nil {
		t.Fatalf("NewController: %v", err)
	}
	// results 在调用返回之后发送：测试协程收到它再读结果，不与界面线程抢。
	type outcome struct {
		items []domain.Item
		err   error
	}
	results := make(chan outcome, 2)
	app.Post(func() {
		runtime.session = &accountSession{account: "alice", gateway: gateway, controller: controller}
		gateway.created = []domain.Item{todo}
		go func() {
			items, err := runtime.MyList(context.Background(), view)
			results <- outcome{items, err}
		}()
	})
	app.WaitUntil(2*time.Second, func() bool { return len(results) >= 1 })
	first := <-results
	if first.err != nil || len(first.items) != 1 || first.items[0].ID != "5" {
		t.Fatalf("MyList = %#v, %v", first.items, first.err)
	}
	if len(gateway.views) != 1 || gateway.views[0] != view {
		t.Fatalf("gateway was asked for %#v, want %#v", gateway.views, view)
	}
	// 基线登记了：不在指派列表里的待办也能做操作。
	if err := controller.RunItemAction(context.Background(), todo, "edit"); err != nil {
		t.Fatalf("RunItemAction after MyList: %v", err)
	}

	app.Post(func() {
		gateway.err = errors.New("secret internal detail")
		go func() {
			items, err := runtime.MyList(context.Background(), view)
			results <- outcome{items, err}
		}()
	})
	app.WaitUntil(2*time.Second, func() bool { return len(results) >= 1 })
	second := <-results
	if second.err == nil || second.items != nil || strings.Contains(second.err.Error(), "secret") {
		t.Fatalf("failed MyList = %#v, %v; want a categorized message without internals", second.items, second.err)
	}

	signedOut := make(chan error, 1)
	app.Post(func() {
		runtime.session = nil
		_, err := runtime.MyList(context.Background(), view)
		signedOut <- err
	})
	app.WaitUntil(2*time.Second, func() bool { return len(signedOut) >= 1 })
	if err := <-signedOut; err == nil || !strings.Contains(err.Error(), "未登录") {
		t.Fatalf("MyList without a session = %v", err)
	}
}
