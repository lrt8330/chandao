package main

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"chandao/zentaotray/internal/application"
	"chandao/zentaotray/internal/domain"
	"chandao/zentaotray/internal/infrastructure/storage"
	"chandao/zentaotray/internal/ui"
)

// createdBugGateway 在 fixedGateway 之上多给一份地盘列表（按调用方指定的列表
// 返回同一份结果），并记下读的是哪一张。
type createdBugGateway struct {
	fixedGateway
	created []domain.Item
	err     error
	views   []domain.MyListView
}

func (g *createdBugGateway) FetchMyListView(_ context.Context, view domain.MyListView) ([]domain.Item, error) {
	g.views = append(g.views, view)
	return g.created, g.err
}

type silentNotifier struct{}

func (silentNotifier) Notify(context.Context, []domain.Change) {}

// 运行时读完「我创建的 Bug」列表后把它记成控制器的基线：这些 Bug 不在指派
// 列表里，详情里的操作要先过这一关；列表读失败时界面收到错误文案，已有的
// 基线不动。
func TestLoadMyListViewRegistersControllerBaseline(t *testing.T) {
	bug := domain.Item{ID: "312130", Type: domain.ItemBug, Title: "登录偶发白屏", Status: "active"}
	createdBugs := domain.MyListView{Source: domain.MyListContribute, Kind: domain.ItemBug, BrowseType: "openedBy"}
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
	// results 在 done 之后发送：测试协程收到它再读 got / message，不与界面线程抢。
	results := make(chan struct{}, 2)
	var got []domain.Item
	var message string
	done := func(items []domain.Item, failure string) {
		got, message = items, failure
		results <- struct{}{}
	}
	app.Post(func() {
		runtime.session = &accountSession{account: "alice", gateway: gateway, controller: controller}
		runtime.viewSession.Set(runtime.session)
		// 基线还没登记：不在指派列表里的 Bug 被控制器拒绝。
		if err := controller.RunItemAction(context.Background(), bug, "resolve"); !errors.Is(err, application.ErrItemChanged) {
			t.Errorf("action before the created list loaded: %v, want ErrItemChanged", err)
		}
		gateway.created = []domain.Item{bug}
		runtime.loadMyListView(createdBugs, done)
	})
	app.WaitUntil(2*time.Second, func() bool { return len(results) >= 1 })
	<-results
	if message != "" || len(got) != 1 || got[0].ID != "312130" {
		t.Fatalf("loadMyListView = %#v, %q", got, message)
	}
	if len(gateway.views) != 1 || gateway.views[0] != createdBugs {
		t.Fatalf("gateway was asked for %#v, want the created-bug view %#v", gateway.views, createdBugs)
	}
	if err := controller.RunItemAction(context.Background(), bug, "resolve"); err != nil {
		t.Fatalf("RunItemAction after the created list loaded: %v", err)
	}

	app.Post(func() {
		gateway.err = errors.New("boom")
		runtime.loadMyListView(createdBugs, done)
	})
	app.WaitUntil(2*time.Second, func() bool { return len(results) >= 1 })
	<-results
	if message == "" || got != nil {
		t.Fatalf("failed reload = %#v, %q, want an error message and no items", got, message)
	}
	if err := controller.RunItemAction(context.Background(), bug, "resolve"); err != nil {
		t.Fatalf("a failed reload dropped the created baseline: %v", err)
	}
	if len(gateway.actions) != 2 || gateway.actions[1] != "bug:312130:resolve" {
		t.Fatalf("actions = %v, want the two accepted resolves", gateway.actions)
	}
}
