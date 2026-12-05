package ui

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"chandao/zentaotray/internal/domain"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// 标题卡右侧的动效插画（264×98）：任务 / 需求 / Bug 三张事项卡沿着一条流动
// 的光点被「指派」过来，落进右边的待办托盘；每落进来一张，托盘轻轻一沉，
// 落点荡开一圈。图层都是矢量，动效交给平台的原生动画（AnimatedValue），
// 每一帧不经过 Go；一直循环的装饰动效按 headerArtFrameRate 走。系统开了
// 「减弱动效」时不起动画，停在一张静止的画面上。
const (
	headerArtWidth, headerArtHeight = 264, 98
	// headerArtCycle 是一张卡片从出现到落进托盘的一轮；三张卡片错开
	// headerArtStagger 起步，之后每隔这么久落进来一张。
	headerArtCycle     = 4200 * time.Millisecond
	headerArtStagger   = 1400 * time.Millisecond
	headerArtFrameRate = 30

	// 事项卡的视图：54 宽 38 高，卡片身 34 高，下方 4pt 留给投影。
	headerCardWidth, headerCardHeight, headerCardBodyHeight = 54, 38, 34
	// 一轮里的三个时刻（占一轮的比例）：卡片从头像后面现身、滑到托盘口上方、
	// 碰着托盘（托盘一沉、落点荡开）、完全落进去。
	headerCardShown, headerCardArrive, headerCardTouch, headerCardLanded = 0.1, 0.44, 0.5, 0.54
)

// headerCardPath 是卡片中心走过的三次曲线（画布坐标）：从左下角那组头像
// （指派给我的人）后面出来，向右上抬一下，落到托盘口上方。流动的光点取同
// 一条曲线上的点。
var headerCardPath = [4][2]float64{{34, 62}, {72, 64}, {88, 22}, {172, 38}}

// headerCardLanding 是卡片落进托盘时中心的位置。
var headerCardLanding = [2]float64{198, 54}

var (
	// headerArtLinear 用在沿曲线滑行的分段插值上：快慢已经排进 stops。
	headerArtLinear = core.BezierEasing(core.Linear)
	// headerArtSoft 是其余动效的缓入缓出。
	headerArtSoft = core.BezierEasing(core.Curve{X1: 0.37, X2: 0.63, Y2: 1})
	// 图层启动时解析一次。
	headerArtBackdrop = core.MustParseSVG([]byte(headerArtBackdropSVG()))
	headerArtGlow     = core.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="264" height="98" viewBox="0 0 264 98"><defs><radialGradient id="glow"><stop offset="0" stop-color="#E4D0A4" stop-opacity="0.24"/><stop offset="1" stop-color="#E4D0A4" stop-opacity="0"/></radialGradient></defs><ellipse cx="204" cy="52" rx="74" ry="50" fill="url(#glow)"/></svg>`))
	// headerArtTeam 是左下角那组头像：事项从他们那里指派过来。它压在事项卡
	// 上面，卡片看着是从头像后面滑出来的。
	headerArtTeam = core.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="60" height="44" viewBox="0 0 60 44"><g stroke="#C6DCD2" stroke-opacity="0.42"><g transform="translate(15 27)"><circle r="9" fill="#1E4A43"/></g><g transform="translate(45 31)"><circle r="9" fill="#1E4A43"/></g><g transform="translate(30 12)"><circle r="9" fill="#24554E"/></g></g><g fill="#C6DCD2"><g transform="translate(15 27)"><circle cy="-2.4" r="2.4"/><path d="M-4.4 5.2c0-3.7 2-5.4 4.4-5.4s4.4 1.7 4.4 5.4z"/></g><g transform="translate(45 31)"><circle cy="-2.4" r="2.4"/><path d="M-4.4 5.2c0-3.7 2-5.4 4.4-5.4s4.4 1.7 4.4 5.4z"/></g><g transform="translate(30 12)"><circle cy="-2.4" r="2.4"/><path d="M-4.4 5.2c0-3.7 2-5.4 4.4-5.4s4.4 1.7 4.4 5.4z"/></g></g></svg>`))
	// headerArtTrayBack 是托盘的后壁和槽口；槽里靠右插着两张已经在里面的事项
	// （静态），落进来的卡片落在槽口左边，不与它们重叠。
	headerArtTrayBack  = core.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="96" height="56" viewBox="0 0 96 56"><rect x="6" y="6" width="84" height="50" rx="10" fill="#20504A" stroke="#C6DCD2" stroke-opacity="0.18"/><rect x="13" y="13" width="70" height="30" rx="7" fill="#11322E"/><rect x="54" y="19" width="20" height="22" rx="4" fill="#D9D2BC" transform="rotate(-7 64 30)"/><g transform="rotate(8 72 30)"><rect x="61" y="15" width="22" height="26" rx="4" fill="#EFE9D6"/><rect x="65" y="19" width="9" height="9" rx="3" fill="#E5F3ED" stroke="#A2C9BB"/><rect x="65" y="30.5" width="14" height="2.4" rx="1.2" fill="#173E38" opacity="0.22"/></g></svg>`))
	headerArtTrayFront = core.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="110" height="70" viewBox="0 0 110 70"><defs><linearGradient id="lip" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="#FFFDF4"/><stop offset="1" stop-color="#E9E2CC"/></linearGradient></defs><ellipse cx="55" cy="65" rx="47" ry="4.5" fill="#061A17" opacity="0.32"/><rect x="10" y="32" width="90" height="30" rx="10" fill="url(#lip)" stroke="#173E38" stroke-opacity="0.1"/><rect x="13" y="33" width="86" height="2" rx="1" fill="#FFFFFF" opacity="0.6"/><g fill="#173E38"><circle cx="30" cy="43.2" r="3.4"/><path d="M24.2 53.6c0-3.9 2.6-6.2 5.8-6.2s5.8 2.3 5.8 6.2z"/></g><rect x="42" y="40.5" width="34" height="3" rx="1.5" fill="#173E38" opacity="0.3"/><rect x="42" y="46" width="26" height="3" rx="1.5" fill="#173E38" opacity="0.2"/><rect x="42" y="51.5" width="30" height="3" rx="1.5" fill="#173E38" opacity="0.2"/><circle cx="96" cy="32" r="8.5" fill="#DCC49A" stroke="#173E38" stroke-width="2.5"/><path d="m92.2 32.3 2.6 2.6 5.2-6" fill="none" stroke="#173E38" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"/></svg>`))
	headerArtCards     = map[domain.ItemType]*core.SVG{
		domain.ItemTask:  core.MustParseSVG([]byte(headerCardSVG(domain.ItemTask))),
		domain.ItemStory: core.MustParseSVG([]byte(headerCardSVG(domain.ItemStory))),
		domain.ItemBug:   core.MustParseSVG([]byte(headerCardSVG(domain.ItemBug))),
	}
)

