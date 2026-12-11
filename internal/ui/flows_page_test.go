package ui

import (
	"strings"
	"testing"
	"time"

	"chandao/zentaotray/internal/domain"
	"chandao/zentaotray/internal/infrastructure/agentflow"
	"chandao/zentaotray/internal/infrastructure/gitrepo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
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

// flowRecord 是一条测试用的处理流程记录。
func flowRecord(stage agentflow.Stage, mutate func(*agentflow.Record)) agentflow.Record {
	record := agentflow.Record{
		ID: "20261206-100000", ItemKey: "bug:312130", ItemType: "bug", ItemID: "312130",
		Title: "登录后白屏", Project: "智慧停车云平台", Repo: `D:\code\demo`, Branch: "main", BaseCommit: "abc1234567",
		Stage: stage, CreatedAt: time.Now(), UpdatedAt: time.Now(),
		Report: agentflow.Report{Sections: map[string]string{
			"问题": "期望进首页，实际白屏。", "现状": "根因（确定）：src/login.go:8 没判空。",
			"影响面": "- 登录接口的全部调用方", "验证思路": "加一个空值的测试。",
			"方案": "1. 在 src/login.go:8 判空 2. 补单测", "验收标准": "- go test ./... 通过",
			"假设": "- 空值只来自旧版本客户端", "需要你确认": "- 要不要兼容旧接口？", "范围外": "- 无",
		}},
		Evidence: []agentflow.Evidence{{Ref: "src/login.go:8", OK: true}},
	}
	if mutate != nil {
		mutate(&record)
	}
	return record
}

// startFlows 用给定的记录和回调渲染「处理流程」页。
func startFlows(t *testing.T, readOnly bool, handlers FlowHandlers, records ...agentflow.Record) *nsgotest.App {
	t.Helper()
	data := WorkbenchData{Connected: true, ReadOnly: readOnly, Flows: records}
	props := WorkbenchProps{Data: data, DataFunc: func() WorkbenchData { return data }, Flow: handlers}
	return startPage(t, func(cx *core.Scope) core.Node { return flowsBody(cx, props, nil) })
}

// startFlowDetail 单独渲染一条流程的详情面板。详情现在是独立窗口，面板测试
// 不需要经过列表点击，直接把 flowPanelFor 的结果挂进同款窗口即可。
func startFlowDetail(t *testing.T, readOnly bool, handlers FlowHandlers, record agentflow.Record) *nsgotest.App {
	t.Helper()
	data := WorkbenchData{Connected: true, ReadOnly: readOnly, Flows: []agentflow.Record{record}}
	props := WorkbenchProps{Data: data, DataFunc: func() WorkbenchData { return data }, Flow: handlers}
	return nsgotest.Start(t, func(cx *core.Scope) core.Node {
		body, actions := flowPanelFor(cx, props, nil, func() agentflow.Record { return record })
		children := []core.Node{ui.ScrollView{TestID: "flow-detail-scroll", Style: ui.FillRest, ContentStyle: core.Style{Gap: 14}, Children: []core.Node{body}}}
		if actions != nil {
			children = append(children, actions)
		}
		return core.View{TestID: "flow-detail", Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinHeight: core.Pt(0), Gap: 12}, Children: children}
	}, append(workbenchTestOptions(), nsgotest.Size(900, 780))...)
}

func TestFlowsPageEmptyState(t *testing.T) {
	app := startFlows(t, false, FlowHandlers{})
	app.Find("id:flows-empty")
	app.Find("text:还没有处理流程")
	if app.Exists("id:flow-detail") {
		t.Fatal("the detail pane must not render without flows")
	}
}

