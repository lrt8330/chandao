package ui

import (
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
