package ui

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

const (
	toastWindowWidth  = 356
	toastWindowHeight = 104
	toastWindowMargin = 28
	// toastVisibleFor 与窗口内提示的 3 秒保持一致。
	toastVisibleFor = 3 * time.Second

	toastSuccessFill = 0xE3F4EA
	toastWarningFill = 0xFBF0DF
	toastDangerFill  = 0xF9E9E6
	toastInfoFill    = 0xEAF0FF
)

type toastView struct {
	Kind   ui.ToastType
	Title  string
	Detail string
}

// ToastWindow 把「复制成功」这类反馈放在桌面最上层：窗口内的浮层虽然能盖住
// 应用自己的对话框，却会被别的程序、以及本应用自己的置顶面板（变化弹窗）
// 盖住。独立面板 + WindowLevelFloating 才盖得住。
type ToastWindow struct {
	cx     *core.Scope
	window *desktop.Window
	data   *core.Signal[toastView]
	timer  *time.Timer
	hover  bool
	closed bool
}

func NewToastWindow(cx *core.Scope) *ToastWindow {
	w := &ToastWindow{cx: cx, data: core.NewSignal(cx, toastView{})}
	cx.Cleanup(w.Close)
	return w
}

// Show 展示一条置顶提示，返回 false 表示面板开不出来（如无窗口环境），
// 调用方应退回窗口内提示。只能在 UI 线程调用。
func (w *ToastWindow) Show(kind ui.ToastType, title, detail string) bool {
	if w == nil || w.closed || w.cx == nil {
		return false
	}
	// 先写内容再开面板，避免第一次弹出时闪一帧空白卡片。
	w.data.Set(toastView{Kind: kind, Title: title, Detail: detail})
	if w.window == nil || w.window.Closed() {
		w.window = w.open()
	}
	if w.window == nil {
		return false
	}
	w.layout()
	w.window.Show()
	w.restart()
	return true
}

func (w *ToastWindow) open() *desktop.Window {
	// 流光：一条高光沿卡片横向扫过，4.2 秒一轮。用 AnimatedValue 交给平台
	// 驱动，不触发重排；系统开了「减少动态效果」时保持静止。
	shimmer := core.NewAnimatedValue(w.cx, -140)
	if !ui.ReduceMotion(w.cx) {
		w.cx.StartAnimation(core.Loop(
			core.Timing(shimmer, 440, core.TimingConfig{Duration: 4200 * time.Millisecond}), 0), nil)
	}
	return desktop.OpenPanel(w.cx, desktop.PanelOptions{
		Width: toastWindowWidth, Height: toastWindowHeight, Transparent: true, NoActivate: true,
	}, func(cx *core.Scope) core.Node {
		// 置顶：别的程序和本应用的置顶面板都在它下面。
		desktop.SetWindowLevel(cx, desktop.WindowLevelFloating)
		return core.Dynamic(func(dynCx *core.Scope) core.Node {
			return feedbackCard(dynCx, w.data.Get(), w.hide, w.hovering, shimmer)
		})
	})
}

func (w *ToastWindow) hovering(entered bool) {
	if w == nil || w.closed || w.hover == entered {
		return
	}
	w.hover = entered
	if entered {
		w.stopTimer()
		return
	}
	w.restart()
}

func (w *ToastWindow) restart() {
	w.stopTimer()
	if w.hover {
		return
	}
	w.timer = time.AfterFunc(toastVisibleFor, func() {
		w.cx.Post(func() { w.hide() })
	})
}

func (w *ToastWindow) stopTimer() {
	if w.timer != nil {
		w.timer.Stop()
		w.timer = nil
	}
}

func (w *ToastWindow) hide() {
	if w == nil || w.closed {
		return
	}
	w.stopTimer()
	w.hover = false
	if w.window != nil {
		w.window.Hide()
	}
}

func (w *ToastWindow) Close() {
	if w == nil || w.closed {
		return
	}
	w.closed = true
	w.stopTimer()
	if w.window != nil {
		w.window.Close()
		w.window = nil
	}
}

// layout 把提示放在主屏底边居中：锚点在底边，面板向上展开。
func (w *ToastWindow) layout() {
	display := primaryDisplay(w.cx.Env().Displays())
	area := display.VisibleFrame
	if area.Size.Width == 0 || area.Size.Height == 0 {
		area = core.Bounds{Size: core.Size{Width: 1200, Height: 800}}
	}
	anchor := core.Bounds{Origin: core.Point{
		X: area.Origin.X + area.Size.Width/2,
		Y: area.Origin.Y + area.Size.Height - core.Points(toastWindowMargin),
	}}
	_ = w.window.ShowAt(anchor, core.PlaceTop)
}