// 方案待确认：报告、证据、校验结果都在页面上；批准时带上人改过的方案、
// 确认过的假设、对问题的回答和追加的路径。
func TestFlowsPagePlanPanelApprovesWithHumanEdits(t *testing.T) {
	record := flowRecord(agentflow.StagePlanReview, func(record *agentflow.Record) {
		record.Evidence = []agentflow.Evidence{{Ref: "src/login.go:8", OK: true}}
		record.Checks = []agentflow.Check{{Kind: "question", Text: "有 1 个问题需要你回答"}}
	})
	var approved agentflow.Plan
	var approveKey string
	app := startFlowDetail(t, false, FlowHandlers{
		Approve: func(key string, plan agentflow.Plan, done func(string)) { approved, approveKey = plan, key; done("") },
	}, record)

	app.Find("id:flow-plan")
	app.Find("text:期望进首页，实际白屏。")
	app.Find("id:flow-checks")
	app.Find("id:flow-evidence")
	app.Find("id:flow-question-0")
	if app.Exists("id:flow-approve") == false {
		t.Fatal("approve button missing")
	}
	app.Type("id:flow-answer-0", "用 CSV")
	app.Press("id:flow-assumption-0-confirm")
	app.Settle()
	app.Type("id:flow-plan-constraints", "不要改数据库结构")
	app.Type("id:flow-plan-protected", "migrations/，config/prod.yml")
	app.Press("id:flow-approve")
	app.Settle()

	if approveKey != record.Key() {
		t.Fatalf("approve key = %q, want %q", approveKey, record.Key())
	}
	if approved.Text != record.Report.Section("方案") {
		t.Errorf("plan text = %q", approved.Text)
	}
	if strings.Join(approved.Acceptance, "|") != "go test ./... 通过" {
		t.Errorf("acceptance = %v", approved.Acceptance)
	}
	if len(approved.Answers) != 1 || approved.Answers[0].Question != "要不要兼容旧接口？" || !strings.Contains(approved.Answers[0].Answer, "用 CSV") {
		t.Errorf("answers = %+v", approved.Answers)
	}
	if !strings.Contains(approved.Constraints, "不要改数据库结构") || !strings.Contains(approved.Constraints, "已确认的假设：\n- 空值只来自旧版本客户端") {
		t.Errorf("constraints = %q", approved.Constraints)
	}
	if strings.Join(approved.ProtectedPaths, "|") != "migrations/|config/prod.yml" {
		t.Errorf("protected paths = %v", approved.ProtectedPaths)
	}
}

// 驳回只改本地记录：不带批准，理由留空时写「人工驳回」。
func TestFlowsPagePlanPanelRejectsWithoutApproving(t *testing.T) {
	var approved, rejected, reason string
	app := startFlowDetail(t, false, FlowHandlers{
		Approve: func(string, agentflow.Plan, func(string)) { approved = "yes" },
		Reject:  func(key, text string, done func(string)) { rejected, reason = key, text; done("") },
	}, flowRecord(agentflow.StagePlanReview, nil))

	app.Press("id:flow-reject")
	app.Settle()
	if rejected == "" || approved != "" {
		t.Fatalf("reject = %q approve = %q", rejected, approved)
	}
	if reason != "人工驳回" {
		t.Fatalf("reject reason = %q, want the default", reason)
	}
}

// 带意见重查：意见原样交给运行时。
func TestFlowsPagePlanPanelReinvestigatesWithFeedback(t *testing.T) {
	var gotKey, gotFeedback string
	app := startFlowDetail(t, false, FlowHandlers{
		Reinvestigate: func(key, feedback string, done func(string)) { gotKey, gotFeedback = key, feedback; done("") },
	}, flowRecord(agentflow.StagePlanReview, nil))

	app.Type("id:flow-reinvestigate-feedback", "影响面漏了调用方")
	app.Press("id:flow-reinvestigate")
	app.Settle()
	if gotKey == "" || !strings.Contains(gotFeedback, "影响面漏了调用方") {
		t.Fatalf("reinvestigate = %q %q", gotKey, gotFeedback)
	}
}

// 结果待确认：验证没过、越界、提交被动过、偏离方案都要在页面上标出来；
// 接受才进入写回。
func TestFlowsPageResultPanelShowsWarningsAndAccepts(t *testing.T) {
	record := flowRecord(agentflow.StageResultReview, func(record *agentflow.Record) {
		record.Error = "整体验证没有通过"
		record.BaselineVerify = &agentflow.RunResult{OK: true, DurationSeconds: 12}
		record.FinalVerify = &agentflow.RunResult{ExitCode: 1, Output: "FAIL\tdemo", DurationSeconds: 30}
		record.Attempts = 2
		record.Steps = []agentflow.Step{
			{Seq: 1, Name: "investigate", Label: "梳理", StartedAt: time.Now().Add(-time.Hour), FinishedAt: time.Now().Add(-50 * time.Minute)},
			{Seq: 2, Name: "execute", Label: "执行", StartedAt: time.Now().Add(-40 * time.Minute), FinishedAt: time.Now().Add(-30 * time.Minute),
				Changes:   []gitrepo.Change{{Path: "src/login.go", Status: "M", Added: 12, Deleted: 3}},
				PatchFile: "steps/02-execute.diff.patch", Protected: []string{"docs/guide.md"}, Violations: []string{"提交变了：abc1234 → def5678（约束是不提交）"},
				Outcome: agentflow.Outcome{Done: "- src/login.go:8 判空", Verified: "- go test 没过", Deviations: "- 顺手改了配置"}},
		}
	})
	var accepted string
	app := startFlowDetail(t, false, FlowHandlers{Accept: func(key string, done func(string)) { accepted = key; done("") }}, record)

	app.Find("id:flow-result")
	app.Find("id:flow-result-verify-failed")
	app.Find("id:flow-result-protected")
	app.Find("id:flow-result-violation")
	app.Find("id:flow-result-deviation")
	app.Find("id:flow-result-blocked")
	app.Find("id:flow-result-changes-2")
	if app.Exists("id:flow-result-decision") {
		t.Fatal("「需要你决定」是「无」时不该报警告")
	}
	if !app.Find("id:flow-accept").Props.Disabled {
		t.Fatal("存在验证失败和约束违规时不应允许接受")
	}
	if accepted != "" {
		t.Fatalf("blocked accept callback = %q", accepted)
	}
}

