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
		return cliFlowsDialog(cx, func() []CLIFlowView { return nil }, open, nil, nil, ui.NewToaster(cx))
	}, workbenchTestOptions()...)

	app.Find("text:还没有自动处理记录。在设置里启用 CLI 自动处理后，分诊结果与方案会出现在这里。")
}
