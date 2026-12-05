package application_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"sync"
	"testing"
	"time"

	"chandao/zentaotray/internal/application"
	"chandao/zentaotray/internal/domain"
)

type fakeGateway struct {
	mu            sync.Mutex
	items         []domain.Item
	updatedItems  []domain.Item
	updatedErr    error
	updatedCalls  int
	fetchErrors   []error
	loginErrors   []error
	loginCalls    int
	fetchCalls    int
	fetchStarted  chan struct{}
	fetchContinue chan struct{}

	actionCalls    int
	actionErrs     []error
	lastActionItem domain.Item
	lastAction     string
}

// AddComment 评论不参与本文件的用例，直接拒绝以防误用。
func (g *fakeGateway) DownloadAttachment(context.Context, string, int64) ([]byte, error) {
	return nil, errors.New("unexpected DownloadAttachment in this test")
}

func (g *fakeGateway) AddComment(context.Context, domain.ItemType, string, string) error {
	return errors.New("unexpected AddComment in this test")
}

// RunItemAction 记录调用并按预设错误序列返回。
func (g *fakeGateway) RunItemAction(ctx context.Context, itemType domain.ItemType, id, action string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.actionCalls++
	g.lastActionItem = domain.Item{ID: id, Type: itemType}
	g.lastAction = action
	if len(g.actionErrs) > 0 {
		err := g.actionErrs[0]
		g.actionErrs = g.actionErrs[1:]
		return err
	}
	return nil
}

func (g *fakeGateway) Login(ctx context.Context) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.loginCalls++
	if len(g.loginErrors) > 0 {
		err := g.loginErrors[0]
		g.loginErrors = g.loginErrors[1:]
		if err != nil {
			return err
		}
	}
	return nil
}

func (g *fakeGateway) FetchAssignedItemsUpdatedSince(ctx context.Context, since time.Time) ([]domain.Item, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.updatedCalls++
	if len(g.fetchErrors) > 0 {
		err := g.fetchErrors[0]
		g.fetchErrors = g.fetchErrors[1:]
		if err != nil {
			return nil, err
		}
	}
	if g.updatedErr != nil {
		return nil, g.updatedErr
	}
	if g.updatedItems != nil {
		return append([]domain.Item(nil), g.updatedItems...), nil
	}
	return append([]domain.Item(nil), g.items...), nil
}