// feedbackWindow 是应用装配时注册的置顶提示窗口。
var feedbackWindow *ToastWindow

// SetFeedbackWindow 注册桌面级置顶提示窗口；传 nil 注销。
func SetFeedbackWindow(w *ToastWindow) { feedbackWindow = w }

func feedbackCard(cx *core.Scope, view toastView, close func(), hover func(bool), shimmer *core.AnimatedValue) core.Node {
	useWorkbenchTheme(cx)
	colors := ui.ColorsOf(cx)
	fill, ink, drawing := toastTone(view.Kind)
	titleStyle := ui.TypeTitle.Merge(core.Style{FontFamily: "Microsoft YaHei UI", FontSize: 15, LineHeight: 20, FontWeight: ui.Semibold})
	body := []core.Node{
		core.Text{Content: view.Title, MaxLines: 1, TestID: "toast-title", Style: titleStyle, StyleFunc: ui.Colored(colors.Text)},
	}
	if view.Detail != "" {
		body = append(body, core.Text{Content: view.Detail, MaxLines: 1, TestID: "toast-detail", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)})
	}
	content := core.View{
		Style: core.Style{FlexGrow: 1, Direction: core.Row, AlignItems: core.AlignCenter, Gap: 11,
			Padding: core.Edges{Left: 13, Right: 9, Top: 10, Bottom: 10}},
		Children: []core.Node{
			core.View{Style: core.Style{Width: core.Pt(28), Height: core.Pt(28), FlexShrink: 0,
				AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, CornerRadius: 14, Background: core.RGB(fill)},
				Children: []core.Node{core.Icon{SVG: drawing, Style: core.Style{FontSize: 17}, StyleFunc: ui.Colored(func() core.Color { return core.RGB(ink) })}}},
			core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), Gap: 2}, Children: body},
			ui.IconButton{Icon: lucide.X, Label: "关闭提示", Size: 22, IconSize: 12, Tint: colors.Muted, TestID: "close-toast", OnPress: close},
		},
	}
	// 卡片本体：圆角内裁切，一条斜向高光在里面扫过，形成「流光」。
	card := core.View{
		TestID: "feedback-toast", Role: core.RoleButton, Label: view.Title + " " + view.Detail,
		OnPress: func(core.PressEvent) { close() },
		Style: core.Style{FlexGrow: 1, CornerRadius: 14, Background: colors.Surface(),
			Overflow: core.Hidden, Cursor: core.CursorPointer},
		Children: []core.Node{
			core.View{PointerEvents: core.PointerEventsNone, Style: core.Style{
				Position: core.Absolute, Top: core.Pt(0), Bottom: core.Pt(0), Width: core.Pt(64),
				// 香槟金的高光带：纯白在白色卡片上几乎看不见，用金色才有「流光」。
				Gradients: []core.Gradient{core.LinearGradient(90,
					core.RGBA(0xE4CE9C, 0), core.RGBA(0xE4CE9C, 0.55), core.RGBA(0xF3E6C8, 0.35), core.RGBA(0xE4CE9C, 0))},
				Animated: &core.AnimatedStyle{TranslateX: shimmer},
			}},
			content,
		},
	}
	// 外圈：香槟金 ↔ 云白的渐变描边，1.2pt 厚，衬出「尊贵」的金属质感。
	return core.View{
		Style:        core.Style{FlexGrow: 1, Padding: core.All(10)},
		OnMouseEnter: func(core.MouseEvent) { hover(true) }, OnMouseLeave: func(core.MouseEvent) { hover(false) },
		Children: []core.Node{
			core.View{
				Style: core.Style{
					FlexGrow: 1, Padding: core.All(1), CornerRadius: 15,
					Gradients: []core.Gradient{core.LinearGradient(135,
						core.RGB(champagneLine), core.RGB(0xFFFFFF), core.RGB(0xB9CDF3), core.RGB(champagneLine))},
					Shadows: []core.BoxShadow{ui.Shadow(0, 2, 7, 0, core.RGBA(cloudInk, 0.09))},
				},
				Children: []core.Node{card},
			},
		},
	}
}

func toastTone(kind ui.ToastType) (fill, ink uint32, drawing *core.SVG) {
	switch kind {
	case ui.ToastSuccess:
		return toastSuccessFill, cloudSuccess, lucide.CircleCheck()
	case ui.ToastWarning:
		return toastWarningFill, cloudWarning, lucide.TriangleAlert()
	case ui.ToastError:
		return toastDangerFill, cloudDanger, lucide.CircleX()
	default:
		return toastInfoFill, cobaltDark, lucide.Info()
	}
}