// 写回待定：备注预览可以改，写入由人点；只读的禅道不给写入口。
func TestFlowsPageWritebackComment(t *testing.T) {
	record := flowRecord(agentflow.StageWriteback, func(record *agentflow.Record) {
		record.Plan = agentflow.Plan{Text: "判空", Acceptance: []string{"go test ./... 通过"}}
		record.Steps = []agentflow.Step{{Seq: 2, Name: "execute", Outcome: agentflow.Outcome{Done: "- src/login.go:8 判空", Verified: "- go test 通过"}}}
	})
	var gotKey, gotComment string
	app := startFlowDetail(t, false, FlowHandlers{Comment: func(key, comment string, done func(string)) { gotKey, gotComment = key, comment; done("") }}, record)

	app.Find("id:flow-writeback")
	app.Press("id:flow-writeback-comment-submit")
	app.Settle()
	if gotKey != record.Key() {
		t.Fatalf("comment key = %q", gotKey)
	}
	for _, want := range []string{"已人工确认", "改动：", "- src/login.go:8 判空", "验证：", "- go test 通过", "- go test ./... 通过"} {
		if !strings.Contains(gotComment, want) {
			t.Errorf("write-back comment lacks %q:\n%s", want, gotComment)
		}
	}

	app = startFlowDetail(t, true, FlowHandlers{}, record)
	app.Find("id:item-readonly")
	if !app.Find("id:flow-writeback-status").Props.Disabled || !app.Find("id:flow-writeback-comment-submit").Props.Disabled {
		t.Fatal("read-only mode must not offer write-back actions")
	}
}

// 正在推进时可以停止；停止只通知运行时，不替人做别的。
func TestFlowsPageBusyPanelStops(t *testing.T) {
	record := flowRecord(agentflow.StageExecuting, func(record *agentflow.Record) {
		record.Pending = &agentflow.Step{Seq: 2, Name: "execute", Label: "执行", StartedAt: time.Now()}
	})
	var stopped string
	app := startFlowDetail(t, false, FlowHandlers{Stop: func(key string) { stopped = key }}, record)
	app.Find("id:flow-busy")
	app.Press("id:flow-stop")
	app.Settle()
	if stopped != record.Key() {
		t.Fatalf("stop key = %q", stopped)
	}
}

func TestFlowsPageShowsStageRailAndRecoveryState(t *testing.T) {
	record := flowRecord(agentflow.StageExecuting, func(record *agentflow.Record) {
		record.AutoRecoveryCount = 1
		record.AutoRecoveryState = agentflow.AutoRecoveryStateRecovered
		record.AutoRecoveryReason = "自动恢复第 1 次完成"
		record.Pending = &agentflow.Step{Seq: 2, Name: "execute", Label: "执行", StartedAt: time.Now()}
	})
	app := startFlowDetail(t, false, FlowHandlers{}, record)
	app.Find("id:flow-stage-rail")
	app.Find("id:flow-stage-0")
	app.Find("id:flow-stage-5")
	app.Find("id:flow-auto-recovery")
	app.Find("text:自动恢复第 1 次已完成：自动恢复第 1 次完成")
}

