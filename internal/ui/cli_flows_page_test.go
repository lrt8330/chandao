package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// startPage 在工作台同款的窗口里单独渲染一页正文，页面靠 FlexGrow 填满。
func startPage(t *testing.T, render func(cx *core.Scope) core.Node) *nsgotest.App {
	t.Helper()
	return nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0)}, Children: []core.Node{render(cx)}}
	}, workbenchTestOptions()...)
}

// writable 是没开只读的禅道。
var writable = func() bool { return false }

// 待审方案要能在页面上看到方案正文，并直接批准。
func TestCLIFlowsPageShowsPlanAndApproves(t *testing.T) {
	flows := []CLIFlowView{{
		ItemKey: "bug:2339", Title: "登录白屏", Project: "智慧停车云平台",
		Stage: "plan_review", StageLabel: "待审方案", Complexity: "complex",
		Plan: "1. 改 login.go 的空值判断 2. 补单测",
	}}
	var approved, rejected string
	app := startPage(t, func(cx *core.Scope) core.Node {
		return cliFlowsBody(cx, func() []CLIFlowView { return flows }, writable,
			func(key string) { approved = key },
			func(key string) { rejected = key },
			nil,
			nil)
	})

	app.Find("id:cli-flows")
	app.Find("text:待审方案")
	app.Find("text:方案：1. 改 login.go 的空值判断 2. 补单测")
	// 标题行带着条数与待批数。
	app.Find("text:自动处理的记录；共 1 条记录，1 条方案待批准")
	// 页面没有关闭按钮：离开走左侧导航。
	if app.Exists("id:close-cli-flows") {
		t.Fatal("the CLI flows page has a close button: pages are left through the sidebar")
	}

	app.Press("id:approve-bug:2339")
	if approved != "bug:2339" {
		t.Fatalf("approved = %q", approved)
	}
	app.Press("id:reject-bug:2339")
	if rejected != "bug:2339" {
		t.Fatalf("rejected = %q", rejected)
	}
}

// 没有记录时给出说明，不渲染空列表。
func TestCLIFlowsPageEmptyState(t *testing.T) {
	app := startPage(t, func(cx *core.Scope) core.Node {
		return cliFlowsBody(cx, func() []CLIFlowView { return nil }, writable, nil, nil, nil, nil)
	})

	app.Find("id:cli-flows-empty")
	app.Find("text:还没有自动处理记录。在设置里启用 CLI 自动处理后，分诊结果与方案会出现在这里。")
}

// 失败记录显示重试按钮，点击后重新跑这条事项。
func TestCLIFlowsPageRetriesFailedFlow(t *testing.T) {
	flows := []CLIFlowView{{
		ItemKey: "bug:312130", Title: "复杂 Bug", Project: "p",
		Stage: "failed", StageLabel: "失败", Error: "审核失败：CLI 超时",
	}}
	var retried string
	app := startPage(t, func(cx *core.Scope) core.Node {
		return cliFlowsBody(cx, func() []CLIFlowView { return flows }, writable, nil, nil,
			func(key string) { retried = key }, nil)
	})

	app.Find("id:retry-bug:312130")
	app.Find("text:审核失败：CLI 超时")
	app.Press("id:retry-bug:312130")
	if retried != "bug:312130" {
		t.Fatalf("retried = %q, want bug:312130", retried)
	}
}

// 禅道只读时，批准与重试都会写回禅道：不给入口，标题行说明原因；驳回只改
// 本地记录，照常可用；记录与「命令与输出」照常能看。
func TestCLIFlowsPageReadOnlyHidesWriteActions(t *testing.T) {
	flows := []CLIFlowView{
		{ItemKey: "bug:2339", Title: "登录白屏", Stage: "plan_review", StageLabel: "待审方案", Plan: "1. 改 login.go"},
		{ItemKey: "bug:312130", Title: "复杂 Bug", Stage: "failed", StageLabel: "失败"},
	}
	var clicked int
	app := startPage(t, func(cx *core.Scope) core.Node {
		return cliFlowsBody(cx, func() []CLIFlowView { return flows }, func() bool { return true },
			func(string) { clicked++ }, func(string) { clicked++ }, func(string) { clicked++ },
			func(string, func(CLIFlowDetailView, string)) {})
	})

	app.Find("text:自动处理的记录；共 2 条记录；禅道是只读模式，不批准、不重试")
	for _, id := range []string{"approve-bug:2339", "retry-bug:312130"} {
		if app.Exists("id:" + id) {
			t.Fatalf("read-only mode still offers %s", id)
		}
	}
	app.Find("id:reject-bug:2339")
	app.Find("id:detail-bug:312130")
	if clicked != 0 {
		t.Fatalf("a write action was triggered in read-only mode: %d", clicked)
	}
}

// 点「命令与输出」展开该条记录最近一次运行的每步命令与输出。
func TestCLIFlowsPageShowsCommandsAndOutput(t *testing.T) {
	flows := []CLIFlowView{{
		ItemKey: "bug:312130", Title: "复杂 Bug", Project: "p",
		Stage: "failed", StageLabel: "失败", Error: "审核失败：CLI 超时",
	}}
	var requested string
	app := startPage(t, func(cx *core.Scope) core.Node {
		return cliFlowsBody(cx, func() []CLIFlowView { return flows }, writable, nil, nil, nil,
			func(key string, done func(CLIFlowDetailView, string)) {
				requested = key
				done(CLIFlowDetailView{
					RunID: "20261202-094934", Dir: "C:/data/auto/bug-312130/20261202-094934",
					Steps: []CLIStepView{
						{Label: "分诊", Command: "zcode -p <prompt> --effort high", Output: `{"complexity":"simple"}`},
						{Label: "执行", Command: "zcode -p <prompt>", Output: "已修复并补单测", Truncated: true},
					},
				}, "")
			})
	})

	app.Press("id:detail-bug:312130")
	app.Settle()
	if requested != "bug:312130" {
		t.Fatalf("detail requested %q", requested)
	}
	app.Find("id:cli-flow-detail")
	app.Find("text:1. 分诊")
	app.Find("id:cli-step-0-command")
	app.Find("id:cli-step-0-output")
	app.Find("text:输出过长，已截断；完整内容见上方运行目录。")
}
