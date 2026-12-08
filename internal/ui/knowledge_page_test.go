package ui

import (
	"strings"
	"testing"
	"time"

	"chandao/zentaotray/internal/infrastructure/agentflow"
	"github.com/nsgo-dev/nsgo/core"
)

func TestKnowledgePageLoadsAndEditsEntry(t *testing.T) {
	entry := agentflow.KnowledgeEntry{ID: "k1", Title: "旧规则", Project: "停车平台", Kind: "business_rule", Status: agentflow.KnowledgeApproved, Content: "必须幂等", UpdatedAt: time.Now()}
	var saved agentflow.KnowledgeEntry
	app := startPage(t, func(cx *core.Scope) core.Node {
		return knowledgePage{props: WorkbenchProps{Flow: FlowHandlers{
			LoadKnowledge:      func(done func([]agentflow.KnowledgeEntry, string)) { done([]agentflow.KnowledgeEntry{entry}, "") },
			SaveKnowledgeEntry: func(got agentflow.KnowledgeEntry, done func(string)) { saved = got; done("") },
		}}}.Render(cx)
	})
	app.Find("id:knowledge-page")
	app.Press("id:knowledge-row-k1")
	app.Find("id:knowledge-read-view")
	app.Press("id:knowledge-edit")
	app.Type("id:knowledge-content", "，补充审计证据")
	app.Press("id:knowledge-save")
	if saved.ID != "k1" || saved.Status != agentflow.KnowledgeDraft || saved.Content == "" {
		t.Fatalf("saved entry = %#v, want edited approved entry demoted to draft", saved)
	}
}

func TestKnowledgePageCanStartNewEntry(t *testing.T) {
	var saved agentflow.KnowledgeEntry
	app := startPage(t, func(cx *core.Scope) core.Node {
		return knowledgePage{props: WorkbenchProps{Flow: FlowHandlers{
			LoadKnowledge:      func(done func([]agentflow.KnowledgeEntry, string)) { done(nil, "") },
			SaveKnowledgeEntry: func(got agentflow.KnowledgeEntry, done func(string)) { saved = got; done("") },
		}}}.Render(cx)
	})
	app.Press("id:knowledge-new")
	app.Type("id:knowledge-project", "停车平台")
	app.Type("id:knowledge-content", "回调必须幂等")
	app.Press("id:knowledge-save")
	if saved.ID != "" || saved.Project != "停车平台" || saved.Status != agentflow.KnowledgeDraft {
		t.Fatalf("new entry = %#v, want a draft without an id", saved)
	}
}

func TestKnowledgePageShowsReviewWorkspace(t *testing.T) {
	entries := []agentflow.KnowledgeEntry{
		{ID: "draft", Title: "低置信度规则", Project: "停车平台", Kind: "business_rule", Status: agentflow.KnowledgeDraft, Content: "先确认", Confidence: 42, Evidence: 1, UpdatedAt: time.Now()},
		{ID: "approved", Title: "已确认规则", Project: "停车平台", Kind: "business_rule", Status: agentflow.KnowledgeApproved, Content: "必须幂等", Confidence: 92, Evidence: 3, UpdatedAt: time.Now()},
	}
	app := startPage(t, func(cx *core.Scope) core.Node {
		return knowledgePage{props: WorkbenchProps{Flow: FlowHandlers{LoadKnowledge: func(done func([]agentflow.KnowledgeEntry, string)) { done(entries, "") }}}}.Render(cx)
	})
	app.Find("id:knowledge-stats")
	app.Find("id:knowledge-filters")
	app.Press("id:knowledge-row-draft")
	app.Find("id:knowledge-read-view")
	app.Find("id:knowledge-risk")
	app.Find("id:knowledge-read-view >> text:低置信度规则")
}

// 详情弹窗：正文里的超宽表格不能把整块正文撑出视口，审核动作要钉在页脚。
func TestKnowledgeDetailKeepsWideTableInsideTheViewport(t *testing.T) {
	var b strings.Builder
	b.WriteString("| 提交 | 说明 | 关联规范 |\n|---|---|---|\n")
	for i := 0; i < 30; i++ {
		b.WriteString("| 3afdbc6e | 支付宝停车助手 3.0（AliPaySmall 网关重写：order.create 走内部 CreateOrderPay、新配键 siteDomain_AliPaySmall_LocalHost、日志“查费”“改”“请求”） | 支付宝侧业务细节 §7.2 路回归 |\n")
	}
	entry := agentflow.KnowledgeEntry{
		ID: "wide", Title: "01-架构·智慧停车云平台 架构文档", Project: "智慧停车云平台",
		Kind: "data_contract", Status: agentflow.KnowledgeApproved, Content: b.String(),
		Confidence: 94, Evidence: 3, UpdatedAt: time.Now(),
	}
	app := startPage(t, func(cx *core.Scope) core.Node {
		return knowledgePage{props: WorkbenchProps{Flow: FlowHandlers{
			LoadKnowledge: func(done func([]agentflow.KnowledgeEntry, string)) {
				done([]agentflow.KnowledgeEntry{entry}, "")
			},
		}}}.Render(cx)
	})
	app.Press("id:knowledge-row-wide")
	app.Settle()

	scroll := app.Find("id:knowledge-detail-scroll").Bounds()
	body := app.Find("id:knowledge-body").Bounds()
	if body.Size.Width > scroll.Size.Width+1 {
		t.Fatalf("正文宽 %g pt，超出滚动视口 %g pt：超宽表格把正文撑破了", body.Size.Width, scroll.Size.Width)
	}

	dialog := app.Find("id:knowledge-detail-dialog").Bounds()
	for _, id := range []string{"knowledge-approve", "knowledge-reject", "knowledge-detail-close"} {
		bounds := app.Find("id:" + id).Bounds()
		if bottom := bounds.Origin.Y + bounds.Size.Height; bottom > dialog.Origin.Y+dialog.Size.Height+1 {
			t.Fatalf("%s 落在弹窗外（%g > %g）", id, bottom, dialog.Origin.Y+dialog.Size.Height)
		}
	}
	approve := app.Find("id:knowledge-approve").Bounds()
	closeBounds := app.Find("id:knowledge-detail-close").Bounds()
	if approve.Origin.Y+approve.Size.Height < closeBounds.Origin.Y-approve.Size.Height {
		t.Fatalf("批准按钮没和关闭并排：批准 y=%g 关闭 y=%g", approve.Origin.Y, closeBounds.Origin.Y)
	}
}