// headerPathPoint 是曲线上参数为 t（0 到 1）的点。
func headerPathPoint(t float64) (x, y float64) {
	rest := 1 - t
	for index, weight := range [4]float64{rest * rest * rest, 3 * rest * rest * t, 3 * rest * t * t, t * t * t} {
		x += weight * headerCardPath[index][0]
		y += weight * headerCardPath[index][1]
	}
	return x, y
}

// headerGlideStops 是「沿曲线滑过去」在一个轴上的 stops：时间上匀速地取
// 11 个点，位置按两头慢、中间快取曲线上的点，相邻两点之间由平台线性
// 插值。axis 是 0（横）或 1（纵），center 是卡片中心在这个轴上到视图左上角
// 的距离（卡片身 34 高，下方 4pt 是投影，所以纵向取 17）。
func headerGlideStops(axis int, center float64) []core.KeyframeStop {
	stops := make([]core.KeyframeStop, 0, 13)
	for step := 0; step <= 10; step++ {
		even := float64(step) / 10
		eased := even * even * (3 - 2*even)
		point := [2]float64{}
		point[0], point[1] = headerPathPoint(eased)
		stops = append(stops, core.StopAt(headerCardArrive*even, point[axis]-center))
	}
	stops = append(stops,
		core.StopAt(headerCardLanded, headerCardLanding[axis]-center),
		core.StopAt(1, headerCardLanding[axis]-center))
	return stops
}

// headerLandings 给出三次「碰着托盘」在一轮里的时刻：第 i 张卡片晚
// i×stagger 起步，落点也依次错开。第一轮只有前两张落进来（warm）；第三张
// 落进来时已经是下一轮，它在稳定之后的那一轮里的时刻要折回来（steady）。
func headerLandings() (warm, steady []float64) {
	for index := 0; index < 3; index++ {
		at := float64(index)*float64(headerArtStagger)/float64(headerArtCycle) + headerCardTouch
		if at < 1 {
			warm = append(warm, at)
		}
		steady = append(steady, math.Mod(at, 1))
	}
	slices.Sort(warm)
	slices.Sort(steady)
	return warm, steady
}

