package ui

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// 智能体页：记录行渲染，点行看时间线与回报全文，建议操作回到指派列表定位
// 事项；写回与剪贴板导入的回调照旧。
func TestAgentRunsPage(t *testing.T) {
	var requests, writebacks, focused int
	app := startWorkbench(t, WorkbenchProps{
		Data: WorkbenchData{Connected: true, PollSeconds: 60, AgentRuns: []AgentRunView{
			{Dir: "C:/runs/task-999/x", ItemKey: "task-999", ItemType: "task", ItemID: "999",
				Suggest: "任务可标记为完成", Status: "done", Completion: "完全解决",
				Message: "已在 result.md 收到回报。", StartedAt: time.Now()},
			{ItemKey: "task-998", Status: "timeout", Message: "等待结果超时。", StartedAt: time.Now().Add(-time.Hour)},
		}},
		OnImportAgentResult: func(done func(string)) { requests++; done("") },
		OnWriteBackComment:  func(done func(string)) { writebacks++; done("") },
		OnAgentRunDetail: func(dir string, done func(detail AgentRunDetailView, errMessage string)) {
			done(AgentRunDetailView{
				Events:   []AgentRunEventView{{Time: time.Now(), Type: "injected", Message: "已把任务粘贴到 Qoder"}},
				Result:   "## 问题分析\n根因说明",
				Suggest:  "任务可标记为完成",
				ItemType: "task", ItemID: "999",
			}, "")
		},
		OnFocusAgentRunItem: func(itemKey string) { focused++ },
	})
	app.Press("id:nav-agents")
	app.Settle()
	app.Find("id:agent-runs")
	app.Find("text:最近的桌面智能体调度记录，共 2 条；点一条查看时间线与回报全文")
	app.Find("text:已收到回报（待验证） · task-999 · 完全解决")
	app.Find("text:超时 · task-998")
	// 还没选时右栏是提示，不是详情。
	app.Find("id:agent-run-detail-empty")
	if app.Exists("id:workbench-list") || app.Exists("id:close-agent-runs") {
		t.Fatal("the agent page must replace the list and have no close button")
	}
	if !app.Find("id:nav-agents").Props.Selected {
		t.Fatal("「智能体」is not marked selected on its page")
	}

	// 点行 → 加载详情 → 时间线、回报全文与建议操作。
	app.Press("text:已收到回报（待验证） · task-999 · 完全解决")
	app.Settle()
	app.Find("id:agent-run-detail")
	app.Find(`text:回报全文
## 问题分析
根因说明`)
	app.Find("text:建议的禅道操作：任务可标记为完成")

	// 建议操作 → 回到指派列表定位事项，页面收起。
	app.Press("id:focus-agent-item")
	app.Settle()
	app.WaitForGone("id:agent-runs", time.Second)
	app.Find("id:workbench-list")
	if focused != 1 {
		t.Fatalf("focus requests = %d, want 1", focused)
	}

	// 重新进入验证写回与导入回调。
	app.Press("id:nav-agents")
	app.Settle()
	app.Press("id:writeback-agent-comment")
	app.Settle()
	if writebacks != 1 {
		t.Fatalf("writeback requests = %d, want 1", writebacks)
	}
	app.Find(`text:写回成功`)
	app.Press("id:import-agent-result")
	app.Settle()
	if requests != 1 {
		t.Fatalf("import requests = %d, want 1", requests)
	}
	app.Find(`text:导入成功`)
}

func TestAgentRunsPageEmptyState(t *testing.T) {
	app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{Connected: true, PollSeconds: 60}})
	app.Press("id:nav-agents")
	app.Settle()
	app.Find("id:agent-runs-empty")
}

// 智能体页左列表、右详情：两栏并排，都落在内容区里；窗口再窄一档也一样。
func TestAgentRunsPageKeepsListAndDetailSideBySide(t *testing.T) {
	props := WorkbenchProps{Data: WorkbenchData{Connected: true, PollSeconds: 60, AgentRuns: []AgentRunView{
		{Dir: "C:/runs/task-999/x", ItemKey: "task-999", ItemType: "task", ItemID: "999",
			Suggest: "任务可标记为完成", Status: "done", Completion: "完全解决",
			Message: "已在 result.md 收到回报。", StartedAt: time.Now()},
	}}}
	for _, size := range [][2]int{{1200, 900}, {1024, 720}} {
		app := startWorkbench(t, props, nsgotest.Size(core.Points(size[0]), core.Points(size[1])))
		app.Press("id:nav-agents")
		app.Settle()
		content := app.Find("id:workbench-content").Bounds()
		list := app.Find("id:agent-run-list").Bounds()
		detail := app.Find("id:agent-run-detail-empty").Bounds()
		if gap := detail.Origin.X - (list.Origin.X + list.Size.Width); gap < 8 || gap > 16 {
			t.Fatalf("%dx%d: detail starts %v after the list ends, want the two side by side", size[0], size[1], gap)
		}
		if right := detail.Origin.X + detail.Size.Width; right > content.Origin.X+content.Size.Width+0.5 {
			t.Fatalf("%dx%d: detail pane ends at %v, past the content area (%v)", size[0], size[1], right, content.Origin.X+content.Size.Width)
		}
		if bottom := detail.Origin.Y + detail.Size.Height; bottom > content.Origin.Y+content.Size.Height+0.5 {
			t.Fatalf("%dx%d: detail pane ends at %v, below the content area (%v)", size[0], size[1], bottom, content.Origin.Y+content.Size.Height)
		}
		// 详情比列表宽：版面的大头留给时间线与回报全文。
		if detail.Size.Width <= list.Size.Width {
			t.Fatalf("%dx%d: detail width %v is not wider than the list %v", size[0], size[1], detail.Size.Width, list.Size.Width)
		}
	}
}
