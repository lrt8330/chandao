package ui

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
)

func TestLogsDialogShowsFiltersAndRefreshes(t *testing.T) {
	var open *core.Signal[bool]
	loads := 0
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		open = core.NewSignal(cx, false)
		return logsDialog(cx, open, func(done func([]LogEntryView, string)) {
			loads++
			done([]LogEntryView{
				{Time: "2026-11-30 14:48:20.598", Level: "INFO", Source: "应用", Message: "智能体调度开始"},
				{Time: "2026-11-30 14:48:21.000", Level: "ERROR", Source: "应用", Message: "智能体调度失败: 路径未配置"},
				{Time: "2026-11-30 14:47:00.000", Level: "WARN", Source: "应用", Message: "轮询耗时较长"},
				{Time: "2026-11-30 14:42:09", Level: "PANIC", Source: "崩溃", Message: "panic: runtime error"},
			}, "")
		}, ui.NewToaster(cx))
	}, workbenchTestOptions()...)

	app.Post(func() { open.Set(true) })
	app.Settle()
	app.Find("id:logs-dialog")
	app.Find("text:智能体调度开始")
	app.Find("text:panic: runtime error")

	app.Press("id:logs-filter-crash")
	app.Settle()
	if app.Exists("text:智能体调度开始") {
		t.Fatal("crash filter still shows application logs")
	}
	app.Find("text:panic: runtime error")

	app.Press("id:logs-filter-all")
	app.Press("id:logs-level-error")
	app.Settle()
	app.Find("text:智能体调度失败: 路径未配置")
	if app.Exists("text:智能体调度开始") || app.Exists("text:轮询耗时较长") {
		t.Fatal("level filter shows entries of other levels")
	}

	app.Press("id:logs-level-all")
	app.Type("id:logs-query", "调度")
	app.Settle()
	app.Find("text:智能体调度开始")
	app.Find("text:智能体调度失败: 路径未配置")
	if app.Exists("text:轮询耗时较长") {
		t.Fatal("keyword filter still shows unrelated entries")
	}
	app.Press("id:logs-query-clear")
	app.Settle()
	app.Find("text:轮询耗时较长")

	app.Press("id:logs-refresh")
	app.Settle()
	if loads != 2 {
		t.Fatalf("loads = %d, want 2", loads)
	}
	app.Press("id:close-logs")
	app.Settle()
	app.WaitForGone("id:logs-dialog", time.Second)
}