// 首屏的状态指标与队列排序把人工决策优先呈现，刷新时同一优先级仍按最近活动排序。
func TestFlowsPageOverviewAndQueuePrioritizeHumanWork(t *testing.T) {
	old := flowRecord(agentflow.StageExecuting, func(record *agentflow.Record) {
		record.ID = "old"
		record.UpdatedAt = time.Now().Add(-time.Hour)
	})
	waiting := flowRecord(agentflow.StageResultReview, func(record *agentflow.Record) {
		record.ID = "waiting"
		record.Title = "需要确认的结果"
		record.UpdatedAt = time.Now().Add(-10 * time.Minute)
	})
	newer := flowRecord(agentflow.StagePlanReview, func(record *agentflow.Record) {
		record.ID = "newer"
		record.Title = "需要确认的方案"
		record.UpdatedAt = time.Now()
	})
	app := startFlows(t, false, FlowHandlers{}, old, waiting, newer)
	for _, id := range []string{"flow-overview", "flow-metric-total", "flow-metric-waiting", "flow-metric-active", "flow-metric-finished", "flow-list-head"} {
		app.Find("id:" + id)
	}
	// DOM order is the user-visible queue order; the newest waiting item comes first.
	first := app.Find("id:flow-card-" + newer.Key())
	second := app.Find("id:flow-card-" + waiting.Key())
	if first.Frame.Origin.Y >= second.Frame.Origin.Y {
		t.Fatalf("newest waiting flow should be first: newer y=%g, waiting y=%g", first.Frame.Origin.Y, second.Frame.Origin.Y)
	}
}

func TestFlowRiskSummaryAndFocusFilter(t *testing.T) {
	clean := flowRecord(agentflow.StagePlanReview, nil)
	if got := flowRiskCount(clean); got != 0 {
		t.Fatalf("clean flow risks = %d, want 0", got)
	}
	if got := flowNextAction(clean); !strings.Contains(got, "批准") {
		t.Fatalf("plan next action = %q", got)
	}
	risky := flowRecord(agentflow.StageResultReview, func(record *agentflow.Record) {
		record.FinalVerify = &agentflow.RunResult{ExitCode: 1, Output: "FAIL"}
		record.Error = "整体验证没有通过"
	})
	if got := flowRiskSummary(risky); got != "验证未通过" {
		t.Fatalf("risk summary = %q", got)
	}
	if got := filterFlowFocus([]agentflow.Record{clean, risky}, "risk"); len(got) != 1 || got[0].Key() != risky.Key() {
		t.Fatalf("risk focus = %+v", got)
	}
}

func TestFlowOverviewMetricFocusesQueue(t *testing.T) {
	waiting := flowRecord(agentflow.StagePlanReview, nil)
	risky := flowRecord(agentflow.StageResultReview, func(record *agentflow.Record) {
		record.ID = "result-risk"
		record.FinalVerify = &agentflow.RunResult{ExitCode: 1}
		record.Error = "整体验证没有通过"
	})
	app := startFlows(t, false, FlowHandlers{}, waiting, risky)
	app.Find("id:flow-card-" + waiting.Key())
	app.Find("id:flow-card-" + risky.Key())
	app.Press("id:flow-metric-waiting")
	app.Settle()
	app.Find("id:flow-focus-clear")
	app.Find("id:flow-card-" + risky.Key())
	if app.Exists("id:flow-card-" + waiting.Key()) {
		t.Fatal("waiting metric should filter the queue to risky result only")
	}
	app.Press("id:flow-focus-clear")
	app.Settle()
	app.Find("id:flow-card-" + waiting.Key())
}

func TestFlowSearchCanRecoverFromNoMatches(t *testing.T) {
	record := flowRecord(agentflow.StageExecuting, nil)
	app := startFlows(t, false, FlowHandlers{}, record)
	app.Type("id:flow-filter-query", "不存在的标题")
	app.Settle()
	app.Find("id:flow-no-matches")
	app.Press("id:flow-reset-filters")
	app.Settle()
	app.Find("id:flow-card-" + record.Key())
}

func TestFlowsPageDecisionCardsAndRiskBadges(t *testing.T) {
	plan := flowRecord(agentflow.StagePlanReview, nil)
	result := flowRecord(agentflow.StageResultReview, func(record *agentflow.Record) {
		record.ID = "result-risk"
		record.FinalVerify = &agentflow.RunResult{ExitCode: 1, Output: "FAIL"}
		record.Error = "整体验证没有通过"
	})
	app := startFlows(t, false, FlowHandlers{}, plan, result)
	app.Find("id:flow-risk-" + result.Key())
	app.Find("id:flow-card-" + plan.Key())

	app = startFlowDetail(t, false, FlowHandlers{}, plan)
	app.Find("id:flow-decision-summary")
	app.Find("id:flow-decision-card")

	app = startFlowDetail(t, false, FlowHandlers{}, result)
	app.Find("id:flow-result-decision-card")
	app.Find("text:先处理风险")
}