// headerLandingStops 排出一轮里的 stops：每到一个落点，按 pulse 给出的几个
// stops 动一下，其余时间停在 rest 上；收尾补到 1。pulse 里越过了 1 的 stops
// 压到 1 之前，给收尾让位。
func headerLandingStops(landings []float64, rest float64, pulse func(at float64) []core.KeyframeStop) []core.KeyframeStop {
	stops := []core.KeyframeStop{core.StopAt(0, rest)}
	last := rest
	for _, at := range landings {
		for _, stop := range pulse(at) {
			offset, _ := stop.Offset()
			stops = append(stops, core.StopAt(min(offset, 0.998), stop.Value))
			last = stop.Value
		}
	}
	return append(stops, core.StopAt(1, last))
}

// headerArtBackdropSVG 是底图：点阵越靠左越淡，融进标题那一侧；几颗星点，
// 和光点底下的那条细线。
func headerArtBackdropSVG() string {
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="264" height="98" viewBox="0 0 264 98">`)
	for y := 9; y < headerArtHeight; y += 13 {
		for x := 26; x < headerArtWidth; x += 13 {
			fade := math.Min(math.Max(float64(x-26)/70, 0), 1)
			fmt.Fprintf(&b, `<circle cx="%d" cy="%d" r="0.9" fill="#C6DCD2" opacity="%.3f"/>`, x, y, 0.17*fade)
		}
	}
	fmt.Fprintf(&b, `<path d="M%g %gC%g %g %g %g %g %g" fill="none" stroke="#C6DCD2" stroke-opacity="0.12" stroke-width="1"/>`,
		headerCardPath[0][0], headerCardPath[0][1], headerCardPath[1][0], headerCardPath[1][1],
		headerCardPath[2][0], headerCardPath[2][1], headerCardPath[3][0], headerCardPath[3][1])
	b.WriteString(`<g stroke="#DCC49A" stroke-opacity="0.5" stroke-width="1.4" stroke-linecap="round"><path d="M54 14v8M50 18h8"/><path d="M120 83v8M116 87h8"/><path d="M240 8v8M236 12h8"/></g></svg>`)
	return b.String()
}

// headerCardSVG 是一张事项卡：米白的卡片身、类型色的小方块和图形、两行
// 文字。图形沿用应用里的类型识别色，和列表里的类型胶囊对得上。
func headerCardSVG(kind domain.ItemType) string {
	tone := itemTone(kind)
	glyph := map[domain.ItemType]string{
		domain.ItemTask:  `<path d="m12 17.6 3 3 6.6-7.2" fill="none" stroke-width="2"/>`,
		domain.ItemStory: `<path d="M11.5 12.5h11M11.5 17h11M11.5 21.5h6.5" fill="none" stroke-width="2"/>`,
		domain.ItemBug:   `<g transform="translate(7.9 7.9) scale(0.78)" fill="none" stroke-width="2" stroke-linecap="round"><path d="M6 3 4 0m10 3 2-3M2 8 0 7m2 6H0m3 5-2 2m17-12 2-1m-2 6h2m-3 5 2 2"/><rect x="4" y="4" width="12" height="15" rx="6"/><path d="M4 10h12m-6 0v8"/></g>`,
	}[kind]
	return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d">`+
		`<rect x="2" y="4" width="50" height="30" rx="7" fill="#061A17" opacity="0.3"/>`+
		`<rect x="0" y="0" width="54" height="34" rx="7" fill="#FDFBF2" stroke="#173E38" stroke-opacity="0.1"/>`+
		`<rect x="7" y="7" width="20" height="20" rx="6" fill="#%06X" stroke="#%06X"/>`+
		`<g stroke="#%06X" stroke-linecap="round" stroke-linejoin="round">%s</g>`+
		`<rect x="31" y="9" width="16" height="3.4" rx="1.7" fill="#173E38" opacity="0.34"/>`+
		`<rect x="31" y="15.4" width="11" height="3" rx="1.5" fill="#173E38" opacity="0.18"/>`+
		`</svg>`,
		headerCardWidth, headerCardHeight, headerCardWidth, headerCardHeight,
		tone.fill, tone.line, tone.ink, glyph)
}

