package application_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"chandao/zentaotray/internal/application"
	"chandao/zentaotray/internal/domain"
)

// fakeBatchGateway 是支持批量操作的网关：记下每次调用的参数，按预设的错误
// 序列回应。
type fakeBatchGateway struct {
	*fakeGateway
	batchErrs  []error
	batchCalls int
	lastKind   domain.ItemType
	lastAction string
	lastIDs    []string
	lastParams map[string]string
}

func (g *fakeBatchGateway) RunBatchAction(_ context.Context, itemType domain.ItemType, action string, ids []string, params map[string]string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.batchCalls++
	g.lastKind, g.lastAction, g.lastIDs, g.lastParams = itemType, action, ids, params
	if len(g.batchErrs) > 0 {
		err := g.batchErrs[0]
		g.batchErrs = g.batchErrs[1:]
		return err
	}
	return nil
}

// newBatchController 建一个基线里有着这些事项的控制器。
func newBatchController(t *testing.T, gateway application.ZentaoGateway, items ...domain.Item) *application.Controller {
	t.Helper()
	snapshot := application.DefaultSnapshot()
	snapshot.Initialized = true
	snapshot.Items = itemMap(items...)
	controller, err := application.NewController(context.Background(), gateway, &fakeStore{snapshot: snapshot}, &fakeNotifier{})
	if err != nil {
		t.Fatalf("NewController: %v", err)
	}
	return controller
}

// 批量提交：对象、操作、编号与参数原样交给网关；登录过一次就不再登录；禅道
// 跳过了一部分按原样带回（能处理的已经处理了）。
func TestControllerRunBatchAction(t *testing.T) {
	gateway := &fakeBatchGateway{fakeGateway: &fakeGateway{}}
	items := []domain.Item{testItem("28", domain.ItemTask, "wait"), testItem("29", domain.ItemTask, "doing")}
	bug := testItem("108", domain.ItemBug, "active")
	controller := newBatchController(t, gateway, append(slices.Clone(items), bug)...)
	ctx := context.Background()
	if err := controller.RunBatchAction(ctx, items, domain.BatchAssignTo, map[string]string{"assignedTo": "dev2"}); err != nil {
		t.Fatalf("RunBatchAction: %v", err)
	}
	if gateway.batchCalls != 1 || gateway.lastKind != domain.ItemTask || gateway.lastAction != domain.BatchAssignTo ||
		!slices.Equal(gateway.lastIDs, []string{"28", "29"}) || gateway.lastParams["assignedTo"] != "dev2" {
		t.Fatalf("batch = %d, %s %s %v %v", gateway.batchCalls, gateway.lastKind, gateway.lastAction, gateway.lastIDs, gateway.lastParams)
	}
	// 没选事项、网关不支持批量、混了类型：都不提交。
	if err := controller.RunBatchAction(ctx, nil, domain.BatchClose, nil); !errors.Is(err, application.ErrBatchEmpty) {
		t.Fatalf("empty: %v, want ErrBatchEmpty", err)
	}
	mixed := append(slices.Clone(items), bug)
	if err := controller.RunBatchAction(ctx, mixed, domain.BatchClose, nil); !errors.Is(err, application.ErrBatchUnsupported) {
		t.Fatalf("mixed kinds: %v, want ErrBatchUnsupported", err)
	}
	plain := newCreateController(t, &fakeGateway{})
	if err := plain.RunBatchAction(ctx, items, domain.BatchClose, nil); !errors.Is(err, application.ErrBatchUnsupported) {
		t.Fatalf("gateway without batch support: %v, want ErrBatchUnsupported", err)
	}
	if gateway.batchCalls != 1 {
		t.Fatalf("rejected batches reached the gateway: %d calls", gateway.batchCalls)
	}
	// 禅道跳过了一部分：原样带回（能处理的已经处理了，由界面转述）。
	gateway.batchErrs = []error{errors.New("batch close bug: zentao skipped part of a batch action: Bug 108 不是已解决状态")}
	if err := controller.RunBatchAction(ctx, items, domain.BatchClose, nil); err == nil || !strings.Contains(err.Error(), "不是已解决状态") {
		t.Fatalf("skipped batch: %v", err)
	}
	// 会话失效：重新登录后再提交一次（那时禅道什么都没做）。
	gateway.batchErrs = []error{application.ErrSessionExpired, nil}
	if err := controller.RunBatchAction(ctx, items, domain.BatchCancel, nil); err != nil {
		t.Fatalf("after re-login: %v", err)
	}
	if gateway.batchCalls != 4 || gateway.loginCalls != 2 {
		t.Fatalf("batch calls = %d, logins = %d; want 4 and 2", gateway.batchCalls, gateway.loginCalls)
	}
	// 重新登录后还是会话失效：交还给界面去登录。
	gateway.batchErrs = []error{application.ErrSessionExpired, application.ErrSessionExpired}
	if err := controller.RunBatchAction(ctx, items, domain.BatchCancel, nil); !errors.Is(err, application.ErrSessionExpired) {
		t.Fatalf("session still expired: %v", err)
	}
}