// 执行失败：重试带上意见；验证没跑完时只给「重新验证」。
func TestFlowsPageFailedPanel(t *testing.T) {
	record := flowRecord(agentflow.StageExecFailed, func(record *agentflow.Record) {
		record.Error, record.FailedAt = "执行失败：CLI 超时", agentflow.FailedAtExecute
	})
	var gotKey, gotFeedback string
	app := startFlowDetail(t, false, FlowHandlers{Execute: func(key, feedback string, done func(string)) { gotKey, gotFeedback = key, feedback; done("") }}, record)
	app.Find("id:flow-failed-reason")
	app.Type("id:flow-retry-feedback", "上次超时了")
	app.Press("id:flow-retry")
	app.Settle()
	if gotKey != record.Key() || !strings.Contains(gotFeedback, "上次超时了") {
		t.Fatalf("retry = %q %q", gotKey, gotFeedback)
	}

	app = startFlowDetail(t, false, FlowHandlers{}, flowRecord(agentflow.StageExecFailed, func(record *agentflow.Record) {
		record.FailedAt = agentflow.FailedAtVerify
	}))
	app.Find("id:flow-retry")
	if app.Exists("id:flow-retry-feedback") {
		t.Fatal("re-verify needs no feedback box")
	}
}

// 基线验证没过：带着已知失败继续，或者放弃。
func TestFlowsPageBaselineFailed(t *testing.T) {
	record := flowRecord(agentflow.StageBaselineFailed, func(record *agentflow.Record) {
		record.BaselineVerify = &agentflow.RunResult{ExitCode: 1, Output: "FAIL\tdemo", DurationSeconds: 5}
	})
	var continued, abandoned string
	app := startFlowDetail(t, false, FlowHandlers{
		Continue: func(key string, done func(string)) { continued = key; done("") },
		Abandon:  func(key, _ string, done func(string)) { abandoned = key; done("") },
	}, record)
	app.Find("id:flow-baseline-failed")
	app.Find("text:FAIL\tdemo")
	app.Press("id:flow-baseline-continue")
	app.Settle()
	if continued != record.Key() || abandoned != "" {
		t.Fatalf("continue = %q abandon = %q", continued, abandoned)
	}
}

// 操作栏固定在面板底部，不跟着正文滚动：报告再长、停在最上面没滚，「批准」
// 也在面板里点得到。
func TestFlowsPageActionsStayPinnedBelowTheScrollArea(t *testing.T) {
	long := strings.Repeat("现状写得很长，一行一行往下排，正文比面板高出很多。\n\n", 150)
	record := flowRecord(agentflow.StagePlanReview, func(record *agentflow.Record) { record.Report.Sections["现状"] = long })
	app := startFlowDetail(t, false, FlowHandlers{}, record)

	body, scroll := app.Find("id:flow-plan"), scrollArea(app.Find("id:flow-plan"))
	if scroll == nil {
		t.Fatal("the report must be in the scroll area")
	}
	if body.Frame.Size.Height <= scroll.Frame.Size.Height {
		t.Fatalf("the report is %g pt tall in a %g pt scroll area; the test needs a longer one", body.Frame.Size.Height, scroll.Frame.Size.Height)
	}
	button := app.Find("id:flow-approve")
	if scrollArea(button) != nil || scrollArea(app.Find("id:flow-plan-actions")) != nil {
		t.Fatal("the action bar must not scroll with the report")
	}
	paneTop, paneBottom := frameInWindow(app.Find("id:flow-detail"))
	buttonTop, buttonBottom := frameInWindow(button)
	if buttonTop < paneTop || buttonBottom > paneBottom+0.5 {
		t.Fatalf("the approve button (y %g..%g) is outside the pane (y %g..%g)", buttonTop, buttonBottom, paneTop, paneBottom)
	}
	if gap := paneBottom - buttonBottom; gap > 40 {
		t.Errorf("the approve button sits %g pt above the pane's bottom; it should be pinned there", gap)
	}
}