func (g *fakeGateway) FetchAssignedItems(ctx context.Context) ([]domain.Item, error) {
	g.mu.Lock()
	g.fetchCalls++
	started, continueFetch := g.fetchStarted, g.fetchContinue
	var err error
	if len(g.fetchErrors) > 0 {
		err = g.fetchErrors[0]
		g.fetchErrors = g.fetchErrors[1:]
	}
	items := append([]domain.Item(nil), g.items...)
	g.mu.Unlock()

	if started != nil {
		select {
		case started <- struct{}{}:
		default:
		}
	}
	if continueFetch != nil {
		select {
		case <-continueFetch:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return items, err
}

type fakeLazyGateway struct {
	*fakeGateway
	recent      application.RecentItems
	recentCalls int
	page        application.ItemPage
	detail      domain.ItemDetail
	detailCalls int
	pageCalls   int
	lastKind    domain.ItemType
	lastPage    int
	lastSize    int
}

func (g *fakeLazyGateway) FetchRecentItems(ctx context.Context, limit int) (application.RecentItems, error) {
	g.recentCalls++
	return g.recent, nil
}

func (g *fakeLazyGateway) FetchAssignedPage(ctx context.Context, kind domain.ItemType, page, pageSize int) (application.ItemPage, error) {
	g.pageCalls++
	g.lastKind, g.lastPage, g.lastSize = kind, page, pageSize
	return g.page, nil
}

func (g *fakeLazyGateway) FetchItemDetail(ctx context.Context, kind domain.ItemType, id string) (domain.ItemDetail, error) {
	g.detailCalls++
	return g.detail, nil
}

func (g *fakeGateway) counts() (int, int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.loginCalls, g.fetchCalls
}

func TestControllerUsesLightweightPollingAndOnDemandPages(t *testing.T) {
	oldTask := testItem("1", domain.ItemTask, "doing")
	updatedTask := oldTask
	updatedTask.Status = "done"
	newBug := testItem("2", domain.ItemBug, "active")
	snapshot := application.DefaultSnapshot()
	snapshot.Initialized = true
	snapshot.Items = itemMap(oldTask)
	gateway := &fakeLazyGateway{
		fakeGateway: &fakeGateway{},
		recent: application.RecentItems{
			Items:  []domain.Item{updatedTask, newBug},
			Totals: map[domain.ItemType]int{domain.ItemTask: 5, domain.ItemBug: 2, domain.ItemStory: 1},
		},
		page: application.ItemPage{Items: []domain.Item{testItem("3", domain.ItemStory, "active")}, Total: 1, Page: 2, PageSize: 20},
	}
	store := &fakeStore{snapshot: snapshot}
	notifier := &fakeNotifier{}
	controller, err := application.NewController(context.Background(), gateway, store, notifier)
	if err != nil {
		t.Fatal(err)
	}
	result, err := controller.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if gateway.recentCalls != 1 || gateway.fetchCalls != 0 || gateway.updatedCalls != 0 {
		t.Fatalf("recent/full/incremental calls = %d/%d/%d, want 1/0/0", gateway.recentCalls, gateway.fetchCalls, gateway.updatedCalls)
	}
	if len(result.Changes) != 2 || result.Snapshot.Totals[domain.ItemTask] != 5 {
		t.Fatalf("result = %#v, want two changes and totals", result)
	}
	if result.Snapshot.Items[oldTask.Key()] != updatedTask || result.Snapshot.Items[newBug.Key()] != newBug {
		t.Fatalf("recent items were not merged into the cache: %#v", result.Snapshot.Items)
	}
	page, err := controller.FetchAssignedPage(context.Background(), domain.ItemStory, 2, 20)
	if err != nil {
		t.Fatal(err)
	}
	if gateway.pageCalls != 1 || gateway.lastKind != domain.ItemStory || gateway.lastPage != 2 || gateway.lastSize != 20 {
		t.Fatalf("page request = %#v", gateway)
	}
	if len(page.Items) != 1 || controller.CurrentSnapshot().Items["story:3"].ID != "3" {
		t.Fatalf("page was not cached: %#v", page)
	}
	if _, err := controller.FetchAssignedPage(context.Background(), domain.ItemStory, 2, 20); err != nil {
		t.Fatal(err)
	}
	if gateway.pageCalls != 1 {
		t.Fatalf("page calls = %d, want cached page to avoid a second request", gateway.pageCalls)
	}
	gateway.detail = domain.ItemDetail{Main: "完整正文"}
	detail, err := controller.FetchItemDetail(context.Background(), newBug)
	if err != nil || detail.Main != "完整正文" || gateway.detailCalls != 1 {
		t.Fatalf("detail = %#v, err %v, calls %d", detail, err, gateway.detailCalls)
	}
	stale := newBug
	stale.Status = "closed"
	if _, err := controller.FetchItemDetail(context.Background(), stale); !errors.Is(err, application.ErrItemChanged) {
		t.Fatalf("stale detail error = %v", err)
	}
}

type fakeStore struct {
	mu        sync.Mutex
	snapshot  application.Snapshot
	loadErr   error
	saveErr   error
	saveCalls int
}

func (s *fakeStore) Load(ctx context.Context) (application.Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneSnapshot(s.snapshot), s.loadErr
}

func (s *fakeStore) Save(ctx context.Context, snapshot application.Snapshot) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.saveCalls++
	if s.saveErr != nil {
		return s.saveErr
	}
	s.snapshot = cloneSnapshot(snapshot)
	return nil
}

func (s *fakeStore) state() (application.Snapshot, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneSnapshot(s.snapshot), s.saveCalls
}

type fakeNotifier struct {
	mu      sync.Mutex
	batches [][]domain.Change
	hook    func()
}

func (n *fakeNotifier) Notify(ctx context.Context, changes []domain.Change) {
	n.mu.Lock()
	n.batches = append(n.batches, append([]domain.Change(nil), changes...))
	hook := n.hook
	n.mu.Unlock()
	if hook != nil {
		hook()
	}
}

func (n *fakeNotifier) notifications() [][]domain.Change {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([][]domain.Change(nil), n.batches...)
}

func cloneSnapshot(snapshot application.Snapshot) application.Snapshot {
	items := make(map[string]domain.Item, len(snapshot.Items))
	for key, item := range snapshot.Items {
		items[key] = item
	}
	snapshot.Items = items
	totals := make(map[domain.ItemType]int, len(snapshot.Totals))
	for kind, total := range snapshot.Totals {
		totals[kind] = total
	}
	snapshot.Totals = totals
	return snapshot
}

// FetchAllAssigned 是项目/搜索跨页筛选的数据源：它把全量结果并入本地
// 快照（详情与写操作的状态校验要用），并清掉可能过期的按页缓存。
func TestControllerFetchAllAssignedMergesSnapshotAndClearsPages(t *testing.T) {
	recent := testItem("1", domain.ItemTask, "doing")
	story := testItem("7", domain.ItemStory, "active")
	bug := testItem("9", domain.ItemBug, "active")
	snapshot := application.DefaultSnapshot()
	snapshot.Initialized = true
	snapshot.Items = itemMap(recent)
	gateway := &fakeLazyGateway{
		fakeGateway: &fakeGateway{items: []domain.Item{recent, story, bug}},
		page:        application.ItemPage{Items: []domain.Item{story}, Total: 1, Page: 1, PageSize: 10},
	}
	controller, err := application.NewController(context.Background(), gateway, &fakeStore{snapshot: snapshot}, &fakeNotifier{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := controller.FetchAssignedPage(context.Background(), domain.ItemStory, 1, 10); err != nil {
		t.Fatal(err)
	}
	if gateway.pageCalls != 1 {
		t.Fatalf("page calls = %d, want 1", gateway.pageCalls)
	}

	items, err := controller.FetchAllAssigned(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 || gateway.fetchCalls != 1 {
		t.Fatalf("items = %d, full fetch calls = %d, want 3/1", len(items), gateway.fetchCalls)
	}
	cached := controller.CurrentSnapshot().Items
	for _, item := range []domain.Item{recent, story, bug} {
		if cached[item.Key()] != item {
			t.Fatalf("%s was not merged into the snapshot: %#v", item.Key(), cached[item.Key()])
		}
	}
	// 全量结果比按页缓存新：下一次翻页必须重新请求。
	if _, err := controller.FetchAssignedPage(context.Background(), domain.ItemStory, 1, 10); err != nil {
		t.Fatal(err)
	}
	if gateway.pageCalls != 2 {
		t.Fatalf("page calls after full fetch = %d, want the stale page cache dropped", gateway.pageCalls)
	}
}

func itemMap(items ...domain.Item) map[string]domain.Item {
	result := make(map[string]domain.Item, len(items))
	for _, item := range items {
		result[item.Key()] = item
	}
	return result
}

func testItem(id string, itemType domain.ItemType, status string) domain.Item {
	return domain.Item{
		ID:        id,
		Type:      itemType,
		Title:     "Item " + id,
		Project:   "Web",
		Status:    status,
		UpdatedAt: "2026-11-27T10:00:00Z",
		URL:       "https://example.com/item-" + id + ".html",
	}
}

func newTestController(t *testing.T, gateway *fakeGateway, store *fakeStore, notifier *fakeNotifier) *application.Controller {
	t.Helper()
	controller, err := application.NewController(context.Background(), gateway, store, notifier)
	if err != nil {
		t.Fatalf("NewController() error = %v", err)
	}
	return controller
}

func TestRefreshNotifiesForNewAndStatusChangesAfterSave(t *testing.T) {
	oldTask := testItem("1", domain.ItemTask, "doing")
	updatedTask := oldTask
	updatedTask.Status = "done"
	newBug := testItem("2", domain.ItemBug, "active")
	snapshot := application.DefaultSnapshot()
	snapshot.Initialized = true
	snapshot.Items = itemMap(oldTask)
	gateway := &fakeGateway{items: []domain.Item{updatedTask, newBug}}
	store := &fakeStore{snapshot: snapshot}
	notifier := &fakeNotifier{}
	notifier.hook = func() {
		saved, saveCalls := store.state()
		if _, exists := saved.Items[updatedTask.Key()]; exists {
			t.Errorf("Notify() ran before the finished task was removed from the index")
		}
		if saveCalls != 1 || saved.Items[newBug.Key()].Status != "active" {
			t.Errorf("Notify() ran before updated snapshot was saved")
		}
	}
	controller := newTestController(t, gateway, store, notifier)

	result, err := controller.Refresh(context.Background())
	if err != nil {
		t.Fatalf("Refresh() error = %v", err)
	}
	want := []domain.Change{
		{Kind: domain.ChangeNew, Item: newBug},
		{Kind: domain.ChangeStatus, Item: updatedTask, Old: "doing", New: "done"},
	}
	if !reflect.DeepEqual(result.Changes, want) {
		t.Errorf("Refresh() changes = %#v, want %#v", result.Changes, want)
	}
	if got := notifier.notifications(); len(got) != 1 || !reflect.DeepEqual(got[0], want) {
		t.Errorf("Notify() batches = %#v, want one batch %#v", got, want)
	}
}

func TestRefreshNotificationCanUpdateSettings(t *testing.T) {
	oldItem := testItem("1", domain.ItemTask, "doing")
	newItem := testItem("2", domain.ItemBug, "active")
	snapshot := application.DefaultSnapshot()
	snapshot.Initialized = true
	snapshot.Items = itemMap(oldItem)
	gateway := &fakeGateway{items: []domain.Item{newItem}}
	store := &fakeStore{snapshot: snapshot}
	notifier := &fakeNotifier{}
	controller := newTestController(t, gateway, store, notifier)
	settingsDone := make(chan error, 1)
	notifier.hook = func() {
		settingsDone <- controller.UpdateSettings(context.Background(), 30, true, 12)
	}
	refreshDone := make(chan error, 1)
	go func() {
		_, err := controller.Refresh(context.Background())
		refreshDone <- err
	}()

	select {
	case err := <-settingsDone:
		if err != nil {
			t.Fatalf("UpdateSettings() from Notify() error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Refresh() deadlocked: Notify() could not call UpdateSettings() while refreshMu was held")
	}
	select {
	case err := <-refreshDone:
		if err != nil {
			t.Fatalf("Refresh() error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Refresh() did not finish after Notify() updated settings")
	}
	saved, saveCalls := store.state()
	if saveCalls != 2 {
		t.Errorf("Save() calls = %d, want 2", saveCalls)
	}
	if saved.PollSeconds != 30 || !saved.NotificationsEnabled || saved.PopupSeconds != 12 || saved.Items[newItem.Key()] != newItem {
		t.Errorf("final snapshot = %#v, want updated settings and new baseline", saved)
	}
}

func TestControllerPersistsPendingNotificationsUntilAcknowledged(t *testing.T) {
	oldTask := testItem("1", domain.ItemTask, "doing")
	updatedTask := oldTask
	updatedTask.Status = "done"
	newBug := testItem("2", domain.ItemBug, "active")
	snapshot := application.DefaultSnapshot()
	snapshot.Initialized = true
	snapshot.Items = itemMap(oldTask)
	store := &fakeStore{snapshot: snapshot}
	controller := newTestController(t, &fakeGateway{items: []domain.Item{updatedTask, newBug}}, store, &fakeNotifier{})

	if _, err := controller.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh() error = %v", err)
	}
	saved, _ := store.state()
	if len(saved.PendingNotifications) != 2 {
		t.Fatalf("pending notifications after refresh = %d, want 2", len(saved.PendingNotifications))
	}
	restored := controller.PendingNotifications(application.PendingNotificationMaxAge)
	if len(restored) != 2 {
		t.Fatalf("PendingNotifications() = %d, want 2", len(restored))
	}

	if err := controller.AcknowledgeNotifications(context.Background(), []string{newBug.Key()}); err != nil {
		t.Fatalf("AcknowledgeNotifications() error = %v", err)
	}
	saved, _ = store.state()
	if len(saved.PendingNotifications) != 1 || saved.PendingNotifications[0].Change.Item.Key() != updatedTask.Key() {
		t.Fatalf("pending after acknowledge = %#v, want only %s", saved.PendingNotifications, updatedTask.Key())
	}

	if err := controller.UpdateSettings(context.Background(), 60, false, 8); err != nil {
		t.Fatalf("UpdateSettings() error = %v", err)
	}
	saved, _ = store.state()
	if len(saved.PendingNotifications) != 0 {
		t.Fatalf("pending after disabling notifications = %#v, want none", saved.PendingNotifications)
	}
}

func TestStopCancelsInFlightRefreshAndWaitsForErrorCallback(t *testing.T) {
	fetchStarted := make(chan struct{}, 1)
	continueFetch := make(chan struct{})
	gateway := &fakeGateway{fetchStarted: fetchStarted, fetchContinue: continueFetch}
	controller := newTestController(t, gateway, &fakeStore{snapshot: application.DefaultSnapshot()}, &fakeNotifier{})
	errorsSeen := make(chan error, 1)
	controller.Start(context.Background(), nil, func(err error) {
		errorsSeen <- err
	})
	select {
	case <-fetchStarted:
	case <-time.After(time.Second):
		t.Fatal("Start() did not begin fetching")
	}

	stopped := make(chan struct{})
	go func() {
		controller.Stop()
		close(stopped)
	}()
	select {
	case err := <-errorsSeen:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("onError() = %v, want context cancellation", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Stop() did not cancel the in-flight refresh")
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("Stop() returned before the controller goroutine exited")
	}
}

func TestStartRefreshesImmediatelyAndStopWaits(t *testing.T) {
	item := testItem("1", domain.ItemTask, "doing")
	fetchStarted := make(chan struct{}, 1)
	continueFetch := make(chan struct{})
	gateway := &fakeGateway{
		items:         []domain.Item{item},
		fetchStarted:  fetchStarted,
		fetchContinue: continueFetch,
	}
	store := &fakeStore{snapshot: application.DefaultSnapshot()}
	controller := newTestController(t, gateway, store, &fakeNotifier{})
	results := make(chan application.RefreshResult, 1)
	errorsSeen := make(chan error, 1)

	controller.Start(context.Background(), func(result application.RefreshResult) {
		results <- result
	}, func(err error) {
		errorsSeen <- err
	})
	select {
	case <-fetchStarted:
	case <-time.After(time.Second):
		t.Fatal("Start() did not begin an immediate refresh")
	}
	select {
	case result := <-results:
		t.Fatalf("onResult ran before immediate fetch completed: %#v", result)
	default:
	}
	close(continueFetch)
	select {
	case result := <-results:
		if !result.Snapshot.Initialized || result.Snapshot.Items[item.Key()] != item {
			t.Errorf("immediate result snapshot = %#v, want initialized item", result.Snapshot)
		}
	case err := <-errorsSeen:
		t.Fatalf("immediate refresh error = %v", err)
	case <-time.After(time.Second):
		t.Fatal("Start() did not report immediate refresh result")
	}

	stopped := make(chan struct{})
	go func() {
		controller.Stop()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("Stop() did not return")
	}
	controller.Stop()
}

func TestStartPollingSkipsImmediateRefresh(t *testing.T) {
	item := testItem("1", domain.ItemTask, "doing")
	gateway := &fakeGateway{items: []domain.Item{item}}
	store := &fakeStore{snapshot: application.DefaultSnapshot()}
	controller := newTestController(t, gateway, store, &fakeNotifier{})
	if _, err := controller.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh() error = %v", err)
	}

	controller.StartPolling(context.Background(), nil, nil)
	time.Sleep(50 * time.Millisecond)
	loginCalls, fetchCalls := gateway.counts()
	if loginCalls != 1 || fetchCalls != 1 {
		t.Errorf("gateway calls after StartPolling = (%d logins, %d fetches), want (1, 1)", loginCalls, fetchCalls)
	}
	controller.Stop()
}

func TestConcurrentRefreshIsSerialized(t *testing.T) {
	fetchStarted := make(chan struct{}, 2)
	continueFetch := make(chan struct{})
	gateway := &fakeGateway{fetchStarted: fetchStarted, fetchContinue: continueFetch}
	store := &fakeStore{snapshot: application.DefaultSnapshot()}
	controller := newTestController(t, gateway, store, &fakeNotifier{})
	firstDone := make(chan error, 1)
	secondStarted := make(chan struct{})
	secondDone := make(chan error, 1)

	go func() {
		_, err := controller.Refresh(context.Background())
		firstDone <- err
	}()
	select {
	case <-fetchStarted:
	case <-time.After(time.Second):
		t.Fatal("first Refresh() did not start fetching")
	}
	go func() {
		close(secondStarted)
		_, err := controller.Refresh(context.Background())
		secondDone <- err
	}()
	<-secondStarted

	select {
	case <-fetchStarted:
		t.Fatal("second Refresh() fetched while the first refresh was blocked")
	case <-time.After(50 * time.Millisecond):
	}
	close(continueFetch)
	for name, done := range map[string]<-chan error{"first": firstDone, "second": secondDone} {
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("%s Refresh() error = %v", name, err)
			}
		case <-time.After(time.Second):
			t.Errorf("%s Refresh() did not finish", name)
		}
	}
	loginCalls, fetchCalls := gateway.counts()
	if loginCalls != 1 || fetchCalls+gateway.updatedCalls != 2 {
		t.Errorf("gateway calls = (%d logins, %d fetches, %d incremental), want (1, 2 total)", loginCalls, fetchCalls, gateway.updatedCalls)
	}
}

func TestUpdateSettingsWaitsForInFlightRefresh(t *testing.T) {
	fetchStarted := make(chan struct{}, 1)
	continueFetch := make(chan struct{})
	gateway := &fakeGateway{fetchStarted: fetchStarted, fetchContinue: continueFetch}
	store := &fakeStore{snapshot: application.DefaultSnapshot()}
	controller := newTestController(t, gateway, store, &fakeNotifier{})
	refreshDone := make(chan error, 1)
	settingsStarted := make(chan struct{})
	settingsDone := make(chan error, 1)

	go func() {
		_, err := controller.Refresh(context.Background())
		refreshDone <- err
	}()
	select {
	case <-fetchStarted:
	case <-time.After(time.Second):
		t.Fatal("Refresh() did not start fetching")
	}
	go func() {
		close(settingsStarted)
		settingsDone <- controller.UpdateSettings(context.Background(), 30, false, 0)
	}()
	<-settingsStarted
	select {
	case err := <-settingsDone:
		t.Fatalf("UpdateSettings() completed during refresh: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	close(continueFetch)
	for name, done := range map[string]<-chan error{"refresh": refreshDone, "settings": settingsDone} {
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("%s error = %v", name, err)
			}
		case <-time.After(time.Second):
			t.Errorf("%s did not finish", name)
		}
	}
	saved, saveCalls := store.state()
	if saveCalls != 2 {
		t.Errorf("Save() calls = %d, want 2", saveCalls)
	}
	if saved.PollSeconds != 30 || saved.NotificationsEnabled || saved.PopupSeconds != 0 || !saved.Initialized {
		t.Errorf("final snapshot = %#v, want initialized snapshot with settings (30, false)", saved)
	}
}

func TestUpdateSettingsSaveFailureDoesNotChangeSettings(t *testing.T) {
	saveErr := errors.New("read-only state")
	store := &fakeStore{snapshot: application.DefaultSnapshot(), saveErr: saveErr}
	controller := newTestController(t, &fakeGateway{}, store, &fakeNotifier{})

	if err := controller.UpdateSettings(context.Background(), 30, false, 8); !errors.Is(err, saveErr) {
		t.Fatalf("UpdateSettings() error = %v, want wrapped save error", err)
	}
	saved, _ := store.state()
	if saved.PollSeconds != 60 || !saved.NotificationsEnabled {
		t.Errorf("settings after failed save = (%d, %t), want unchanged (60, true)", saved.PollSeconds, saved.NotificationsEnabled)
	}
}

func TestUpdateSettingsValidatesAndPersistsWithoutChangingBaseline(t *testing.T) {
	item := testItem("1", domain.ItemTask, "doing")
	lastSuccess := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	snapshot := application.DefaultSnapshot()
	snapshot.Initialized = true
	snapshot.Items = itemMap(item)
	snapshot.LastSuccess = lastSuccess
	store := &fakeStore{snapshot: snapshot}
	controller := newTestController(t, &fakeGateway{}, store, &fakeNotifier{})

	for _, seconds := range []int{-1, 0, 29, 301} {
		if err := controller.UpdateSettings(context.Background(), seconds, false, 8); !errors.Is(err, application.ErrInvalidSettings) {
			t.Errorf("UpdateSettings(%d) error = %v, want ErrInvalidSettings", seconds, err)
		}
	}
	if _, saveCalls := store.state(); saveCalls != 0 {
		t.Fatalf("Save() calls after invalid settings = %d, want 0", saveCalls)
	}

	for _, settings := range []struct {
		seconds       int
		notifications bool
		popupSeconds  int
	}{{seconds: 30, notifications: false, popupSeconds: 0}, {seconds: 300, notifications: true, popupSeconds: 60}} {
		if err := controller.UpdateSettings(context.Background(), settings.seconds, settings.notifications, settings.popupSeconds); err != nil {
			t.Fatalf("UpdateSettings(%d, %t, %d) error = %v", settings.seconds, settings.notifications, settings.popupSeconds, err)
		}
	}
	saved, saveCalls := store.state()
	if saveCalls != 2 {
		t.Errorf("Save() calls = %d, want 2", saveCalls)
	}
	if saved.PollSeconds != 300 || !saved.NotificationsEnabled || saved.PopupSeconds != 60 {
		t.Errorf("saved settings = (%d, %t, %d), want (300, true, 60)", saved.PollSeconds, saved.NotificationsEnabled, saved.PopupSeconds)
	}
	if !saved.Initialized || !saved.LastSuccess.Equal(lastSuccess) || !reflect.DeepEqual(saved.Items, snapshot.Items) {
		t.Errorf("UpdateSettings() changed baseline: %#v", saved)
	}
}

func TestNewControllerRejectsUnloadableOrInvalidState(t *testing.T) {
	loadErr := errors.New("decode state file: invalid character")
	invalidSnapshot := application.DefaultSnapshot()
	invalidSnapshot.PollSeconds = 0
	tests := []struct {
		name  string
		store *fakeStore
	}{
		{name: "load failure", store: &fakeStore{loadErr: loadErr}},
		{name: "invalid loaded settings", store: &fakeStore{snapshot: invalidSnapshot}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gateway := &fakeGateway{}
			controller, err := application.NewController(context.Background(), gateway, tt.store, &fakeNotifier{})
			if err == nil {
				t.Fatal("NewController() error = nil, want startup failure")
			}
			if controller != nil {
				t.Errorf("NewController() controller = %#v, want nil", controller)
			}
			if !errors.Is(err, application.ErrStateLoad) {
				t.Errorf("NewController() error = %v, want ErrStateLoad", err)
			}
			if tt.store.loadErr != nil && !errors.Is(err, loadErr) {
				t.Errorf("NewController() error = %v, want wrapped load cause", err)
			}
			loginCalls, fetchCalls := gateway.counts()
			if loginCalls != 0 || fetchCalls != 0 {
				t.Errorf("gateway calls = (%d logins, %d fetches), want no calls", loginCalls, fetchCalls)
			}
		})
	}
}

func TestRefreshNotificationsDisabledStillReportsChanges(t *testing.T) {
	oldItem := testItem("1", domain.ItemTask, "doing")
	newItem := testItem("2", domain.ItemBug, "active")
	snapshot := application.DefaultSnapshot()
	snapshot.Initialized = true
	snapshot.NotificationsEnabled = false
	snapshot.Items = itemMap(oldItem)
	gateway := &fakeGateway{items: []domain.Item{newItem}}
	store := &fakeStore{snapshot: snapshot}
	notifier := &fakeNotifier{}
	controller := newTestController(t, gateway, store, notifier)

	events := &fakeNotifier{}
	controller.SetOnChanges(events.Notify)

	result, err := controller.Refresh(context.Background())
	if err != nil {
		t.Fatalf("Refresh() error = %v", err)
	}
	want := []domain.Change{{Kind: domain.ChangeNew, Item: newItem}}
	if !reflect.DeepEqual(result.Changes, want) {
		t.Errorf("Refresh() changes = %#v, want %#v", result.Changes, want)
	}
	if got := events.notifications(); !reflect.DeepEqual(got, [][]domain.Change{want}) {
		t.Errorf("onChanges batches = %#v, want one batch %#v", got, want)
	}
	if _, saveCalls := store.state(); saveCalls != 1 {
		t.Errorf("Save() calls = %d, want 1", saveCalls)
	}
	if got := notifier.notifications(); len(got) != 0 {
		t.Errorf("Notify() calls = %d, want 0 when disabled", len(got))
	}
}

func TestRefreshSaveFailureSkipsNotificationAndPreservesBaseline(t *testing.T) {
	oldItem := testItem("1", domain.ItemTask, "doing")
	newItem := testItem("2", domain.ItemBug, "active")
	snapshot := application.DefaultSnapshot()
	snapshot.Initialized = true
	snapshot.Items = itemMap(oldItem)
	saveErr := errors.New("disk full")
	gateway := &fakeGateway{items: []domain.Item{newItem}}
	store := &fakeStore{snapshot: snapshot, saveErr: saveErr}
	notifier := &fakeNotifier{}
	controller := newTestController(t, gateway, store, notifier)

	if _, err := controller.Refresh(context.Background()); !errors.Is(err, saveErr) {
		t.Fatalf("Refresh() error = %v, want wrapped save error", err)
	}
	if got := notifier.notifications(); len(got) != 0 {
		t.Fatalf("Notify() calls after failed save = %d, want 0", len(got))
	}

	store.mu.Lock()
	store.saveErr = nil
	store.mu.Unlock()
	result, err := controller.Refresh(context.Background())
	if err != nil {
		t.Fatalf("second Refresh() error = %v", err)
	}
	want := []domain.Change{{Kind: domain.ChangeNew, Item: newItem}}
	if !reflect.DeepEqual(result.Changes, want) {
		t.Errorf("second Refresh() changes = %#v, want %#v from preserved baseline", result.Changes, want)
	}
	if got := notifier.notifications(); len(got) != 1 {
		t.Errorf("Notify() calls = %d, want 1 after successful save", len(got))
	}
}

func TestRefreshRepeatedSessionExpiryDoesNotSaveOrNotify(t *testing.T) {
	item := testItem("1", domain.ItemTask, "doing")
	snapshot := application.DefaultSnapshot()
	snapshot.Initialized = true
	snapshot.Items = itemMap(item)
	gateway := &fakeGateway{fetchErrors: []error{
		fmt.Errorf("first fetch: %w", application.ErrSessionExpired),
		fmt.Errorf("retry fetch: %w", application.ErrSessionExpired),
	}}
	store := &fakeStore{snapshot: snapshot}
	notifier := &fakeNotifier{}
	controller := newTestController(t, gateway, store, notifier)

	_, err := controller.Refresh(context.Background())
	if !errors.Is(err, application.ErrSessionExpired) {
		t.Fatalf("Refresh() error = %v, want session expiry", err)
	}
	loginCalls, fetchCalls := gateway.counts()
	if loginCalls != 2 || fetchCalls+gateway.updatedCalls != 2 {
		t.Errorf("gateway calls = (%d logins, %d fetches, %d incremental), want (2, 2 total)", loginCalls, fetchCalls, gateway.updatedCalls)
	}
	if _, saveCalls := store.state(); saveCalls != 0 {
		t.Errorf("Save() calls = %d, want 0", saveCalls)
	}
	if got := notifier.notifications(); len(got) != 0 {
		t.Errorf("Notify() calls = %d, want 0", len(got))
	}

	gateway.mu.Lock()
	gateway.fetchErrors = append(gateway.fetchErrors, nil)
	gateway.mu.Unlock()
	if _, err := controller.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh() after repeated expiry error = %v", err)
	}
	loginCalls, fetchCalls = gateway.counts()
	if loginCalls != 3 || fetchCalls+gateway.updatedCalls != 3 {
		t.Errorf("gateway calls after recovery = (%d logins, %d fetches, %d incremental), want (3, 3 total)", loginCalls, fetchCalls, gateway.updatedCalls)
	}
}

func TestRefreshSessionExpiryLogsInOnceAndRetries(t *testing.T) {
	oldItem := testItem("1", domain.ItemTask, "doing")
	newItem := testItem("2", domain.ItemBug, "active")
	snapshot := application.DefaultSnapshot()
	snapshot.Initialized = true
	snapshot.Items = itemMap(oldItem)
	gateway := &fakeGateway{
		items:       []domain.Item{newItem},
		fetchErrors: []error{fmt.Errorf("fetch page: %w", application.ErrSessionExpired), nil},
	}
	store := &fakeStore{snapshot: snapshot}
	notifier := &fakeNotifier{}
	controller := newTestController(t, gateway, store, notifier)

	result, err := controller.Refresh(context.Background())
	if err != nil {
		t.Fatalf("Refresh() error = %v", err)
	}
	want := []domain.Change{{Kind: domain.ChangeNew, Item: newItem}}
	if !reflect.DeepEqual(result.Changes, want) {
		t.Errorf("Refresh() changes = %#v, want %#v", result.Changes, want)
	}
	loginCalls, fetchCalls := gateway.counts()
	if loginCalls != 2 || fetchCalls+gateway.updatedCalls != 2 {
		t.Errorf("gateway calls = (%d logins, %d fetches, %d incremental), want (2, 2 total)", loginCalls, fetchCalls, gateway.updatedCalls)
	}
	if _, saveCalls := store.state(); saveCalls != 1 {
		t.Errorf("Save() calls = %d, want 1", saveCalls)
	}
	if got := notifier.notifications(); len(got) != 1 {
		t.Errorf("Notify() calls = %d, want 1", len(got))
	}
}

func TestRefreshFetchFailurePreservesSnapshotWithoutSaveOrNotification(t *testing.T) {
	oldItem := testItem("1", domain.ItemTask, "doing")
	newItem := testItem("2", domain.ItemBug, "active")
	lastSuccess := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	snapshot := application.DefaultSnapshot()
	snapshot.Initialized = true
	snapshot.Items = itemMap(oldItem)
	snapshot.LastSuccess = lastSuccess
	fetchErr := errors.New("parse assigned page")
	gateway := &fakeGateway{items: []domain.Item{newItem}, fetchErrors: []error{fetchErr}}
	store := &fakeStore{snapshot: snapshot}
	notifier := &fakeNotifier{}
	controller := newTestController(t, gateway, store, notifier)

	_, err := controller.Refresh(context.Background())
	if !errors.Is(err, fetchErr) {
		t.Fatalf("Refresh() error = %v, want wrapped fetch error", err)
	}
	saved, saveCalls := store.state()
	if saveCalls != 0 {
		t.Errorf("Save() calls = %d, want 0", saveCalls)
	}
	if !reflect.DeepEqual(saved, snapshot) {
		t.Errorf("saved snapshot = %#v, want unchanged %#v", saved, snapshot)
	}
	if got := notifier.notifications(); len(got) != 0 {
		t.Errorf("Notify() calls = %d, want 0", len(got))
	}
}

func TestRefreshDuplicateDoesNotNotify(t *testing.T) {
	item := testItem("1", domain.ItemTask, "doing")
	snapshot := application.DefaultSnapshot()
	snapshot.Initialized = true
	snapshot.Items = itemMap(item)
	gateway := &fakeGateway{items: []domain.Item{item, item}}
	store := &fakeStore{snapshot: snapshot}
	notifier := &fakeNotifier{}
	controller := newTestController(t, gateway, store, notifier)

	result, err := controller.Refresh(context.Background())
	if err != nil {
		t.Fatalf("Refresh() error = %v", err)
	}
	if len(result.Changes) != 0 {
		t.Errorf("Refresh() changes = %#v, want no changes", result.Changes)
	}
	if got := notifier.notifications(); len(got) != 0 {
		t.Errorf("Notify() calls = %d, want 0", len(got))
	}
	if _, saveCalls := store.state(); saveCalls != 0 {
		t.Errorf("Save() calls = %d, want 0 for an unchanged incremental refresh", saveCalls)
	}
}

func TestIncrementalRefreshPersistsEveryTenRounds(t *testing.T) {
	item := testItem("1", domain.ItemTask, "doing")
	snapshot := application.DefaultSnapshot()
	snapshot.Initialized = true
	snapshot.Items = itemMap(item)
	gateway := &fakeGateway{updatedItems: []domain.Item{item}}
	store := &fakeStore{snapshot: snapshot}
	controller := newTestController(t, gateway, store, &fakeNotifier{})

	for round := 1; round <= 10; round++ {
		if _, err := controller.Refresh(context.Background()); err != nil {
			t.Fatalf("Refresh() round %d: %v", round, err)
		}
		_, saveCalls := store.state()
		wantSaves := 0
		if round == 10 {
			wantSaves = 1
		}
		if saveCalls != wantSaves {
			t.Fatalf("round %d Save() calls = %d, want %d", round, saveCalls, wantSaves)
		}
	}
}

func TestRefreshRejectsOversizedSnapshot(t *testing.T) {
	items := make([]domain.Item, 20001)
	for index := range items {
		items[index] = testItem(fmt.Sprint(index+1), domain.ItemTask, "doing")
	}
	gateway := &fakeGateway{items: items}
	store := &fakeStore{snapshot: application.DefaultSnapshot()}
	notifier := &fakeNotifier{}
	controller := newTestController(t, gateway, store, notifier)

	if _, err := controller.Refresh(context.Background()); !errors.Is(err, application.ErrSnapshotTooLarge) {
		t.Fatalf("Refresh() error = %v, want ErrSnapshotTooLarge", err)
	}
	if _, saveCalls := store.state(); saveCalls != 0 {
		t.Fatalf("Save() calls = %d, want 0 for rejected snapshot", saveCalls)
	}
	if got := notifier.notifications(); len(got) != 0 {
		t.Fatalf("Notify() calls = %d, want 0 for rejected snapshot", len(got))
	}
}

func TestRefreshFirstBaselineSavesWithoutNotification(t *testing.T) {
	item := testItem("1", domain.ItemTask, "doing")
	gateway := &fakeGateway{items: []domain.Item{item}}
	store := &fakeStore{snapshot: application.DefaultSnapshot()}
	notifier := &fakeNotifier{}
	controller := newTestController(t, gateway, store, notifier)
	before := time.Now()

	result, err := controller.Refresh(context.Background())
	if err != nil {
		t.Fatalf("Refresh() error = %v", err)
	}
	if len(result.Changes) != 0 {
		t.Fatalf("Refresh() changes = %#v, want no changes for first baseline", result.Changes)
	}
	if !result.Snapshot.Initialized {
		t.Error("Refresh() snapshot Initialized = false, want true")
	}
	if result.Snapshot.LastSuccess.Before(before) || result.Snapshot.LastSuccess.After(time.Now()) {
		t.Errorf("Refresh() LastSuccess = %v, want current time", result.Snapshot.LastSuccess)
	}
	if got := result.Snapshot.Items[item.Key()]; got != item {
		t.Errorf("Refresh() item = %#v, want %#v", got, item)
	}
	saved, saveCalls := store.state()
	if saveCalls != 1 || !saved.Initialized || saved.Items[item.Key()] != item {
		t.Errorf("saved snapshot = %#v after %d saves, want initialized baseline", saved, saveCalls)
	}
	if got := notifier.notifications(); len(got) != 0 {
		t.Errorf("Notify() calls = %d, want 0", len(got))
	}
	loginCalls, fetchCalls := gateway.counts()
	if loginCalls != 1 || fetchCalls != 1 {
		t.Errorf("gateway calls = (%d logins, %d fetches), want (1, 1)", loginCalls, fetchCalls)
	}
}

// TestLargeAccountReconcileThrottledByTime 验证大账号（超过 1 万条）的
// 全量对账按时间节流：1 小时窗口内持续增量、不触发全量爬取；窗口过后
// 回退一次全量对账。
func TestLargeAccountReconcileThrottledByTime(t *testing.T) {
	largeItems := make([]domain.Item, 0, 10001)
	for index := 1; index <= 10001; index++ {
		largeItems = append(largeItems, domain.Item{
			ID: strconv.Itoa(index), Type: domain.ItemBug, Title: "大批量", Status: "active",
		})
	}

	// 阶段一：对账时间在节流窗口内 → 连续 21 轮全部走增量。
	throttledSnapshot := application.DefaultSnapshot()
	throttledSnapshot.Initialized = true
	throttledSnapshot.LastSuccess = time.Now().Add(-2 * time.Minute)
	throttledSnapshot.LastReconcile = time.Now()
	throttledSnapshot.Items = itemMap(largeItems...)
	gatewayA := &fakeGateway{items: largeItems, updatedItems: largeItems}
	storeA := &fakeStore{snapshot: cloneSnapshot(throttledSnapshot)}
	controllerA := newTestController(t, gatewayA, storeA, &fakeNotifier{})
	for round := 0; round < 21; round++ {
		if _, err := controllerA.Refresh(context.Background()); err != nil {
			t.Fatalf("throttled refresh %d: %v", round, err)
		}
	}
	if gatewayA.fetchCalls != 0 {
		t.Fatalf("full crawls during throttle window = %d, want 0", gatewayA.fetchCalls)
	}
	if gatewayA.updatedCalls != 21 {
		t.Fatalf("incremental fetches = %d, want 21", gatewayA.updatedCalls)
	}

	// 阶段二：对账时间拨回 2 小时前 → 下一次刷新回退全量对账。
	staleSnapshot := throttledSnapshot
	staleSnapshot.LastReconcile = time.Now().Add(-2 * time.Hour)
	gatewayB := &fakeGateway{items: largeItems, updatedItems: largeItems}
	storeB := &fakeStore{snapshot: cloneSnapshot(staleSnapshot)}
	controllerB := newTestController(t, gatewayB, storeB, &fakeNotifier{})

	result, err := controllerB.Refresh(context.Background())
	if err != nil {
		t.Fatalf("reconcile refresh: %v", err)
	}
	if gatewayB.fetchCalls == 0 {
		t.Fatal("reconcile refresh did not run the full crawl")
	}
	if len(result.Snapshot.Items) != len(largeItems) {
		t.Fatalf("reconcile items = %d, want %d", len(result.Snapshot.Items), len(largeItems))
	}
	if saved, _ := storeB.state(); saved.LastReconcile.IsZero() {
		t.Fatal("lastReconcile not persisted after reconciliation")
	}
}

func TestRunItemActionRejectsStaleItemBeforeGatewayCall(t *testing.T) {
	selected := testItem("108", domain.ItemTask, "wait")
	updated := selected
	updated.Status = "doing"
	for _, tc := range []struct {
		name  string
		items map[string]domain.Item
	}{
		{"removed", itemMap()},
		{"different status", itemMap(updated)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snapshot := application.DefaultSnapshot()
			snapshot.Initialized = true
			snapshot.Items = tc.items
			gateway := &fakeGateway{}
			controller := newTestController(t, gateway, &fakeStore{snapshot: snapshot}, &fakeNotifier{})
			if err := controller.RunItemAction(context.Background(), selected, "start"); !errors.Is(err, application.ErrItemChanged) {
				t.Fatalf("RunItemAction() error = %v, want ErrItemChanged", err)
			}
			if gateway.loginCalls != 0 || gateway.actionCalls != 0 {
				t.Errorf("stale selection caused %d logins and %d actions", gateway.loginCalls, gateway.actionCalls)
			}
		})
	}
}

