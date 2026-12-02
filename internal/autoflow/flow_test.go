package autoflow

import (
	"context"
	"errors"
	"strings"
	"testing"

	"chandao/zentaotray/internal/domain"
	"chandao/zentaotray/internal/infrastructure/agentcli"
)

type fakeGateway struct {
	detail    domain.ItemDetail
	actions   []string
	comments  []string
	actionErr error
}

func (f *fakeGateway) FetchItemDetail(context.Context, domain.ItemType, string) (domain.ItemDetail, error) {
	return f.detail, nil
}

func (f *fakeGateway) RunItemAction(_ context.Context, itemType domain.ItemType, id, action string, _ map[string]string) error {
	f.actions = append(f.actions, string(itemType)+":"+id+":"+action)
	return f.actionErr
}

func (f *fakeGateway) AddComment(_ context.Context, itemType domain.ItemType, id, comment string) error {
	f.comments = append(f.comments, string(itemType)+":"+id+":"+comment)
	return nil
}

type fakeRunner struct {
	calls     []string
	triage    []string
	exec      []string
	review    []string
	triageIdx int
	execIdx   int
	reviewIdx int
}

func (f *fakeRunner) Run(_ context.Context, _ agentcli.Spec, _ agentcli.Options, prompt, _ string) (agentcli.Result, error) {
	switch {
	case strings.Contains(prompt, "你在帮我分诊"):
		f.calls = append(f.calls, "triage")
		out := f.next(f.triage, &f.triageIdx)
		if out == "" {
			return agentcli.Result{}, errors.New("没有更多分诊输出")
		}
		return agentcli.Result{Stdout: out}, nil
	case strings.Contains(prompt, "你在审核另一位工程师"):
		f.calls = append(f.calls, "review")
		out := f.next(f.review, &f.reviewIdx)
		if out == "" {
			return agentcli.Result{}, errors.New("没有更多审核输出")
		}
		return agentcli.Result{Stdout: out}, nil
	default:
		f.calls = append(f.calls, "execute")
		out := f.next(f.exec, &f.execIdx)
		if out == "" {
			return agentcli.Result{}, errors.New("没有更多执行输出")
		}
		return agentcli.Result{Stdout: out}, nil
	}
}

func (f *fakeRunner) next(values []string, index *int) string {
	if *index >= len(values) {
		return ""
	}
	value := values[*index]
	*index++
	return value
}

const execReport = "## 问题分析\n空指针\n\n## 已完成\n- 修复 login.go\n\n## 验证结果\n- go test ./... 通过\n\n## 完成程度\n- 完全解决\n"

func newFlow(t *testing.T, gateway Gateway, runner Runner, auto bool, retries int) *Flow {
	t.Helper()
	return &Flow{
		Gateway: gateway,
		Runner:  runner,
		Config: Config{
			Spec:       agentcli.Spec{Kind: agentcli.KindZCode, Executable: "zcode"},
			MaxRetries: retries,
			Auto:       auto,
			Workdir:    t.TempDir(),
		},
	}
}

func testItem() domain.Item {
	return domain.Item{ID: "2339", Type: domain.ItemBug, Title: "登录白屏", Project: "智慧停车云平台", URL: "http://x/bug-view-2339.html"}
}

// 简单事项：分诊 → 执行 → 审核通过 → 备注 + 改状态。
func TestFlowSimpleItemCompletesAndWritesBack(t *testing.T) {
	gateway := &fakeGateway{}
	runner := &fakeRunner{
		triage: []string{`{"complexity":"simple","reason":"单点修复"}`},
		exec:   []string{execReport},
		review: []string{"```json\n{\"approved\":true,\"summary\":\"改动准确\"}\n```"},
	}
	flow := newFlow(t, gateway, runner, false, 2)

	record := flow.Start(context.Background(), testItem())
	if record.Stage != StageDone {
		t.Fatalf("stage = %s, error = %s", record.Stage, record.Error)
	}
	if record.Complexity != ComplexitySimple || record.Attempts != 1 {
		t.Fatalf("record = %+v", record)
	}
	if strings.Join(runner.calls, ",") != "triage,execute,review" {
		t.Fatalf("calls = %v", runner.calls)
	}
	if len(gateway.comments) != 1 || !strings.Contains(gateway.comments[0], "修复 login.go") {
		t.Fatalf("comments = %v", gateway.comments)
	}
	if strings.Join(gateway.actions, ",") != "bug:2339:resolve" {
		t.Fatalf("actions = %v", gateway.actions)
	}
}

// 复杂事项：分诊后停在待审方案，人工批准才执行。
func TestFlowComplexItemWaitsForApproval(t *testing.T) {
	gateway := &fakeGateway{}
	runner := &fakeRunner{
		triage: []string{`{"complexity":"complex","plan":"1. 改表 2. 改接口","reason":"跨模块"}`},
		exec:   []string{execReport},
		review: []string{`{"approved":true,"summary":"通过"}`},
	}
	flow := newFlow(t, gateway, runner, false, 2)

	record := flow.Start(context.Background(), testItem())
	if record.Stage != StagePlanReview {
		t.Fatalf("stage = %s, want plan_review", record.Stage)
	}
	if record.Plan == "" || len(gateway.actions) != 0 {
		t.Fatalf("record = %+v actions = %v", record, gateway.actions)
	}

	record = flow.Approve(context.Background(), record)
	if record.Stage != StageDone {
		t.Fatalf("stage after approve = %s, error = %s", record.Stage, record.Error)
	}
	if strings.Join(runner.calls, ",") != "triage,execute,review" {
		t.Fatalf("calls = %v", runner.calls)
	}
}

