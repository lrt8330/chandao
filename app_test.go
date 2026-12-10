package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"chandao/zentaotray/internal/application"
	"chandao/zentaotray/internal/domain"
	"chandao/zentaotray/internal/infrastructure/zentao"
	"chandao/zentaotray/internal/ui"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestMain keeps runtime-backed tests away from the user's real application data.
// The production runtime resolves its directories before nsgotest creates its
// Scope, so this must be installed before any test starts an app.
func TestMain(m *testing.M) {
	dataDir, err := os.MkdirTemp("", "chandao-test-data-")
	if err != nil {
		panic(err)
	}
	localDir := filepath.Join(dataDir, "local")
	if err := os.MkdirAll(localDir, 0o700); err != nil {
		_ = os.RemoveAll(dataDir)
		panic(err)
	}
	oldData, hadData := os.LookupEnv("CHANDAO_DATA_DIR")
	oldLocal, hadLocal := os.LookupEnv("CHANDAO_LOCAL_DIR")
	_ = os.Setenv("CHANDAO_DATA_DIR", dataDir)
	_ = os.Setenv("CHANDAO_LOCAL_DIR", localDir)
	nsgotest.MainFunc(func() int {
		defer func() {
			if hadData {
				_ = os.Setenv("CHANDAO_DATA_DIR", oldData)
			} else {
				_ = os.Unsetenv("CHANDAO_DATA_DIR")
			}
			if hadLocal {
				_ = os.Setenv("CHANDAO_LOCAL_DIR", oldLocal)
			} else {
				_ = os.Unsetenv("CHANDAO_LOCAL_DIR")
			}
			_ = os.RemoveAll(dataDir)
		}()
		return m.Run()
	})
}

func TestAppStartsAndShowsLoginPanel(t *testing.T) {
	var appScope *core.Scope
	app := nsgotest.StartApp(t, func(cx *core.Scope) {
		appScope = cx
		App(cx)
	},
		nsgotest.Size(1200, 900),
		nsgotest.Environment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop, Locale: "zh-CN"}),
	)
	window := app.Surface("title:禅道助手")
	config := window.Config()
	if config.Width != 1200 || config.Height != 900 {
		t.Fatalf("window size = %vx%v, want 1200x900", config.Width, config.Height)
	}
	app.Post(func() {
		if !appScope.MainWindow().Visible() {
			t.Fatal("main window is not visible on launch")
		}
	})
	app.Settle()
	window.Find("id:workbench")
	window.Find("id:login-panel")
	window.Find("text:请先登录禅道账号")
	window.Find("id:login-account")
	if !window.Find("id:login-password").Input.Masked {
		t.Fatal("login password field is not masked")
	}
	if !window.Find("id:login-submit").Props.Disabled {
		t.Fatal("login submit is enabled before credentials are entered")
	}
	if window.Exists("id:item-list") || window.Exists("id:filter-all") {
		t.Fatal("workbench data controls are visible before login")
	}
	window.Press("id:open-settings")
	if got := window.Find("id:zentao-base-url").Text; got == "" {
		t.Fatal("initial Zentao base URL is empty")
	}
	window.Press("id:cancel-settings")
}

func TestAppUsesMainViewWithoutDesktopWindow(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("uses a simulated windowless platform")
	}

	var appScope *core.Scope
	app := nsgotest.StartApp(t, func(cx *core.Scope) {
		appScope = cx
		App(cx)
	},
		nsgotest.Size(390, 844),
		nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, Locale: "zh-CN"}),
	)
	app.Post(func() {
		if appScope.MainWindow() != nil {
			t.Fatal("windowless platform unexpectedly opened a main window")
		}
	})
	app.Settle()
	surface := app.Surface("index:0")
	surface.Find("id:workbench")
	surface.Find("id:login-panel")
	surface.Find("text:请先登录禅道账号")
}

func TestWorkbenchTrayOptionsUseEmbeddedIconAndTooltip(t *testing.T) {
	var clicks int
	opts := workbenchTrayOptions(func() { clicks++ }, func() []desktop.MenuItem { return nil })
	if !bytes.HasPrefix(opts.Icon, []byte("\x89PNG\r\n\x1a\n")) {
		t.Fatal("tray icon is not an embedded PNG")
	}
	if opts.Tooltip != "禅道助手" || opts.Title != "禅道助手" {
		t.Fatalf("tray title/tooltip = %q/%q, want 禅道助手", opts.Title, opts.Tooltip)
	}
	if opts.OnClick == nil || opts.Menu == nil {
		t.Fatal("tray click or menu handler is missing")
	}
	opts.OnClick()
	if clicks != 1 {
		t.Fatalf("tray click callbacks = %d, want 1", clicks)
	}
}