// 「待我评审」的需求不在指派基线里：读详情、做操作前按最近一次评审列表复核
// 状态；列表里已经没有它（评审完了）或从没见过的事项仍然拒绝。
func TestReviewBaselineAllowsDetailAndActionForReviewItems(t *testing.T) {
	snapshot := application.DefaultSnapshot()
	snapshot.Initialized = true
	snapshot.Items = itemMap()
	gateway := &fakeLazyGateway{fakeGateway: &fakeGateway{loginErrors: []error{nil}}}
	controller, err := application.NewController(context.Background(), gateway, &fakeStore{snapshot: snapshot}, &fakeNotifier{})
	if err != nil {
		t.Fatalf("NewController: %v", err)
	}
	story := testItem("2340", domain.ItemStory, "reviewing")
	if _, err := controller.FetchItemDetail(context.Background(), story); !errors.Is(err, application.ErrItemChanged) {
		t.Fatalf("detail before the review list loaded: %v, want ErrItemChanged", err)
	}

	controller.SetReviewBaseline([]domain.Item{story})
	gateway.detail = domain.ItemDetail{Main: "需求正文"}
	if detail, err := controller.FetchItemDetail(context.Background(), story); err != nil || detail.Main != "需求正文" {
		t.Fatalf("FetchItemDetail() = %#v, %v", detail, err)
	}
	if err := controller.RunItemAction(context.Background(), story, "review"); err != nil {
		t.Fatalf("RunItemAction: %v", err)
	}
	if gateway.actionCalls != 1 || gateway.lastAction != "review" || gateway.lastActionItem.ID != "2340" {
		t.Fatalf("actions = %d, last = %s %v", gateway.actionCalls, gateway.lastAction, gateway.lastActionItem)
	}

	// 状态以评审列表为准：禅道里已经评审掉的需求不能再提交。
	controller.SetReviewBaseline(nil)
	if err := controller.RunItemAction(context.Background(), story, "review"); !errors.Is(err, application.ErrItemChanged) {
		t.Fatalf("RunItemAction after the story left the review list: %v, want ErrItemChanged", err)
	}
	unknown := testItem("9999", domain.ItemStory, "reviewing")
	if _, err := controller.FetchItemDetail(context.Background(), unknown); !errors.Is(err, application.ErrItemChanged) {
		t.Fatalf("detail of an item in neither baseline: %v, want ErrItemChanged", err)
	}
	if gateway.actionCalls != 1 {
		t.Fatalf("actions = %d, want 1", gateway.actionCalls)
	}
}

