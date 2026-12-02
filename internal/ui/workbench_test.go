package ui

import (
	"slices"
	"strconv"
	"testing"
	"time"

	"chandao/zentaotray/internal/application"
	"chandao/zentaotray/internal/domain"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

const settingsTestBaseURL = "http://zentao.example/biz/"

func TestWorkbenchShowsLoginPanel(t *testing.T) {
	app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{NeedsLogin: true, Items: testItems()}})

	app.Find("text:未登录")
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
	if !app.Find("id:refresh").Props.Disabled {
		t.Fatal("refresh is enabled before login")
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
		t.Fatal("detail dialog is visible before a row is selected")
	}
	app.Press("label:修复登录页")
	detail := app.Find("id:item-detail")
	if got := detail.Frame.Size.Width; got != 760 {
		t.Fatalf("detail dialog width = %v, want 760", got)
	}
	if detail.Props.Role != core.RoleDialog {
		t.Fatalf("detail role = %v, want dialog", detail.Props.Role)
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
	if !app.Find("id:changes-only").Props.Checked {
		t.Fatal("changes-only switch is not checked")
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
	for id, want := range map[string]string{
		"kpi-tasks-value":  "1",
		"kpi-bugs-value":   "2",
		"kpi-new-value":    "2",
		"kpi-status-value": "1",
	} {
		if got := app.Find("id:" + id).Text; got != want {
			t.Errorf("%s after refresh = %q, want %q", id, got, want)
		}
	}
	app.Find("text:refreshed.account")
	app.Find("text:未连接")
	app.Find("text:上次刷新 2026-11-27 19:30")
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

func TestWorkbenchAlwaysUsesWideDetailDialog(t *testing.T) {
	app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{Connected: true, Items: testItems()}})
	app.Press("label:修复登录页")
	if got := app.Find("id:item-detail").Frame.Size.Width; got != 760 {
		t.Fatalf("wide detail width = %v, want 760", got)
	}
	if got := app.Find("id:item-detail").Props.Role; got != core.RoleDialog {
		t.Fatalf("wide detail role = %v, want dialog", got)
	}

	app.Resize(390, 844)
	if got := app.Find("id:item-detail").Frame.Size.Width; got > 390 {
		t.Fatalf("narrow detail width = %v, exceeds the window", got)
	}
	app.Find("id:detail-title")
	app.Find("id:close-item-detail")

	app.Resize(1200, 900)
	if got := app.Find("id:item-detail").Frame.Size.Width; got != 760 {
		t.Fatalf("detail width after resizing wide = %v, want 760", got)
	}
	if !app.Exists("id:close-item-detail") {
		t.Fatal("detail dialog has no close action")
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

func TestWorkbenchShowsHeaderAndKPIs(t *testing.T) {
	var refreshed bool
	app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{
		Account:     "rt.liang",
		Connected:   true,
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
	}, OnRefresh: func() { refreshed = true }})

	if got := app.Find("id:workbench").Style.Background; got != core.RGB(cloudCanvas) {
		t.Errorf("workbench background = %x, want %x", got, cloudCanvas)
	}
	if got := app.Find("id:refresh").Children[0].Style.Background; got != core.RGB(cobalt) {
		t.Errorf("refresh background = %x, want %x", got, cobalt)
	}

	app.Find("text:禅道助手")
	app.Find("text:rt.liang")
	app.Find("text:已连接")
	app.Find("text:上次刷新 2026-11-27 18:30")
	for _, label := range []string{"指派记录", "本轮动态", "指派任务", "指派 Bug", "状态变化"} {
		if !app.Exists("text:" + label) {
			t.Errorf("missing label %q", label)
		}
	}
	for id, want := range map[string]string{
		"kpi-open-value":   "2",
		"kpi-tasks-value":  "1",
		"kpi-bugs-value":   "1",
		"kpi-new-value":    "2",
		"kpi-status-value": "1",
	} {
		if got := app.Find("id:" + id).Text; got != want {
			t.Errorf("%s = %q, want %q", id, got, want)
		}
	}
	app.Find("id:refresh")
	app.Press("id:refresh")
	if !refreshed {
		t.Fatal("refresh callback was not called")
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
	if dialog.Style.Background != core.RGB(cloudSurface) || dialog.Style.BorderColor != core.RGB(champagneLine) {
		t.Fatalf("settings background/border = %x/%x, want %x/%x", dialog.Style.Background, dialog.Style.BorderColor, cloudSurface, champagneLine)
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
	app.Press("id:local-search")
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
	if got := app.Find("id:workbench").Style.Background; got != core.RGB(cloudCanvas) {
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

// 智能体任务对话框：空态提示、记录行渲染、剪贴板导入回调。
func TestAgentRunsDialog(t *testing.T) {
	var requests, writebacks, focused int
	app := startWorkbench(t, WorkbenchProps{
		Data: WorkbenchData{Connected: true, PollSeconds: 60, AgentRuns: []AgentRunView{
			{Dir: "C:/runs/task-999/x", ItemKey: "task-999", ItemType: "task", ItemID: "999",
				Suggest: "任务可标记为完成", Status: "done", Completion: "完全解决",
				Message: "已在 result.md 收到回报。", StartedAt: time.Now()},
			{ItemKey: "task-998", Status: "timeout", Message: "等待结果超时。", StartedAt: time.Now().Add(-time.Hour)},
		}},
		OnImportAgentResult: func(done func(string)) { requests++; done("") },
		OnWriteBackComment:  func(done func(string)) { writebacks++; done("") },
		OnAgentRunDetail: func(dir string, done func(detail AgentRunDetailView, errMessage string)) {
			done(AgentRunDetailView{
				Events:   []AgentRunEventView{{Time: time.Now(), Type: "injected", Message: "已把任务粘贴到 Qoder"}},
				Result:   "## 问题分析\n根因说明",
				Suggest:  "任务可标记为完成",
				ItemType: "task", ItemID: "999",
			}, "")
		},
		OnFocusAgentRunItem: func(itemKey string) { focused++ },
	})
	app.Press("id:open-agent-runs")
	app.Settle()
	app.Find("id:agent-runs")
	app.Find("text:已完成 · task-999 · 完全解决")
	app.Find("text:超时 · task-998")

	// 点行 → 加载详情 → 时间线、回报全文与建议操作。
	app.Press("text:已完成 · task-999 · 完全解决")
	app.Settle()
	app.Find("id:agent-run-detail")
	app.Find(`text:回报全文
## 问题分析
根因说明`)
	app.Find("text:建议的禅道操作：任务可标记为完成")

	// 建议操作 → 跳转事项（对话框关闭）。
	app.Press("id:focus-agent-item")
	app.Settle()
	app.WaitForGone("id:agent-runs", time.Second)
	if focused != 1 {
		t.Fatalf("focus requests = %d, want 1", focused)
	}

	// 重新打开验证写回与导入回调。
	app.Press("id:open-agent-runs")
	app.Settle()
	app.Press("id:writeback-agent-comment")
	app.Settle()
	if writebacks != 1 {
		t.Fatalf("writeback requests = %d, want 1", writebacks)
	}
	app.Find(`text:写回成功`)
	app.Press("id:import-agent-result")
	app.Settle()
	if requests != 1 {
		t.Fatalf("import requests = %d, want 1", requests)
	}
	app.Find(`text:导入成功`)
	app.Press("id:close-agent-runs")
	app.WaitForGone("id:agent-runs", time.Second)
}

func TestAgentRunsDialogEmptyState(t *testing.T) {
	app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{Connected: true, PollSeconds: 60}})
	app.Press("id:open-agent-runs")
	app.Settle()
	app.Find("id:agent-runs-empty")
	app.Press("id:close-agent-runs")
	app.WaitForGone("id:agent-runs", time.Second)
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

func TestWorkbenchMyDashboardButtonOpensWindow(t *testing.T) {
	opened := 0
	app := startWorkbench(t, WorkbenchProps{
		Data:              WorkbenchData{Connected: true, Account: "tester", PollSeconds: 60},
		OnOpenMyDashboard: func() { opened++ },
	})
	app.Press("id:open-my")
	app.Settle()
	if opened != 1 {
		t.Fatalf("open-my callbacks = %d, want 1", opened)
	}
}

// 点击工作台头的「CLI 流程」应打开对话框并展示待审方案。
func TestWorkbenchOpensCLIFlowsDialog(t *testing.T) {
	initial := WorkbenchData{
		Connected: true, NeedsLogin: false, Account: "alice",
		Items: []domain.Item{{ID: "312130", Type: domain.ItemBug, Title: "复杂 Bug", Project: "p", Status: "active"}},
		CLIFlows: []CLIFlowView{{
			ItemKey: "bug:312130", Title: "复杂 Bug", Project: "p",
			Stage: "plan_review", StageLabel: "待审方案", Complexity: "complex",
			Plan: "1. 新增 parser 2. 补测试",
		}},
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		data := core.NewSignalFunc(cx, initial, nil)
		return Workbench(cx, WorkbenchProps{
			DataFunc:         data.Get,
			OnStartCLIFlow:   func(domain.Item) {},
			OnApproveCLIFlow: func(string) {},
			OnRejectCLIFlow:  func(string) {},
		})
	}, workbenchTestOptions()...)

	app.Find("text:CLI 流程 · 1 待批")
	app.Press("id:open-cli-flows")
	app.Find("id:cli-flows")
	app.Find("text:待审方案")
	app.Find("text:方案：1. 新增 parser 2. 补测试")
	app.Find("id:approve-bug:312130")
}
