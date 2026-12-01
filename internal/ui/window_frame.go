package ui

import (
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

// windowFrameThickness 是内嵌金线的厚度。
const windowFrameThickness = 2

// frameGlowTravel 是一段高光的长度。
const frameGlowTravel = 190

// FrameGlow 是窗口四周的流光动画值：四条边各一段高光，时长错开，
// 看起来像光绕着窗口游动。
type FrameGlow struct {
	width, height float64
	top, right    *core.AnimatedValue
	bottom, left  *core.AnimatedValue
}

// frameGlows 按窗口 scope 缓存：窗口 scope 活多久就复用多久，避免每次
// 重绘都新建动画值（那会让动画停在第一帧）。
var frameGlows sync.Map

// frameGlowFor 取（必要时创建并启动）当前窗口的流光动画。
func frameGlowFor(cx *core.Scope) *FrameGlow {
	if cached, ok := frameGlows.Load(cx); ok {
		return cached.(*FrameGlow)
	}
	window := cx.Env().Window()
	width := float64(max(window.Width, 320))
	height := float64(max(window.Height, 320))
	glow := &FrameGlow{
		width: width, height: height,
		top:    core.NewAnimatedValue(cx, -frameGlowTravel),
		right:  core.NewAnimatedValue(cx, -frameGlowTravel),
		bottom: core.NewAnimatedValue(cx, width),
		left:   core.NewAnimatedValue(cx, height),
	}
	frameGlows.Store(cx, glow)
	cx.Cleanup(func() { frameGlows.Delete(cx) })
	if core.Untracked(cx, cx.Env().ReduceMotion) {
		return glow
	}
	cx.StartAnimation(core.Loop(core.Timing(glow.top, width, core.TimingConfig{Duration: 4200 * time.Millisecond}), 0), nil)
	cx.StartAnimation(core.Loop(core.Timing(glow.right, height, core.TimingConfig{Duration: 5200 * time.Millisecond}), 0), nil)
	cx.StartAnimation(core.Loop(core.Timing(glow.bottom, -frameGlowTravel, core.TimingConfig{Duration: 6200 * time.Millisecond}), 0), nil)
	cx.StartAnimation(core.Loop(core.Timing(glow.left, -frameGlowTravel, core.TimingConfig{Duration: 7200 * time.Millisecond}), 0), nil)
	return glow
}

// WindowFrameGlow 沿窗口四边画一条香槟金细线，并让一段高光在边上巡游。
//
// Windows 10 那条 1px 的窗口边框是 DWM 画的，应用改不了颜色（Win11 才有
// DWMWA_BORDER_COLOR）。这里在窗口内容最外圈压一条金线，把那条深色系统
// 边框盖住，再用移动的高光做出「流光」。
func WindowFrameGlow(cx *core.Scope) core.Node {
	glow := frameGlowFor(cx)
	nodes := []core.Node{
		// 静态金线：先把那条深色系统边框盖住。
		core.View{
			PointerEvents: core.PointerEventsNone,
			Style: core.Style{Position: core.Absolute, Left: core.Pt(0), Top: core.Pt(0),
				Width: core.Pct(100), Height: core.Pct(100),
				BorderWidth: 1, BorderColor: core.RGB(champagneLine)},
		},
	}
	// 横向的两条：上边从左到右，下边从右到左。
	nodes = append(nodes,
		core.View{
			PointerEvents: core.PointerEventsNone,
			Style: core.Style{Position: core.Absolute, Left: core.Pt(0), Top: core.Pt(0),
				Width: core.Pct(100), Height: core.Pt(windowFrameThickness), Overflow: core.Hidden},
			Children: []core.Node{core.View{
				PointerEvents: core.PointerEventsNone,
				Style: core.Style{Position: core.Absolute, Top: core.Pt(0),
					Width: core.Pt(frameGlowTravel), Height: core.Pt(windowFrameThickness),
					Gradients: []core.Gradient{horizontalGlow()}},
				StyleFunc: func() core.Style { return core.Style{Animated: &core.AnimatedStyle{TranslateX: glow.top}} },
			}},
		},
		core.View{
			PointerEvents: core.PointerEventsNone,
			Style: core.Style{Position: core.Absolute, Left: core.Pt(0), Bottom: core.Pt(0),
				Width: core.Pct(100), Height: core.Pt(windowFrameThickness), Overflow: core.Hidden},
			Children: []core.Node{core.View{
				PointerEvents: core.PointerEventsNone,
				Style: core.Style{Position: core.Absolute, Top: core.Pt(0),
					Width: core.Pt(frameGlowTravel), Height: core.Pt(windowFrameThickness),
					Gradients: []core.Gradient{horizontalGlow()}},
				StyleFunc: func() core.Style { return core.Style{Animated: &core.AnimatedStyle{TranslateX: glow.bottom}} },
			}},
		},
	)
	// 纵向的两条：右边从上到下，左边从下到上。
	nodes = append(nodes,
		core.View{
			PointerEvents: core.PointerEventsNone,
			Style: core.Style{Position: core.Absolute, Right: core.Pt(0), Top: core.Pt(0),
				Height: core.Pct(100), Width: core.Pt(windowFrameThickness), Overflow: core.Hidden},
			Children: []core.Node{core.View{
				PointerEvents: core.PointerEventsNone,
				Style: core.Style{Position: core.Absolute, Left: core.Pt(0),
					Height: core.Pt(frameGlowTravel), Width: core.Pt(windowFrameThickness),
					Gradients: []core.Gradient{verticalGlow()}},
				StyleFunc: func() core.Style { return core.Style{Animated: &core.AnimatedStyle{TranslateY: glow.right}} },
			}},
		},
		core.View{
			PointerEvents: core.PointerEventsNone,
			Style: core.Style{Position: core.Absolute, Left: core.Pt(0), Top: core.Pt(0),
				Height: core.Pct(100), Width: core.Pt(windowFrameThickness), Overflow: core.Hidden},
			Children: []core.Node{core.View{
				PointerEvents: core.PointerEventsNone,
				Style: core.Style{Position: core.Absolute, Left: core.Pt(0),
					Height: core.Pt(frameGlowTravel), Width: core.Pt(windowFrameThickness),
					Gradients: []core.Gradient{verticalGlow()}},
				StyleFunc: func() core.Style { return core.Style{Animated: &core.AnimatedStyle{TranslateY: glow.left}} },
			}},
		},
	)
	return core.View{
		TestID:        "window-frame-glow",
		PointerEvents: core.PointerEventsNone,
		Style: core.Style{Position: core.Absolute, Left: core.Pt(0), Top: core.Pt(0),
			Width: core.Pct(100), Height: core.Pct(100)},
		Children: nodes,
	}
}

// horizontalGlow 是横向高光：两端透明、中间香槟金。
func horizontalGlow() core.Gradient {
	return core.LinearGradient(90, core.RGBA(champagneLine, 0), core.RGBA(0xF6E7C4, 0.95), core.RGBA(champagneLine, 0))
}

// verticalGlow 是纵向高光。
func verticalGlow() core.Gradient {
	return core.LinearGradient(180, core.RGBA(champagneLine, 0), core.RGBA(0xF6E7C4, 0.95), core.RGBA(champagneLine, 0))
}