// 每个没结束的阶段都有自己的操作栏，都贴在面板底部、不在滚动区里；结束了的
// 流程没有操作栏。
func TestFlowsPageEveryOpenStageHasAPinnedActionBar(t *testing.T) {
	const busy, plan, baseline, failed, result, writeback = "flow-busy-actions", "flow-plan-actions", "flow-baseline-actions", "flow-failed-actions", "flow-result-actions", "flow-writeback-actions"
	cases := []struct {
		stage agentflow.Stage
		bar   string // 空的是已经结束的流程
	}{
		{agentflow.StageInvestigating, busy},
		{agentflow.StageBaseline, busy},
		{agentflow.StageExecuting, busy},
		{agentflow.StageVerifying, busy},
		{agentflow.StagePlanReview, plan},
		{agentflow.StageBaselineFailed, baseline},
		{agentflow.StageExecFailed, failed},
		{agentflow.StageResultReview, result},
		{agentflow.StageWriteback, writeback},
		{agentflow.StageArchived, ""},
		{agentflow.StageRejected, ""},
		{agentflow.StageAbandoned, ""},
	}
	for _, tc := range cases {
		app := startFlowDetail(t, false, FlowHandlers{}, flowRecord(tc.stage, nil))
		for _, bar := range []string{busy, plan, baseline, failed, result, writeback} {
			if got, want := app.Exists("id:"+bar), bar == tc.bar; got != want {
				t.Errorf("%s: %s exists = %v, want %v", tc.stage, bar, got, want)
			}
		}
		if tc.bar == "" {
			continue
		}
		view := app.Find("id:" + tc.bar)
		if scrollArea(view) != nil {
			t.Errorf("%s: the action bar is in the scroll area", tc.stage)
		}
		paneTop, paneBottom := frameInWindow(app.Find("id:flow-detail"))
		barTop, barBottom := frameInWindow(view)
		if barTop < paneTop || barBottom > paneBottom+0.5 {
			t.Errorf("%s: the action bar (y %g..%g) is outside the pane (y %g..%g)", tc.stage, barTop, barBottom, paneTop, paneBottom)
		}
		if gap := paneBottom - barBottom; gap > 40 {
			t.Errorf("%s: the action bar sits %g pt above the pane's bottom; it should be pinned there", tc.stage, gap)
		}
		if app.Exists("id:flow-message") {
			t.Errorf("%s: nothing failed, yet the failure box is drawn", tc.stage)
		}
	}
}

// 没成的原因显示在操作栏里，不跟着正文滚动；没有要说的就不画空框。
func TestFlowsPageFailureReasonShowsInTheActionBar(t *testing.T) {
	busy := true
	record := flowRecord(agentflow.StagePlanReview, func(record *agentflow.Record) {
		record.Evidence = []agentflow.Evidence{{Ref: "src/login.go:8", OK: true}}
	})
	app := startFlowDetail(t, false, FlowHandlers{
		Approve: func(key string, plan agentflow.Plan, done func(string)) {
			if busy {
				done("运行时正忙，稍后再试")
				return
			}
			done("")
		},
	}, record)
	if app.Exists("id:flow-message") {
		t.Fatal("no failure yet, yet the failure box is drawn")
	}
	app.Type("id:flow-answer-0", "兼容")
	app.Press("id:flow-assumption-0-confirm")
	app.Settle()

	app.Press("id:flow-approve")
	app.Settle()
	reason := app.Find("text:运行时正忙，稍后再试")
	if !within(reason, app.Find("id:flow-plan-actions")) || scrollArea(reason) != nil {
		t.Fatal("the failure reason must show in the action bar, outside the scroll area")
	}

	busy = false
	app.Press("id:flow-approve")
	app.Settle()
	if app.Exists("id:flow-message") {
		t.Fatal("the failure reason must go once the action goes through")
	}
}

