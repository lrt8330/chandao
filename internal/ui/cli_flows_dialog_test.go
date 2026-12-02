package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
)

// 待审方案要能在对话框里看到方案正文，并直接批准。
func TestCLIFlowsDialogShowsPlanAndApproves(t *testing.T) {
	flows := []CLIFlowView{{
		ItemKey: "bug:2339", Title: "登录白屏", Project: "智慧停车云平台",
		Stage: "plan_review", StageLabel: "待审方案", Complexity: "complex",
		Plan: "1. 改 login.go 的空值判断 2. 补单测",
	}}
	var approved, rejected string
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		open := core.NewSignal(cx, true)
		return cliFlowsDialog(cx, func() []CLIFlowView { return flows }, open,
			func(key string) { approved = key },
			func(key string) { rejected = key },
			nil,
			nil,
			ui.NewToaster(cx))
	}, workbenchTestOptions()...)

	app.Find("id:cli-flows")
	app.Find("text:待审方案")
	app.Find("text:方案：1. 改 login.go 的空值判断 2. 补单测")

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
func TestCLIFlowsDialogEmptyState(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		open := core.NewSignal(cx, true)
		return cliFlowsDialog(cx, func() []CLIFlowView { return nil }, open, nil, nil, nil, nil, ui.NewToaster(cx))
	}, workbenchTestOptions()...)

	app.Find("text:还没有自动处理记录。在设置里启用 CLI 自动处理后，分诊结果与方案会出现在这里。")
}

// 失败记录显示重试按钮，点击后重新跑这条事项。
func TestCLIFlowsDialogRetriesFailedFlow(t *testing.T) {
	flows := []CLIFlowView{{
		ItemKey: "bug:312130", Title: "复杂 Bug", Project: "p",
		Stage: "failed", StageLabel: "失败", Error: "审核失败：CLI 超时",
	}}
	var retried string
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		open := core.NewSignal(cx, true)
		return cliFlowsDialog(cx, func() []CLIFlowView { return flows }, open,
			nil, nil, func(key string) { retried = key }, nil, ui.NewToaster(cx))
	}, workbenchTestOptions()...)

	app.Find("id:retry-bug:312130")
	app.Find("text:审核失败：CLI 超时")
	app.Press("id:retry-bug:312130")
	if retried != "bug:312130" {
		t.Fatalf("retried = %q, want bug:312130", retried)
	}
}

// 点「命令与输出」展开该条记录最近一次运行的每步命令与输出。
func TestCLIFlowsDialogShowsCommandsAndOutput(t *testing.T) {
	flows := []CLIFlowView{{
		ItemKey: "bug:312130", Title: "复杂 Bug", Project: "p",
		Stage: "failed", StageLabel: "失败", Error: "审核失败：CLI 超时",
	}}
	var requested string
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		open := core.NewSignal(cx, true)
		return cliFlowsDialog(cx, func() []CLIFlowView { return flows }, open,
			nil, nil, nil,
			func(key string, done func(CLIFlowDetailView, string)) {
				requested = key
				done(CLIFlowDetailView{
					RunID: "20261202-094934", Dir: "C:/data/auto/bug-312130/20261202-094934",
					Steps: []CLIStepView{
						{Label: "分诊", Command: "zcode -p <prompt> --effort high", Output: `{"complexity":"simple"}`},
						{Label: "执行", Command: "zcode -p <prompt>", Output: "已修复并补单测", Truncated: true},
					},
				}, "")
			},
			ui.NewToaster(cx))
	}, workbenchTestOptions()...)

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
