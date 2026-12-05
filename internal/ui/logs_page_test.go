package ui

import (
	"testing"
	"time"
)

// 「日志」页：进来读一遍，来源、级别、关键字筛选照旧；刷新不清筛选条件，
// 离开再进来才重读。
func TestLogsPageShowsFiltersAndRefreshes(t *testing.T) {
	loads := 0
	props := WorkbenchProps{Data: WorkbenchData{Connected: true}}
	props.OnLoadLogs = func(done func([]LogEntryView, string)) {
		loads++
		done([]LogEntryView{
			{Time: "2026-11-30 14:48:20.598", Level: "INFO", Source: "应用", Message: "智能体调度开始"},
			{Time: "2026-11-30 14:48:21.000", Level: "ERROR", Source: "应用", Message: "智能体调度失败: 路径未配置"},
			{Time: "2026-11-30 14:47:00.000", Level: "WARN", Source: "应用", Message: "轮询耗时较长"},
			{Time: "2026-11-30 14:42:09", Level: "PANIC", Source: "崩溃", Message: "panic: runtime error"},
		}, "")
	}
	app := startWorkbench(t, props)

	app.Press("id:nav-logs")
	app.Settle()
	app.Find("id:logs")
	if loads != 1 {
		t.Fatalf("loads after entering the page = %d, want 1", loads)
	}
	if app.Exists("id:workbench-list") || app.Exists("id:close-logs") {
		t.Fatal("the logs page must replace the list and have no close button")
	}
	app.Find("text:智能体调度开始")
	app.Find("text:panic: runtime error")
	if got := app.Find("id:logs-count").Text; got != "4 条" {
		t.Fatalf("log count = %q, want 4 条", got)
	}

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
	if got := app.Find("id:logs-count").Text; got != "1 条" {
		t.Fatalf("filtered log count = %q, want 1 条", got)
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

	// 刷新后筛选条件还在：级别仍是 ERROR。
	app.Press("id:logs-level-error")
	app.Settle()
	app.Press("id:logs-refresh")
	app.Settle()
	if loads != 2 {
		t.Fatalf("loads = %d, want 2", loads)
	}
	app.Find("text:智能体调度失败: 路径未配置")
	if app.Exists("text:智能体调度开始") {
		t.Fatal("refresh dropped the level filter")
	}

	// 离开这一页再回来：重新读，筛选条件重置。
	app.Press("id:nav-assigned")
	app.Settle()
	app.WaitForGone("id:logs", time.Second)
	app.Press("id:nav-logs")
	app.Settle()
	app.Find("id:logs")
	if loads != 3 {
		t.Fatalf("loads after re-entering = %d, want 3", loads)
	}
	app.Find("text:智能体调度开始")
}