func TestTrayMenuReflectsWorkbenchState(t *testing.T) {
	tests := []struct {
		name string
		data ui.WorkbenchData
	}{
		{name: "login required", data: ui.WorkbenchData{NeedsLogin: true, PollSeconds: 60, NotificationsEnabled: true}},
		{name: "loading", data: ui.WorkbenchData{Loading: true, PollSeconds: 90, NotificationsEnabled: false}},
		{name: "ready", data: ui.WorkbenchData{PollSeconds: 120, NotificationsEnabled: true}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			menu := buildTrayMenu(tc.data, func() {}, func() {}, func(int, bool, int) {}, func() {}, func() {})
			if len(menu) != 6 {
				t.Fatalf("menu has %d items, want 6", len(menu))
			}
			for i, want := range []string{"打开工作台", "立即刷新", "", "消息弹窗", "检查更新…", "退出"} {
				if menu[i].Label != want {
					t.Errorf("menu[%d].Label = %q, want %q", i, menu[i].Label, want)
				}
			}
			if !menu[2].Separator || menu[0].Separator || menu[1].Separator || menu[3].Separator || menu[4].Separator || menu[5].Separator {
				t.Fatal("tray menu separator is not between refresh and notifications")
			}
			if got, want := menu[1].Disabled, tc.data.Loading || tc.data.NeedsLogin; got != want {
				t.Errorf("refresh disabled = %v, want %v", got, want)
			}
			if !menu[3].Checkable || menu[3].Checked != tc.data.NotificationsEnabled {
				t.Errorf("notification item checkable/checked = %v/%v, want true/%v", menu[3].Checkable, menu[3].Checked, tc.data.NotificationsEnabled)
			}
			for _, i := range []int{0, 1, 3, 4, 5} {
				if menu[i].OnSelect == nil {
					t.Errorf("menu[%d] has no action", i)
				}
			}
		})
	}
}

func TestTrayMenuActionsUseCurrentSettings(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		t.Run(fmt.Sprintf("notifications %v", enabled), func(t *testing.T) {
			var opened, refreshed, quit int
			var gotPollSeconds int
			var gotNotifications bool
			var gotPopupSeconds int
			var checked int
			menu := buildTrayMenu(ui.WorkbenchData{PollSeconds: 75, NotificationsEnabled: enabled, PopupSeconds: 12},
				func() { opened++ },
				func() { refreshed++ },
				func(pollSeconds int, notifications bool, popupSeconds int) {
					gotPollSeconds, gotNotifications, gotPopupSeconds = pollSeconds, notifications, popupSeconds
				},
				func() { checked++ },
				func() { quit++ },
			)
			menu[0].OnSelect()
			menu[1].OnSelect()
			menu[3].OnSelect()
			menu[4].OnSelect()
			menu[5].OnSelect()
			if opened != 1 || refreshed != 1 || checked != 1 || quit != 1 {
				t.Fatalf("open/refresh/check/quit calls = %d/%d/%d/%d, want 1/1/1/1", opened, refreshed, checked, quit)
			}
			if gotPollSeconds != 75 || gotNotifications == enabled || gotPopupSeconds != 12 {
				t.Fatalf("settings callback = (%d, %v, %d), want (75, %v, 12)", gotPollSeconds, gotNotifications, gotPopupSeconds, !enabled)
			}
		})
	}
}

func TestAppWindowCloseHidesAndTrayClickShows(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("uses headless window-close and tray-click models")
	}
	app, cx, runtime := startMountedWorkbench(t)
	window := cx.MainWindow()
	if window == nil {
		t.Fatal("main window is missing")
	}
	if app.CloseWindow() {
		t.Fatal("normal window close destroyed the main window")
	}
	app.Settle()
	app.Post(func() {
		if window.Closed() || window.Visible() {
			t.Fatalf("after close: closed = %v, visible = %v; want false/false", window.Closed(), window.Visible())
		}
		if cx.MainWindow() != window || app.Quits != 0 || runtime.ctx.Err() != nil {
			t.Fatalf("close stopped the app: main window preserved = %v, quits = %d, runtime error = %v", cx.MainWindow() == window, app.Quits, runtime.ctx.Err())
		}
	})
	app.Settle()
	app.Find("id:workbench")

	app.ClickTrayTitle("禅道助手", core.MouseButtonLeft)
	app.Settle()
	app.Post(func() {
		if window.Closed() || !window.Visible() {
			t.Fatalf("after tray click: closed = %v, visible = %v; want false/true", window.Closed(), window.Visible())
		}
	})
	app.Settle()
}

func TestAppTrayOpenAndQuitActions(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("uses the headless tray menu model")
	}
	app, cx, _ := startMountedWorkbench(t)
	window := cx.MainWindow()
	app.Post(window.Hide)
	app.Settle()

	app.ClickTrayTitle("禅道助手", core.MouseButtonRight)
	app.ChoosePopup("打开工作台")
	app.Settle()
	app.Post(func() {
		if window.Closed() || !window.Visible() {
			t.Fatal("tray Open Workbench action did not show the main window")
		}
	})
	app.Settle()

	app.ClickTrayTitle("禅道助手", core.MouseButtonRight)
	app.ChoosePopup("退出")
	app.Settle()
	if app.Quits != 1 {
		t.Fatalf("quit requests = %d, want 1", app.Quits)
	}
}

func TestAppForcedQuitAllowsWindowClose(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("uses the headless window-close model")
	}
	app, cx, _ := startMountedWorkbench(t)
	window := cx.MainWindow()
	app.RequestQuit(true)
	if app.Quits != 1 {
		t.Fatalf("forced quit requests = %d, want 1", app.Quits)
	}
	if !app.CloseWindow() || !window.Closed() {
		t.Fatal("forced shutdown did not allow the normal window-close path")
	}
}

