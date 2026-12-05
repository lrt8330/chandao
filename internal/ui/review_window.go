package ui

import (
	"fmt"

	"chandao/zentaotray/internal/domain"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

const (
	reviewWindowWidth  = 1100
	reviewWindowHeight = 760
)

// ReviewCallbacks 是「待我评审」窗口用到的主工作台能力：读详情与操作页、
// 提交操作、写备注、交给桌面智能体、在浏览器打开。操作页链接（pagePath）
// 原样透传，任务指派、需求的评审这类地址才拼得对。
type ReviewCallbacks struct {
	LoadDetail     func(domain.Item, func(domain.ItemDetail, string))
	LoadImage      func(string, func([]byte, string))
	LoadActionForm func(domain.Item, string, string, func(domain.ActionForm, string))
	RunAction      func(domain.Item, string, map[string][]string, string, func(string))
	AddComment     func(domain.Item, string, []core.File, func(string))
	DispatchAgent  func(domain.Item, func(string))
	OpenURL        func(string)
}

// ReviewWindow 是「待我评审」的独立窗口：列出等我评审的需求，选中后详情里
// 直接评审。禅道操作、备注与主工作台走同一套表单与回调。
type ReviewWindow struct {
	cx        *core.Scope
	window    *desktop.Window
	loadItems func(done func([]domain.Item, string))
	callbacks ReviewCallbacks
}

func NewReviewWindow(cx *core.Scope, loadItems func(done func([]domain.Item, string)), callbacks ReviewCallbacks) *ReviewWindow {
	return &ReviewWindow{cx: cx, loadItems: loadItems, callbacks: callbacks}
}

func (w *ReviewWindow) Close() {
	if w == nil {
		return
	}
	if w.window != nil && !w.window.Closed() {
		w.window.Close()
	}
	w.window = nil
}

func (w *ReviewWindow) Open() {
	if w == nil {
		return
	}
	if w.window != nil && !w.window.Closed() {
		w.window.Show()
		w.window.Focus()
		return
	}
	w.window = desktop.OpenWindow(w.cx, desktop.WindowOptions{
		Key: "story-review", Title: "待我评审 · 禅道助手", Width: reviewWindowWidth, Height: reviewWindowHeight,
	}, func(cx *core.Scope) core.Node {
		return WindowChrome(cx, "待我评审 · 禅道助手", reviewWindowBody(cx, w.loadItems, w.callbacks))
	})
}

// reviewWindowBody 是「待我评审」窗口的内容：说明行、列表与带禅道操作的详情。
func reviewWindowBody(cx *core.Scope, loadItems func(func([]domain.Item, string)), callbacks ReviewCallbacks) core.Node {
	useWorkbenchTheme(cx)
	colors := ui.ColorsOf(cx)
	toaster := ui.NewToaster(cx)
	rows := core.NewSignal(cx, &[]domain.Item{})
	loading := core.NewSignal(cx, false)
	errMessage := core.NewSignal(cx, "")
	loaded := core.NewSignal(cx, false)
	selected := core.NewSignal[*domain.Item](cx, nil)
	// reload 在一次操作成功后自增：详情重新拉取，列表也重新读一遍。
	reload := core.NewSignal(cx, 0)
	rowsView := func() []domain.Item {
		value := rows.Get()
		if value == nil {
			return nil
		}
		return *value
	}
	selectedView := func() domain.Item {
		value := selected.Get()
		if value == nil {
			return domain.Item{}
		}
		return *value
	}
	props := WorkbenchProps{
		OnLoadItemDetail:     callbacks.LoadDetail,
		OnLoadImage:          callbacks.LoadImage,
		OnLoadItemActionForm: callbacks.LoadActionForm,
		OnRunItemAction:      callbacks.RunAction,
		OnAddItemComment:     callbacks.AddComment,
		OnOpenURL:            callbacks.OpenURL,
	}
	// 操作控制器按这份 Items 判断事项是否仍在基线里：待我评审的列表就是它的基线。
	props.DataFunc = func() WorkbenchData { return WorkbenchData{Connected: true, Items: rowsView()} }
	actions := newItemActionController(cx, props, selectedView, toaster, reload)

	var request int
	load := func() {
		request++
		current := request
		loading.Set(true)
		errMessage.Set("")
		loadItems(func(items []domain.Item, message string) {
			if cx.Disposed() || current != request {
				return
			}
			loading.Set(false)
			loaded.Set(true)
			errMessage.Set(message)
			if message != "" {
				return
			}
			rows.Set(&items)
			// 评审完的需求会从列表里消失：选中的那条不在了就收起详情。
			if value := selected.Get(); value != nil && !containsItemKey(items, value.Key()) {
				selected.Set(nil)
			}
		})
	}
	// 这个副作用只认 reload：重读列表时会读选中项（评审掉的移出后收起详情），
	// 那些读取不能变成这里的依赖，否则写选中项会把列表再读一遍。
	cx.Effect(func() {
		if reload.Get() > 0 {
			core.Untracked(cx, func() bool { load(); return true })
		}
	})
	load()

	dispatchItem := func(item domain.Item) {
		if callbacks.DispatchAgent == nil {
			return
		}
		callbacks.DispatchAgent(item, func(message string) {
			if message == "" {
				showFeedback(toaster, ui.ToastSuccess, "已交给桌面智能体", "需求已注入客户端窗口")
				return
			}
			showFeedback(toaster, ui.ToastInfo, "桌面智能体", message)
		})
	}
	return core.View{
		TestID: "review-window",
		Style:  core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0), Padding: core.All(24), Gap: 16},
		StyleFunc: func() core.Style {
			return core.Style{
				Background: colors.Background(),
				Gradients: []core.Gradient{core.LinearGradient(180,
					core.RGBA(accent, 0.05),
					core.RGBA(surfaceWhite, 0),
					core.RGBA(surfaceWhite, 0),
				)},
			}
		},
		Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 12}, Children: []core.Node{
				core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), Gap: 4}, Children: []core.Node{
					core.Text{Content: "待我评审", Role: core.RoleHeader, Style: ui.TypeHeading},
					core.Text{Content: "等我评审的需求；评审后自动移出列表", Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)},
				}},
				ui.Button{Text: "刷新", TestID: "review-refresh", Variant: ui.ButtonOutline, Icon: lucide.RefreshCw, OnPress: load},
			}},
			core.Dynamic(func(cx *core.Scope) core.Node {
				switch {
				case loading.Get():
					return core.Text{Content: "正在读取待我评审的需求…", TestID: "review-loading", Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)}
				case errMessage.Get() != "":
					return core.View{Style: core.Style{Gap: 8, AlignItems: core.AlignStart}, Children: []core.Node{
						settingsError(cx, errMessage.Get, "review-error"),
						ui.Button{Text: "重试", TestID: "review-retry", Variant: ui.ButtonOutline, OnPress: load},
					}}
				case loaded.Get() && len(rowsView()) == 0:
					return core.Text{Content: "没有等我评审的需求", TestID: "review-empty", Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)}
				}
				return core.Text{Content: fmt.Sprintf("共 %d 条", len(rowsView())), TestID: "review-count", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)}
			}),
			ui.ScrollView{Style: ui.FillRest, ContentStyle: core.Style{Gap: 8}, Children: []core.Node{
				core.Dynamic(func(cx *core.Scope) core.Node {
					items := rowsView()
					children := make([]core.Node, 0, len(items))
					for _, item := range items {
						children = append(children, reviewRow(cx, item, func() bool { return selectedView().Key() == item.Key() }, func(row domain.Item) {
							value := row
							selected.Set(&value)
						}))
					}
					return core.View{TestID: "review-list", Style: core.Style{Gap: 6}, Children: children}
				}),
			}},
			actions.confirmDialog(cx),
			actions.formDialog(cx),
			itemDetailDialog(cx, selectedView, callbacks.OpenURL, func() { selected.Set(nil) }, actions, nil, dispatchItem,
				func() string { return "交给桌面智能体" }, toaster, callbacks.LoadDetail, callbacks.LoadImage, callbacks.AddComment, reload),
			TopToasts(toaster, "review-toasts"),
		},
	}
}