// headerArtLayer 把一张矢量图绝对定位在插画里；animated 是它的动效绑定。
func headerArtLayer(drawing *core.SVG, left, top, width, height float64, animated *core.AnimatedStyle, testID string, zIndex int) core.Node {
	return core.SVGView{SVG: drawing, TestID: testID, Style: core.Style{
		Position: core.Absolute, Left: core.Pt(core.Points(left)), Top: core.Pt(core.Points(top)),
		Width: core.Pt(core.Points(width)), Height: core.Pt(core.Points(height)), ZIndex: zIndex, Animated: animated,
	}}
}

// headerArtView 是标题卡右侧的动效插画；调用方按 headerArtWidth ×
// headerArtHeight 给它留位置。
func headerArtView(cx *core.Scope) core.Node {
	reduced := ui.ReduceMotion(cx)
	// loop 让 v 按 stops 一轮一轮地走；减弱动效时什么都不做，v 停在初值上。
	loop := func(v *core.AnimatedValue, delay, cycle time.Duration, direction core.PlaybackDirection, easing core.Easing, stops ...core.KeyframeStop) {
		if reduced {
			return
		}
		cx.StartAnimation(core.AtFrameRate(core.ValueKeyframes(v, core.KeyframeTiming{
			Duration: cycle, Delay: delay, Iterations: core.Forever, Direction: direction, Easing: easing,
		}, stops...), headerArtFrameRate), nil)
	}
	// landingLoop 让 v 在每一次「碰着托盘」时按 pulse 动一下：第一轮只有前
	// 两张卡落进来，之后每轮三次。
	landingLoop := func(v *core.AnimatedValue, rest float64, pulse func(at float64) []core.KeyframeStop) {
		if reduced {
			return
		}
		warm, steady := headerLandings()
		keyframes := func(iterations int, landings []float64) *core.Animation {
			return core.ValueKeyframes(v, core.KeyframeTiming{Duration: headerArtCycle, Iterations: iterations, Easing: headerArtSoft},
				headerLandingStops(landings, rest, pulse)...)
		}
		cx.StartAnimation(core.AtFrameRate(core.Sequence(keyframes(1, warm), keyframes(core.Forever, steady)), headerArtFrameRate), nil)
	}

	// 托盘底下的暖光：缓慢地亮一下、暗一下。
	glow := core.NewAnimatedValue(cx, 0.78)
	loop(glow, 0, 2800*time.Millisecond, core.PlayAlternate, headerArtSoft, core.StopAt(0, 0.55), core.StopAt(1, 1))
	children := []core.Node{
		headerArtLayer(headerArtGlow, 0, 0, headerArtWidth, headerArtHeight, &core.AnimatedStyle{Opacity: glow}, "header-art-glow", 0),
		headerArtLayer(headerArtBackdrop, 0, 0, headerArtWidth, headerArtHeight, nil, "header-art-backdrop", 1),
	}

	// 光点沿曲线依次亮起，指出「指派过来」的方向。
	for index := 0; index < 7; index++ {
		x, y := headerPathPoint(0.14 + 0.12*float64(index))
		fade := core.NewAnimatedValue(cx, 0.16)
		if reduced {
			fade.Set(0.5)
		} else {
			loop(fade, time.Duration(index)*90*time.Millisecond, headerArtStagger, core.PlayNormal, headerArtSoft,
				core.StopAt(0, 0.16), core.StopAt(0.28, 1), core.StopAt(0.56, 0.16), core.StopAt(1, 0.16))
		}
		children = append(children, core.View{TestID: fmt.Sprintf("header-art-dot-%d", index), Style: core.Style{
			Position: core.Absolute, Left: core.Pt(core.Points(x - 1.8)), Top: core.Pt(core.Points(y - 1.8)),
			Width: core.Pt(3.6), Height: core.Pt(3.6), CornerRadius: 1.8,
			Background: core.RGB(champagneLine), ZIndex: 1, Animated: &core.AnimatedStyle{Opacity: fade},
		}})
	}

	// 托盘每落进来一张就沉一下：后壁和前檐绑在同一个值上。
	dip := core.NewAnimatedValue(cx, 0)
	landingLoop(dip, 0, func(at float64) []core.KeyframeStop {
		return []core.KeyframeStop{core.StopAt(at, 0), core.StopAt(at+0.05, 3), core.StopAt(at+0.125, 0)}
	})
	trayMotion := &core.AnimatedStyle{TranslateY: dip}
	children = append(children, headerArtLayer(headerArtTrayBack, 158, 18, 96, 56, trayMotion, "header-art-tray-back", 2))

	// 三张事项卡：出现、沿曲线滑到托盘口上方、落进去。
	startX, startY := headerPathPoint(0)
	// 减弱动效时的静止画面：任务卡在半路，需求卡挨着托盘，Bug 卡不出现。
	resting := [3][4]float64{
		{59, 28, -4, 1},
		{123, 19, 6, 1},
		{0, 0, 0, 0},
	}
	for index, kind := range []domain.ItemType{domain.ItemTask, domain.ItemStory, domain.ItemBug} {
		x := core.NewAnimatedValue(cx, startX-headerCardWidth/2)
		y := core.NewAnimatedValue(cx, startY-headerCardBodyHeight/2)
		rotate := core.NewAnimatedValue(cx, -10)
		scale := core.NewAnimatedValue(cx, 0.92)
		fade := core.NewAnimatedValue(cx, 0)
		if reduced {
			x.Set(resting[index][0])
			y.Set(resting[index][1])
			rotate.Set(resting[index][2])
			fade.Set(resting[index][3])
			scale.Set(1)
		} else {
			delay := time.Duration(index) * headerArtStagger
			loop(x, delay, headerArtCycle, core.PlayNormal, headerArtLinear, headerGlideStops(0, headerCardWidth/2)...)
			loop(y, delay, headerArtCycle, core.PlayNormal, headerArtLinear, headerGlideStops(1, headerCardBodyHeight/2)...)
			loop(rotate, delay, headerArtCycle, core.PlayNormal, headerArtSoft,
				core.StopAt(0, -10), core.StopAt(0.22, -2), core.StopAt(headerCardArrive, 7), core.StopAt(headerCardLanded, 2), core.StopAt(1, 2))
			loop(scale, delay, headerArtCycle, core.PlayNormal, headerArtSoft,
				core.StopAt(0, 0.92), core.StopAt(0.18, 1), core.StopAt(headerCardArrive, 1), core.StopAt(headerCardLanded, 0.5), core.StopAt(1, 0.5))
			loop(fade, delay, headerArtCycle, core.PlayNormal, headerArtSoft,
				core.StopAt(0, 0), core.StopAt(headerCardShown, 1), core.StopAt(0.47, 1), core.StopAt(headerCardLanded, 0), core.StopAt(1, 0))
		}
		children = append(children, headerArtLayer(headerArtCards[kind], 0, 0, headerCardWidth, headerCardHeight,
			&core.AnimatedStyle{TranslateX: x, TranslateY: y, Rotate: rotate, Scale: scale, Opacity: fade},
			"header-art-card-"+string(kind), 3))
	}

	// 落点荡开的一圈：画在托盘前檐后面，看着是从槽里荡出来的。
	ring := core.NewAnimatedValue(cx, 0.4)
	ringFade := core.NewAnimatedValue(cx, 0)
	landingLoop(ring, 0.4, func(at float64) []core.KeyframeStop {
		return []core.KeyframeStop{core.StopAt(at, 0.4), core.StopAt(at+0.2, 1.6)}
	})
	landingLoop(ringFade, 0, func(at float64) []core.KeyframeStop {
		return []core.KeyframeStop{core.StopAt(at, 0.9), core.StopAt(at+0.2, 0)}
	})
	children = append(children, core.View{TestID: "header-art-ping", Style: core.Style{
		Position: core.Absolute, Left: core.Pt(core.Points(headerCardLanding[0] - 13)), Top: core.Pt(core.Points(headerCardLanding[1] - 13)),
		Width: core.Pt(26), Height: core.Pt(26), CornerRadius: 13, BorderWidth: 1.6, BorderColor: core.RGB(champagneLine), ZIndex: 3,
		Animated: &core.AnimatedStyle{Scale: ring, Opacity: ringFade},
	}})

	// 头像压在事项卡上面；托盘前檐压在落进来的卡片上，卡片看着是进了托盘。
	children = append(children,
		headerArtLayer(headerArtTeam, 0, 44, 60, 44, nil, "header-art-team", 4),
		headerArtLayer(headerArtTrayFront, 148, 16, 110, 70, trayMotion, "header-art-tray", 4),
	)

	return core.View{
		TestID: "header-art", PointerEvents: core.PointerEventsNone,
		AccessibilityElementsHidden: func() bool { return true },
		Style:                       core.Style{Position: core.Relative, Width: core.Pt(headerArtWidth), Height: core.Pt(headerArtHeight), FlexShrink: 0, Overflow: core.Hidden},
		Children:                    children,
	}
}