func startMountedWorkbench(t *testing.T) (*nsgotest.App, *core.Scope, *workbenchRuntime) {
	t.Helper()
	dataDir := t.TempDir()
	t.Setenv("CHANDAO_DATA_DIR", dataDir)
	t.Setenv("CHANDAO_LOCAL_DIR", filepath.Join(dataDir, "local"))
	var appScope *core.Scope
	var runtime *workbenchRuntime
	app := nsgotest.StartApp(t, func(cx *core.Scope) {
		appScope = cx
		runtime = mountWorkbench(cx)
	},
		nsgotest.Size(1200, 800),
		nsgotest.Environment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop, Locale: "zh-CN"}),
	)
	return app, appScope, runtime
}

func TestNewWorkbenchRuntimeInitializesResolvedBaseURL(t *testing.T) {
	const resolvedBaseURL = "https://zentao.example/root/"
	t.Setenv("ZENTAO_BASE_URL", "  "+resolvedBaseURL+"  ")
	t.Setenv("ZENTAO_EDITION", " "+zentao.EditionEnterprise+" ")
	initial := ui.WorkbenchData{
		Account: "existing-account", Edition: zentao.EditionStandard, NeedsLogin: true, Loading: true, Connected: true,
		PollSeconds: 90, PopupSeconds: 12, NotificationsEnabled: false, StartupLaunch: true,
	}
	var runtime *workbenchRuntime
	var data *core.Signal[ui.WorkbenchData]
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		data = core.NewSignalFunc(cx, initial, nil)
		runtime = newWorkbenchRuntime(cx, data, core.NewSignal(cx, ""), func() {})
		if runtime.agent == nil {
			t.Error("agent dispatch service is nil")
		}
		if got := data.Get().BaseURL; got != runtime.baseURL {
			t.Errorf("initial WorkbenchData.BaseURL = %q, want resolved runtime base URL %q", got, runtime.baseURL)
		}
		if got := data.Get().Edition; got != runtime.edition || runtime.edition != zentao.EditionEnterprise {
			t.Errorf("initial WorkbenchData.Edition = %q, runtime edition = %q, want enterprise", got, runtime.edition)
		}
		want := initial
		want.BaseURL = runtime.baseURL
		want.Edition = runtime.edition
		if got := data.Get(); !reflect.DeepEqual(got, want) {
			t.Errorf("initial WorkbenchData = %+v, want %+v", got, want)
		}
		return core.View{}
	})
}

// configuredZentaoBaseURL 是测试专用的无参入口：只看环境变量与默认值，
// 不读数据目录。生产代码始终显式传入 dataDir。
func configuredZentaoBaseURL() string {
	return resolveZentaoBaseURL("")
}

func TestConfiguredZentaoBaseURL(t *testing.T) {
	t.Setenv("ZENTAO_BASE_URL", "  http://127.0.0.1:8080/biz/  ")
	if got := configuredZentaoBaseURL(); got != "http://127.0.0.1:8080/biz/" {
		t.Fatalf("configuredZentaoBaseURL() = %q, want trimmed environment URL", got)
	}
	t.Setenv("ZENTAO_BASE_URL", " \t ")
	if got := configuredZentaoBaseURL(); got != defaultZentaoBaseURL {
		t.Fatalf("configuredZentaoBaseURL() = %q, want default %q", got, defaultZentaoBaseURL)
	}
}

func TestMyWorkPollDelayUsesCycleStartInterval(t *testing.T) {
	interval := 60 * time.Second
	tests := []struct {
		name    string
		elapsed time.Duration
		want    time.Duration
	}{
		{name: "before first read", elapsed: 0, want: interval},
		{name: "read took part of interval", elapsed: 20 * time.Second, want: 40 * time.Second},
		{name: "read exceeded interval", elapsed: 70 * time.Second, want: 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := myWorkPollDelay(interval, test.elapsed); got != test.want {
				t.Fatalf("myWorkPollDelay(%v, %v) = %v, want %v", interval, test.elapsed, got, test.want)
			}
		})
	}
}

func TestSnapshotItemsSortsByStableKey(t *testing.T) {
	items := map[string]domain.Item{
		"bug:2":  {ID: "2", Type: domain.ItemBug, Title: "Bug"},
		"task:9": {ID: "9", Type: domain.ItemTask, Title: "Later task"},
		"task:1": {ID: "1", Type: domain.ItemTask, Title: "Earlier task"},
	}
	got := snapshotItems(items)
	keys := []string{got[0].Key(), got[1].Key(), got[2].Key()}
	want := []string{"bug:2", "task:1", "task:9"}
	if !reflect.DeepEqual(keys, want) {
		t.Fatalf("sorted keys = %v, want %v", keys, want)
	}
	if empty := snapshotItems(nil); len(empty) != 0 {
		t.Fatalf("nil snapshot produced %d items", len(empty))
	}
}

