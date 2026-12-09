package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"chandao/zentaotray/internal/application"
	"chandao/zentaotray/internal/domain"
	"chandao/zentaotray/internal/infrastructure/agentflow"
	"chandao/zentaotray/internal/infrastructure/appdir"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

const settingsTestBaseURL = "http://zentao.example/biz/"

func TestWorkbenchShowsLoginPanel(t *testing.T) {
	app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{NeedsLogin: true, Items: testItems()}})

	app.Find("id:login-panel")
	app.Find("text:请先登录禅道账号")
	app.Find("id:login-account")
	password := app.Find("id:login-password")
	if !password.Input.Masked {
		t.Fatal("login password is not masked")
	}
	if !app.Find("id:login-submit").Props.Disabled {
		t.Fatal("login submit is enabled with empty credentials")
	}
	if app.Exists("id:item-list") || app.Exists("id:filter-all") {
		t.Fatal("workbench controls are visible before login")
	}
	if app.Exists("id:workbench-sidebar") {
		t.Fatal("navigation sidebar is visible before login")
	}
}

func TestWorkbenchLoginSubmitsAndClearsPassword(t *testing.T) {
	const (
		account  = "rt.liang"
		password = "test-only-secret"
	)
	var gotAccount, gotPassword string
	var calls int
	app := startWorkbench(t, WorkbenchProps{
		Data: WorkbenchData{NeedsLogin: true},
		OnLogin: func(account, password string) {
			calls++
			gotAccount, gotPassword = account, password
		},
	})

	app.Type("id:login-account", account)
	app.Type("id:login-password", password)
	if app.Find("id:login-submit").Props.Disabled {
		t.Fatal("login submit is disabled with complete credentials")
	}
	assertPasswordNotRendered(t, app.Find("id:workbench"), password)
	app.Press("id:login-submit")
	if calls != 1 || gotAccount != account || gotPassword != password {
		t.Fatal("login callback did not receive the entered credentials")
	}
	if got := app.Find("id:login-password").Text; got != "" {
		t.Fatal("password was not cleared immediately after submission")
	}
	if got := app.Find("id:login-account").Text; got != account {
		t.Fatalf("account after submission = %q, want %q", got, account)
	}
	if !app.Find("id:login-submit").Props.Disabled {
		t.Fatal("login submit is enabled after the password was cleared")
	}
}

func TestWorkbenchLoginClearsPasswordWithoutCallback(t *testing.T) {
	app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{NeedsLogin: true}})
	app.Type("id:login-account", "account")
	app.Type("id:login-password", "test-only-secret")
	app.Press("id:login-submit")
	if got := app.Find("id:login-password").Text; got != "" {
		t.Fatal("password was not cleared when OnLogin is nil")
	}
}

func TestWorkbenchLoginSubmitDisabledUntilComplete(t *testing.T) {
	for _, tc := range []struct {
		name, account, password string
		loading                 bool
	}{
		{name: "empty"},
		{name: "account only", account: "account"},
		{name: "password only", password: "test-only-secret"},
		{name: "blank account", account: "   ", password: "test-only-secret"},
		{name: "loading", account: "account", password: "test-only-secret", loading: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls int
			app := startWorkbench(t, WorkbenchProps{
				Data: WorkbenchData{NeedsLogin: true, Loading: tc.loading},
				OnLogin: func(string, string) {
					calls++
				},
			})
			if tc.account != "" {
				app.Type("id:login-account", tc.account)
			}
			if tc.password != "" {
				app.Type("id:login-password", tc.password)
			}
			if !app.Find("id:login-submit").Props.Disabled {
				t.Fatal("login submit is enabled while submission is unavailable")
			}
			app.Submit("id:login-password")
			if calls != 0 {
				t.Fatal("unavailable login submission called OnLogin")
			}
		})
	}
}

func TestWorkbenchLoginShowsErrorAndFitsNarrowScreen(t *testing.T) {
	app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{
		NeedsLogin: true, ErrorMessage: "账号或密码不正确，请重试",
	}}, nsgotest.Size(390, 844), nsgotest.Environment(core.Environment{
		OS: core.OSWindows, Idiom: core.IdiomPhone, Locale: "zh-CN",
	}))

	banner := app.Find("id:error-banner")
	if banner.Props.Role != core.RoleAlert {
		t.Fatalf("login error role = %v, want alert", banner.Props.Role)
	}
	app.Find("text:账号或密码不正确，请重试")
	panel := app.Find("id:login-panel")
	if panel.Frame.Size.Width > 390 {
		t.Fatalf("login panel width = %v, exceeds the window", panel.Frame.Size.Width)
	}
	for _, id := range []string{"login-account", "login-password", "login-submit"} {
		field := app.Find("id:" + id)
		bounds := field.Bounds()
		if bounds.Origin.X+core.Points(field.Frame.Size.Width) > 390 {
			t.Errorf("%s extends beyond the narrow window", id)
		}
	}
}

func TestWorkbenchShowsLoadingAndErrorStates(t *testing.T) {
	t.Run("initial loading", func(t *testing.T) {
		app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{Loading: true}})
		app.Find("id:loading-state")
		if app.Exists("id:empty-state") {
			t.Fatal("empty state during initial load")
		}
	})
	t.Run("background refresh", func(t *testing.T) {
		app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{Connected: true, Loading: true, Items: testItems()}})
		if app.Exists("id:loading-state") {
			t.Fatal("cached rows must stay visible without skeletons")
		}

		refresh := app.Find("id:refresh")
		if !refresh.Props.Disabled || !refresh.Props.Busy {
			t.Fatalf("refresh disabled = %v, busy = %v; want both true", refresh.Props.Disabled, refresh.Props.Busy)
		}
		app.Find("label:修复登录页")
	})

	t.Run("error", func(t *testing.T) {
		app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{
			Connected: true, ErrorMessage: "网络不可用，请稍后重试", Items: testItems(),
		}})
		banner := app.Find("id:error-banner")
		if banner.Props.Role != core.RoleAlert {
			t.Fatalf("error banner role = %v, want alert", banner.Props.Role)
		}
		app.Find("text:网络不可用，请稍后重试")
		app.Find("label:修复登录页")
	})
}

func TestWorkbenchShowsEmptyStates(t *testing.T) {
	t.Run("no assigned items", func(t *testing.T) {
		app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{Connected: true}})
		app.Find("id:empty-state")
		app.Find("text:暂无指派给我的记录")
	})

	t.Run("no filter matches", func(t *testing.T) {
		app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{Connected: true, Items: testItems()[:1]}})
		app.Press("id:filter-bug")
		app.Find("id:empty-state")
		app.Find("text:当前页没有符合筛选条件的记录")
	})
}

func TestWorkbenchUsesDialogOnNarrowScreens(t *testing.T) {
	items := testItems()
	var opened string
	app := startWorkbench(t, WorkbenchProps{
		Data:      WorkbenchData{Connected: true, Items: items},
		OnOpenURL: func(url string) { opened = url },
	}, nsgotest.Size(390, 844), nsgotest.Environment(core.Environment{
		OS: core.OSWindows, Idiom: core.IdiomPhone, Locale: "zh-CN",
	}))

	app.Press("label:修复登录页")
	detail := app.Find("id:item-detail")
	if detail.Props.Role != core.RoleDialog {
		t.Fatalf("narrow detail role = %v, want dialog", detail.Props.Role)
	}
	if detail.Frame.Size.Width > 390 {
		t.Fatalf("narrow dialog width = %v, exceeds the window", detail.Frame.Size.Width)
	}
	app.Find("id:detail-title")
	app.Press("id:open-zentao")
	if opened != items[0].URL {
		t.Fatalf("opened URL = %q, want %q", opened, items[0].URL)
	}
	app.Press("id:close-item-detail")
	app.WaitForGone("id:item-detail", time.Second)
}

func TestWorkbenchSelectsRowAndOpensZentao(t *testing.T) {
	items := testItems()
	var opened string
	app := startWorkbench(t, WorkbenchProps{
		Data:      WorkbenchData{Connected: true, Items: items},
		OnOpenURL: func(url string) { opened = url },
	})

	if app.Exists("id:item-detail") {
		t.Fatal("detail is visible before a row is selected")
	}
	app.Find("id:detail-empty")
	app.Press("label:修复登录页")
	app.Find("id:item-detail")
	// 宽窗口：详情显示在列表右侧的常驻栏里，不盖住列表。
	assertDetailBesideList(t, app)
	if app.Exists("id:detail-empty") {
		t.Fatal("empty hint remains after selecting a row")
	}
	for id, want := range map[string]string{
		"detail-id":      "#1",
		"detail-title":   "修复登录页",
		"detail-project": "Web 平台",
		"detail-status":  "doing",
		"detail-updated": "2026-11-27 10:00",
	} {
		if got := app.Find("id:" + id).Text; got != want {
			t.Errorf("%s = %q, want %q", id, got, want)
		}
	}

	app.Press("id:open-zentao")
	if opened != items[0].URL {
		t.Fatalf("opened URL = %q, want %q", opened, items[0].URL)
	}

	app.Press("id:close-item-detail")
	app.WaitForGone("id:item-detail", time.Second)
	app.Find("id:detail-empty")
	app.Press("label:登录后白屏")
	if got := app.Find("id:detail-title").Text; got != items[1].Title {
		t.Fatalf("detail title after selecting another row = %q, want %q", got, items[1].Title)
	}
	app.Press("id:close-item-detail")
	app.WaitForGone("id:item-detail", time.Second)
}

func TestWorkbenchFiltersChangesOnly(t *testing.T) {
	items := testItems()
	app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{
		Connected: true,
		Items:     items,
		Changes: []domain.Change{
			{Kind: domain.ChangeNew, Item: items[0]},
			{Kind: domain.ChangeStatus, Item: items[1], Old: "new", New: "active"},
		},
	}})

	app.Find("id:changes-only")
	app.Press("id:changes-only")
	app.Find("label:修复登录页")
	app.Find("label:登录后白屏")
	if app.Exists("label:补充接口文档") {
		t.Fatal("unchanged row remains after enabling changes-only")
	}
	if !app.Find("id:changes-only").Props.Selected {
		t.Fatal("changes-only chip is not selected")
	}

	app.Press("id:filter-task")
	app.Find("label:修复登录页")
	if app.Exists("label:登录后白屏") {
		t.Fatal("type and changes-only filters were not combined")
	}

	app.Press("id:changes-only")
	app.Find("label:补充接口文档")
}

func TestWorkbenchFiltersByType(t *testing.T) {
	items := append(testItems(), domain.Item{ID: "8", Type: domain.ItemStory, Title: "月报导出", Status: "active"})
	app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{Connected: true, Items: items}})

	app.Find("id:filter-all")
	app.Find("id:filter-task")
	app.Find("id:filter-bug")
	app.Press("id:filter-task")
	app.Find("label:修复登录页")
	app.Find("label:补充接口文档")
	if app.Exists("label:登录后白屏") {
		t.Fatal("Bug row remains after selecting the task tab")
	}

	app.Press("id:filter-bug")
	app.Find("label:登录后白屏")
	if app.Exists("label:修复登录页") || app.Exists("label:补充接口文档") {
		t.Fatal("task rows remain after selecting the Bug tab")
	}

	app.Press("id:filter-story")
	app.Find("label:月报导出")
	app.Find("text:#8")
	if app.Exists("label:登录后白屏") || app.Exists("label:修复登录页") {
		t.Fatal("non-story in story list")
	}
	app.Press("id:filter-all")
	app.Find("label:修复登录页")
	app.Find("label:登录后白屏")
	app.Find("label:补充接口文档")
}