// 「我创建的 Bug」多数不在指派基线里：读详情、做操作前按最近一次「贡献 →
// Bug」列表复核状态；列表里已经没有它（或从没见过）的事项仍然拒绝。两边都有
// 的事项（我创建、也指派给我）以轮询刷新的指派基线为准。
func TestCreatedBaselineAllowsDetailAndActionForCreatedBugs(t *testing.T) {
	// bug:7 两边都有：指派基线里是「未开始」（轮询刷新的那份），「我创建的
	// Bug」列表里是「激活」——复核取指派基线。
	assigned := testItem("7", domain.ItemBug, "wait")
	snapshot := application.DefaultSnapshot()
	snapshot.Initialized = true
	snapshot.Items = itemMap(assigned)
	gateway := &fakeLazyGateway{fakeGateway: &fakeGateway{loginErrors: []error{nil}}}
	controller, err := application.NewController(context.Background(), gateway, &fakeStore{snapshot: snapshot}, &fakeNotifier{})
	if err != nil {
		t.Fatalf("NewController: %v", err)
	}
	bug := testItem("312130", domain.ItemBug, "active")
	if _, err := controller.FetchItemDetail(context.Background(), bug); !errors.Is(err, application.ErrItemChanged) {
		t.Fatalf("detail before the created list loaded: %v, want ErrItemChanged", err)
	}

	controller.SetCreatedBaseline([]domain.Item{bug, testItem("7", domain.ItemBug, "active")})
	gateway.detail = domain.ItemDetail{Main: "重现步骤"}
	if detail, err := controller.FetchItemDetail(context.Background(), bug); err != nil || detail.Main != "重现步骤" {
		t.Fatalf("FetchItemDetail() = %#v, %v", detail, err)
	}
	if err := controller.RunItemAction(context.Background(), bug, "resolve"); err != nil {
		t.Fatalf("RunItemAction: %v", err)
	}
	if gateway.actionCalls != 1 || gateway.lastAction != "resolve" || gateway.lastActionItem.ID != "312130" {
		t.Fatalf("actions = %d, last = %s %v", gateway.actionCalls, gateway.lastAction, gateway.lastActionItem)
	}

	// 状态以列表为准：列表里已经没有它（或已经解决）的 Bug 不能再按旧状态提交。
	stale := testItem("312129", domain.ItemBug, "active")
	controller.SetCreatedBaseline([]domain.Item{testItem("312129", domain.ItemBug, "resolved")})
	if err := controller.RunItemAction(context.Background(), stale, "resolve"); !errors.Is(err, application.ErrItemChanged) {
		t.Fatalf("RunItemAction after the bug was resolved elsewhere: %v, want ErrItemChanged", err)
	}
	if err := controller.RunItemAction(context.Background(), testItem("7", domain.ItemBug, "active"), "resolve"); !errors.Is(err, application.ErrItemChanged) {
		t.Fatalf("RunItemAction with the created-list status of an assigned item: %v, want ErrItemChanged (assigned baseline wins)", err)
	}
	if err := controller.RunItemAction(context.Background(), assigned, "resolve"); err != nil {
		t.Fatalf("RunItemAction with the assigned-baseline status: %v", err)
	}
	unknown := testItem("9999", domain.ItemBug, "active")
	if _, err := controller.FetchItemDetail(context.Background(), unknown); !errors.Is(err, application.ErrItemChanged) {
		t.Fatalf("detail of an item in no baseline: %v, want ErrItemChanged", err)
	}
	if gateway.actionCalls != 2 {
		t.Fatalf("actions = %d, want 2", gateway.actionCalls)
	}
}