func TestSnapshotItemsIfChangedReusesUnchangedSlice(t *testing.T) {
	items := []domain.Item{{ID: "1", Type: domain.ItemTask, Title: "任务", Status: "doing"}}
	byKey := map[string]domain.Item{items[0].Key(): items[0]}
	got := snapshotItemsIfChanged(items, byKey)
	if len(got) != 1 || &got[0] != &items[0] {
		t.Fatal("unchanged snapshot did not reuse the existing slice")
	}

	updated := items[0]
	updated.Status = "pause"
	got = snapshotItemsIfChanged(items, map[string]domain.Item{updated.Key(): updated})
	if len(got) != 1 || got[0].Status != "pause" {
		t.Fatalf("changed snapshot = %#v, want updated item", got)
	}
}

func TestApplyRefreshUpdatesWorkbenchData(t *testing.T) {
	lastSuccess := time.Date(2026, 11, 27, 20, 0, 0, 0, time.Local)
	item := domain.Item{ID: "7", Type: domain.ItemBug, Title: "登录后白屏", Status: "active"}
	changes := []domain.Change{{Kind: domain.ChangeStatus, Item: item, Old: "new", New: "active"}}
	current := ui.WorkbenchData{
		BaseURL: "http://zentao.example/biz/", NeedsLogin: true, Loading: true, Connected: false, ErrorMessage: "旧错误",
		PollSeconds: 60, NotificationsEnabled: true,
	}
	got := applyRefresh(current, "test.account", application.RefreshResult{
		Snapshot: application.Snapshot{
			Items: map[string]domain.Item{item.Key(): item}, LastSuccess: lastSuccess,
			PollSeconds: 90, NotificationsEnabled: false, PopupSeconds: 12, Initialized: true,
		},
		Changes: changes,
	})

	if got.Account != "test.account" || got.NeedsLogin || !got.Connected || got.Loading || got.ErrorMessage != "" {
		t.Fatalf("session state was not applied: %+v", got)
	}
	if got.BaseURL != current.BaseURL {
		t.Fatalf("BaseURL after refresh = %q, want %q", got.BaseURL, current.BaseURL)
	}
	if !got.LastSuccess.Equal(lastSuccess) || got.PollSeconds != 90 || got.NotificationsEnabled || got.PopupSeconds != 12 {
		t.Fatalf("refresh metadata was not applied: %+v", got)
	}
	if !reflect.DeepEqual(got.Items, []domain.Item{item}) || !reflect.DeepEqual(got.Changes, changes) {
		t.Fatalf("items/changes were not applied: %+v", got)
	}
	if !reflect.DeepEqual(got.LocalItems, []domain.Item{item}) {
		t.Fatalf("local baseline was not applied: %+v", got.LocalItems)
	}
}

// 按页模式下刷新结果不改当前页的组成：只更新页里事项的状态、补上新出现的；
// 本机基线整体进 LocalItems（归「其它」分类），不再并进分页列表。
func TestApplyRefreshKeepsTheServerPageAndTracksTheBaseline(t *testing.T) {
	page := []domain.Item{
		{ID: "7", Type: domain.ItemBug, Title: "页里的缺陷", Status: "active"},
		{ID: "8", Type: domain.ItemBug, Title: "另一条", Status: "active"},
	}
	baseline := map[string]domain.Item{
		"bug:7":    {ID: "7", Type: domain.ItemBug, Title: "页里的缺陷", Status: "resolved"},
		"bug:8":    {ID: "8", Type: domain.ItemBug, Title: "另一条", Status: "active"},
		"bug:9":    {ID: "9", Type: domain.ItemBug, Title: "新指派的缺陷", Status: "active"},
		"story:17": {ID: "17", Type: domain.ItemStory, Title: "早已不指派给我的需求", Status: "active"},
	}
	changes := []domain.Change{
		{Kind: domain.ChangeStatus, Item: baseline["bug:7"], Old: "active", New: "resolved"},
		{Kind: domain.ChangeNew, Item: baseline["bug:9"]},
	}
	got := applyRefresh(ui.WorkbenchData{Items: page}, "test.account", application.RefreshResult{
		Snapshot: application.Snapshot{Items: baseline},
		Changes:  changes,
	})

	// 分页列表 = 当前页 + 新指派的那条；基线里的旧需求不进来。
	if keys := itemKeys(got.Items); !reflect.DeepEqual(keys, []string{"bug:7", "bug:8", "bug:9"}) {
		t.Fatalf("page items = %v, want the server page plus the new assignment", keys)
	}
	if got.Items[0].Status != "resolved" {
		t.Fatalf("changed item on the page was not refreshed: %+v", got.Items[0])
	}
	if page[0].Status != "active" {
		t.Fatalf("the caller's page slice was modified in place: %+v", page)
	}
	// 本机基线整体保留，排成列表顺序。
	if keys := itemKeys(got.LocalItems); !reflect.DeepEqual(keys, []string{"bug:9", "bug:8", "bug:7", "story:17"}) {
		t.Fatalf("local baseline = %v, want every baseline item in list order", keys)
	}
}

func itemKeys(items []domain.Item) []string {
	keys := make([]string, 0, len(items))
	for _, item := range items {
		keys = append(keys, item.Key())
	}
	return keys
}