func TestWorkbenchDataFuncUpdatesWithoutResettingFilters(t *testing.T) {
	items := testItems()
	initial := WorkbenchData{
		Account:     "initial.account",
		Connected:   true,
		LastSuccess: time.Date(2026, 11, 27, 18, 30, 0, 0, time.Local),
		Items:       items,
	}
	var data *core.Signal[WorkbenchData]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		data = core.NewSignalFunc(cx, initial, nil)
		return core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0)}, Children: []core.Node{
			Workbench(cx, WorkbenchProps{
				Data:     WorkbenchData{Account: "stale.account"},
				DataFunc: data.Get,
			}),
		}}
	}, workbenchTestOptions()...)

	app.Find("text:initial.account")
	app.Find("label:修复登录页")
	app.Press("id:filter-bug")
	app.Find("label:登录后白屏")

	refreshed := WorkbenchData{
		Account:      "refreshed.account",
		Connected:    false,
		Loading:      true,
		LastSuccess:  time.Date(2026, 11, 27, 19, 30, 0, 0, time.Local),
		ErrorMessage: "刷新完成，请检查连接",
		Items: []domain.Item{
			{ID: "4", Type: domain.ItemTask, Title: "刷新后的任务", Status: "doing"},
			{ID: "5", Type: domain.ItemBug, Title: "刷新后的 Bug", Status: "active"},
			{ID: "6", Type: domain.ItemBug, Title: "新增的 Bug", Status: "new"},
		},
		Changes: []domain.Change{
			{Kind: domain.ChangeNew},
			{Kind: domain.ChangeNew},
			{Kind: domain.ChangeStatus},
		},
	}
	app.Post(func() { data.Set(refreshed) })
	app.Settle()

	if !app.Find("id:filter-bug").Props.Selected {
		t.Fatal("Bug filter was reset after the data signal changed")
	}
	app.Find("label:刷新后的 Bug")
	app.Find("label:新增的 Bug")
	app.Find("text:2 条记录")
	for _, label := range []string{"修复登录页", "登录后白屏", "补充接口文档", "刷新后的任务"} {
		if app.Exists("label:" + label) {
			t.Errorf("filtered row %q remains after refresh", label)
		}
	}
	// 筛选胶囊上的计数跟着刷新后的数据走。
	for id, want := range map[string]string{
		"filter-all-count":   "3",
		"filter-task-count":  "1",
		"filter-bug-count":   "2",
		"changes-only-count": "3",
	} {
		if got := app.Find("id:" + id).Text; got != want {
			t.Errorf("%s after refresh = %q, want %q", id, got, want)
		}
	}
	app.Find("text:refreshed.account")
	app.Find("text:未连接")
	app.Find("id:workbench-footer >> text:上次刷新 2026-11-27 19:30")
	if app.Exists("id:loading-state") {
		t.Fatal("cached rows must stay visible without skeletons")
	}
	app.Find("text:刷新完成，请检查连接")
	if refresh := app.Find("id:refresh"); !refresh.Props.Disabled || !refresh.Props.Busy {
		t.Fatalf("refresh disabled/busy after refresh = %v/%v, want true/true", refresh.Props.Disabled, refresh.Props.Busy)
	}
}

func TestWorkbenchUsesExternalSelectedKey(t *testing.T) {
	items := testItems()
	var selectedKey *core.Signal[string]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		selectedKey = core.NewSignal(cx, "")
		return core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0)}, Children: []core.Node{
			Workbench(cx, WorkbenchProps{
				Data:        WorkbenchData{Connected: true, Items: items},
				SelectedKey: selectedKey,
			}),
		}}
	}, workbenchTestOptions(
		nsgotest.Size(390, 844),
		nsgotest.Environment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomPhone, Locale: "zh-CN"}),
	)...)

	if app.Exists("id:item-detail") {
		t.Fatal("detail is visible before the external selection is set")
	}
	app.Post(func() { selectedKey.Set(items[1].Key()) })
	app.Settle()
	detail := app.Find("id:item-detail")
	if detail.Props.Role != core.RoleDialog {
		t.Fatalf("external detail role = %v, want dialog", detail.Props.Role)
	}
	for id, want := range map[string]string{
		"detail-title": items[1].Title,
		"detail-id":    "#" + items[1].ID,
	} {
		if got := app.Find("id:" + id).Text; got != want {
			t.Errorf("%s = %q, want %q", id, got, want)
		}
	}

	app.Press("id:close-item-detail")
	app.WaitForGone("id:item-detail", time.Second)
	if got := selectedKey.Get(); got != "" {
		t.Fatalf("external selection after closing detail = %q, want empty", got)
	}

	app.Press("label:修复登录页")
	if got := selectedKey.Get(); got != items[0].Key() {
		t.Fatalf("external selection after row press = %q, want %q", got, items[0].Key())
	}
}

func TestWorkbenchDataFuncUpdatesLoginAndRefreshesSettingsOnOpen(t *testing.T) {
	initial := WorkbenchData{
		NeedsLogin:           true,
		PollSeconds:          60,
		NotificationsEnabled: true,
	}
	var data *core.Signal[WorkbenchData]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		data = core.NewSignalFunc(cx, initial, nil)
		return core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0)}, Children: []core.Node{
			Workbench(cx, WorkbenchProps{DataFunc: data.Get}),
		}}
	}, workbenchTestOptions()...)

	app.Type("id:login-account", "account")
	app.Type("id:login-password", "test-only-secret")
	if app.Find("id:login-submit").Props.Disabled {
		t.Fatal("login submit is disabled before the reactive loading update")
	}
	loading := initial
	loading.Loading = true
	app.Post(func() { data.Set(loading) })
	app.Settle()
	if !app.Find("id:login-submit").Props.Disabled {
		t.Fatal("login submit did not react to the loading update")
	}

	connected := WorkbenchData{
		Connected:   true,
		PollSeconds: 90,
		Items:       testItems(),
	}
	app.Post(func() { data.Set(connected) })
	app.Settle()
	app.Find("id:item-list")
	if app.Exists("id:login-panel") {
		t.Fatal("login panel remains after NeedsLogin becomes false")
	}
	app.Press("id:open-settings")
	if got := app.Find("id:poll-seconds").Text; got != "90" {
		t.Fatalf("reactive poll seconds = %q, want 90", got)
	}
	if app.Find("id:notifications-enabled").Props.Checked {
		t.Fatal("reactive notifications setting is still enabled")
	}
	app.Clear("id:poll-seconds")
	app.Type("id:poll-seconds", "99")
	app.Press("id:notifications-enabled")

	connected.PollSeconds = 120
	app.Post(func() { data.Set(connected) })
	app.Settle()
	if got := app.Find("id:poll-seconds").Text; got != "99" {
		t.Errorf("poll seconds after refresh = %q, want unsaved draft 99", got)
	}
	if !app.Find("id:notifications-enabled").Props.Checked {
		t.Error("unsaved notifications draft was overwritten by the data refresh")
	}

	app.Press("id:cancel-settings")
	app.WaitForGone("id:settings-dialog", time.Second)
	app.Press("id:open-settings")
	if got := app.Find("id:poll-seconds").Text; got != "120" {
		t.Errorf("poll seconds after reopening = %q, want latest value 120", got)
	}
	if app.Find("id:notifications-enabled").Props.Checked {
		t.Error("notifications setting did not reset to the latest value after reopening")
	}
}

func TestSettingsDialogInitializesDraftOnProgrammaticOpen(t *testing.T) {
	var open *core.Signal[bool]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		open = core.NewSignal(cx, false)
		data := core.NewSignalFunc(cx, WorkbenchData{BaseURL: settingsTestBaseURL, PollSeconds: 75, NotificationsEnabled: true}, nil)
		return core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0)}, Children: []core.Node{
			settingsDialog(cx, WorkbenchProps{DataFunc: data.Get}, open),
		}}
	}, workbenchTestOptions()...)

	app.Post(func() { open.Set(true) })
	app.Settle()
	app.Find("id:settings-dialog")
	if got := app.Find("id:poll-seconds").Text; got != "75" {
		t.Fatalf("poll seconds on programmatic open = %q, want 75", got)
	}
	if got := app.Find("id:zentao-base-url").Text; got != settingsTestBaseURL {
		t.Fatalf("base URL on programmatic open = %q, want %q", got, settingsTestBaseURL)
	}
	if !app.Find("id:notifications-enabled").Props.Checked {
		t.Fatal("notifications draft was not initialized on programmatic open")
	}
}

func TestWorkbenchRendersItemRows(t *testing.T) {
	app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{Connected: true, Items: testItems()}})

	app.Find("id:item-list")
	for _, text := range []string{"修复登录页", "doing", "2026-11-27 10:00", "登录后白屏", "2026-11-27 11:30"} {
		app.Find("text:" + text)
	}
	// 项目名同时出现在分组头和行内色点标签里，按分组头 TestID 校验。
	app.Find("id:project-group-Web 平台")
	app.Find("id:project-group-移动端")
	app.Find("label:修复登录页")
	app.Find("label:登录后白屏")
}

// wideContent 是 1200 宽窗口里列表卡的可分宽度：去掉导航栏、内容区页边距与
// 卡片描边。
const wideContent = 1200 - contentChrome - sidebarWidth

// 宽窗口分栏：内容区里左列表、右详情。窗口拖窄到放不下两栏时详情改用弹窗，
// 再拉宽回到分栏，选中的事项不丢。
func TestWorkbenchWideWindowSplitsAndNarrowWindowDialogs(t *testing.T) {
	app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{Connected: true, Items: testItems()}})

	app.Find("id:workbench-split")
	app.Find("id:detail-empty")
	app.Press("label:修复登录页")
	assertDetailBesideList(t, app)
	if got := app.Find("id:detail-pane").Bounds().Size.Width; got != detailPaneWidth(wideContent) {
		t.Fatalf("detail pane width = %v, want %v", got, detailPaneWidth(wideContent))
	}

	// 分栏线下正好是阈值宽度。
	app.Resize(splitWindowWidth-1, 900)
	if app.Exists("id:workbench-split") || app.Find("id:item-detail").Props.Role != core.RoleDialog {
		t.Fatal("window below the split width does not fall back to the detail dialog")
	}
	app.Resize(splitWindowWidth, 900)
	assertDetailBesideList(t, app)

	app.Resize(390, 844)
	if app.Exists("id:workbench-split") {
		t.Fatal("split remains in a narrow window")
	}
	if got := app.Find("id:item-detail").Frame.Size.Width; got > 390 {
		t.Fatalf("narrow detail width = %v, exceeds the window", got)
	}
	if app.Find("id:item-detail").Props.Role != core.RoleDialog {
		t.Fatalf("narrow detail role = %v, want dialog", app.Find("id:item-detail").Props.Role)
	}
	app.Find("id:detail-title")
	app.Find("id:close-item-detail")

	app.Resize(1200, 900)
	assertDetailBesideList(t, app)
	if got := app.Find("id:detail-title").Text; got != "修复登录页" {
		t.Fatalf("detail title after resizing wide = %q, want the selection kept", got)
	}
	app.Find("id:close-item-detail")
}

// 分隔条可拖动：左右拖动在列表与详情之间分配宽度，两栏都不会被拖没。
func TestWorkbenchDividerResizesListAndDetail(t *testing.T) {
	app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{Connected: true, Items: testItems()}})
	app.Press("label:修复登录页")
	app.Find("role:adjustable 调整列表与详情的宽度")
	assertWidths := func(step string, wantList, wantDetail core.Points) {
		t.Helper()
		app.Settle()
		list, detail := app.Find("id:list-panel").Bounds().Size.Width, app.Find("id:detail-pane").Bounds().Size.Width
		if list != wantList || detail != wantDetail {
			t.Fatalf("%s: list/detail widths = %v/%v, want %v/%v", step, list, detail, wantList, wantDetail)
		}
		assertDetailBesideList(t, app)
	}
	assertWidths("start", wideContent-detailPaneWidth(wideContent), detailPaneWidth(wideContent))

	app.Pan("id:workbench-panes-handle-0", core.Point{X: -100})
	assertWidths("dragged towards the list", wideContent-detailPaneWidth(wideContent)-100, detailPaneWidth(wideContent)+100)

	app.Pan("id:workbench-panes-handle-0", core.Point{X: 500})
	assertWidths("detail at its minimum", wideContent-detailPaneMinWidth, detailPaneMinWidth)

	app.Pan("id:workbench-panes-handle-0", core.Point{X: -2000})
	assertWidths("list at its minimum", listPaneMinWidth, wideContent-listPaneMinWidth)
}

// 右栏详情按事项重建：每选一条重新读取，收起后回到空态提示。
func TestWorkbenchDetailPaneReloadsForEachItem(t *testing.T) {
	items := testItems()
	var loaded []string
	app := startWorkbench(t, WorkbenchProps{
		Data: WorkbenchData{Connected: true, Items: items},
		OnLoadItemDetail: func(item domain.Item, done func(domain.ItemDetail, string)) {
			loaded = append(loaded, item.Key())
			done(domain.ItemDetail{Main: "正文 " + item.Key()}, "")
		},
	})
	app.Find("id:detail-empty")
	for _, item := range items[:2] {
		app.Press("label:" + item.Title)
		app.Settle()
		if got := app.Find("id:detail-main").Text; got != "正文 "+item.Key() {
			t.Fatalf("detail body = %q, want the body of %s", got, item.Key())
		}
		if app.Exists("id:detail-empty") {
			t.Fatalf("empty hint remains while %s is selected", item.Key())
		}
	}
	if !slices.Equal(loaded, []string{items[0].Key(), items[1].Key()}) {
		t.Fatalf("loaded items = %v, want one load per selection", loaded)
	}

	app.Press("id:close-item-detail")
	app.WaitForGone("id:item-detail", time.Second)
	app.Find("id:detail-empty")
	if len(loaded) != 2 {
		t.Fatalf("collapsing the detail issued %d loads, want 2", len(loaded))
	}
}