// 按编号打开的事项不在指派列表里：登记打开时读到的状态后，详情和操作与
// 列表里的事项同样处理；界面拿着旧状态提交时同样被拒。
func TestPinnedItemAllowsDetailAndActionOutsideTheList(t *testing.T) {
	snapshot := application.DefaultSnapshot()
	snapshot.Initialized = true
	snapshot.Items = itemMap()
	gateway := &fakeLazyGateway{fakeGateway: &fakeGateway{loginErrors: []error{nil}}}
	controller, err := application.NewController(context.Background(), gateway, &fakeStore{snapshot: snapshot}, &fakeNotifier{})
	if err != nil {
		t.Fatalf("NewController: %v", err)
	}
	bug := testItem("108", domain.ItemBug, "active")
	if err := controller.RunItemAction(context.Background(), bug, "resolve"); !errors.Is(err, application.ErrItemChanged) {
		t.Fatalf("action before the item was opened by id: %v, want ErrItemChanged", err)
	}

	controller.PinItem(bug)
	if err := controller.RunItemAction(context.Background(), bug, "resolve"); err != nil {
		t.Fatalf("RunItemAction: %v", err)
	}
	if gateway.actionCalls != 1 || gateway.lastAction != "resolve" || gateway.lastActionItem.ID != "108" {
		t.Fatalf("actions = %d, last = %s %v", gateway.actionCalls, gateway.lastAction, gateway.lastActionItem)
	}

	// 操作之后以页面上的新状态为准：还拿着旧状态的界面不能再提交。
	controller.PinItem(testItem("108", domain.ItemBug, "resolved"))
	if err := controller.RunItemAction(context.Background(), bug, "close"); !errors.Is(err, application.ErrItemChanged) {
		t.Fatalf("RunItemAction with the status read before resolving: %v, want ErrItemChanged", err)
	}
	if err := controller.RunItemAction(context.Background(), testItem("108", domain.ItemBug, "resolved"), "close"); err != nil {
		t.Fatalf("RunItemAction with the status read from the page: %v", err)
	}
	if gateway.actionCalls != 2 {
		t.Fatalf("actions = %d, want 2", gateway.actionCalls)
	}
}

