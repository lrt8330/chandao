package agentflow

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"chandao/zentaotray/internal/infrastructure/gitrepo"
)

func TestKnowledgeBudgetKeepsWholeCards(t *testing.T) {
	risk := KnowledgeCandidate{Entry: KnowledgeEntry{ID: "risk-1", Title: "冲突待核实", Content: "风险内容"}}
	large := KnowledgeCandidate{Entry: KnowledgeEntry{Title: "超长规则", Exceptions: strings.Repeat("场", maxKnowledgeContextBytes)}}
	small := KnowledgeCandidate{Entry: KnowledgeEntry{Title: "短规则", SourceKeys: []string{"source.md:8"}}}
	text := KnowledgePromptContext(KnowledgeContext{HardConstraints: []KnowledgeCandidate{large, small}, Risks: []KnowledgeCandidate{risk}})
	if !utf8.ValidString(text) || len(text) > maxKnowledgeContextBytes || strings.Contains(text, "超长规则") || !strings.Contains(text, "风险内容") || !strings.Contains(text, "source.md:8") || !strings.Contains(text, "省略") {
		t.Fatal("invalid prompt budget")
	}
}

func TestParkingTaskKnowledgeSelection(t *testing.T) {
	store := KnowledgeStore{ProjectDir: t.TempDir()}
	if _, err := store.SeedCuratedKnowledge(); err != nil {
		t.Fatal(err)
	}
	const page = " Parking.Web/Views/ParkOrder/PayOrderDetail.cshtml "
	for _, tc := range []struct{ name, body, want string }{
		{"核对欠费订单的停车时长截止点", "分析任务。针对" + page + "，核对状态 204 的出场时间和在场订单的当前时间。给出一个跨天样例和验收依据。", "sp-v54-outtime-display"},
		{"核对收费详情中优惠券的单位", "分析任务。检查" + page + "，列出优惠券类型 101、102、103、104 对应展示单位，并指出哪些结论仅由页面证实。", "sp-v54-coupon-display-unit"},
		{"核对取消按钮的界面文案", "分析任务。定位" + page + "中的取消按钮，说明把标签改为“返回”的最小变更及验证方式。", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, err := store.BuildContext(KnowledgeQuery{Project: "智慧停车平台", TargetVersion: "v5.4", Query: tc.name + " " + tc.body, Tags: []string{"task", "doing"}}, 24)
			if err != nil {
				t.Fatal(err)
			}
			text, ids := renderKnowledgeContext(ctx)
			if strings.Join(ids, ",") != tc.want || (tc.want == "") != (text == "") {
				t.Fatalf("selected %v, want %q", ids, tc.want)
			}
		})
	}
}

func TestPromptCompetingStateCards(t *testing.T) {
	store := KnowledgeStore{ProjectDir: t.TempDir()}
	for _, e := range []KnowledgeEntry{
		{ID: "general", Invariants: "出场时间按本地时间显示", Tags: []string{"出场时间"}, Authority: 5},
		{ID: "200", Invariants: "状态200隐藏出场时间", Tags: []string{"出场时间"}},
		{ID: "204", Invariants: "状态 204 展示出场时间", Tags: []string{"出场时间", "204"}},
		{ID: "coupon", Invariants: "优惠券必须显示单位", Tags: []string{"task", "doing"}},
	} {
		e.Project, e.Kind, e.VersionScope = "停车", "business_rule", "v5.4"
		if err := store.UpsertApproved(e); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		query string
		want  []string
	}{
		{"核对状态204的出场时间", []string{"204", "general"}},
		{"状态200和204的出场时间", []string{"200", "204", "general"}},
		{"状态 200 的出场时间", []string{"200", "general"}},
		{"task #12045 doing，仅改按钮文案", nil},
	} {
		t.Run(tc.query, func(t *testing.T) {
			ctx, err := store.BuildContext(KnowledgeQuery{Project: "停车", TargetVersion: "v5.4", Tags: []string{"task", "doing"}, Query: tc.query}, 24)
			if err != nil {
				t.Fatal(err)
			}
			_, ids := renderKnowledgeContext(ctx)
			if len(ids) != len(tc.want) {
				t.Fatalf("入选 %v，期望 %v", ids, tc.want)
			}
			for index, id := range tc.want {
				if !slices.Contains(ids, id) {
					t.Fatalf("入选 %v，缺少 %s", ids, id)
				}
				if id == "general" && index > 0 && !slices.Contains(tc.want[:index], ids[0]) {
					t.Fatalf("通用卡排在专用卡前面：%v", ids)
				}
			}
			if len(tc.want) > 1 && tc.want[0] == "204" && ids[0] != "204" {
				t.Fatalf("明确状态 204 的专用卡没有排首位：%v", ids)
			}
		})
	}
}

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
	ctx, err := store.BuildContext(KnowledgeQuery{Project: "智慧停车平台", Query: "PayOrder 支付回调 退款", TargetVersion: "v5.5"}, 12)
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