// assertDetailBesideList 校验宽窗口的左右布局：详情栏紧贴在列表右侧、与列表
// 同高，并且不是盖在列表上的弹窗。
func assertDetailBesideList(t *testing.T, app *nsgotest.App) {
	t.Helper()
	list, pane := app.Find("id:list-panel").Bounds(), app.Find("id:detail-pane").Bounds()
	if gap := pane.Origin.X - (list.Origin.X + list.Size.Width); gap < 0 || gap > 1.5 {
		t.Fatalf("detail pane starts %v after the list ends, want the two side by side", gap)
	}
	if pane.Origin.Y != list.Origin.Y || pane.Size.Height != list.Size.Height {
		t.Fatalf("list/detail frames = %v / %v, want the same top and height", list, pane)
	}
	if app.Find("id:item-detail").Props.Role == core.RoleDialog {
		t.Fatal("wide window shows the detail as a dialog over the list")
	}
}

func TestWorkbenchVirtualizesLongLists(t *testing.T) {
	items := make([]domain.Item, 500)
	for i := range items {
		items[i] = domain.Item{
			ID: strconv.Itoa(i), Type: domain.ItemTask, Title: "记录 " + strconv.Itoa(i),
			Project: "Web", Status: "doing", UpdatedAt: "2026-11-27T10:00:00Z",
		}
	}
	app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{Connected: true, Items: items}})
	app.Press("id:page-size-100")
	app.Find("text:第 1–100 条 / 共 500 条")
	if app.Exists("label:记录 99") || app.Exists("label:记录 100") {
		t.Fatal("last or next-page row was built before it was visible")
	}
	app.Press("label:记录 0")
	app.Press("id:close-item-detail")
	app.WaitForGone("id:item-detail", time.Second)
	app.Key("end")
	app.Find("label:记录 99")
	if app.Exists("label:记录 100") {
		t.Fatal("next-page row was built after scrolling the current page")
	}
}

// 左右布局：左侧导航栏带分组与计数，右侧标题卡显示范围与条数，底部状态栏
// 显示账号与连接状态。
func TestWorkbenchShellShowsSidebarHeaderAndStatus(t *testing.T) {
	var refreshed bool
	props := WorkbenchProps{Data: WorkbenchData{
		Account:     "rt.liang",
		Connected:   true,
		SyncMode:    "hybrid",
		LastSuccess: time.Date(2026, 11, 27, 18, 30, 0, 0, time.Local),
		Items: []domain.Item{
			{ID: "1", Type: domain.ItemTask, Title: " unfinished task ", Status: "doing"},
			{ID: "2", Type: domain.ItemTask, Status: "done"},
			{ID: "3", Type: domain.ItemBug, Status: "active"},
			{ID: "4", Type: domain.ItemBug, Status: "resolved"},
		},
		Changes: []domain.Change{
			{Kind: domain.ChangeNew},
			{Kind: domain.ChangeNew},
			{Kind: domain.ChangeStatus},
		},
	}, OnRefresh: func() { refreshed = true }}
	props.OnLoadMyDashboard = func(func(domain.MyDashboard, string)) {}
	props.OnLoadMyListView = func(domain.MyListView, func([]domain.Item, string)) {}
	props.OnLoadLogs = func(func([]LogEntryView, string)) {}
	app := startWorkbench(t, props)

	if got := app.Find("id:workbench").Style.Background; got != core.RGB(pageCanvas) {
		t.Errorf("workbench background = %x, want %x", got, pageCanvas)
	}

	// 导航栏在左、内容区在右，紧挨着铺满窗口。
	sidebar, content := app.Find("id:workbench-sidebar").Bounds(), app.Find("id:workbench-content").Bounds()
	if sidebar.Size.Width != sidebarWidth {
		t.Fatalf("sidebar width = %v, want %v", sidebar.Size.Width, sidebarWidth)
	}
	if gap := content.Origin.X - (sidebar.Origin.X + sidebar.Size.Width); gap < 0 || gap > 1.5 {
		t.Fatalf("content starts %v after the sidebar ends, want the two side by side", gap)
	}

	// 分组依次是 工作台 → 项目 → 处理 → 系统，各入口都在导航栏里（「报表」
	// 「通知」要配了通知历史存储才出现，「CLI 流程」要开了自动处理才出现，
	// 这里都不在预期内）。
	sections := []string{"工作台", "项目", "处理", "系统"}
	for i, label := range sections {
		section := app.Find("id:sidebar-section-" + label)
		if got := section.Children[0].Text; got != label {
			t.Errorf("sidebar section %q = %q", label, got)
		}
		if i > 0 && section.Bounds().Origin.Y <= app.Find("id:sidebar-section-"+sections[i-1]).Bounds().Origin.Y {
			t.Errorf("section %q is not below %q", label, sections[i-1])
		}
	}
	for _, id := range []string{"nav-assigned", "nav-changes", "nav-my", "open-project-picker", "open-projects",
		"nav-agents", "nav-logs", "open-settings"} {
		app.Find("id:" + id)
	}
	// 没标识过项目时，「项目」分组里没有项目行。
	if app.Exists("id:nav-project-未分组") {
		t.Fatal("a project row is listed before the user marks any project")
	}
	// 导航行与胶囊的计数按未完结口径（2）；标题卡的条数按列表里的全部记录
	// 算（这份合成数据含已完结事项，所以是 4；真实列表只有未完结指派，
	// 两者一致）。
	for id, want := range map[string]string{"nav-assigned": "2", "nav-changes": "3"} {
		row := app.Find("id:" + id)
		if got := row.Children[len(row.Children)-1].Text; got != want {
			t.Errorf("%s count = %q, want %q", id, got, want)
		}
	}
	if !app.Find("id:nav-assigned").Props.Selected {
		t.Fatal("全部指派 is not selected in the default scope")
	}

	// 标题卡跟着范围走，状态栏显示账号、通道与上次刷新。
	if got := app.Find("id:workbench-title").Text; got != "指派记录" {
		t.Fatalf("header title = %q, want 指派记录", got)
	}
	if got := app.Find("id:workbench-subtitle").Text; !strings.Contains(got, "4 条记录") {
		t.Fatalf("header subtitle = %q, want the record count", got)
	}
	app.Find("id:workbench-footer >> text:rt.liang")
	app.Find("id:workbench-footer >> text:已连接 · API + 网页")
	app.Find("id:workbench-footer >> text:上次刷新 2026-11-27 18:30")
	app.Find("text:Ctrl+K 命令")

	// 筛选胶囊上的计数。
	for id, want := range map[string]string{
		"filter-all-count":   "2",
		"filter-task-count":  "1",
		"filter-bug-count":   "1",
		"changes-only-count": "3",
	} {
		if got := app.Find("id:" + id).Text; got != want {
			t.Errorf("%s = %q, want %q", id, got, want)
		}
	}

	app.Press("id:refresh")
	if !refreshed {
		t.Fatal("refresh callback was not called")
	}
}

// 导航栏切换范围：项目行与「本轮变化」是筛选，选中有高亮；「全部指派」
// 回到未筛选的范围，标题卡随之变化。
func TestWorkbenchSidebarSwitchesScope(t *testing.T) {
	items := testItems()
	// 「移动端」是用户标识了要显示在导航栏里的项目。
	app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{Connected: true, Items: items,
		Sidebar: application.SidebarSettings{Projects: []string{"移动端"}},
		Changes: []domain.Change{{Kind: domain.ChangeNew, Item: items[0]}}}})

	title := func() string { return app.Find("id:workbench-title").Text }
	app.Press("id:nav-project-移动端")
	if got := title(); got != "移动端" {
		t.Fatalf("header title after picking a project = %q, want 移动端", got)
	}
	app.Find("label:登录后白屏")
	if app.Exists("label:修复登录页") {
		t.Fatal("another project's row remains after picking a project in the sidebar")
	}
	if !app.Find("id:nav-project-移动端").Props.Selected || app.Find("id:nav-assigned").Props.Selected {
		t.Fatal("project row is not the selected navigation item")
	}
	// 已选项目在筛选行里是一枚可取消的胶囊。
	app.Press("id:clear-project")
	if !app.Find("id:nav-assigned").Props.Selected {
		t.Fatal("clearing the project chip does not return to the default scope")
	}

	app.Press("id:nav-changes")
	if !app.Find("id:nav-changes").Props.Selected || !app.Find("id:changes-only").Props.Selected {
		t.Fatal("本轮变化 is not selected in the sidebar and the filter row")
	}
	if got := title(); got != "本轮变化" {
		t.Fatalf("header title after picking 本轮变化 = %q, want 本轮变化", got)
	}
	app.Find("label:修复登录页")
	if app.Exists("label:补充接口文档") {
		t.Fatal("unchanged row remains after picking 本轮变化")
	}

	app.Press("id:nav-assigned")
	if app.Find("id:changes-only").Props.Selected || !app.Find("id:nav-assigned").Props.Selected {
		t.Fatal("全部指派 does not clear the changes-only scope")
	}
	if got := title(); got != "指派记录" {
		t.Fatalf("header title after 全部指派 = %q, want 指派记录", got)
	}
	app.Find("label:补充接口文档")
}

// 导航栏「项目」分组只列用户标识过的项目，顺序沿用「项目概览」（首次出现）
// 的顺序而不是标识顺序；标识了但当前没有记录的项目排在最后。
func TestWorkbenchSidebarListsOnlyMarkedProjects(t *testing.T) {
	// 首次出现的顺序：云平台、开放平台、移动端。
	items := []domain.Item{
		{ID: "1", Type: domain.ItemBug, Title: "云平台 1", Project: "云平台", Status: "active"},
		{ID: "2", Type: domain.ItemBug, Title: "开放平台 1", Project: "开放平台", Status: "active"},
		{ID: "3", Type: domain.ItemTask, Title: "云平台 2", Project: "云平台", Status: "doing"},
		{ID: "4", Type: domain.ItemBug, Title: "移动端 1", Project: "移动端", Status: "active"},
	}
	// 标识顺序故意和数据顺序不同，还多一个当前没有记录的项目。
	sidebar := application.SidebarSettings{Projects: []string{"停车管理", "移动端", "云平台"}}
	app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{Connected: true, Items: items, Sidebar: sidebar}})

	rowY := func(id string) core.Points { return app.Find("id:" + id).Bounds().Origin.Y }
	if !(rowY("nav-project-云平台") < rowY("nav-project-移动端") && rowY("nav-project-移动端") < rowY("nav-project-停车管理")) {
		t.Fatal("marked projects are not listed in overview order")
	}
	if app.Exists("id:nav-project-开放平台") {
		t.Fatal("a project the user did not mark is listed")
	}
	for id, want := range map[string]string{"nav-project-云平台": "2", "nav-project-停车管理": "0"} {
		row := app.Find("id:" + id)
		if got := row.Children[len(row.Children)-1].Text; got != want {
			t.Errorf("%s count = %q, want %q", id, got, want)
		}
	}

	app.Press("id:nav-project-云平台")
	if got := app.Find("id:workbench-title").Text; got != "云平台" {
		t.Fatalf("header title after picking a marked project = %q, want 云平台", got)
	}
	if !app.Find("id:nav-project-云平台").Props.Selected {
		t.Fatal("the picked project row is not selected")
	}
}

