package agentflow

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestKnowledgeStoreDraftApprovalAndRecall(t *testing.T) {
	dir := t.TempDir()
	store := KnowledgeStore{ProjectDir: dir}
	if err := store.AddDraft(KnowledgeEntry{Title: "支付回调规则", Content: "回调必须幂等", Project: "停车平台", Tags: []string{"支付", "幂等"}, SourceKeys: []string{"bug-1/flow-1"}}); err != nil {
		t.Fatal(err)
	}
	entries, err := store.Load()
	if err != nil || len(entries) != 1 {
		t.Fatalf("load = %+v, %v", entries, err)
	}
	if entries[0].Status != KnowledgeDraft {
		t.Fatalf("status = %q", entries[0].Status)
	}
	if got, err := store.Recall("停车平台", []string{"支付"}, "幂等", 5); err != nil || len(got) != 0 {
		t.Fatalf("draft must not recall: %+v %v", got, err)
	}
	if err := store.SetStatus(entries[0].ID, KnowledgeApproved); err != nil {
		t.Fatal(err)
	}
	got, err := store.Recall("停车平台", []string{"支付"}, "幂等", 5)
	if err != nil || len(got) != 1 {
		t.Fatalf("approved recall = %+v %v", got, err)
	}
	if got[0].Score <= 0 || len(got[0].Reasons) == 0 {
		t.Fatalf("score evidence missing: %+v", got[0])
	}
	if filepath.Base(store.path()) != KnowledgeFileName {
		t.Fatalf("path = %s", store.path())
	}
	findings, err := store.AuditCriteria([]AuditCriterion{{ID: "a1", Text: "回调必须幂等", Project: "停车平台", Tags: []string{"支付"}}, {ID: "a2", Text: "缓存必须淘汰", Project: "停车平台"}}, 3)
	if err != nil || len(findings) != 2 {
		t.Fatalf("audit = %+v %v", findings, err)
	}
	if findings[0].Status != "supported" || findings[1].Status != "insufficient" {
		t.Fatalf("audit statuses = %+v", findings)
	}
}

func TestKnowledgeStoreUpdateEditableFields(t *testing.T) {
	dir := t.TempDir()
	store := KnowledgeStore{ProjectDir: dir}
	if err := store.AddDraft(KnowledgeEntry{ID: "k1", Title: "旧标题", Content: "旧内容", Project: "项目", Tags: []string{"旧"}, SourceKeys: []string{"flow-1"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.Update(KnowledgeEntry{ID: "k1", Title: "新标题", Content: "新内容", Project: "项目", Kind: "business_rule", Status: KnowledgeDraft, Tags: []string{"新", "规则"}, Evidence: 2, Confidence: 80}); err != nil {
		t.Fatal(err)
	}
	entries, err := store.Load()
	if err != nil || len(entries) != 1 {
		t.Fatalf("Load = %#v, %v", entries, err)
	}
	got := entries[0]
	if got.Title != "新标题" || got.Content != "新内容" || got.Evidence != 2 || got.Confidence != 80 || len(got.Tags) != 2 {
		t.Fatalf("updated entry = %#v", got)
	}
	if len(got.SourceKeys) != 1 || got.SourceKeys[0] != "flow-1" {
		t.Fatalf("source keys were lost: %#v", got.SourceKeys)
	}
}

func TestAnalysisPromptIsStructuredAndBounded(t *testing.T) {
	record := Record{Project: "项目甲", ItemType: "bug", ItemID: "12", Title: "回调重复", Stage: StageResultReview, Report: Report{Sections: map[string]string{"问题": strings.Repeat("问题 ", 1000), "方案": "加幂等", "验收标准": "重复请求只处理一次"}}, UpdatedAt: time.Now()}
	prompt := AnalysisPrompt([]Record{record})
	for _, want := range []string{"业务共性", "业务规则", "回调重复", "验收标准"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt missing %q", want)
		}
	}
	if len([]rune(prompt)) > 7000 {
		t.Fatalf("prompt unbounded: %d", len([]rune(prompt)))
	}
}