// 右栏滚到下面看正文时，轮询推来的数据（整份 WorkbenchData 重新发布）不能
// 把面板拆掉重建——否则滚动条每次都跳回顶部。同一阶段里记录多了步骤也一样：
// 内容跟着变，滚动位置不动。
func TestFlowsPageKeepsDetailScrollWhenDataRefreshes(t *testing.T) {
	long := strings.Repeat("现状写得很长，一行一行往下排，正文比面板高出很多。\n\n", 150)
	record := flowRecord(agentflow.StagePlanReview, func(record *agentflow.Record) { record.Report.Sections["现状"] = long })

	var data *core.Signal[WorkbenchData]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		data = core.NewSignalFunc(cx, WorkbenchData{Connected: true, Flows: []agentflow.Record{record}}, nil)
		props := WorkbenchProps{DataFunc: data.Get, Flow: FlowHandlers{}}
		body, actions := flowPanelFor(cx, props, nil, func() agentflow.Record { return data.Get().Flows[0] })
		children := []core.Node{ui.ScrollView{TestID: "flow-detail-scroll", Style: ui.FillRest, ContentStyle: core.Style{Gap: 14}, Children: []core.Node{body}}}
		if actions != nil {
			children = append(children, actions)
		}
		return core.View{TestID: "flow-detail", Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinHeight: core.Pt(0), Gap: 12}, Children: children}
	}, append(workbenchTestOptions(), nsgotest.Size(900, 780))...)
	app.Find("id:flow-detail")
	before := app.Find("id:flow-head").Bounds().Origin.Y
	app.Scroll("id:flow-detail-scroll", 400)
	app.Settle()
	scrolled := app.Find("id:flow-head").Bounds().Origin.Y
	if scrolled >= before {
		t.Fatalf("the detail pane did not scroll: head at y %g, then %g", before, scrolled)
	}

	// 一次轮询：记录没变，只是整份数据重新发布。
	app.Post(func() {
		data.Update(func(current WorkbenchData) WorkbenchData {
			current.PollSeconds++
			return current
		})
	})
	app.Settle()
	if got := app.Find("id:flow-head").Bounds().Origin.Y; got != scrolled {
		t.Fatalf("the detail pane jumped from y %g to %g when the data refreshed", scrolled, got)
	}

	// 同一阶段里记录变了：面板内容要跟着更新，滚动位置不能动。
	app.Post(func() {
		data.Update(func(current WorkbenchData) WorkbenchData {
			next := record
			next.UpdatedAt = next.UpdatedAt.Add(time.Minute)
			next.Title = "登录后白屏（记录更新过）"
			current.Flows = []agentflow.Record{next}
			return current
		})
	})
	app.Settle()
	app.Find("id:flow-head >> text:登录后白屏（记录更新过）")
	if got := app.Find("id:flow-head").Bounds().Origin.Y; got != scrolled {
		t.Fatalf("the detail pane jumped from y %g to %g when the flow record changed", scrolled, got)
	}
}

// within 报告 view 是不是在 ancestor 里面。
func within(view, ancestor *nsgotest.View) bool {
	for v := view; v != nil; v = v.Parent {
		if v.ID == ancestor.ID {
			return true
		}
	}
	return false
}

// scrollArea 是包住这个视图的滚动区，没有就返回 nil。
func scrollArea(view *nsgotest.View) *nsgotest.View {
	for v := view.Parent; v != nil; v = v.Parent {
		if v.Kind == nsgotest.KindScroll {
			return v
		}
	}
	return nil
}

// frameInWindow 把视图的坐标一路加上父级的，得到它在窗口里的上下边。
func frameInWindow(view *nsgotest.View) (top, bottom float32) {
	for v := view; v != nil; v = v.Parent {
		top += float32(v.Frame.Origin.Y)
	}
	return top, top + float32(view.Frame.Size.Height)
}

// 详情里的「生成修复方案」：只有接上了处理流程、禅道不是只读、事项未完结
// 且读得到项目名时才出现；点下去把事项交给运行时。
func TestDetailOffersStartFlow(t *testing.T) {
	var started domain.Item
	var messages []string
	handlers := FlowHandlers{Start: func(item domain.Item, done func(string)) {
		started = item
		messages = append(messages, "started")
		done("")
	}}
	app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{Connected: true, Items: testItems()}, Flow: handlers})
	app.Press("label:登录后白屏")
	app.Find("id:item-detail")
	app.Press("id:start-flow")
	app.Settle()
	if started.Key() != "bug:1" {
		t.Fatalf("start-flow item = %s, want bug:1", started.Key())
	}
	if len(messages) != 1 || messages[0] != "started" {
		t.Fatalf("start-flow did not report back: %v", messages)
	}

	// 没接上处理流程、或者禅道只读：不给入口。
	app = startWorkbench(t, WorkbenchProps{Data: WorkbenchData{Connected: true, Items: testItems()}})
	app.Press("label:登录后白屏")
	if app.Exists("id:start-flow") {
		t.Fatal("start-flow must not render without the flow handlers")
	}
	app = startWorkbench(t, WorkbenchProps{Data: WorkbenchData{Connected: true, ReadOnly: true, Items: testItems()}, Flow: handlers})
	app.Press("label:登录后白屏")
	if app.Exists("id:start-flow") {
		t.Fatal("start-flow must not render for a read-only instance")
	}
}

// 发起失败时原因回到界面上，按钮恢复可点。
func TestDetailReportsStartFlowFailure(t *testing.T) {
	handlers := FlowHandlers{Start: func(_ domain.Item, done func(string)) {
		done("项目「移动端」还不能处理：处理配置里没有填验证命令")
	}}
	app := startWorkbench(t, WorkbenchProps{Data: WorkbenchData{Connected: true, Items: testItems()}, Flow: handlers})
	app.Press("label:登录后白屏")
	app.Press("id:start-flow")
	app.Settle()
	button := app.Find("id:start-flow")
	if button.Props.Disabled {
		t.Fatal("start-flow stayed disabled after a failed start")
	}
}

