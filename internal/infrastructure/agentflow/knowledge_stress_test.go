package agentflow

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestKnowledgeHub1000CrossDomain 是隔离的本机压力验收项目：数据只在 t.TempDir，
// 不访问真实禅道、不启动真实 CLI，也不碰用户项目仓库。
func TestKnowledgeHub1000CrossDomain(t *testing.T) {
	root := t.TempDir()
	store := KnowledgeStore{ProjectDir: root}
	domains := []string{"身份权限", "订单支付", "库存履约", "财务对账", "客户服务", "内容审核", "数据报表", "设备运维"}
	projects := []string{"流程中枢压力项目", "跨业务订单平台", "多租户服务平台", "数据治理平台"}
	start := time.Now()
	entries := make([]KnowledgeEntry, 0, 1200)
	for i := 0; i < 1200; i++ {
		domain := domains[i%len(domains)]
		project := projects[i%len(projects)]
		tag := strings.ReplaceAll(domain, "业务", "")
		status := KnowledgeDraft
		if i%4 != 0 {
			status = KnowledgeApproved
		}
		entries = append(entries, KnowledgeEntry{ID: fmt.Sprintf("stress-%04d", i), Title: fmt.Sprintf("%s 规则 %04d", domain, i), Content: fmt.Sprintf("%s 场景的业务规则：请求必须幂等，状态变化保留证据，失败后允许安全重试。变体 %d", domain, i), Project: project, Kind: "business_rule", Status: status, CanonicalKey: fmt.Sprintf("stress.%04d", i), Domain: domain, Invariants: "请求必须幂等，失败后允许安全重试", Tags: []string{tag, fmt.Sprintf("scenario-%02d", i%24)}, SourceKeys: []string{fmt.Sprintf("task-%d/flow-%d", i%4, i)}, Evidence: i % 4, Confidence: 45 + i%56, ReuseCount: i % 9, SuccessCount: i % 7, ConflictCount: stressBoolToInt(i%37 == 0)})
	}
	if err := store.addDrafts(entries, false); err != nil {
		t.Fatalf("batch insert: %v", err)
	}
	// Keep the same approved/draft distribution without opening and migrating
	// one SQLite connection per entry.
	db, err := store.open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`UPDATE knowledge_entries SET status=? WHERE id LIKE 'stress-%' AND CAST(substr(id, 8) AS INTEGER) % 4 != 0`, KnowledgeApproved)
	_ = db.Close()
	if err != nil {
		t.Fatalf("batch approve: %v", err)
	}
	for batch := 0; batch < 32; batch++ {
		keys := make([]string, 0, 24)
		for j := 0; j < 24; j++ {
			keys = append(keys, fmt.Sprintf("task-%d/flow-%d", (batch+j)%4, batch*24+j))
		}
		session := AnalysisSession{ID: fmt.Sprintf("session-%03d", batch), Project: projects[batch%len(projects)], Status: "completed", PromptVersion: "analysis-v1", PromptDigest: fmt.Sprintf("digest-%03d", batch), Prompt: "bounded structured prompt", Result: "domain insights and audit findings", FlowKeys: keys, CreatedAt: time.Now(), FinishedAt: time.Now()}
		if err := store.SaveAnalysisSession(session); err != nil {
			t.Fatalf("save session %d: %v", batch, err)
		}
		candidates, err := store.Recall(session.Project, []string{domains[batch%len(domains)]}, "幂等", 20)
		if err != nil {
			t.Fatalf("recall %d: %v", batch, err)
		}
		if len(candidates) > 0 {
			selected := []string{candidates[0].Entry.ID}
			if err := store.RecordRetrieval(session.ID, candidates, selected); err != nil {
				t.Fatal(err)
			}
		}
		criteria := []AuditCriterion{{ID: fmt.Sprintf("criterion-%03d-a", batch), Text: domains[batch%len(domains)] + " 请求幂等", Project: session.Project, Tags: []string{domains[batch%len(domains)]}}, {ID: fmt.Sprintf("criterion-%03d-b", batch), Text: "外部业务未定义的人工决策规则", Project: session.Project}}
		findings, err := store.AuditCriteria(criteria, 12)
		if err != nil {
			t.Fatalf("audit %d: %v", batch, err)
		}
		if err := store.RecordAudit(session.ID, findings); err != nil {
			t.Fatal(err)
		}
	}
	stats, err := store.DatabaseStats()
	if err != nil {
		t.Fatal(err)
	}
	if stats["knowledge_entries"] != 1200 || stats["analysis_sessions"] != 32 || stats["audit_criteria"] != 64 || stats["retrieval_events"] == 0 {
		t.Fatalf("unexpected stress data counts: %#v", stats)
	}
	if elapsed := time.Since(start); elapsed > 90*time.Second {
		t.Fatalf("1200 knowledge entries + audit workload took %s", elapsed)
	}
	t.Logf("stress rows=%v elapsed=%s db=%s", stats, time.Since(start), store.dbPath())
}

func stressBoolToInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