func TestUserMessageSanitizesFailures(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{name: "login", err: fmt.Errorf("login: %w", zentao.ErrLoginFailed), want: loginMessage},
		{name: "login challenge", err: fmt.Errorf("login: %w", zentao.ErrInvalidLoginChallenge), want: loginChallengeMessage},
		{name: "application session", err: fmt.Errorf("fetch: %w", application.ErrSessionExpired), want: sessionMessage},
		{name: "zentao session", err: fmt.Errorf("fetch: %w", zentao.ErrSessionExpired), want: sessionMessage},
		{name: "state load", err: fmt.Errorf("load: %w", application.ErrStateLoad), want: stateLoadMessage},
		{name: "state save", err: fmt.Errorf("%w: save snapshot: private filesystem detail", application.ErrStateSave), want: stateSaveMessage},
		{name: "settings save", err: fmt.Errorf("%w: save settings: private filesystem detail", application.ErrStateSave), want: stateSaveMessage},
		{name: "parse prefix", err: fmt.Errorf("%w: parse assigned task page 1: bad html", zentao.ErrParse), want: parseMessage},
		{name: "invalid settings", err: fmt.Errorf("update: %w", application.ErrInvalidSettings), want: settingsMessage},
		{name: "invalid edition", err: fmt.Errorf("update: %w", zentao.ErrInvalidEdition), want: invalidEditionMessage},
		{name: "edition detection", err: fmt.Errorf("login: %w", zentao.ErrEditionDetectionFailed), want: editionDetectionMessage},
		{name: "invalid base URL", err: fmt.Errorf("update: %w", zentao.ErrInvalidBaseURL), want: "请输入有效的禅道服务地址。"},
		{name: "parse", err: fmt.Errorf("page 1: %w", zentao.ErrUnexpectedStructure), want: parseMessage},
		{name: "login response parse", err: fmt.Errorf("login: %w", zentao.ErrInvalidLoginResponse), want: "禅道登录响应格式不兼容，请检查服务版本或联系管理员。"},
		{name: "response size", err: fmt.Errorf("fetch: %w", zentao.ErrResponseTooLarge), want: responseSizeMessage},
		{name: "snapshot too large", err: fmt.Errorf("fetch: %w", application.ErrSnapshotTooLarge), want: snapshotTooLargeMessage},
		{name: "secure store", err: fmt.Errorf("read: %w", core.ErrSecretsUnavailable), want: secureReadMessage},
		{name: "action link required", err: fmt.Errorf("run task:108 assignTo: %w", zentao.ErrActionLinkRequired), want: actionLinkRequiredMessage},
		{name: "action form missing", err: fmt.Errorf("fetch bug:109 review form: %w", zentao.ErrActionFormNotFound), want: actionFormMissingMessage},
		{name: "item not found", err: fmt.Errorf("fetch item detail: %w", zentao.ErrItemNotFound), want: itemNotFoundMessage},
		{name: "cancelled", err: fmt.Errorf("refresh: %w", context.Canceled), want: cancelledMessage},
		{name: "network", err: errors.New("private transport detail"), want: networkMessage},
		{name: "unknown", err: errors.New("private implementation detail"), want: networkMessage},
		{name: "batch unsupported", err: fmt.Errorf("batch review task: %w", zentao.ErrBatchUnsupported), want: batchUnsupportedMessage},
		{name: "batch channel unsupported", err: application.ErrBatchUnsupported, want: batchUnsupportedMessage},
		{name: "batch empty", err: application.ErrBatchEmpty, want: batchEmptyMessage},
		{name: "batch invalid", err: fmt.Errorf("batch assignTo task: %w", zentao.ErrBatchInvalid), want: batchInvalidMessage},
		{name: "batch skipped without detail", err: fmt.Errorf("batch close bug: %w", zentao.ErrBatchSkipped), want: batchSkippedMessage},
		{name: "none", want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := userMessage(tc.err); got != tc.want {
				t.Fatalf("userMessage() = %q, want %q", got, tc.want)
			}
		})
	}
}

// 批量操作的文案：提交前复核出对不上基线的事项时一条都没提交，把这几条都
// 报出来（界面上的名字）；禅道跳过了一部分按「没有处理全部」转述，不按
// 「未接受此操作」说，免得用户整批重做。
func TestBatchMessage(t *testing.T) {
	stale := &application.BatchStaleError{Keys: []string{"task:28", "bug:108"}, Err: application.ErrItemChanged}
	if got, want := batchMessage(fmt.Errorf("batch close task: %w", stale)), "任务 28、Bug 108"+batchStaleMessage; got != want {
		t.Fatalf("batchMessage(stale) = %q, want %q", got, want)
	}
	if got := batchMessage(fmt.Errorf("batch close bug: %w", zentao.ErrBatchSkipped)); got != batchSkippedMessage {
		t.Fatalf("batchMessage(skipped) = %q", got)
	}
	if got := batchMessage(fmt.Errorf("batch cancel task: %w", zentao.ErrReadOnly)); got != readOnlyMessage {
		t.Fatalf("batchMessage(read only) = %q", got)
	}
	if got := batchMessage(nil); got != "" {
		t.Fatalf("batchMessage(nil) = %q", got)
	}
}