// 「选择显示的项目」面板：列出全部项目，勾选即保存，导航栏随之增减；可以
// 搜索，也可以一键清除。
func TestSidebarProjectPickerMarksProjects(t *testing.T) {
	items := []domain.Item{
		{ID: "1", Type: domain.ItemBug, Title: "云平台 1", Project: "云平台", Status: "active"},
		{ID: "2", Type: domain.ItemBug, Title: "开放平台 1", Project: "开放平台", Status: "active"},
	}
	var data *core.Signal[WorkbenchData]
	var saved [][]string
	props := WorkbenchProps{OnSidebarProjects: func(projects []string) {
		saved = append(saved, projects)
		next := data.Get()
		next.Sidebar = application.SidebarSettings{Projects: projects}
		data.Set(next)
	}}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		data = core.NewSignalFunc(cx, WorkbenchData{Connected: true, Items: items}, nil)
		props.DataFunc = data.Get
		return Workbench(cx, props)
	}, workbenchTestOptions()...)
	app.Settle()

	app.Press("id:open-project-picker")
	app.Find("id:project-picker")
	if got := app.Find("id:project-picker-count").Text; got != "已选 0 个" {
		t.Fatalf("picker count = %q, want 已选 0 个", got)
	}
	// 面板里列的是全部项目，初始都没勾；没有可清除的东西时不出「全部清除」。
	for _, name := range []string{"云平台", "开放平台"} {
		if app.Find("id:sidebar-project-toggle-" + name).Props.Checked {
			t.Fatalf("%s is checked before the user marks it", name)
		}
	}
	if app.Exists("id:clear-sidebar-projects") {
		t.Fatal("clear action is offered with nothing marked")
	}

	app.Press("id:sidebar-project-toggle-云平台")
	app.Settle()
	if len(saved) != 1 || !slices.Equal(saved[0], []string{"云平台"}) {
		t.Fatalf("saved marks = %v, want one save with [云平台]", saved)
	}
	if !app.Find("id:sidebar-project-toggle-云平台").Props.Checked {
		t.Fatal("云平台 is not checked after marking it")
	}
	app.Find("id:nav-project-云平台")
	if app.Exists("id:nav-project-开放平台") {
		t.Fatal("an unmarked project appeared in the sidebar")
	}

	// 搜索只收窄面板里的列表，导航栏不受影响。
	app.Type("id:project-picker-query", "开放")
	app.Settle()
	if app.Exists("id:sidebar-project-云平台") || app.Exists("id:sidebar-project-toggle-云平台") {
		t.Fatal("search does not narrow the picker list")
	}
	app.Find("id:nav-project-云平台")
	app.Press("id:sidebar-project-toggle-开放平台")
	app.Settle()
	if len(saved) != 2 || !slices.Equal(saved[1], []string{"云平台", "开放平台"}) {
		t.Fatalf("saved marks = %v, want the second save with both projects", saved)
	}
	app.Find("id:nav-project-开放平台")
	if got := app.Find("id:project-picker-count").Text; got != "已选 2 个" {
		t.Fatalf("picker count = %q, want 已选 2 个", got)
	}

	// 取消勾选会把它从导航栏里拿掉。
	app.Clear("id:project-picker-query")
	app.Settle()
	app.Press("id:sidebar-project-toggle-云平台")
	app.Settle()
	if len(saved) != 3 || !slices.Equal(saved[2], []string{"开放平台"}) {
		t.Fatalf("saved marks = %v, want 云平台 removed", saved)
	}
	if app.Exists("id:nav-project-云平台") || !app.Exists("id:nav-project-开放平台") {
		t.Fatal("unmarking a project does not remove it from the sidebar")
	}

	app.Press("id:clear-sidebar-projects")
	app.Settle()
	if len(saved) != 4 || len(saved[3]) != 0 {
		t.Fatalf("saved marks = %v, want the last save to clear every project", saved)
	}
	if app.Exists("id:nav-project-开放平台") || app.Find("id:project-picker-count").Text != "已选 0 个" {
		t.Fatal("clearing does not empty the sidebar project rows")
	}

	app.Press("id:close-project-picker")
	app.WaitForGone("id:project-picker", time.Second)
}

// 按页模式下打开面板会按需拉取全部未完成指派（要列的是全部项目），已加载
// 过就不再拉。
func TestSidebarProjectPickerLoadsAllProjectsInPagedMode(t *testing.T) {
	pageItem := domain.Item{ID: "1", Type: domain.ItemTask, Title: "本页任务", Project: "本页项目", Status: "wait"}
	fullItem := domain.Item{ID: "2", Type: domain.ItemTask, Title: "全量任务", Project: "全量项目", Status: "wait"}
	var data *core.Signal[WorkbenchData]
	var loads int
	props := WorkbenchProps{
		OnLoadPage: func(_ domain.ItemType, page, size int, done func([]domain.Item, int, string)) {
			next := data.Get()
			next.Items = []domain.Item{pageItem}
			next.Page, next.PageSize = page, size
			next.PageLoading = false
			next.Total = 1
			data.Set(next)
			done([]domain.Item{pageItem}, 1, "")
		},
		OnLoadAll: func() {
			loads++
			next := data.Get()
			// 全量集覆盖全部未完成指派，包含当前页上的那条。
			next.AllItems = []domain.Item{fullItem, pageItem}
			next.AllLoaded = true
			next.AllLoading = false
			data.Set(next)
		},
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		data = core.NewSignalFunc(cx, WorkbenchData{Connected: true, Totals: map[domain.ItemType]int{domain.ItemTask: 1}, Total: 1}, nil)
		props.DataFunc = data.Get
		return Workbench(cx, props)
	}, workbenchTestOptions()...)
	app.Settle()
	if loads != 0 {
		t.Fatalf("full load calls before opening the picker = %d, want 0", loads)
	}

	app.Press("id:open-project-picker")
	app.Settle()
	if loads != 1 {
		t.Fatalf("full load calls after opening the picker = %d, want 1", loads)
	}
	app.Find("id:sidebar-project-toggle-全量项目")
	app.Find("id:sidebar-project-toggle-本页项目")
	// 口径文案说明面板已覆盖全部未完成指派，而不是只按当前页统计。
	app.Find("text:覆盖全部未完成指派（共 2 条）")

	// 关了再开：全量集已在，不再重复拉。
	app.Press("id:close-project-picker")
	app.WaitForGone("id:project-picker", time.Second)
	app.Press("id:open-project-picker")
	app.Settle()
	if loads != 1 {
		t.Fatalf("full load calls after reopening the picker = %d, want the loaded set reused", loads)
	}
}

// 按页模式下，导航栏里标识了项目就会按需拉全量：项目行的计数要覆盖全部未
// 完成指派。全量集到位前不显示计数（不把不在当前页的项目数成 0），列表
// 本身仍按服务器分页，不因为拉了全量而切换。
func TestWorkbenchSidebarProjectCountsWaitForTheFullSet(t *testing.T) {
	pageItem := domain.Item{ID: "1", Type: domain.ItemBug, Title: "本页缺陷", Project: "云平台", Status: "active"}
	var data *core.Signal[WorkbenchData]
	var loads int
	var finishLoad func()
	props := WorkbenchProps{
		OnLoadPage: func(_ domain.ItemType, page, size int, done func([]domain.Item, int, string)) {
			next := data.Get()
			next.Items = []domain.Item{pageItem}
			next.Page, next.PageSize = page, size
			next.PageLoading = false
			next.Total = 3
			data.Set(next)
			done([]domain.Item{pageItem}, 3, "")
		},
		OnLoadAll: func() {
			loads++
			next := data.Get()
			next.AllLoading = true
			data.Set(next)
			// 云平台那 1 条在当前页，移动端的 2 条在后面的页里。
			finishLoad = func() {
				next := data.Get()
				next.AllItems = []domain.Item{pageItem,
					{ID: "2", Type: domain.ItemTask, Title: "移动端 1", Project: "移动端", Status: "wait"},
					{ID: "3", Type: domain.ItemTask, Title: "移动端 2", Project: "移动端", Status: "wait"}}
				next.AllLoading = false
				next.AllLoaded = true
				data.Set(next)
			}
		},
	}
	sidebar := application.SidebarSettings{Projects: []string{"云平台", "移动端"}}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		data = core.NewSignalFunc(cx, WorkbenchData{Connected: true, Total: 3, Sidebar: sidebar}, nil)
		props.DataFunc = data.Get
		return Workbench(cx, props)
	}, workbenchTestOptions()...)
	app.Settle()

	// 行尾没有计数时，最后一个子节点就是项目名本身。
	lastText := func(id string) string {
		row := app.Find("id:" + id)
		return row.Children[len(row.Children)-1].Text
	}
	if loads != 1 {
		t.Fatalf("full load calls with marked projects = %d, want 1", loads)
	}
	for id, label := range map[string]string{"nav-project-云平台": "云平台", "nav-project-移动端": "移动端"} {
		if got := lastText(id); got != label {
			t.Errorf("%s shows %q before the full set arrives, want only the label %q", id, got, label)
		}
	}
	// 列表仍是服务器那一页：全量集里别的页的记录不会混进来。
	app.Find("label:本页缺陷")
	if app.Exists("label:移动端 1") {
		t.Fatal("a row from the full set leaked into the server page")
	}

	finishLoad()
	app.Settle()
	for id, want := range map[string]string{"nav-project-云平台": "1", "nav-project-移动端": "2"} {
		if got := lastText(id); got != want {
			t.Errorf("%s count = %q, want %q", id, got, want)
		}
	}
	if loads != 1 {
		t.Fatalf("full load calls after the set arrived = %d, want no reload", loads)
	}
	if app.Exists("label:移动端 1") {
		t.Fatal("loading the full set for the sidebar switched the list away from the server page")
	}
}

// othersFixture 造一份按页模式的数据：服务器当前页是 10 条仍在指派里的 Bug，
// 本机基线里另有 25 条早已不指派给用户的需求（旧项目丙 3 条、乙 10 条、
// 甲 12 条）。
func othersFixture() (page, local []domain.Item) {
	for index := 0; index < 10; index++ {
		id := strconv.Itoa(700 + index)
		page = append(page, domain.Item{ID: id, Type: domain.ItemBug, Title: "当前缺陷 " + id, Project: "云平台", Status: "active"})
	}
	local = append(local, page...)
	// 故意按编号升序给，验证界面会排成列表顺序（编号倒序）。
	for index := 1; index <= 25; index++ {
		project := "旧项目甲"
		switch {
		case index >= 23:
			project = "旧项目丙"
		case index >= 13:
			project = "旧项目乙"
		}
		local = append(local, domain.Item{ID: strconv.Itoa(index), Type: domain.ItemStory, Title: "旧需求 " + strconv.Itoa(index), Project: project, Status: "active"})
	}
	return page, local
}

// sidebarRowText 是导航行行尾的文字：有计数时是计数，没有时就是名称本身。
func sidebarRowText(app *nsgotest.App, id string) string {
	row := app.Find("id:" + id)
	return row.Children[len(row.Children)-1].Text
}

// 「其它」列出本机基线里已不在当前指派中的记录，走本地分页：每页条数实在、
// 能翻页、按项目成组，不夹带当前指派的记录；打开时按需拉一次全量集，用来
// 判断哪些记录还在指派里。
func TestWorkbenchOthersListsLocalRecordsWithLocalPaging(t *testing.T) {
	page, local := othersFixture()
	var data *core.Signal[WorkbenchData]
	var pageCalls, allLoads int
	props := WorkbenchProps{
		OnLoadPage: func(_ domain.ItemType, pageNumber, size int, done func([]domain.Item, int, string)) {
			pageCalls++
			next := data.Get()
			next.Items, next.Page, next.PageSize, next.Total = page, pageNumber, size, len(page)
			next.PageLoading = false
			data.Set(next)
			done(page, len(page), "")
		},
		OnLoadAll: func() {
			allLoads++
			next := data.Get()
			// 全量未完成指派就是当前页这 10 条。
			next.AllItems, next.AllLoaded = page, true
			data.Set(next)
		},
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		data = core.NewSignalFunc(cx, WorkbenchData{Connected: true, Totals: map[domain.ItemType]int{domain.ItemBug: 10}, LocalItems: local}, nil)
		props.DataFunc = data.Get
		return Workbench(cx, props)
	}, workbenchTestOptions()...)
	app.Settle()

	if pageCalls != 1 || allLoads != 0 {
		t.Fatalf("initial loads: page calls = %d, full loads = %d; want one page request and no full load", pageCalls, allLoads)
	}
	app.Find("text:第 1–10 条 / 共 10 条")
	app.Find("label:当前缺陷 700")
	// 全量集还没拉过，分不出哪些记录还在指派里：导航栏先只给名称。
	if got := sidebarRowText(app, "nav-others"); got != "其它" {
		t.Fatalf("others row shows %q before the full set arrives, want only the label", got)
	}

	app.Press("id:nav-others")
	app.Settle()
	if allLoads != 1 || pageCalls != 1 {
		t.Fatalf("after opening others: full loads = %d, page calls = %d; want one full load and no page request", allLoads, pageCalls)
	}
	if got := app.Find("id:workbench-title").Text; got != "其它" {
		t.Fatalf("title after opening others = %q, want 其它", got)
	}
	if subtitle := app.Find("id:workbench-subtitle").Text; !strings.Contains(subtitle, "25 条记录") || !strings.Contains(subtitle, "已排除当前指派的 10 条") {
		t.Fatalf("subtitle after opening others = %q", subtitle)
	}
	if !app.Find("id:nav-others").Props.Selected || app.Find("id:nav-assigned").Props.Selected {
		t.Fatal("others is not the selected scope")
	}
	if got := sidebarRowText(app, "nav-others"); got != "25" {
		t.Fatalf("others row count = %q, want 25", got)
	}
	// 每页条数实在：第一页是编号 25–16，同一项目的记录收在同一个分组头下。
	app.Find("text:第 1–10 条 / 共 25 条")
	app.Find("id:project-group-旧项目丙")
	app.Find("label:旧需求 25")
	app.Find("id:project-group-旧项目乙")
	app.Find("label:旧需求 16")
	for _, gone := range []string{"label:旧需求 15", "id:project-group-旧项目甲", "label:当前缺陷 700"} {
		if app.Exists(gone) {
			t.Fatalf("%s is on the first page of others", gone)
		}
	}
	// 类型胶囊数的是「其它」里的记录。
	for id, want := range map[string]string{"filter-all-count": "25", "filter-story-count": "25", "filter-bug-count": "0"} {
		if got := app.Find("id:" + id).Text; got != want {
			t.Errorf("%s = %q, want %q", id, got, want)
		}
	}

	// 翻页走本地，不再打服务器。
	app.Press("label:下一页")
	app.Settle()
	app.Find("text:第 11–20 条 / 共 25 条")
	app.Find("label:旧需求 15")
	app.Find("id:project-group-旧项目甲")
	app.Find("label:旧需求 6")
	if app.Exists("label:旧需求 5") {
		t.Fatal("a row from the third page leaked into the second")
	}
	app.Press("label:下一页")
	app.Settle()
	app.Find("text:第 21–25 条 / 共 25 条")
	app.Find("label:旧需求 1")
	if pageCalls != 1 {
		t.Fatalf("paging inside others requested server pages: %d page calls", pageCalls)
	}

	// 「其它」里没有 Bug：给出本范围的空状态，并能一键回到指派记录。
	app.Press("id:filter-bug")
	app.Settle()
	app.Find("text:本机快照里没有其它记录")
	app.Press("id:clear-all-filters")
	app.Settle()
	if got := app.Find("id:workbench-title").Text; got != "指派记录" {
		t.Fatalf("title after clearing = %q, want 指派记录", got)
	}
	app.Find("label:当前缺陷 700")
	app.Find("text:第 1–10 条 / 共 10 条")
	if !app.Find("id:nav-assigned").Props.Selected || app.Find("id:nav-others").Props.Selected {
		t.Fatal("clearing filters did not return to the assigned scope")
	}
	if pageCalls != 2 {
		t.Fatalf("page calls after leaving others = %d, want the server page requested again", pageCalls)
	}
}