func TestArchiveKnowledgeReviewAndReuse(t *testing.T) {
	store := KnowledgeStore{ProjectDir: t.TempDir()}
	f := Flow{Store: Store{Root: t.TempDir()}, KnowledgeStore: &store}
	const rule = "优惠券类型 102 的展示单位必须为元"
	r := Record{ID: "r1", ItemType: "task", ItemID: "12", Title: "核对收费详情", Project: "停车", TargetVersion: "v5.4", Stage: StageResultReview,
		Plan: Plan{Acceptance: []string{rule, rule, "优惠券测试必须通过"}}, FinalVerify: &RunResult{OK: true, Output: "PASS", File: "verify/final.txt"},
		Steps: []Step{{Name: "execute", Changes: []gitrepo.Change{{Path: "src/price.go", Status: "M", Added: 1}}, Outcome: Outcome{Done: "- 修正规则", Verified: "- 测试通过", Deviations: "- 无", Decisions: "- 无"}}}}
	r.AcceptanceResults = []AcceptanceResult{{Criterion: rule, Status: AcceptancePassed, Evidence: "测试输出"}, {Criterion: rule, Status: AcceptancePassed, Evidence: "代码核对"}, {Criterion: "优惠券测试必须通过", Status: AcceptancePassed, Evidence: "测试输出"}}
	r, err := f.Accept(r)
	if err != nil {
		t.Fatal(err)
	}
	r, err = f.AddWriteback(r, Writeback{Kind: WritebackLocal, Summary: "仅本地归档"})
	if err != nil {
		t.Fatal(err)
	}
	// Simulate SQLite being unavailable on the first archive attempt.
	f.KnowledgeStore = &KnowledgeStore{DBPath: t.TempDir()}
	blocked, err := f.FinishWriteback(r)
	if err == nil || blocked.Stage != StageWriteback {
		t.Fatalf("blocked archive = %v, %v", blocked.Stage, err)
	}
	f.KnowledgeStore = &store
	a, err := f.FinishWriteback(blocked)
	if err != nil || a.Stage != StageArchived || len(a.KnowledgeDraftIDs) != 1 {
		t.Fatalf("archive = %v, %v, %v", a.Stage, a.KnowledgeDraftIDs, err)
	}
	entries, err := store.Load()
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries %v, %v", entries, err)
	}
	entry := entries[0]
	if entry.ID != a.KnowledgeDraftIDs[0] || entry.Content != rule || entry.Status != KnowledgeDraft || entry.VersionScope != "v5.4" || len(entry.SourceKeys) != 2 {
		t.Fatalf("draft %#v", entry)
	}
	query := KnowledgeQuery{Project: "停车", Query: "如何展示另一张优惠券的面值", TargetVersion: "v5.4"}
	check := func(n int) {
		t.Helper()
		ctx, err := store.BuildContext(query, 10)
		if err != nil || len(ctx.HardConstraints) != n || len(ctx.ReferenceRules)+len(ctx.Risks) != 0 {
			t.Fatalf("context %#v, %v", ctx, err)
		}
	}
	check(0)
	entry.Title = "已核实的券面值单位"
	if err := store.Update(entry); err != nil {
		t.Fatal(err)
	}
	if err := store.SetStatus(entry.ID, KnowledgeApproved); err != nil {
		t.Fatal(err)
	}
	check(1)
	for _, state := range []string{KnowledgeApproved, KnowledgeRejected} {
		if err := store.SetStatus(entry.ID, state); err != nil {
			t.Fatal(err)
		}
		if _, err := f.FinishWriteback(r); err != nil {
			t.Fatal(err)
		}
		entries, err = store.Load()
		if err != nil || len(entries) != 1 || entries[0].Title != entry.Title || entries[0].Status != state {
			t.Fatalf("retry overwrote review %#v, %v", entries, err)
		}
	}
	check(0)
}

func TestArchiveKnowledgeSkipsUnverifiedAndDeliveryCriteria(t *testing.T) {
	for _, tc := range []struct {
		name, criterion string
		verify          *RunResult
		want            int
	}{
		{"missing verification", "借阅凭证必须唯一", nil, 0},
		{"failed verification", "借阅凭证必须唯一", &RunResult{}, 0},
		{"build", "管理端构建和测试通过", &RunResult{OK: true}, 0},
		{"unclassified domain", "借阅凭证必须唯一", &RunResult{OK: true}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := KnowledgeStore{ProjectDir: t.TempDir()}
			f := Flow{KnowledgeStore: &store, Store: Store{Root: t.TempDir()}}
			r := Record{ID: "r1", ItemType: "task", ItemID: "t1", Stage: StageWriteback, Project: "图书馆", Title: "新建借阅", FinalVerify: tc.verify, Plan: Plan{Acceptance: []string{tc.criterion}}, Writeback: []Writeback{{Kind: WritebackLocal, Summary: "本地归档"}}}
			if _, err := f.FinishWriteback(r); err != nil {
				t.Fatal(err)
			}
			entries, err := store.Load()
			if err != nil || len(entries) != tc.want {
				t.Fatalf("entries %#v, %v", entries, err)
			}
		})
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