// reviewRow 是待我评审列表里的一行：类型与编号、标题和项目、状态。
func reviewRow(cx *core.Scope, item domain.Item, selected func() bool, onSelect func(domain.Item)) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: "review-item-" + string(item.Type) + "-" + item.ID,
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, Padding: core.Symmetric(10, 14), CornerRadius: 10, FlexShrink: 0,
			BorderWidth: 1, Cursor: core.CursorPointer},
		StyleFunc: func() core.Style {
			style := core.Style{Background: colors.Surface(), BorderColor: colors.Border()}
			if selected() {
				style.Background = colors.Now().Selection
				style.BorderColor = colors.Accent()
			}
			return style
		},
		OnPress: func(core.PressEvent) { onSelect(item) },
		Children: []core.Node{
			typePill(cx, item.Type),
			core.Text{Content: "#" + item.ID, Style: ui.TypeCaption.Merge(core.Style{FontFamily: Mono}), StyleFunc: ui.Colored(colors.Muted)},
			core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), Gap: 2}, Children: []core.Node{
				core.Text{Content: item.Title, TestID: "review-item-title-" + item.Key(), MaxLines: 1, Style: ui.TypeBody}, core.Text{Content: item.Project, MaxLines: 1, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
			}},
			statusBadge(cx, func() string { return item.Status }),
		},
	}
}

func containsItemKey(items []domain.Item, key string) bool {
	for _, item := range items {
		if item.Key() == key {
			return true
		}
	}
	return false
}
