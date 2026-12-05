package ui

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// 标题卡右侧的动效插画：宽窗口里占住卡片右端 264×98，窄于 900 时让位给
// 标题与说明，再放宽时回来。
func TestHeaderArtShowsInWideWindowAndYieldsInNarrow(t *testing.T) {
	app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{Connected: true, Items: testItems()}})
	art := app.Find("id:header-art").Bounds()
	header := app.Find("id:workbench-header").Bounds()
	if art.Size.Width != 264 || art.Size.Height != 98 {
		t.Fatalf("header art size = %v, want 264x98", art.Size)
	}
	if art.Origin.X+art.Size.Width > header.Origin.X+header.Size.Width || art.Origin.Y < header.Origin.Y {
		t.Fatalf("header art %v sits outside the header card %v", art, header)
	}
	for _, id := range []string{"header-art-team", "header-art-tray", "header-art-tray-back", "header-art-card-task", "header-art-card-story", "header-art-card-bug"} {
		app.Find("id:" + id)
	}

	app.Resize(880, 700)
	app.Settle()
	if app.Exists("id:header-art") {
		t.Fatal("header art still shown in a window narrower than 900")
	}
	app.Find("id:workbench-title")
	app.Resize(1200, 900)
	app.Settle()
	app.Find("id:header-art")
}

// 事项卡沿着曲线从头像后面滑到托盘：卡片确实在动，三张错开起步，落进
// 托盘时托盘沉一下。
func TestHeaderArtMovesCardsIntoTray(t *testing.T) {
	app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{Connected: true, Items: testItems()}})
	card := func(id string) nsgotest.ViewStyle { return app.Animated("id:header-art-card-" + id) }
	// 起步时三张卡片都藏在头像后面。
	for _, id := range []string{"task", "story", "bug"} {
		if got := card(id); got.Opacity != 0 {
			t.Fatalf("%s card starts visible: opacity %v", id, got.Opacity)
		}
	}
	start := card("task").Transform
	app.Advance(900 * time.Millisecond)
	flying := card("task")
	if flying.Opacity < 0.99 || flying.Transform.TranslateX-start.TranslateX < 20 || flying.Transform.TranslateY >= start.TranslateY {
		t.Fatalf("task card did not leave the avatars: opacity %v, translate %v/%v (from %v/%v)",
			flying.Opacity, flying.Transform.TranslateX, flying.Transform.TranslateY, start.TranslateX, start.TranslateY)
	}
	if waiting := card("bug"); waiting.Opacity != 0 {
		t.Fatalf("bug card took off before its turn: opacity %v", waiting.Opacity)
	}
	if tray := app.Animated("id:header-art-tray"); tray.Transform.TranslateY != 0 {
		t.Fatalf("tray moved before anything landed: translate %v", tray.Transform.TranslateY)
	}

	// 第一张卡碰着托盘（一轮的 50%，2.1 秒处；2.3 秒处沉到底）：托盘往下沉，
	// 落点的圈亮着。
	app.Advance(1400 * time.Millisecond)
	if tray := app.Animated("id:header-art-tray"); tray.Transform.TranslateY < 2 {
		t.Fatalf("tray did not dip when the first card landed: translate %v", tray.Transform.TranslateY)
	}
	if ring := app.Animated("id:header-art-ping"); ring.Opacity <= 0 {
		t.Fatalf("landing ring is not visible when the card lands: opacity %v", ring.Opacity)
	}
	// 3.2 秒处：第一张卡已经完全落进去（一轮 4.2 秒，它还没开始下一轮），
	// 托盘回到原位；第二张卡正在路上。
	app.Advance(900 * time.Millisecond)
	if landed := card("task"); landed.Opacity != 0 {
		t.Fatalf("landed card is still visible: opacity %v", landed.Opacity)
	}
	if tray := app.Animated("id:header-art-tray"); tray.Transform.TranslateY != 0 {
		t.Fatalf("tray did not come back up: translate %v", tray.Transform.TranslateY)
	}
	if second := card("story"); second.Opacity < 0.99 {
		t.Fatalf("story card should be in flight 3.2s in: opacity %v", second.Opacity)
	}
}

// 系统要减弱动效时插画不起动画：停在一张静止的画面上，过一会儿也不变。
func TestHeaderArtStaysStillUnderReducedMotion(t *testing.T) {
	app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{Connected: true, Items: testItems()}},
		nsgotest.Environment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop, Locale: "zh-CN", ReduceMotion: true}))
	before := map[string]nsgotest.ViewStyle{}
	for _, id := range []string{"header-art-card-task", "header-art-card-story", "header-art-card-bug", "header-art-tray", "header-art-ping", "header-art-glow", "header-art-dot-3"} {
		before[id] = app.Animated("id:" + id)
	}
	// 静止画面：任务卡在半路、需求卡挨着托盘，Bug 卡不出现。
	if before["header-art-card-task"].Opacity != 1 || before["header-art-card-story"].Opacity != 1 || before["header-art-card-bug"].Opacity != 0 {
		t.Fatalf("still frame = task %v, story %v, bug %v", before["header-art-card-task"].Opacity, before["header-art-card-story"].Opacity, before["header-art-card-bug"].Opacity)
	}
	if before["header-art-ping"].Opacity != 0 {
		t.Fatalf("landing ring shows in the still frame: opacity %v", before["header-art-ping"].Opacity)
	}
	app.Advance(3 * time.Second)
	for id, want := range before {
		if got := app.Animated("id:" + id); got != want {
			t.Fatalf("%s moved under reduced motion: %+v → %+v", id, want.Transform, got.Transform)
		}
	}
}