// TestControllerRunsItemActionWithSessionRetry 会话过期时重登录并重试一次。
func TestControllerRunsItemActionWithSessionRetry(t *testing.T) {
	snapshot := application.DefaultSnapshot()
	snapshot.Initialized = true
	snapshot.Items = itemMap(testItem("108", domain.ItemTask, ""))
	store := &fakeStore{snapshot: snapshot}
	gateway := &fakeGateway{
		loginErrors: []error{nil},
		actionErrs:  []error{application.ErrSessionExpired},
	}
	controller, err := application.NewController(context.Background(), gateway, store, nil)
	if err != nil {
		t.Fatalf("NewController: %v", err)
	}
	if err := controller.RunItemAction(context.Background(), domain.Item{ID: "108", Type: domain.ItemTask}, "start"); err != nil {
		t.Fatalf("RunItemAction: %v", err)
	}
	if gateway.loginCalls != 2 { // 首次登录 + 过期后重登录
		t.Errorf("login calls = %d, want 2", gateway.loginCalls)
	}
	if gateway.actionCalls != 2 {
		t.Errorf("action calls = %d, want 2 (one retry)", gateway.actionCalls)
	}
	if gateway.lastAction != "start" || gateway.lastActionItem.ID != "108" {
		t.Errorf("last action = %s %v", gateway.lastAction, gateway.lastActionItem)
	}
}