// 全量集加载失败时「其它」分不清哪些记录还在指派里：退回列出本机全部记录，
// 用错误行说明口径并给出重试；重试成功后回到真正的「其它」。
func TestWorkbenchOthersFallsBackWhenTheFullSetFails(t *testing.T) {
	page, local := othersFixture()
	var data *core.Signal[WorkbenchData]
	var attempts int
	props := WorkbenchProps{
		OnLoadPage: func(_ domain.ItemType, pageNumber, size int, done func([]domain.Item, int, string)) {
			next := data.Get()
			next.Items, next.Page, next.PageSize, next.Total = page, pageNumber, size, len(page)
			next.PageLoading = false
			data.Set(next)
			done(page, len(page), "")
		},
		OnLoadAll: func() {
			attempts++
			next := data.Get()
			if attempts == 1 {
				next.AllError = "网络连接异常或禅道暂时不可用，请稍后重试。"
				data.Set(next)
				return
			}
			next.AllError, next.AllItems, next.AllLoaded = "", page, true
			data.Set(next)
		},
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		data = core.NewSignalFunc(cx, WorkbenchData{Connected: true, Totals: map[domain.ItemType]int{domain.ItemBug: 10}, LocalItems: local}, nil)
		props.DataFunc = data.Get
		return Workbench(cx, props)
	}, workbenchTestOptions()...)
	app.Settle()

	app.Press("id:nav-others")
	app.Settle()
	app.Find("id:full-filter-error")
	// 回退时当前指派的记录也在列表里：本机 35 条全列出来。
	app.Find("text:第 1–10 条 / 共 35 条")
	app.Find("label:当前缺陷 709")
	if subtitle := app.Find("id:workbench-subtitle").Text; !strings.Contains(subtitle, "暂时列出本机全部记录") {
		t.Fatalf("subtitle after the full set failed = %q, want the fallback spelled out", subtitle)
	}

	app.Press("id:retry-full-filter")
	app.Settle()
	if attempts != 2 {
		t.Fatalf("full load attempts after retry = %d, want 2", attempts)
	}
	if app.Exists("id:full-filter-error") || app.Exists("label:当前缺陷 709") {
		t.Fatal("the retry succeeded but the list still shows the fallback")
	}
	app.Find("text:第 1–10 条 / 共 25 条")
	app.Find("label:旧需求 25")
}

// 手动刷新成功后（PageReload 加一）按页列表重新取当前这一页，页码不变；
// 轮询带来的普通数据更新不取页、也不把页码弹回第一页，只有总数跟着变。
func TestWorkbenchManualRefreshReloadsTheCurrentPage(t *testing.T) {
	var data *core.Signal[WorkbenchData]
	var calls []string
	props := WorkbenchProps{OnLoadPage: func(_ domain.ItemType, page, size int, done func([]domain.Item, int, string)) {
		calls = append(calls, strconv.Itoa(page)+":"+strconv.Itoa(size))
		start := (page - 1) * size
		end := min(start+size, 30)
		items := make([]domain.Item, 0, end-start)
		for index := start; index < end; index++ {
			id := strconv.Itoa(index + 1)
			items = append(items, domain.Item{ID: id, Type: domain.ItemTask, Title: "按页记录 " + id, Project: "云平台", Status: "wait"})
		}
		next := data.Get()
		next.Items, next.Page, next.PageSize, next.Total = items, page, size, 30
		next.PageLoading = false
		data.Set(next)
		done(items, 30, "")
	}}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		data = core.NewSignalFunc(cx, WorkbenchData{Connected: true, Totals: map[domain.ItemType]int{domain.ItemTask: 30}}, nil)
		props.DataFunc = data.Get
		return Workbench(cx, props)
	}, workbenchTestOptions()...)
	app.Settle()
	if want := []string{"1:10"}; !slices.Equal(calls, want) {
		t.Fatalf("initial page calls = %v, want %v", calls, want)
	}
	app.Press("label:下一页")
	app.Settle()
	if want := []string{"1:10", "2:10"}; !slices.Equal(calls, want) {
		t.Fatalf("page calls after next page = %v, want %v", calls, want)
	}
	app.Find("text:第 11–20 条 / 共 30 条")

	// 轮询式更新：总数变了、上次刷新时间变了，列表不该动。
	next := data.Get()
	next.Totals = map[domain.ItemType]int{domain.ItemTask: 31}
	next.LastSuccess = time.Now()
	data.Set(next)
	app.Settle()
	if len(calls) != 2 {
		t.Fatalf("a polling update requested a server page: %v", calls)
	}
	app.Find("text:第 11–20 条 / 共 31 条")
	app.Find("label:按页记录 11")

	next = data.Get()
	next.PageReload++
	data.Set(next)
	app.Settle()
	if want := []string{"1:10", "2:10", "2:10"}; !slices.Equal(calls, want) {
		t.Fatalf("page calls after a manual refresh = %v, want the current page fetched again", calls)
	}
	app.Find("text:第 11–20 条 / 共 31 条")
	app.Find("label:按页记录 11")
}

// otherRecords 只挑出已不在当前指派（全量集）里的记录；全量集没到位时先
// 给空，加载失败时退回整份本机记录。
func TestOtherRecordsExcludeCurrentAssignments(t *testing.T) {
	assigned := []domain.Item{{ID: "7", Type: domain.ItemBug}, {ID: "8", Type: domain.ItemBug}}
	local := []domain.Item{
		{ID: "7", Type: domain.ItemBug, Title: "仍在指派"},
		{ID: "17", Type: domain.ItemStory, Title: "早已不指派"},
		{ID: "8", Type: domain.ItemBug, Title: "仍在指派"},
		{ID: "18", Type: domain.ItemStory, Title: "已关闭"},
	}
	keys := func(items []domain.Item) []string {
		out := make([]string, 0, len(items))
		for _, item := range items {
			out = append(out, item.Key())
		}
		return out
	}
	if got := otherRecords(WorkbenchData{LocalItems: local}); len(got) != 0 {
		t.Fatalf("without the full set = %v, want nothing until it arrives", keys(got))
	}
	if got := otherRecords(WorkbenchData{LocalItems: local, AllLoading: true, AllError: "x"}); len(got) != 0 {
		t.Fatalf("while retrying = %v, want nothing", keys(got))
	}
	got := otherRecords(WorkbenchData{LocalItems: local, AllLoaded: true, AllItems: assigned})
	if want := []string{"story:17", "story:18"}; !slices.Equal(keys(got), want) {
		t.Fatalf("others = %v, want %v", keys(got), want)
	}
	if got := otherRecords(WorkbenchData{LocalItems: local, AllError: "网络异常"}); len(got) != len(local) {
		t.Fatalf("after the full set failed = %v, want the whole local baseline", keys(got))
	}
	if got := otherRecords(WorkbenchData{AllLoaded: true, AllItems: assigned}); len(got) != 0 {
		t.Fatalf("without a local baseline = %v, want nothing", keys(got))
	}
	if counts := countOthers(local); counts != (othersKpis{total: 4, bugs: 2, stories: 2}) {
		t.Fatalf("others counts = %+v", counts)
	}
}

// 没有服务器分页时列表本来就是全部记录，不存在「其它」，导航栏不给这一行。
func TestWorkbenchHidesOthersWithoutServerPaging(t *testing.T) {
	app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{Connected: true, Items: []domain.Item{
		{ID: "1", Type: domain.ItemTask, Title: "任务", Project: "云平台", Status: "wait"},
	}}})
	if app.Exists("id:nav-others") {
		t.Fatal("the others row is shown without server paging")
	}
}

// 窄窗口放不下导航栏：默认收起，搜索行里给一个展开按钮；选完一行自动收起。
func TestWorkbenchSidebarCollapsesOnNarrowWindows(t *testing.T) {
	app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{Connected: true, Items: testItems()}}, nsgotest.Size(700, 800))

	if app.Exists("id:workbench-sidebar") {
		t.Fatal("sidebar stays expanded in a narrow window")
	}
	app.Find("id:toggle-sidebar")
	app.Press("id:toggle-sidebar")
	app.Find("id:workbench-sidebar")
	// 展开后内容区仍在导航栏右侧，不被挤没。
	content := app.Find("id:workbench-content").Bounds()
	if content.Origin.X < sidebarWidth || content.Size.Width < 300 {
		t.Fatalf("content frame with the sidebar expanded = %v", content)
	}

	// 选一行导航即收起导航栏。
	app.Press("id:nav-changes")
	app.WaitForGone("id:workbench-sidebar", time.Second)
	if !app.Find("id:changes-only").Props.Selected {
		t.Fatal("picking 本轮变化 in the expanded sidebar did not apply the scope")
	}

	// 拉宽到放得下导航栏后常驻，展开按钮消失。
	app.Resize(1200, 900)
	app.Find("id:workbench-sidebar")
	if app.Exists("id:toggle-sidebar") {
		t.Fatal("sidebar toggle remains in a wide window")
	}
}

// 视图切换：分栏是左列表右详情，列表是整宽列表加弹窗。
func TestWorkbenchViewToggleSwitchesSplitAndList(t *testing.T) {
	app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{Connected: true, Items: testItems()}})
	app.Find("id:workbench-split")
	if !app.Find("id:view-split").Props.Selected {
		t.Fatal("分栏 is not the active view by default")
	}

	app.Press("id:view-list")
	if app.Exists("id:workbench-split") {
		t.Fatal("split remains after switching to the list view")
	}
	if got := app.Find("id:list-panel").Bounds().Size.Width; got < 900 {
		t.Fatalf("list width in the list view = %v, want the full content width", got)
	}
	app.Press("label:修复登录页")
	if app.Find("id:item-detail").Props.Role != core.RoleDialog {
		t.Fatal("list view does not open the detail as a dialog")
	}
	// 弹窗开着时切回分栏：选中随之清掉，右栏先是空态，再选一行详情才落进去。
	app.Press("id:view-split")
	app.Find("id:workbench-split")
	app.WaitForGone("id:item-detail", time.Second)
	app.Find("id:detail-empty")
	if !app.Find("id:view-split").Props.Selected {
		t.Fatal("分栏 is not marked active after switching back")
	}
	app.Press("label:修复登录页")
	assertDetailBesideList(t, app)

	// 反过来，带着选中从分栏切到列表也不会突然弹出详情。
	app.Press("id:view-list")
	if app.Exists("id:item-detail") {
		t.Fatal("switching to the list view with a selection pops the detail dialog")
	}
	app.Press("label:修复登录页")
	if app.Find("id:item-detail").Props.Role != core.RoleDialog {
		t.Fatal("list view does not open the detail as a dialog")
	}

	// 窗口放不下分栏时没有切换入口，即使之前选了分栏也退回列表。
	app.Resize(900, 800)
	if app.Exists("id:workbench-split") || app.Exists("id:view-split") {
		t.Fatal("split view or its toggle remains in a window too narrow for the split")
	}
}

