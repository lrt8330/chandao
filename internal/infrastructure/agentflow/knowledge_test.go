package agentflow

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestKnowledgeStoreDraftApprovalAndRecall(t *testing.T) {
	dir := t.TempDir()
	store := KnowledgeStore{ProjectDir: dir}
	if err := store.AddDraft(KnowledgeEntry{Title: "支付回调规则", Content: "回调必须幂等", Project: "停车平台", Kind: "business_rule", CanonicalKey: "payment.idempotency", Domain: "支付与财务", Invariants: "回调必须幂等", Tags: []string{"支付", "幂等"}, SourceKeys: []string{"bug-1/flow-1"}}); err != nil {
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

func TestKnowledgeStoreUsesExplicitDBPath(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "shared", KnowledgeDBName)
	store := KnowledgeStore{DBPath: path}
	if err := store.AddDraft(KnowledgeEntry{ID: "shared-1", Project: "项目", Content: "共享知识"}); err != nil {
		t.Fatal(err)
	}
	if _, err := filepath.Abs(path); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("shared database was not created: %v", err)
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

func TestKnowledgeValidationAndRecallWeighting(t *testing.T) {
	store := KnowledgeStore{ProjectDir: t.TempDir()}
	if err := store.AddDraft(KnowledgeEntry{Content: "无项目", Evidence: 0, Confidence: 0}); err == nil || !strings.Contains(err.Error(), "项目") {
		t.Fatalf("missing project validation = %v", err)
	}
	if err := store.AddDraft(KnowledgeEntry{Project: "项目", Content: "证据越界", Evidence: 4}); err == nil || !strings.Contains(err.Error(), "证据等级") {
		t.Fatalf("evidence validation = %v", err)
	}
	if err := store.AddDraft(KnowledgeEntry{Project: "项目", Content: "置信度越界", Confidence: 101}); err == nil || !strings.Contains(err.Error(), "置信度") {
		t.Fatalf("confidence validation = %v", err)
	}
	if err := store.AddDraft(KnowledgeEntry{ID: "high-trust", Project: "别的项目", Content: "无关内容", Kind: "business_rule", CanonicalKey: "other.rule", Domain: "其他", Invariants: "无关内容", Evidence: 3, Confidence: 100, ReuseCount: 20, SourceKeys: []string{"doc"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetStatus("high-trust", KnowledgeApproved); err != nil {
		t.Fatal(err)
	}
	if got, err := store.Recall("目标项目", nil, "目标关键词", 10); err != nil || len(got) != 0 {
		t.Fatalf("unrelated high-trust entry recalled: %+v, %v", got, err)
	}
	if score, reasons := scoreKnowledge(KnowledgeEntry{Evidence: 3, Confidence: 80, ReuseCount: 9, ConflictCount: 1}, true, true, true); score != 2+2+4+3.6+1.6+0.9-4 {
		t.Fatalf("score = %v, reasons = %v", score, reasons)
	}
}

func TestKnowledgeApprovalValidatesQualityFields(t *testing.T) {
	store := KnowledgeStore{ProjectDir: t.TempDir()}
	if err := store.AddDraft(KnowledgeEntry{ID: "k1", Project: "项目", Content: "规则", Kind: "business_rule", CanonicalKey: "payment.idempotency", Domain: "支付与财务", Invariants: "回调必须幂等", Evidence: 1, Confidence: 40, SourceKeys: []string{"doc.md:1"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetStatus("k1", KnowledgeApproved); err != nil {
		t.Fatal(err)
	}
}

func TestKnowledgeAuditConflictOverridesSupport(t *testing.T) {
	store := KnowledgeStore{ProjectDir: t.TempDir()}
	if err := store.AddDraft(KnowledgeEntry{ID: "conflict", Project: "项目", Content: "回调必须幂等", Kind: "business_rule", CanonicalKey: "payment.idempotency", Domain: "支付与财务", Invariants: "回调必须幂等", Evidence: 3, Confidence: 100, ConflictCount: 1, SourceKeys: []string{"doc"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetStatus("conflict", KnowledgeApproved); err != nil {
		t.Fatal(err)
	}
	findings, err := store.AuditCriteria([]AuditCriterion{{ID: "criterion", Project: "项目", Text: "回调必须幂等"}}, 3)
	if err != nil || len(findings) != 1 {
		t.Fatalf("findings = %+v, err = %v", findings, err)
	}
	if findings[0].Status != "conflict" {
		t.Fatalf("status = %q, want conflict", findings[0].Status)
	}
}

func TestCuratedKnowledgeCardsAreStructuredAndPromptReady(t *testing.T) {
	cards := CuratedKnowledgeCards()
	if len(cards) < 10 {
		t.Fatalf("curated cards = %d, want a useful baseline", len(cards))
	}
	seen := map[string]bool{}
	for _, card := range cards {
		if card.CanonicalKey == "" || card.Domain == "" || card.Invariants == "" || card.Authority < 4 || card.Status != "" {
			t.Fatalf("card is not structured for review: %+v", card)
		}
		if seen[card.CanonicalKey] {
			t.Fatalf("duplicate canonical key %q", card.CanonicalKey)
		}
		seen[card.CanonicalKey] = true
	}
	store := KnowledgeStore{ProjectDir: t.TempDir()}
	for _, card := range cards {
		if err := store.UpsertApproved(card); err != nil {
			t.Fatal(err)
		}
	}
	ctx, err := store.BuildContext(KnowledgeQuery{Project: "智慧停车平台", Query: "PayOrder 支付回调 退款"}, 12)
	if err != nil {
		t.Fatal(err)
	}
	if len(ctx.HardConstraints) == 0 {
		t.Fatal("pay-order query returned no hard constraints")
	}
	prompt := KnowledgePromptContext(ctx)
	for _, want := range []string{"硬约束与状态规则", "PayOrder", "支付回调", "证据"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("knowledge prompt missing %q: %s", want, prompt)
		}
	}
}

func TestExtractKnowledgeCandidatesSplitsExplicitRules(t *testing.T) {
	got := ExtractKnowledgeCandidates("智慧停车平台", "支付回调分析", "- 回调必须幂等\n- 失败不得确认消息\n- 说明性段落", []string{"doc.md:1"})
	if len(got) != 2 {
		t.Fatalf("candidates = %#v", got)
	}
	if got[0].Domain != "支付与财务" || got[0].Evidence != 1 || got[0].Status != "" {
		t.Fatalf("candidate metadata = %#v", got[0])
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