// TestControllerDoesNotRetryNonSessionActionFailure 除会话过期外的失败一律
// 不重试：写操作可能已被服务端执行（结果未知），重试会造成重复提交。
func TestControllerDoesNotRetryNonSessionActionFailure(t *testing.T) {
	snapshot := application.DefaultSnapshot()
	snapshot.Initialized = true
	snapshot.Items = itemMap(testItem("108", domain.ItemTask, ""))
	gateway := &fakeGateway{actionErrs: []error{errors.New("submit zentao action form")}}
	controller, err := application.NewController(context.Background(), gateway, &fakeStore{snapshot: snapshot}, nil)
	if err != nil {
		t.Fatalf("NewController: %v", err)
	}
	if err := controller.RunItemAction(context.Background(), domain.Item{ID: "108", Type: domain.ItemTask}, "start"); err == nil {
		t.Fatal("RunItemAction() error = nil, want failure")
	}
	if gateway.actionCalls != 1 {
		t.Errorf("action calls = %d, want 1 (no retry)", gateway.actionCalls)
	}
}

// TestControllerRunsItemActionWithoutLogin 首次调用前会先登录。
func TestControllerRunsItemActionWithoutLogin(t *testing.T) {
	snapshot := application.DefaultSnapshot()
	snapshot.Initialized = true
	snapshot.Items = itemMap(testItem("6", domain.ItemBug, ""))
	store := &fakeStore{snapshot: snapshot}
	gateway := &fakeGateway{}
	controller, err := application.NewController(context.Background(), gateway, store, nil)
	if err != nil {
		t.Fatalf("NewController: %v", err)
	}
	if err := controller.RunItemAction(context.Background(), domain.Item{ID: "6", Type: domain.ItemBug}, "resolve"); err != nil {
		t.Fatalf("RunItemAction: %v", err)
	}
	if gateway.loginCalls != 1 {
		t.Errorf("login calls = %d, want 1", gateway.loginCalls)
	}
}