func TestWorkbenchSettingsOpensAndCloses(t *testing.T) {
	var calls int
	app := startWorkbench(t, WorkbenchProps{
		Data:       WorkbenchData{BaseURL: settingsTestBaseURL, Connected: true, PollSeconds: 60, NotificationsEnabled: true, PopupSeconds: 8},
		OnSettings: func(int, bool, int) { calls++ },
	})

	if app.Exists("id:settings-dialog") {
		t.Fatal("settings dialog is visible before it is opened")
	}
	app.Find("id:open-settings")
	app.Press("id:open-settings")
	dialog := app.Find("id:settings-dialog")
	if dialog.Props.Role != core.RoleDialog {
		t.Fatalf("settings role = %v, want dialog", dialog.Props.Role)
	}
	// 对话框外壳统一用香槟金描边（dialogChrome），白底不变。
	if dialog.Style.Background != core.RGB(surfaceWhite) || dialog.Style.BorderColor != core.RGB(champagneLine) {
		t.Fatalf("settings background/border = %x/%x, want %x/%x", dialog.Style.Background, dialog.Style.BorderColor, surfaceWhite, champagneLine)
	}
	if got := app.Find("id:poll-seconds").Text; got != "60" {
		t.Fatalf("poll seconds = %q, want 60", got)
	}
	if got := app.Find("id:zentao-base-url").Text; got != settingsTestBaseURL {
		t.Fatalf("zentao base URL = %q, want %q", got, settingsTestBaseURL)
	}
	if got := app.Find("id:popup-seconds").Text; got != "8" {
		t.Fatalf("popup seconds = %q, want 8", got)
	}
	if !app.Find("id:notifications-enabled").Props.Checked {
		t.Fatal("notifications switch is not prefilled")
	}

	app.Clear("id:poll-seconds")
	app.Type("id:poll-seconds", "99")
	app.Press("id:notifications-enabled")
	app.Press("id:cancel-settings")
	app.WaitForGone("id:settings-dialog", time.Second)
	if calls != 0 {
		t.Fatal("cancel called OnSettings")
	}

	app.Press("id:open-settings")
	if got := app.Find("id:poll-seconds").Text; got != "60" {
		t.Fatalf("poll seconds after reopening = %q, want 60", got)
	}
	if !app.Find("id:notifications-enabled").Props.Checked {
		t.Fatal("cancelled notification change survived reopening")
	}
	app.Key("escape")
	app.WaitForGone("id:settings-dialog", time.Second)
	if calls != 0 {
		t.Fatal("closing with Escape called OnSettings")
	}
}

func TestWorkbenchSettingsSavesValidValues(t *testing.T) {
	for _, seconds := range []int{30, 120, 300} {
		t.Run(strconv.Itoa(seconds), func(t *testing.T) {
			var gotSeconds int
			var gotNotifications bool
			var gotPopupSeconds int
			var calls int
			app := startWorkbench(t, WorkbenchProps{
				Data: WorkbenchData{BaseURL: settingsTestBaseURL, Connected: true, PollSeconds: 60, NotificationsEnabled: true, PopupSeconds: 8},
				OnSettings: func(pollSeconds int, notificationsEnabled bool, popupSeconds int) {
					calls++
					gotSeconds = pollSeconds
					gotNotifications = notificationsEnabled
					gotPopupSeconds = popupSeconds
				},
			})
			app.Press("id:open-settings")
			app.Clear("id:poll-seconds")
			app.Type("id:poll-seconds", strconv.Itoa(seconds))
			app.Clear("id:popup-seconds")
			app.Type("id:popup-seconds", "12")
			app.Press("id:notifications-enabled")
			app.Press("id:save-settings")
			app.WaitForGone("id:settings-dialog", time.Second)
			if calls != 1 || gotSeconds != seconds || gotNotifications || gotPopupSeconds != 12 {
				t.Fatalf("settings callback calls/values = %d/%d/%t/%d, want 1/%d/false/12", calls, gotSeconds, gotNotifications, gotPopupSeconds, seconds)
			}
		})
	}
}

func TestWorkbenchSettingsSavesBaseURLAsynchronously(t *testing.T) {
	var gotURL string
	var callbacks []func(string)
	var settingsCalls int
	var editionCalls int
	app := startWorkbench(t, WorkbenchProps{
		Data: WorkbenchData{
			BaseURL: settingsTestBaseURL, Connected: true, PollSeconds: 60,
			NotificationsEnabled: true, PopupSeconds: 8,
		},
		OnBaseURL: func(baseURL string, done func(string)) {
			gotURL = baseURL
			callbacks = append(callbacks, done)
		},
		OnEdition:  func(string, func(string)) { editionCalls++ },
		OnSettings: func(int, bool, int) { settingsCalls++ },
	})

	app.Press("id:open-settings")
	app.Clear("id:zentao-base-url")
	app.Press("id:save-settings")
	if len(callbacks) != 0 {
		t.Fatal("empty base URL called OnBaseURL")
	}
	if !app.Exists("id:settings-dialog") || !app.Find("id:zentao-base-url").Props.Invalid {
		t.Fatal("empty base URL did not keep the dialog open with an invalid input")
	}
	app.Find("id:base-url-error")
	app.Find("text:请输入有效的禅道服务地址。")

	const newBaseURL = "https://new-zentao.example/biz/"
	app.Type("id:zentao-base-url", newBaseURL)
	if app.Exists("id:base-url-error") {
		t.Fatal("base URL error remained after editing the input")
	}
	app.Press("id:edition-enterprise")
	app.Press("id:save-settings")
	if len(callbacks) != 1 || gotURL != newBaseURL {
		t.Fatalf("OnBaseURL calls/URL = %d/%q, want 1/%q", len(callbacks), gotURL, newBaseURL)
	}
	if editionCalls != 0 {
		t.Fatal("OnEdition was called before the higher-priority base URL switch")
	}
	if !app.Exists("id:settings-dialog") {
		t.Fatal("settings dialog closed before OnBaseURL completed")
	}
	if settingsCalls != 0 {
		t.Fatal("session settings were applied before the server switch completed")
	}

	app.Post(func() { callbacks[0]("服务地址验证失败") })
	app.Settle()
	if !app.Exists("id:settings-dialog") {
		t.Fatal("settings dialog closed after OnBaseURL returned an error")
	}
	if got := app.Find("id:base-url-error").Props.Role; got != core.RoleAlert {
		t.Fatalf("base URL error role = %v, want alert", got)
	}
	app.Find("text:服务地址验证失败")

	app.Press("id:save-settings")
	if len(callbacks) != 2 {
		t.Fatalf("OnBaseURL calls after retry = %d, want 2", len(callbacks))
	}
	app.Post(func() { callbacks[1]("") })
	app.Settle()
	app.WaitForGone("id:settings-dialog", time.Second)
	if settingsCalls != 0 {
		t.Fatal("server switch applied session settings from the previous server")
	}
}

func TestSettingsInitializesEditionAndShowsConfiguredVersion(t *testing.T) {
	for _, tc := range []struct {
		name       string
		edition    string
		selectedID string
		label      string
	}{
		{name: "default auto", selectedID: "edition-auto", label: "自动识别（登录时探测）"},
		{name: "standard", edition: "standard", selectedID: "edition-standard", label: "普通版"},
		{name: "enterprise", edition: "enterprise", selectedID: "edition-enterprise", label: "企业版"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{Edition: tc.edition, PollSeconds: 60}})
			app.Press("id:open-settings")
			app.Settle()
			for _, id := range []string{"edition-auto", "edition-standard", "edition-enterprise"} {
				app.Find("id:" + id)
			}
			if !app.Find("id:" + tc.selectedID).Props.Selected {
				t.Fatalf("edition tab %s is not selected", tc.selectedID)
			}
			if got := app.Find("id:configured-edition").Text; got != "禅道版本："+tc.label {
				t.Fatalf("configured edition = %q, want %q", got, "禅道版本："+tc.label)
			}
			app.Press("id:cancel-settings")
			app.Settle()
		})
	}
}

func TestWorkbenchSettingsSavesEditionAsynchronously(t *testing.T) {
	var gotEdition string
	var callbacks []func(string)
	var settingsCalls int
	app := startWorkbench(t, WorkbenchProps{
		Data: WorkbenchData{
			BaseURL: settingsTestBaseURL, Edition: "auto", Connected: true, PollSeconds: 60,
			NotificationsEnabled: true, PopupSeconds: 8,
		},
		OnEdition: func(edition string, done func(string)) {
			gotEdition = edition
			callbacks = append(callbacks, done)
		},
		OnSettings: func(int, bool, int) { settingsCalls++ },
	})

	app.Press("id:open-settings")
	app.Clear("id:poll-seconds")
	app.Type("id:poll-seconds", "99")
	app.Press("id:edition-enterprise")
	app.Press("id:save-settings")
	if len(callbacks) != 1 || gotEdition != "enterprise" {
		t.Fatalf("OnEdition calls/edition = %d/%q, want 1/enterprise", len(callbacks), gotEdition)
	}
	if !app.Exists("id:settings-dialog") {
		t.Fatal("settings dialog closed before OnEdition completed")
	}
	if settingsCalls != 0 {
		t.Fatal("session settings were applied before the edition switch completed")
	}

	app.Post(func() { callbacks[0]("禅道版本保存失败") })
	app.Settle()
	if !app.Exists("id:settings-dialog") {
		t.Fatal("settings dialog closed after OnEdition returned an error")
	}
	if got := app.Find("id:edition-error").Props.Role; got != core.RoleAlert {
		t.Fatalf("edition error role = %v, want alert", got)
	}
	app.Find("text:禅道版本保存失败")

	app.Press("id:edition-auto")
	if app.Exists("id:edition-error") {
		t.Fatal("edition error remained after changing the selection")
	}
	app.Press("id:edition-enterprise")
	app.Press("id:save-settings")
	if len(callbacks) != 2 {
		t.Fatalf("OnEdition calls after retry = %d, want 2", len(callbacks))
	}
	app.Post(func() { callbacks[1]("") })
	app.Settle()
	app.WaitForGone("id:settings-dialog", time.Second)
	if settingsCalls != 0 {
		t.Fatal("edition switch applied session settings from the previous edition")
	}
}

func TestWorkbenchSettingsRejectsInvalidPollValues(t *testing.T) {
	for _, value := range []string{"29", "301", "abc", "30.5", "", "999999999999999999999999"} {
		t.Run("poll_"+value, func(t *testing.T) {
			var calls int
			app := startWorkbench(t, WorkbenchProps{
				Data:       WorkbenchData{BaseURL: settingsTestBaseURL, Connected: true, PollSeconds: 60, NotificationsEnabled: true, PopupSeconds: 8},
				OnSettings: func(int, bool, int) { calls++ },
			})
			app.Press("id:open-settings")
			app.Clear("id:poll-seconds")
			if value != "" {
				app.Type("id:poll-seconds", value)
			}
			app.Press("id:save-settings")
			if calls != 0 {
				t.Fatal("invalid poll value called OnSettings")
			}
			if !app.Exists("id:settings-dialog") {
				t.Fatal("settings dialog closed after invalid input")
			}
			if !app.Find("id:poll-seconds").Props.Invalid {
				t.Fatal("poll input is not marked invalid")
			}
			errorBanner := app.Find("id:settings-error")
			if errorBanner.Props.Role != core.RoleAlert {
				t.Fatalf("validation error role = %v, want alert", errorBanner.Props.Role)
			}
			app.Find("text:" + pollErrorText)

			app.Clear("id:poll-seconds")
			app.Type("id:poll-seconds", "90")
			if app.Exists("id:settings-error") {
				t.Fatal("validation error remains after correcting the input")
			}
			app.Press("id:save-settings")
			app.WaitForGone("id:settings-dialog", time.Second)
			if calls != 1 {
				t.Fatalf("OnSettings calls after correction = %d, want 1", calls)
			}
		})
	}
}

func TestWorkbenchSettingsRejectsInvalidPopupValues(t *testing.T) {
	for _, value := range []string{"-1", "61", "abc", "1.5", ""} {
		t.Run("popup_"+value, func(t *testing.T) {
			var calls int
			app := startWorkbench(t, WorkbenchProps{
				Data:       WorkbenchData{BaseURL: settingsTestBaseURL, Connected: true, PollSeconds: 60, NotificationsEnabled: true, PopupSeconds: 8},
				OnSettings: func(int, bool, int) { calls++ },
			})
			app.Press("id:open-settings")
			app.Clear("id:popup-seconds")
			if value != "" {
				app.Type("id:popup-seconds", value)
			}
			app.Press("id:save-settings")
			if calls != 0 {
				t.Fatal("invalid popup duration called OnSettings")
			}
			if !app.Exists("id:settings-dialog") {
				t.Fatal("settings closed after invalid popup duration")
			}
			if !app.Find("id:popup-seconds").Props.Invalid {
				t.Fatal("popup duration input is not marked invalid")
			}
			app.Find("id:popup-settings-error")
			app.Find("text:" + popupErrorText)
		})
	}
}

func TestWorkbenchSettingsNotificationsToggle(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(strconv.FormatBool(initial), func(t *testing.T) {
			app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{
				Connected: true, PollSeconds: 45, NotificationsEnabled: initial,
			}})
			app.Press("id:open-settings")
			toggle := app.Find("id:notifications-enabled")
			if toggle.Props.Checked != initial {
				t.Fatalf("initial notifications state = %v, want %v", toggle.Props.Checked, initial)
			}
			app.Press("id:notifications-enabled")
			if got := app.Find("id:notifications-enabled").Props.Checked; got == initial {
				t.Fatal("notifications switch did not toggle")
			}
			app.Press("id:cancel-settings")
			app.WaitForGone("id:settings-dialog", time.Second)
		})
	}
}