// 全自动项目：复杂事项也直接执行，不等人。
func TestFlowAutoProjectSkipsPlanReview(t *testing.T) {
	gateway := &fakeGateway{}
	runner := &fakeRunner{
		triage: []string{`{"complexity":"complex","plan":"方案"}`},
		exec:   []string{execReport},
		review: []string{`{"approved":true,"summary":"通过"}`},
	}
	flow := newFlow(t, gateway, runner, true, 2)
	if record := flow.Start(context.Background(), testItem()); record.Stage != StageDone {
		t.Fatalf("stage = %s", record.Stage)
	}
}

// 审核不通过 → 带着意见重做一次 → 通过。
func TestFlowRetriesAfterRejectedReview(t *testing.T) {
	gateway := &fakeGateway{}
	runner := &fakeRunner{
		triage: []string{`{"complexity":"simple"}`},
		exec:   []string{execReport, execReport},
		review: []string{
			`{"approved":false,"summary":"漏了空值判断","issues":"补 nil 检查"}`,
			`{"approved":true,"summary":"已修好"}`,
		},
	}
	flow := newFlow(t, gateway, runner, false, 2)

	record := flow.Start(context.Background(), testItem())
	if record.Stage != StageDone || record.Attempts != 2 {
		t.Fatalf("record = %+v", record)
	}
	if strings.Join(runner.calls, ",") != "triage,execute,review,execute,review" {
		t.Fatalf("calls = %v", runner.calls)
	}
}

// 重做次数用尽仍不通过 → 失败，且不写回禅道。
func TestFlowStopsWhenRetriesExhausted(t *testing.T) {
	gateway := &fakeGateway{}
	runner := &fakeRunner{
		triage: []string{`{"complexity":"simple"}`},
		exec:   []string{execReport, execReport},
		review: []string{
			`{"approved":false,"summary":"还是不对","issues":"继续改"}`,
			`{"approved":false,"summary":"仍不对","issues":"继续改"}`,
		},
	}
	flow := newFlow(t, gateway, runner, false, 1)

	record := flow.Start(context.Background(), testItem())
	if record.Stage != StageFailed || !strings.Contains(record.Error, "重做上限") {
		t.Fatalf("record = %+v", record)
	}
	if len(gateway.actions) != 0 || len(gateway.comments) != 0 {
		t.Fatalf("must not write back: %v %v", gateway.actions, gateway.comments)
	}
}

// 分诊输出不可解析时直接失败，不误执行。
func TestFlowFailsOnUnparsableTriage(t *testing.T) {
	gateway := &fakeGateway{}
	runner := &fakeRunner{triage: []string{"我觉得还行"}}
	flow := newFlow(t, gateway, runner, true, 2)

	record := flow.Start(context.Background(), testItem())
	if record.Stage != StageFailed || !strings.Contains(record.Error, "分诊输出无法解析") {
		t.Fatalf("record = %+v", record)
	}
	if len(runner.calls) != 1 {
		t.Fatalf("calls = %v", runner.calls)
	}
}

func TestFlowRejectPlan(t *testing.T) {
	gateway := &fakeGateway{}
	runner := &fakeRunner{triage: []string{`{"complexity":"complex","plan":"方案"}`}}
	flow := newFlow(t, gateway, runner, false, 2)

	record := flow.Start(context.Background(), testItem())
	record = flow.Reject(record, "方案太大")
	if record.Stage != StageRejected || record.Error != "方案太大" {
		t.Fatalf("record = %+v", record)
	}
}

func TestParseVerdictsToleratesFencesAndProse(t *testing.T) {
	triage, ok := parseTriage("先说明一下\n```json\n{\"complexity\":\"Complex\",\"plan\":\"步骤\"}\n```\n结束")
	if !ok || triage.Complexity != ComplexityComplex || triage.Plan != "步骤" {
		t.Fatalf("triage = %+v ok = %v", triage, ok)
	}
	review, ok := parseReview(`结论如下：{"approved":false,"summary":"不行","issues":"补测试"}`)
	if !ok || review.Approved || review.Issues != "补测试" {
		t.Fatalf("review = %+v ok = %v", review, ok)
	}
	if _, ok := parseTriage("没有 JSON"); ok {
		t.Fatal("plain text must not parse")
	}
}

func TestWriteBackCommentKeepsSummaryAndReview(t *testing.T) {
	comment := WriteBackComment(Record{Result: execReport, Attempts: 2}, reviewVerdict{Summary: "改动准确"})
	for _, want := range []string{"修复 login.go", "go test ./... 通过", "审核：改动准确", "重做次数：1"} {
		if !strings.Contains(comment, want) {
			t.Fatalf("comment missing %q:\n%s", want, comment)
		}
	}
	if strings.Contains(comment, "## 问题分析") {
		t.Fatalf("comment should not dump the whole report:\n%s", comment)
	}
}