func TestFlowStartable(t *testing.T) {
	cases := []struct {
		name string
		item domain.Item
		want bool
	}{
		{"未完结的 Bug", domain.Item{Type: domain.ItemBug, Status: "active", Project: "p"}, true},
		{"任务", domain.Item{Type: domain.ItemTask, Status: "wait", Project: "p"}, true},
		{"需求", domain.Item{Type: domain.ItemStory, Status: "active", Project: "p"}, true},
		{"已完结", domain.Item{Type: domain.ItemBug, Status: "closed", Project: "p"}, false},
		{"读不到项目名", domain.Item{Type: domain.ItemBug, Status: "active"}, false},
		{"禅道待办", domain.Item{Type: domain.ItemTodo, Status: "wait", Project: "禅道待办"}, false},
	}
	for _, tc := range cases {
		if got := flowStartable(tc.item); got != tc.want {
			t.Errorf("%s: flowStartable = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestFlowHelpers(t *testing.T) {
	if got := flowLines("  - 一条 \n\n-* 二条\n三条"); strings.Join(got, "|") != "一条|二条|三条" {
		t.Errorf("flowLines = %v", got)
	}
	if got := flowPaths("migrations/，config/prod.yml\n\n;src/gen"); strings.Join(got, "|") != "migrations/|config/prod.yml|src/gen" {
		t.Errorf("flowPaths = %v", got)
	}
	record := flowRecord(agentflow.StageResultReview, func(record *agentflow.Record) {
		record.Steps = []agentflow.Step{
			{Changes: []gitrepo.Change{{Path: "a.go", Added: 3, Deleted: 1}}},
			{Changes: []gitrepo.Change{{Path: "a.go", Added: 2}, {Path: "b.go", Added: 0, Deleted: 4}}},
		}
	})
	if files, added, deleted := flowChangeStats(record); files != 2 || added != 5 || deleted != 5 {
		t.Errorf("flowChangeStats = %d +%d −%d", files, added, deleted)
	}
	if got := flowChangeList([]gitrepo.Change{{Path: "a.go", Status: "A"}, {Path: "b.go", Status: "D"}, {Path: "c.go", Status: "M"}}); got != "新增 a.go；删除 b.go；修改 c.go" {
		t.Errorf("flowChangeList = %q", got)
	}
}

// 流程详情是独立窗口：内容再长，正文也必须在窗口内滚动，不能把窗口
// 内容撑到几千点高（那样滚动视口等于内容高度，滚轮实际滚不动）。
func TestFlowDetailWindowScrollsLongPanels(t *testing.T) {
	long := strings.Repeat("这是流程分析报告里的一段很长的正文，用来把面板撑高。\n\n", 200)
	record := flowRecord(agentflow.StagePlanReview, func(r *agentflow.Record) {
		r.Report.Sections["现状"] = long
		r.Steps = []agentflow.Step{{Seq: 1, Label: "执行方案", StartedAt: time.Now(), FinishedAt: time.Now(), Output: long}}
	})
	props := WorkbenchProps{
		Data:     WorkbenchData{Connected: true, Flows: []agentflow.Record{record}},
		DataFunc: func() WorkbenchData { return WorkbenchData{Connected: true} },
		Flow:     FlowHandlers{},
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		body, actions := flowPanelFor(cx, props, nil, func() agentflow.Record { return record })
		children := []core.Node{ui.ScrollView{TestID: "flow-detail-scroll", Style: ui.FillRest, ContentStyle: core.Style{Gap: 14, Padding: core.Edges{Right: 6}}, Children: []core.Node{body}}}
		if actions != nil {
			children = append(children, actions)
		}
		return WindowChrome(cx, "流程详情", core.View{TestID: "flow-detail-window", Style: flowWindowBodyStyle.Merge(core.Style{Padding: core.All(18)}), Children: children})
	}, append(workbenchTestOptions(), nsgotest.Size(900, 780))...)
	app.Settle()

	window := app.Find("id:flow-detail-window").Bounds()
	viewport := app.Find("id:flow-detail-scroll")
	if window.Size.Height > 800 {
		t.Fatalf("窗口内容被正文撑到 %g pt 高，窗口只有 780 pt：滚动视口会等于内容高度", window.Size.Height)
	}
	if viewport.Content.Height <= viewport.Frame.Size.Height {
		t.Fatalf("滚动内容 %g pt 不高于视口 %g pt，长内容没有可滚空间", viewport.Content.Height, viewport.Frame.Size.Height)
	}
}