// commentGateway 是备注用例的网关：分开记录纯文字与带附件的提交。
type commentGateway struct {
	fakeGateway
	plainCalls, fileCalls int
	commentErrs           []error
	lastFiles             []domain.UploadFile
}

func (g *commentGateway) AddComment(context.Context, domain.ItemType, string, string) error {
	g.plainCalls++
	return g.nextErr()
}

func (g *commentGateway) AddCommentWithFiles(_ context.Context, _ domain.ItemType, _ string, _ string, files []domain.UploadFile) error {
	g.fileCalls++
	g.lastFiles = files
	return g.nextErr()
}

func (g *commentGateway) nextErr() error {
	if len(g.commentErrs) == 0 {
		return nil
	}
	err := g.commentErrs[0]
	g.commentErrs = g.commentErrs[1:]
	return err
}

// 备注附件：没有附件走原有的评论通道；带附件走上传通道，附件原样交给
// 网关，会话过期同样重登录重试一次；网关不支持上传时在登录前就拒绝。
func TestControllerAddCommentWithFiles(t *testing.T) {
	snapshot := application.DefaultSnapshot()
	snapshot.Initialized = true
	snapshot.Items = itemMap()
	item := testItem("108", domain.ItemTask, "doing")
	gateway := &commentGateway{fakeGateway: fakeGateway{loginErrors: []error{nil, nil}}}
	controller, err := application.NewController(context.Background(), gateway, &fakeStore{snapshot: snapshot}, &fakeNotifier{})
	if err != nil {
		t.Fatalf("NewController: %v", err)
	}
	files := []domain.UploadFile{{Name: "日志.txt", Content: []byte("内容")}}
	if err := controller.AddCommentWithFiles(context.Background(), item, "备注", nil); err != nil {
		t.Fatalf("AddCommentWithFiles without files: %v", err)
	}
	if gateway.plainCalls != 1 || gateway.fileCalls != 0 {
		t.Fatalf("plain = %d, with files = %d", gateway.plainCalls, gateway.fileCalls)
	}

	// 会话过期：重登录后再提交一次。
	gateway.commentErrs = []error{application.ErrSessionExpired, nil}
	if err := controller.AddCommentWithFiles(context.Background(), item, "", files); err != nil {
		t.Fatalf("AddCommentWithFiles: %v", err)
	}
	if gateway.fileCalls != 2 || gateway.loginCalls != 2 || len(gateway.lastFiles) != 1 || gateway.lastFiles[0].Name != "日志.txt" {
		t.Fatalf("with files = %d, logins = %d, files = %#v", gateway.fileCalls, gateway.loginCalls, gateway.lastFiles)
	}

	if err := controller.AddCommentWithFiles(context.Background(), item, "  ", nil); err == nil {
		t.Fatal("an empty comment without attachments was accepted")
	}

	plain := &fakeGateway{loginErrors: []error{nil}}
	plainController, err := application.NewController(context.Background(), plain, &fakeStore{snapshot: snapshot}, &fakeNotifier{})
	if err != nil {
		t.Fatalf("NewController: %v", err)
	}
	if err := plainController.AddCommentWithFiles(context.Background(), item, "备注", files); !errors.Is(err, application.ErrCommentFilesUnsupported) {
		t.Fatalf("error = %v, want ErrCommentFilesUnsupported", err)
	}
	if plain.loginCalls != 0 || plain.actionCalls != 0 {
		t.Fatalf("gateway was used although it cannot upload: logins = %d", plain.loginCalls)
	}
}