func TestWorkbenchSettingsFitNarrowScreen(t *testing.T) {
	app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{
		Connected: true, PollSeconds: 60, NotificationsEnabled: true,
	}}, nsgotest.Size(390, 844), nsgotest.Environment(core.Environment{
		OS: core.OSWindows, Idiom: core.IdiomPhone, Locale: "zh-CN",
	}))

	// 窄窗口里导航栏默认收起，先展开再进设置。
	app.Press("id:toggle-sidebar")
	app.Press("id:open-settings")
	if got := app.Find("id:settings-dialog").Frame.Size.Width; got > 390 {
		t.Fatalf("narrow settings dialog width = %v, exceeds the window", got)
	}
	for _, id := range []string{"zentao-base-url", "poll-seconds", "popup-seconds", "notifications-enabled", "cancel-settings", "save-settings"} {
		control := app.Find("id:" + id)
		bounds := control.Bounds()
		if bounds.Origin.X+core.Points(control.Frame.Size.Width) > 390 {
			t.Errorf("%s extends beyond the narrow window", id)
		}
	}
	app.Press("id:cancel-settings")
	app.WaitForGone("id:settings-dialog", time.Second)
}

func assertPasswordNotRendered(t *testing.T, view *nsgotest.View, password string) {
	t.Helper()
	if view.Kind == nsgotest.KindText && view.Text == password {
		t.Fatal("password is rendered in a text node")
	}
	for _, child := range view.Children {
		assertPasswordNotRendered(t, child, password)
	}
}

func testItems() []domain.Item {
	return []domain.Item{
		{ID: "1", Type: domain.ItemTask, Title: "修复登录页", Project: "Web 平台", Status: "doing", UpdatedAt: time.Date(2026, 11, 27, 10, 0, 0, 0, time.Local).Format(time.RFC3339), URL: "https://zentao.example.com/task-1.html"},
		{ID: "1", Type: domain.ItemBug, Title: "登录后白屏", Project: "移动端", Status: "active", UpdatedAt: time.Date(2026, 11, 27, 11, 30, 0, 0, time.Local).Format(time.RFC3339), URL: "https://zentao.example.com/bug-1.html"},
		{ID: "3", Type: domain.ItemTask, Title: "补充接口文档", Project: "开放平台", Status: "wait", UpdatedAt: time.Date(2026, 11, 27, 12, 0, 0, 0, time.Local).Format(time.RFC3339), URL: "https://zentao.example.com/task-3.html"},
	}
}

func startWorkbench(t *testing.T, props WorkbenchProps, opts ...nsgotest.Option) *nsgotest.App {
	t.Helper()
	return nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0)}, Children: []core.Node{Workbench(cx, props)}}
	}, workbenchTestOptions(opts...)...)
}

func workbenchTestOptions(opts ...nsgotest.Option) []nsgotest.Option {
	options := []nsgotest.Option{
		nsgotest.Size(1200, 900),
		nsgotest.Environment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop, Locale: "zh-CN"}),
	}
	return append(options, opts...)
}

func TestWorkbenchPaginatesThousandItemsByProject(t *testing.T) {
	const total = 1000
	items := make([]domain.Item, total)
	projects := []string{"云平台", "移动端", "开放平台", "数据中台", "桌面端", "中台服务", "工具链", "官网", "小程序", "插件市场"}
	for index := range items {
		id := strconv.Itoa(index + 1)
		items[index] = domain.Item{
			ID:        id,
			Type:      domain.ItemTask,
			Title:     "记录 " + id,
			Project:   projects[index%len(projects)],
			Status:    "doing",
			UpdatedAt: time.Date(2026, 11, 28, 10, 0, 0, 0, time.Local).Format(time.RFC3339),
		}
	}
	app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{Connected: true, Items: items}})
	app.Find("text:1000 条记录")
	app.Find("text:第 1–10 条 / 共 1000 条")
	app.Find("id:project-group-云平台")
	if app.Exists("label:记录 11") || app.Exists("label:记录 1000") {
		t.Fatal("rows outside the first page were built")
	}
	app.Press("label:下一页")
	app.Find("text:第 11–20 条 / 共 1000 条")
	app.Find("label:记录 11")
	if app.Exists("label:记录 1") || app.Exists("label:记录 1000") {
		t.Fatal("rows outside the second page were built")
	}
}

func TestWorkbenchPaginationResetsForPageSizeAndFilters(t *testing.T) {
	items := make([]domain.Item, 25)
	for index := range items {
		id := strconv.Itoa(index + 1)
		items[index] = domain.Item{ID: id, Type: domain.ItemTask, Title: "记录 " + id, Project: "云平台", Status: "wait"}
	}
	app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{Connected: true, Items: items}})

	app.Press("label:下一页")
	app.Find("text:第 11–20 条 / 共 25 条")
	app.Press("id:page-size-20")
	app.Find("text:第 1–20 条 / 共 25 条")
	app.Press("label:下一页")
	app.Find("text:第 21–25 条 / 共 25 条")
	app.Press("id:page-size-50")
	app.Find("text:第 1–25 条 / 共 25 条")
	app.Press("id:page-size-10")
	app.Press("label:下一页")
	app.Press("id:filter-bug")
	app.Find("id:empty-state")
	app.Find("text:第 0 条 / 共 0 条")
	app.Press("id:filter-all")
	app.Find("text:第 1–10 条 / 共 25 条")
	app.Press("label:下一页")
	app.Type("id:local-query", "记录 25")
	app.Find("label:记录 25")
	app.Find("text:第 1–1 条 / 共 1 条")
}

func TestWorkbenchRequestsServerPages(t *testing.T) {
	var data *core.Signal[WorkbenchData]
	var calls []string
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		data = core.NewSignalFunc(cx, WorkbenchData{
			Connected: true,
			Totals:    map[domain.ItemType]int{domain.ItemTask: 25, domain.ItemBug: 2},
			Total:     27,
		}, nil)
		return core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0)}, Children: []core.Node{
			Workbench(cx, WorkbenchProps{
				DataFunc: data.Get,
				OnLoadPage: func(kind domain.ItemType, page, size int, done func([]domain.Item, int, string)) {
					calls = append(calls, string(kind)+":"+strconv.Itoa(page)+":"+strconv.Itoa(size))
					itemType := domain.ItemType(kind)
					if itemType == "" {
						itemType = domain.ItemTask
					}
					total := 25
					if itemType == domain.ItemBug {
						total = 2
					}
					start := (page - 1) * size
					end := min(start+size, total)
					items := make([]domain.Item, 0, end-start)
					for index := start; index < end; index++ {
						id := strconv.Itoa(index + 1)
						items = append(items, domain.Item{ID: id, Type: itemType, Title: "按页记录 " + id, Status: "wait"})
					}
					next := data.Get()
					next.Items = items
					next.Page = page
					next.PageSize = size
					next.PageLoading = false
					if kind == "" {
						next.Total = 27
					} else {
						next.Total = total
					}
					data.Set(next)
					done(items, total, "")
				},
			}),
		}}
	}, workbenchTestOptions()...)
	app.Settle()

	if len(calls) != 1 || calls[0] != ":1:10" {
		t.Fatalf("initial page calls = %v, want [:1:10]", calls)
	}
	app.Find("text:第 1–10 条 / 共 27 条")
	app.Find("label:按页记录 1")
	if app.Exists("label:按页记录 11") {
		t.Fatal("server returned a row outside the requested page")
	}
	app.Press("label:下一页")
	if len(calls) != 2 || calls[1] != ":2:10" {
		t.Fatalf("next page calls = %v, want second call :2:10", calls)
	}
	app.Find("text:第 11–20 条 / 共 27 条")
	app.Find("label:按页记录 11")
	app.Press("id:page-size-20")
	if len(calls) != 3 || calls[2] != ":1:20" {
		t.Fatalf("page-size calls = %v, want third call :1:20", calls)
	}
	app.Find("text:第 1–20 条 / 共 27 条")
	app.Press("id:filter-bug")
	if len(calls) != 4 || calls[3] != "bug:1:20" {
		t.Fatalf("filter calls = %v, want fourth call bug:1:20", calls)
	}
	app.Find("text:第 1–2 条 / 共 2 条")
	app.Find("label:按页记录 1")
}

func TestPageBounds(t *testing.T) {
	for _, tc := range []struct {
		total, page, size, pages, start, end int
	}{
		{0, 1, 10, 1, 0, 0},
		{25, 1, 10, 3, 0, 10},
		{25, 2, 10, 3, 10, 20},
		{25, 3, 10, 3, 20, 25},
		{25, 99, 10, 3, 20, 25},
		{25, 0, 10, 3, 0, 10},
		{25, 1, 20, 2, 0, 20},
	} {
		pages, start, end := pageBounds(tc.total, tc.page, tc.size)
		if pages != tc.pages || start != tc.start || end != tc.end {
			t.Errorf("pageBounds(%d, %d, %d) = (%d, %d, %d), want (%d, %d, %d)", tc.total, tc.page, tc.size, pages, start, end, tc.pages, tc.start, tc.end)
		}
	}
}

func TestProjectEntriesKeepInterleavedProjectsTogether(t *testing.T) {
	items := []domain.Item{{ID: "1", Project: "A"}, {ID: "2", Project: " B "}, {ID: "3", Project: "A"}, {ID: "4"}, {ID: "5", Project: "B"}}
	got := projectEntries(items)
	want := []listEntry{{header: true, name: "A", count: 2}, {item: items[0]}, {item: items[2]}, {header: true, name: "B", count: 2}, {item: items[1]}, {item: items[4]}, {header: true, name: "未分组", count: 1}, {item: items[3]}}
	if !slices.Equal(got, want) {
		t.Fatalf("grouped entries = %+v, want %+v", got, want)
	}
}

func TestWorkbenchKeepsLightCanvasInDarkMode(t *testing.T) {
	app := startWorkbench(t, WorkbenchProps{}, nsgotest.Environment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop, Dark: true}))
	if got := app.Find("id:workbench").Style.Background; got != core.RGB(pageCanvas) {
		t.Errorf("dark system canvas = %x", got)
	}
}

// 顶部连接状态显示本次登录固定下来的数据通道。
func TestWorkbenchShowsSyncMode(t *testing.T) {
	for mode, want := range map[string]string{
		"api": "已连接 · API 同步",
		"web": "已连接 · 网页抓取",
	} {
		app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{Connected: true, SyncMode: mode}})
		app.Find("text:" + want)
	}
	app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{Connected: true}})
	if app.Exists("text:已连接 · API 同步") || app.Exists("text:已连接 · 网页抓取") {
		t.Fatal("sync mode badge shown before probing")
	}
}

// 设置对话框只读展示当前数据通道。
func TestSettingsShowsSyncMode(t *testing.T) {
	app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{Connected: true, SyncMode: "api", PollSeconds: 60}})
	app.Press("id:open-settings")
	app.Settle()
	app.Find("text:REST API（三类指派列表均支持 API 分页）")
	app.Press("id:cancel-settings")
	app.Settle()
}

// 详情操作行提供「交给桌面智能体」，点击调用运行时并提示结果。
func TestDetailDispatchesToDesktopAgent(t *testing.T) {
	items := []domain.Item{
		{ID: "108", Type: domain.ItemTask, Title: "智能体任务", Project: "Web 平台", Status: "doing", URL: "https://zentao.example.invalid/biz/task-view-108.html"},
	}
	var dispatched domain.Item
	props := WorkbenchProps{Data: WorkbenchData{Connected: true, Items: items}}
	props.OnDispatchAgent = func(item domain.Item, done func(string)) {
		dispatched = item
		done("已把任务粘贴到 ZCode")
	}
	app := startWorkbench(t, props)

	app.Press("id:item-list >> text:智能体任务")
	app.Settle()
	app.Find("id:dispatch-agent")
	app.Press("id:dispatch-agent")
	app.Settle()
	if dispatched.ID != "108" {
		t.Fatalf("dispatched item = %+v", dispatched)
	}
	app.Find("text:已把任务粘贴到 ZCode") // toast 渲染在工作台层
}

// 设置对话框包含桌面智能体配置分组。
func TestSettingsShowAgentGroup(t *testing.T) {
	app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{Connected: true, PollSeconds: 60}})
	app.Press("id:open-settings")
	app.Settle()
	app.Find("id:agent-client")
	app.Find("id:agent-projects-dir")
	app.Find("text:待补全：项目根路径、客户端")
	app.Press("id:cancel-settings")
	app.Settle()
}