// 提交前逐条复核状态：有任何一条与基线对不上就整批不提交，并把对不上的
// 一次全报出来。
func TestControllerRunBatchActionChecksEveryItemFirst(t *testing.T) {
	gateway := &fakeBatchGateway{fakeGateway: &fakeGateway{}}
	task, other := testItem("28", domain.ItemTask, "wait"), testItem("29", domain.ItemTask, "doing")
	third := testItem("30", domain.ItemTask, "pause")
	controller := newBatchController(t, gateway, task, other, third)
	ctx := context.Background()
	staleTask, staleThird := task, third
	staleTask.Status, staleThird.Status = "done", "cancel"
	unknown := testItem("77", domain.ItemTask, "wait")

	for name, items := range map[string][]domain.Item{
		"status changed":  {staleTask, other},
		"not in baseline": {task, unknown},
		"two stale":       {staleTask, other, staleThird},
	} {
		err := controller.RunBatchAction(ctx, items, domain.BatchClose, nil)
		var stale *application.BatchStaleError
		if !errors.As(err, &stale) || !errors.Is(err, application.ErrItemChanged) {
			t.Fatalf("%s: error = %v, want BatchStaleError", name, err)
		}
		want := map[string][]string{
			"status changed":  {"task:28"},
			"not in baseline": {"task:77"},
			"two stale":       {"task:28", "task:30"},
		}[name]
		if !slices.Equal(stale.Keys, want) {
			t.Errorf("%s: stale keys = %v, want %v", name, stale.Keys, want)
		}
	}
	if gateway.batchCalls != 0 {
		t.Fatalf("a stale batch reached the gateway: %d calls", gateway.batchCalls)
	}
	// 状态对得上就照常提交。
	if err := controller.RunBatchAction(ctx, []domain.Item{task, other}, domain.BatchClose, nil); err != nil {
		t.Fatalf("fresh items: %v", err)
	}
}

// 基线：指派列表、「待我评审」的需求都算；复核用同一份状态。
func TestControllerRunBatchActionUsesSideBaselines(t *testing.T) {
	gateway := &fakeBatchGateway{fakeGateway: &fakeGateway{}}
	controller := newBatchController(t, gateway)
	story := testItem("9", domain.ItemStory, "reviewing")
	controller.SetReviewBaseline([]domain.Item{story})
	if err := controller.RunBatchAction(context.Background(), []domain.Item{story}, domain.BatchReview, map[string]string{"result": "pass"}); err != nil {
		t.Fatalf("review baseline item: %v", err)
	}
	changed := story
	changed.Status = "active"
	if err := controller.RunBatchAction(context.Background(), []domain.Item{changed}, domain.BatchReview, map[string]string{"result": "pass"}); !errors.Is(err, application.ErrItemChanged) {
		t.Fatalf("changed review item: %v, want ErrItemChanged", err)
	}
}