func TestRequiresRelogin(t *testing.T) {
	tests := []struct {
		err  error
		want bool
	}{
		{err: application.ErrSessionExpired, want: true},
		{err: zentao.ErrSessionExpired, want: true},
		{err: zentao.ErrLoginFailed, want: true},
		{err: zentao.ErrMissingCredentials, want: true},
		{err: errors.New("network unavailable")},
		{err: zentao.ErrUnexpectedStructure},
		{err: application.ErrStateLoad},
	}
	for _, tc := range tests {
		if got := requiresRelogin(tc.err); got != tc.want {
			t.Errorf("requiresRelogin(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}

func TestSetBaseURLPersistsAndResetsSession(t *testing.T) {
	const (
		oldBaseURL = "http://old.example/biz/"
		newBaseURL = "https://new.example/root/"
	)
	dataDir := t.TempDir()
	credentials := &memoryCredentials{values: map[string]string{}}
	if err := saveLogin(credentials, oldBaseURL, loginSecret{Account: "alice", Password: "old-secret"}); err != nil {
		t.Fatal(err)
	}
	app, runtime, data, selected := startBaseURLRuntime(t, ui.WorkbenchData{
		BaseURL: oldBaseURL, Account: "alice", Connected: true, Items: testRuntimeItems(),
		PollSeconds: 90, PopupSeconds: 12, NotificationsEnabled: false, StartupLaunch: true,
	}, dataDir)
	runtime.credentials = credentials

	result := make(chan string, 1)
	runtime.setBaseURL(" "+newBaseURL+" ", func(message string) { result <- message })
	app.WaitUntil(2*time.Second, func() bool { return len(result) == 1 })
	if message := <-result; message != "" {
		t.Fatalf("setBaseURL error = %q, want success", message)
	}
	app.Settle()
	app.Post(func() {
		if runtime.baseURL != newBaseURL {
			t.Errorf("runtime base URL = %q, want %q", runtime.baseURL, newBaseURL)
		}
		if runtime.session != nil {
			t.Error("previous session still exists after server switch")
		}
		if selected.Get() != "" || runtime.viewSession.Get() != nil {
			t.Error("previous session view was not cleared")
		}
		current := data.Get()
		if current.BaseURL != newBaseURL || !current.NeedsLogin || current.Connected || current.Loading {
			t.Errorf("login reset data = %+v", current)
		}
		if current.Account != "" || len(current.Items) != 0 || current.ErrorMessage != "" {
			t.Errorf("previous session data survived reset: %+v", current)
		}
		if current.PollSeconds != 60 || current.PopupSeconds != 8 || !current.NotificationsEnabled || !current.StartupLaunch {
			t.Errorf("reset defaults = %+v", current)
		}
	})
	app.Settle()

	saved, err := os.ReadFile(zentaoServerPath(dataDir))
	if err != nil {
		t.Fatal(err)
	}
	if string(saved) != newBaseURL {
		t.Fatalf("server.txt = %q, want %q", saved, newBaseURL)
	}
	if secret, found, err := readLogin(credentials, oldBaseURL); err != nil || !found || secret.Password != "old-secret" {
		t.Fatalf("old server credentials were removed: %+v, %v, %v", secret, found, err)
	}
}

func TestSetBaseURLErrorsPreserveCurrentSession(t *testing.T) {
	const oldBaseURL = "http://old.example/biz/"
	tests := []struct {
		name     string
		raw      string
		blockDir bool
		want     string
	}{
		{name: "invalid URL", raw: "http://user:secret@example.com/biz/", want: baseURLMessage},
		{name: "unchanged URL", raw: " " + oldBaseURL + " ", want: ""},
		{name: "save failure", raw: "https://new.example/biz/", blockDir: true, want: serverSaveMessage},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dataDir := t.TempDir()
			if tc.blockDir {
				dataDir = filepath.Join(dataDir, "blocked")
				if err := os.WriteFile(dataDir, []byte("not a directory"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			app, runtime, data, _ := startBaseURLRuntime(t, ui.WorkbenchData{
				BaseURL: oldBaseURL, Account: "alice", Connected: true, Items: testRuntimeItems(),
			}, dataDir)
			result := make(chan string, 1)
			runtime.setBaseURL(tc.raw, func(message string) { result <- message })
			app.WaitUntil(2*time.Second, func() bool { return len(result) == 1 })
			if message := <-result; message != tc.want {
				t.Fatalf("setBaseURL error = %q, want %q", message, tc.want)
			}
			app.Settle()
			app.Post(func() {
				if runtime.baseURL != oldBaseURL || runtime.session == nil {
					t.Error("failed or unchanged server switch disturbed the current session")
				}
				current := data.Get()
				if current.BaseURL != oldBaseURL || current.Account != "alice" || !current.Connected || len(current.Items) != 1 {
					t.Errorf("current workbench data changed after error: %+v", current)
				}
			})
			app.Settle()
			if !tc.blockDir {
				if _, err := os.Stat(zentaoServerPath(dataDir)); !os.IsNotExist(err) {
					t.Fatalf("server.txt stat error = %v, want not exist", err)
				}
			}
		})
	}
}

func TestSetEditionPersistsAndResetsSession(t *testing.T) {
	const (
		oldBaseURL = "http://old.example/biz/"
		newEdition = zentao.EditionEnterprise
	)
	dataDir := t.TempDir()
	credentials := &memoryCredentials{values: map[string]string{}}
	if err := saveLogin(credentials, oldBaseURL, loginSecret{Account: "alice", Password: "old-secret"}); err != nil {
		t.Fatal(err)
	}
	app, runtime, data, selected := startEditionRuntime(t, ui.WorkbenchData{
		BaseURL: oldBaseURL, Edition: zentao.EditionStandard, Account: "alice", Connected: true, Items: testRuntimeItems(),
		PollSeconds: 90, PopupSeconds: 12, NotificationsEnabled: false, StartupLaunch: true,
	}, dataDir)
	runtime.credentials = credentials

	result := make(chan string, 1)
	runtime.setEdition(" "+newEdition+" ", func(message string) { result <- message })
	app.WaitUntil(2*time.Second, func() bool { return len(result) == 1 })
	if message := <-result; message != "" {
		t.Fatalf("setEdition error = %q, want success", message)
	}
	app.Settle()
	app.Post(func() {
		if runtime.edition != newEdition {
			t.Errorf("runtime edition = %q, want %q", runtime.edition, newEdition)
		}
		if runtime.session != nil {
			t.Error("previous session still exists after edition switch")
		}
		if selected.Get() != "" || runtime.viewSession.Get() != nil {
			t.Error("previous session view was not cleared")
		}
		current := data.Get()
		if current.BaseURL != oldBaseURL || current.Edition != newEdition || !current.NeedsLogin || current.Connected || current.Loading {
			t.Errorf("login reset data = %+v", current)
		}
		if current.Account != "" || len(current.Items) != 0 || current.ErrorMessage != "" {
			t.Errorf("previous session data survived reset: %+v", current)
		}
		if current.PollSeconds != 60 || current.PopupSeconds != 8 || !current.NotificationsEnabled || !current.StartupLaunch {
			t.Errorf("reset defaults = %+v", current)
		}
	})
	app.Settle()

	saved, err := os.ReadFile(zentaoEditionPath(dataDir))
	if err != nil {
		t.Fatal(err)
	}
	if string(saved) != newEdition {
		t.Fatalf("edition.txt = %q, want %q", saved, newEdition)
	}
	if secret, found, err := readLogin(credentials, oldBaseURL); err != nil || !found || secret.Password != "old-secret" {
		t.Fatalf("edition switch removed credentials: %+v, %v, %v", secret, found, err)
	}
}

func TestSetEditionErrorsPreserveCurrentSession(t *testing.T) {
	const oldBaseURL = "http://old.example/biz/"
	tests := []struct {
		name     string
		raw      string
		blockDir bool
		want     string
	}{
		{name: "invalid edition", raw: "community", want: invalidEditionMessage},
		{name: "empty edition", raw: " \t ", want: invalidEditionMessage},
		{name: "unchanged edition", raw: " " + zentao.EditionStandard + " ", want: ""},
		{name: "save failure", raw: zentao.EditionEnterprise, blockDir: true, want: editionSaveMessage},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dataDir := t.TempDir()
			if tc.blockDir {
				dataDir = filepath.Join(dataDir, "blocked")
				if err := os.WriteFile(dataDir, []byte("not a directory"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			app, runtime, data, _ := startEditionRuntime(t, ui.WorkbenchData{
				BaseURL: oldBaseURL, Edition: zentao.EditionStandard, Account: "alice", Connected: true, Items: testRuntimeItems(),
			}, dataDir)
			result := make(chan string, 1)
			runtime.setEdition(tc.raw, func(message string) { result <- message })
			app.WaitUntil(2*time.Second, func() bool { return len(result) == 1 })
			if message := <-result; message != tc.want {
				t.Fatalf("setEdition error = %q, want %q", message, tc.want)
			}
			app.Settle()
			app.Post(func() {
				if runtime.edition != zentao.EditionStandard || runtime.session == nil {
					t.Error("failed or unchanged edition switch disturbed the current session")
				}
				current := data.Get()
				if current.Edition != zentao.EditionStandard || current.Account != "alice" || !current.Connected || len(current.Items) != 1 {
					t.Errorf("current workbench data changed after error: %+v", current)
				}
			})
			app.Settle()
			if !tc.blockDir {
				if _, err := os.Stat(zentaoEditionPath(dataDir)); !os.IsNotExist(err) {
					t.Fatalf("edition.txt stat error = %v, want not exist", err)
				}
			}
		})
	}
}

func startEditionRuntime(t *testing.T, initial ui.WorkbenchData, dataDir string) (*nsgotest.App, *workbenchRuntime, *core.Signal[ui.WorkbenchData], *core.Signal[string]) {
	t.Helper()
	t.Setenv("ZENTAO_EDITION", initial.Edition)
	return startBaseURLRuntime(t, initial, dataDir)
}

func startBaseURLRuntime(t *testing.T, initial ui.WorkbenchData, dataDir string) (*nsgotest.App, *workbenchRuntime, *core.Signal[ui.WorkbenchData], *core.Signal[string]) {
	t.Helper()
	t.Setenv("ZENTAO_BASE_URL", initial.BaseURL)
	var (
		app      *nsgotest.App
		runtime  *workbenchRuntime
		data     *core.Signal[ui.WorkbenchData]
		selected *core.Signal[string]
	)
	app = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		data = core.NewSignalFunc(cx, initial, nil)
		selected = core.NewSignal(cx, "task:1")
		runtime = newWorkbenchRuntime(cx, data, selected, func() {})
		runtime.dataDir = dataDir
		runtime.generation = 3
		runtime.session = &accountSession{account: initial.Account, controller: &application.Controller{}}
		return core.View{}
	}, nsgotest.Size(1200, 800), nsgotest.Environment(core.Environment{
		OS: core.OSWindows, Idiom: core.IdiomDesktop, Locale: "zh-CN",
	}))
	return app, runtime, data, selected
}

func testRuntimeItems() []domain.Item {
	return []domain.Item{{ID: "1", Type: domain.ItemTask, Title: "旧服务器任务", Status: "doing"}}
}

func TestSingleViewURLAddsClassicDetailHash(t *testing.T) {
	if got := singleViewURL("http://zentao/biz/story-view-1.html"); got != "http://zentao/biz/story-view-1.html#_single" {
		t.Fatalf("singleViewURL = %q", got)
	}
	if got := singleViewURL("http://zentao/biz/story-view-1.html#_single"); got != "http://zentao/biz/story-view-1.html#_single" {
		t.Fatalf("existing hash changed to %q", got)
	}
	if got := singleViewURL("https://example.com/item"); got != "https://example.com/item" {
		t.Fatalf("external URL changed to %q", got)
	}
}

// 按编号打开的事项没有列表行：标题、状态码、地址取自详情页，页面上没有
// 标题时用「类型 #编号」顶着；之后每次重读详情，页面上的最新值覆盖旧值，
// 页面上没有的保留原值。
func TestItemFromDetailAndWithDetailFacts(t *testing.T) {
	const pageURL = "https://zentao.example/biz/bug-view-108.html"
	item := itemFromDetail(domain.ItemBug, "108", domain.ItemDetail{Title: " 登录后白屏 ", Status: "resolved", URL: pageURL})
	want := domain.Item{ID: "108", Type: domain.ItemBug, Title: "登录后白屏", Status: "resolved", URL: pageURL}
	if item != want {
		t.Fatalf("itemFromDetail() = %+v, want %+v", item, want)
	}
	if got := itemFromDetail(domain.ItemTask, "57", domain.ItemDetail{}); got.Title != "任务 #57" {
		t.Fatalf("fallback title = %+v", got)
	}
	if got := itemFromDetail(domain.ItemStory, "2340", domain.ItemDetail{}); got.Title != "需求 #2340" {
		t.Fatalf("fallback title = %+v", got)
	}

	// 重读详情：状态变了跟着变，标题读不到时保留原值。
	updated := withDetailFacts(item, domain.ItemDetail{Status: "closed", URL: pageURL})
	if updated.Status != "closed" || updated.Title != "登录后白屏" {
		t.Fatalf("withDetailFacts() = %+v", updated)
	}
	if got := withDetailFacts(item, domain.ItemDetail{}); got != item {
		t.Fatalf("an empty detail changed the item: %+v", got)
	}
}

// 备注附件在提交前读成内容，并按上限再查一遍：界面选文件时已经拦过，
// 这里兜住绕过界面的调用（数量、单个大小、读不出来）。
func TestReadUploadFilesEnforcesLimits(t *testing.T) {
	file := func(name string, size int64, content string) core.File {
		return core.File{Name: name, Size: size, Opener: func() (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader(content)), nil
		}}
	}
	uploads, err := readUploadFiles([]core.File{file("日志.txt", 6, "内容"), {Name: "空.txt", Size: 0, Opener: func() (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("")), nil
	}}})
	if err != nil || len(uploads) != 2 || uploads[0].Name != "日志.txt" || string(uploads[0].Content) != "内容" || len(uploads[1].Content) != 0 {
		t.Fatalf("readUploadFiles() = %#v, %v", uploads, err)
	}
	broken := core.File{Name: "读不出.bin", Size: 10, Opener: func() (io.ReadCloser, error) { return nil, errors.New("gone") }}
	if _, err := readUploadFiles([]core.File{broken}); !errors.Is(err, errCommentAttachment) {
		t.Fatalf("unreadable file: %v, want errCommentAttachment", err)
	}
	if _, err := readUploadFiles([]core.File{{Name: "太大.zip", Size: domain.MaxCommentAttachmentBytes + 1}}); !errors.Is(err, errCommentAttachment) {
		t.Fatalf("oversized file: %v, want errCommentAttachment", err)
	}
	tooMany := make([]core.File, domain.MaxCommentAttachments+1)
	if _, err := readUploadFiles(tooMany); !errors.Is(err, errCommentAttachment) {
		t.Fatalf("too many files: %v, want errCommentAttachment", err)
	}
	if got := userMessage(fmt.Errorf("add comment: %w", errCommentAttachment)); got != commentAttachmentMessage {
		t.Fatalf("userMessage() = %q", got)
	}
	if got := userMessage(fmt.Errorf("add comment: %w", application.ErrCommentFilesUnsupported)); got != commentFilesMessage {
		t.Fatalf("userMessage() = %q", got)
	}
}