// 客户端与项目根路径齐备即可调度；exe 只在需要拉起客户端时才必填。
func TestSettingsAgentConfigStatus(t *testing.T) {
	app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{Connected: true, PollSeconds: 60,
		Agent: application.AgentSettings{Client: "qoder", ProjectsDir: "E:/1.1YPT/1Project", TimeoutMinutes: 30}}})
	app.Press("id:open-settings")
	app.Settle()
	app.Find("text:基本配置已就绪：先启动客户端，再点击「交给桌面智能体」")
	app.Press("id:cancel-settings")
	app.Settle()
}

// 自动模式下按钮显示「自动解决」，注入后由运行时发送。
func TestDetailDispatchLabelFollowsMode(t *testing.T) {
	items := []domain.Item{{ID: "7", Type: domain.ItemBug, Title: "自动模式事项", Project: "Web 平台", Status: "active", URL: "https://zentao.example.invalid/biz/bug-view-7.html"}}
	app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{Connected: true, Items: items, Agent: agentSettingsForTest("auto")}})
	app.Press("id:item-list >> text:自动模式事项")
	app.Settle()
	app.Find(`id:item-detail >> text:自动解决`)

	appManual := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{Connected: true, Items: items, Agent: agentSettingsForTest("manual")}})
	appManual.Press("id:item-list >> text:自动模式事项")
	appManual.Settle()
	appManual.Find(`id:item-detail >> text:交给桌面智能体`)
}

func agentSettingsForTest(mode string) application.AgentSettings {
	return application.AgentSettings{Client: "qoder", Mode: mode, TimeoutMinutes: 30}
}

// 设置里的开机启动开关：切换立即回调；数据状态驱动选中态。
func TestSettingsAutoStartToggle(t *testing.T) {
	var requested []bool
	app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{Connected: true, PollSeconds: 60, StartupLaunch: true}, OnAutoStart: func(on bool) { requested = append(requested, on) }})
	app.Press("id:open-settings")
	app.Settle()
	if got := app.Find("id:autostart-enabled").Props.Checked; !got {
		t.Fatal("autostart switch is not checked by default")
	}
	app.Press("id:autostart-enabled")
	app.Settle()
	if len(requested) != 1 || requested[0] != false {
		t.Fatalf("autostart requests = %v, want [false]", requested)
	}
	app.Press("id:autostart-enabled")
	app.Settle()
	if len(requested) != 2 || requested[1] != true {
		t.Fatalf("autostart requests = %v, want second true", requested)
	}
	app.Press("id:cancel-settings")
	app.Settle()
}

// 终态事项：可从「本轮变化」定位详情；「仅看变化」可见；动作栏隐藏。
func TestTerminalChangeLocatableFromChanges(t *testing.T) {
	finished := domain.Item{ID: "500", Type: domain.ItemTask, Title: "已完成的收尾任务", Project: "Web 平台", Status: "done", URL: "https://zentao.example.invalid/biz/task-view-500.html"}
	changed := []domain.Change{{Kind: domain.ChangeStatus, Item: finished, Old: "doing", New: "done"}}
	var key *core.Signal[string]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		key = core.NewSignal(cx, "")
		return Workbench(cx, WorkbenchProps{
			DataFunc: func() WorkbenchData {
				return WorkbenchData{Connected: true, Items: nil, Changes: changed, LastSuccess: time.Now()}
			},
			SelectedKey: key,
		})
	}, workbenchTestOptions()...)

	// 「仅看本轮变化」列出终态事项。
	app.Press("id:changes-only")
	app.Settle()
	app.Find("id:item-list >> text:已完成的收尾任务")

	// 通知点击 → 选中键 → 详情可见（不因离开待办而被清空）。
	app.Post(func() { key.Set("task:500") })
	app.Settle()
	app.Find("id:item-detail")
	app.Find("id:detail-title")
	// 终态且已离开基线：不给应用内操作按钮（控制器也会拒绝过期写入）。
	if app.Exists("id:item-action-close") {
		t.Fatal("terminal removed item still offers lifecycle actions")
	}
}

// 设置里的发送键切换会随保存写回。
func TestSettingsSendKeyOption(t *testing.T) {
	var saved application.AgentSettings
	app := startWorkbench(t, WorkbenchProps{
		Data:            WorkbenchData{Connected: true, PollSeconds: 60, Agent: application.AgentSettings{Client: "qoder", Mode: "auto", SendKey: "enter", TimeoutMinutes: 30}},
		OnAgentSettings: func(agent application.AgentSettings) { saved = agent },
	})
	app.Press("id:open-settings")
	app.Settle()
	app.Press("id:agent-sendkey-ctrl")
	app.Settle()
	app.Press("id:save-settings")
	app.Settle()
	if saved.SendKey != "ctrl+enter" {
		t.Fatalf("saved send key = %q, want ctrl+enter", saved.SendKey)
	}
}

// CLI 选的是 WorkBuddy 的哪个版本，下面就跟着说明怎么装、怎么登录；ZCode 没有
// 这方面的说明。选中的版本随保存写回。
func TestSettingsCLIHintsFollowTheSelectedClient(t *testing.T) {
	var saved application.CLISettings
	app := startWorkbench(t, WorkbenchProps{
		Data:          WorkbenchData{Connected: true, PollSeconds: 60},
		OnCLISettings: func(cli application.CLISettings) { saved = cli },
	})
	app.Press("id:open-settings")
	app.Settle()

	// 默认选中 ZCode，显示对应的安装说明与模型格式。
	if setup := app.Find("id:cli-setup-hint").Text; !strings.Contains(setup, "zcode.exe") || !strings.Contains(setup, "zcode-builtin.json") {
		t.Fatalf("ZCode setup = %q", setup)
	}
	if hints := app.Find("id:cli-field-hints").Text; !strings.Contains(hints, "provider/model") {
		t.Fatalf("ZCode hints = %q", hints)
	}

	app.Press("id:cli-client-workbuddy")
	app.Settle()
	if setup := app.Find("id:cli-setup-hint").Text; !strings.Contains(setup, "npm install -g @tencent-ai/codebuddy-code") || !strings.Contains(setup, "CODEBUDDY_INTERNET_ENVIRONMENT=internal") {
		t.Fatalf("China edition setup = %q", setup)
	}
	if hints := app.Find("id:cli-field-hints").Text; !strings.Contains(hints, "deepseek-v4-pro") {
		t.Fatalf("China edition hints = %q", hints)
	}

	app.Press("id:cli-client-workbuddy-ai")
	app.Settle()
	// 登录说明要带上 external：不带变量的话，国内版登录过的机器上 CLI 连的还是国内版。
	setup := app.Find("id:cli-setup-hint").Text
	if strings.Contains(setup, "internal") || !strings.Contains(setup, "CODEBUDDY_INTERNET_ENVIRONMENT=external") || !strings.Contains(setup, "/login") {
		t.Fatalf("international setup = %q", setup)
	}
	if hints := app.Find("id:cli-field-hints").Text; !strings.Contains(hints, "gpt-5.5") {
		t.Fatalf("international hints = %q", hints)
	}

	app.Press("id:save-settings")
	app.Settle()
	if saved.Client != "workbuddy-ai" {
		t.Fatalf("saved client = %q, want workbuddy-ai", saved.Client)
	}
}

// 导航栏「处理」分组里的「处理流程」带着等人数，点下去右侧内容区换成处理
// 流程页：方案确认面板与批准按钮都在页面上，没人点就不会往下走。
func TestSidebarOpensFlowsPage(t *testing.T) {
	initial := WorkbenchData{
		Connected: true, NeedsLogin: false, Account: "alice",
		Items: []domain.Item{{ID: "312130", Type: domain.ItemBug, Title: "复杂 Bug", Project: "p", Status: "active"}},
		Flows: []agentflow.Record{{
			ID: "20261206-100000", ItemKey: "bug:312130", ItemType: "bug", ItemID: "312130", Title: "复杂 Bug", Project: "p",
			Stage: agentflow.StagePlanReview, UpdatedAt: time.Now(),
			Report: agentflow.Report{Sections: map[string]string{"方案": "1. 新增 parser 2. 补测试", "验收标准": "- 测试通过"}},
		}},
	}
	var approved string
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		data := core.NewSignalFunc(cx, initial, nil)
		return Workbench(cx, WorkbenchProps{
			DataFunc: data.Get,
			Flow: FlowHandlers{
				Start:   func(domain.Item, func(string)) {},
				Approve: func(key string, _ agentflow.Plan, done func(string)) { approved = key; done("") },
			},
		})
	}, workbenchTestOptions()...)

	// 等人数在行内最后一个文本。
	nav := app.Find("id:nav-flows")
	if got := nav.Children[len(nav.Children)-1].Text; got != "1" {
		t.Fatalf("处理流程 waiting count = %q, want 1", got)
	}
	app.Press("id:nav-flows")
	app.Settle()
	app.Find("id:flows")
	// 详情面板现在是独立窗口；这里只断言列表与入口，面板本身由
	// startFlowDetail 系列用例覆盖。
	app.Find("id:flow-card-bug-312130/20261206-100000")
	if !app.Find("id:nav-flows").Props.Selected {
		t.Fatal("「处理流程」is not marked selected on its page")
	}
	if app.Exists("id:workbench-list") {
		t.Fatal("the flows page must replace the list")
	}
	// 没人点批准之前，运行时不会收到任何动作。
	if approved != "" {
		t.Fatal("the flow advanced without a click")
	}
}

// 设置页的「项目处理配置」表：按现有配置回显、能加行、保存时把表格交回去。
func TestSettingsFlowProjectsTable(t *testing.T) {
	var saved []application.FlowProjectConfig
	app := startWorkbench(t, WorkbenchProps{
		Data: WorkbenchData{
			Connected: true, PollSeconds: 60,
			Agent: application.AgentSettings{ProjectsDir: `E:/work`},
		},
		Flow: FlowHandlers{
			Projects: func() []application.FlowProjectConfig {
				return []application.FlowProjectConfig{{Name: "演示项目", Repo: "E:/code", Verify: "go test ./..."}}
			},
			SaveProjects: func(list []application.FlowProjectConfig) string {
				saved = list
				return ""
			},
		},
	})
	app.Press("id:open-settings")
	app.Settle()

	if !app.Exists("id:flow-row-flow-row-0") {
		t.Fatal("现有项目没有回显成一行")
	}
	app.Press("id:flow-add")
	app.Settle()
	if !app.Exists("id:flow-row-flow-row-1") {
		t.Fatal("点「添加项目」后没有新增一行")
	}

	// 「说明」展开多行编辑框，内容随保存交回去。
	app.Press("id:flow-brief-toggle-flow-row-0")
	app.Settle()
	if !app.Exists("id:flow-brief-flow-row-0") {
		t.Fatal("点「说明」后没有展开编辑框")
	}
	app.Type("id:flow-brief-flow-row-0", "# 演示项目说明")

	app.Press("id:save-settings")
	app.Settle()
	// 新增的那行没填项目名，保存时跳过。
	if len(saved) != 1 || saved[0].Name != "演示项目" || saved[0].Repo != "E:/code" || saved[0].Verify != "go test ./..." {
		t.Fatalf("保存的项目处理配置 = %#v", saved)
	}
	if !strings.Contains(saved[0].Brief, "演示项目说明") {
		t.Fatalf("项目说明没交回去 = %q", saved[0].Brief)
	}
}

func TestSettingsDataDirAppliesAndRestores(t *testing.T) {
	base := t.TempDir()
	t.Setenv("APPDATA", base)
	t.Setenv("LOCALAPPDATA", base)
	t.Setenv("XDG_CONFIG_HOME", base)
	t.Setenv(appdir.DataDirEnv, "")
	t.Setenv(appdir.LocalDirEnv, "")
	app := startWorkbench(t, WorkbenchProps{
		Data: WorkbenchData{BaseURL: settingsTestBaseURL, Connected: true, PollSeconds: 60,
			NotificationsEnabled: true, PopupSeconds: 8},
	})
	app.Press("id:open-settings")

	target := filepath.Join(base, "moved")
	app.Type("id:data-dir-input", target)
	app.Press("id:apply-data-dir")
	app.Find("id:data-dir-status")
	if dir, err := appdir.DataDir(); err != nil || dir != target {
		t.Fatalf("DataDir = %q, %v; want %q", dir, err, target)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("the chosen directory was not created: %v", err)
	}

	app.Clear("id:data-dir-input")
	app.Type("id:data-dir-input", "relative/dir")
	app.Press("id:apply-data-dir")
	app.Find("id:data-dir-error")

	app.Clear("id:data-dir-input")
	app.Press("id:apply-data-dir")
	want, err := appdir.DefaultDataDir()
	if err != nil {
		t.Fatalf("DefaultDataDir: %v", err)
	}
	if dir, _ := appdir.DataDir(); dir != want {
		t.Fatalf("DataDir = %q after clearing, want %q", dir, want)
	}
}
