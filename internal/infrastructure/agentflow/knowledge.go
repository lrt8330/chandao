package agentflow

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	_ "modernc.org/sqlite"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

const KnowledgeDBName = "业务知识库.sqlite"
const KnowledgeFileName = KnowledgeDBName
const (
	KnowledgeDraft    = "draft"
	KnowledgeApproved = "approved"
	KnowledgeRejected = "rejected"
)

// Recall scoring deliberately keeps relevance and trust separate. Relevance
// decides whether an entry is a candidate at all; these weights only rank
// candidates that match the requested project, tags, or text.
const (
	knowledgeProjectWeight   = 4.0
	knowledgeTagWeight       = 2.0
	knowledgeQueryWeight     = 3.0
	knowledgeEvidenceUnit    = 1.5
	knowledgeConfidenceUnit  = 0.01
	knowledgeReuseUnit       = 0.2
	knowledgeConflictPenalty = 2.0
	knowledgeMaxReuse        = 5
	knowledgeAuditThreshold  = 6.0
)

// KnowledgeStore persists the shared business knowledge database. ProjectDir
// remains supported for tests and legacy callers; DBPath is preferred by the
// application so all projects can use one database in the local app data dir.
type KnowledgeStore struct {
	ProjectDir string
	DBPath     string
}
type KnowledgeEntry struct {
	ID, Title, Content, Project, Kind, Status                     string
	SourceKeys, Tags                                              []string
	Evidence, Confidence, ReuseCount, SuccessCount, ConflictCount int
	CreatedAt, UpdatedAt                                          time.Time
}
type KnowledgeCandidate struct {
	Entry   KnowledgeEntry
	Score   float64
	Reasons []string
}
type AnalysisSession struct {
	ID, Project, Status, PromptVersion, PromptDigest, Prompt, Result, Error string
	FlowKeys                                                                []string
	CreatedAt, FinishedAt                                                   time.Time
}
type AuditCriterion struct {
	ID, Text, Project string
	Tags              []string
}
type AuditFinding struct {
	Criterion AuditCriterion
	Status    string
	Score     float64
	Sources   []string
	Reason    string
}

func validateKnowledgeEntry(e KnowledgeEntry) error {
	if strings.TrimSpace(e.Content) == "" {
		return errors.New("知识内容为空")
	}
	if strings.TrimSpace(e.Project) == "" {
		return errors.New("知识项目为空")
	}
	if e.Evidence < 0 || e.Evidence > 3 {
		return fmt.Errorf("证据等级必须在 0 到 3 之间")
	}
	if e.Confidence < 0 || e.Confidence > 100 {
		return fmt.Errorf("置信度必须在 0 到 100 之间")
	}
	if e.Status != "" && e.Status != KnowledgeDraft && e.Status != KnowledgeApproved && e.Status != KnowledgeRejected {
		return errors.New("无效的知识状态")
	}
	return nil
}

func (s KnowledgeStore) dbPath() string {
	if strings.TrimSpace(s.DBPath) != "" {
		return s.DBPath
	}
	return filepath.Join(s.ProjectDir, KnowledgeDBName)
}
func (s KnowledgeStore) path() string { return s.dbPath() }
func (s KnowledgeStore) open(ctx context.Context) (*sql.DB, error) {
	path := strings.TrimSpace(s.dbPath())
	if path == "" {
		return nil, errors.New("项目目录为空")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, err
	}
	if _, err = db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_meta(key TEXT PRIMARY KEY,value TEXT NOT NULL);CREATE TABLE IF NOT EXISTS knowledge_entries(id TEXT PRIMARY KEY,project TEXT NOT NULL,title TEXT NOT NULL,content TEXT NOT NULL,kind TEXT NOT NULL DEFAULT 'business_rule',status TEXT NOT NULL,evidence_level INTEGER NOT NULL DEFAULT 0,confidence INTEGER NOT NULL DEFAULT 0,reuse_count INTEGER NOT NULL DEFAULT 0,success_count INTEGER NOT NULL DEFAULT 0,conflict_count INTEGER NOT NULL DEFAULT 0,created_at TEXT NOT NULL,updated_at TEXT NOT NULL);CREATE TABLE IF NOT EXISTS knowledge_tags(entry_id TEXT NOT NULL,tag TEXT NOT NULL,PRIMARY KEY(entry_id,tag));CREATE TABLE IF NOT EXISTS knowledge_sources(entry_id TEXT NOT NULL,source_key TEXT NOT NULL,PRIMARY KEY(entry_id,source_key));CREATE TABLE IF NOT EXISTS analysis_sessions(id TEXT PRIMARY KEY,project TEXT NOT NULL,status TEXT NOT NULL,prompt_version TEXT NOT NULL,prompt_digest TEXT NOT NULL,prompt_text TEXT NOT NULL,result_text TEXT NOT NULL,error_text TEXT NOT NULL,created_at TEXT NOT NULL,finished_at TEXT NOT NULL);CREATE TABLE IF NOT EXISTS analysis_session_flows(session_id TEXT NOT NULL,flow_key TEXT NOT NULL,position INTEGER NOT NULL,PRIMARY KEY(session_id,flow_key));CREATE TABLE IF NOT EXISTS retrieval_events(id INTEGER PRIMARY KEY AUTOINCREMENT,session_id TEXT NOT NULL,entry_id TEXT NOT NULL,score REAL NOT NULL,reason TEXT NOT NULL,selected INTEGER NOT NULL,created_at TEXT NOT NULL);CREATE TABLE IF NOT EXISTS audit_criteria(id INTEGER PRIMARY KEY AUTOINCREMENT,session_id TEXT NOT NULL,criterion_key TEXT NOT NULL,text TEXT NOT NULL,status TEXT NOT NULL,score REAL NOT NULL,reason TEXT NOT NULL,sources TEXT NOT NULL);CREATE INDEX IF NOT EXISTS idx_knowledge_project_status ON knowledge_entries(project,status,updated_at DESC);CREATE INDEX IF NOT EXISTS idx_knowledge_confidence ON knowledge_entries(status,confidence DESC,evidence_level DESC);CREATE INDEX IF NOT EXISTS idx_retrieval_session ON retrieval_events(session_id,score DESC);CREATE INDEX IF NOT EXISTS idx_audit_session ON audit_criteria(session_id,id);`); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func (s KnowledgeStore) AddDraft(e KnowledgeEntry) error {
	e.Status = KnowledgeDraft
	if err := validateKnowledgeEntry(e); err != nil {
		return err
	}
	if strings.TrimSpace(e.Title) == "" {
		e.Title = "流程分析草稿"
	}
	now := time.Now()
	if strings.TrimSpace(e.ID) == "" {
		e.ID = fmt.Sprintf("knowledge-%d", now.UnixNano())
	}
	e.CreatedAt = now
	e.UpdatedAt = now
	ctx := context.Background()
	db, err := s.open(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `INSERT INTO knowledge_entries(id,project,title,content,kind,status,evidence_level,confidence,reuse_count,success_count,conflict_count,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`, e.ID, e.Project, e.Title, e.Content, e.Kind, e.Status, e.Evidence, e.Confidence, e.ReuseCount, e.SuccessCount, e.ConflictCount, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	if err != nil {
		return err
	}
	for _, tag := range unique(e.Tags) {
		if _, err := tx.ExecContext(ctx, `INSERT INTO knowledge_tags(entry_id,tag)VALUES(?,?)`, e.ID, tag); err != nil {
			return err
		}
	}
	for _, key := range unique(e.SourceKeys) {
		if _, err := tx.ExecContext(ctx, `INSERT INTO knowledge_sources(entry_id,source_key)VALUES(?,?)`, e.ID, key); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Update replaces the editable fields of an existing entry and keeps its
// counters and source links unless the caller supplies replacement sources.
func (s KnowledgeStore) Update(e KnowledgeEntry) error {
	if strings.TrimSpace(e.ID) == "" {
		return errors.New("知识条目编号为空")
	}
	if err := validateKnowledgeEntry(e); err != nil {
		return err
	}
	if e.Status != KnowledgeDraft && e.Status != KnowledgeApproved && e.Status != KnowledgeRejected {
		return errors.New("无效的知识状态")
	}
	if strings.TrimSpace(e.Title) == "" {
		e.Title = "未命名业务知识"
	}
	ctx := context.Background()
	db, err := s.open(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().Format(time.RFC3339Nano)
	result, err := tx.ExecContext(ctx, `UPDATE knowledge_entries SET project=?,title=?,content=?,kind=?,status=?,evidence_level=?,confidence=?,updated_at=? WHERE id=?`, e.Project, e.Title, e.Content, e.Kind, e.Status, e.Evidence, e.Confidence, now, e.ID)
	if err != nil {
		return err
	}
	count, _ := result.RowsAffected()
	if count == 0 {
		return errors.New("没有找到知识条目")
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM knowledge_tags WHERE entry_id=?`, e.ID); err != nil {
		return err
	}
	if e.SourceKeys != nil {
		if _, err = tx.ExecContext(ctx, `DELETE FROM knowledge_sources WHERE entry_id=?`, e.ID); err != nil {
			return err
		}
	}
	for _, tag := range unique(e.Tags) {
		if _, err = tx.ExecContext(ctx, `INSERT INTO knowledge_tags(entry_id,tag) VALUES(?,?)`, e.ID, tag); err != nil {
			return err
		}
	}
	if e.SourceKeys != nil {
		for _, key := range unique(e.SourceKeys) {
			if _, err = tx.ExecContext(ctx, `INSERT INTO knowledge_sources(entry_id,source_key) VALUES(?,?)`, e.ID, key); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}
func (s KnowledgeStore) Load() ([]KnowledgeEntry, error) {
	ctx := context.Background()
	db, err := s.open(ctx)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `SELECT id,project,title,content,kind,status,evidence_level,confidence,reuse_count,success_count,conflict_count,created_at,updated_at FROM knowledge_entries ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []KnowledgeEntry
	for rows.Next() {
		var e KnowledgeEntry
		var c, u string
		if err := rows.Scan(&e.ID, &e.Project, &e.Title, &e.Content, &e.Kind, &e.Status, &e.Evidence, &e.Confidence, &e.ReuseCount, &e.SuccessCount, &e.ConflictCount, &c, &u); err != nil {
			return nil, err
		}
		e.CreatedAt, _ = time.Parse(time.RFC3339Nano, c)
		e.UpdatedAt, _ = time.Parse(time.RFC3339Nano, u)
		e.Tags, _ = queryStrings(ctx, db, `SELECT tag FROM knowledge_tags WHERE entry_id=?`, e.ID)
		e.SourceKeys, _ = queryStrings(ctx, db, `SELECT source_key FROM knowledge_sources WHERE entry_id=?`, e.ID)
		out = append(out, e)
	}
	return out, rows.Err()
}
func queryStrings(ctx context.Context, db *sql.DB, q, id string) ([]string, error) {
	rows, err := db.QueryContext(ctx, q, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (s KnowledgeStore) SetStatus(id, status string) error {
	if status != KnowledgeApproved && status != KnowledgeRejected {
		return errors.New("无效的知识状态")
	}
	ctx := context.Background()
	db, err := s.open(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	if status == KnowledgeApproved {
		var project, title, content string
		var evidence, confidence int
		if err := db.QueryRowContext(ctx, `SELECT project,title,content,evidence_level,confidence FROM knowledge_entries WHERE id=?`, id).Scan(&project, &title, &content, &evidence, &confidence); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return errors.New("没有找到知识条目")
			}
			return err
		}
		if err := validateKnowledgeEntry(KnowledgeEntry{Project: project, Title: title, Content: content, Evidence: evidence, Confidence: confidence, Status: status}); err != nil {
			return errors.New("批准前校验失败：" + err.Error())
		}
	}
	r, err := db.ExecContext(ctx, `UPDATE knowledge_entries SET status=?,updated_at=? WHERE id=?`, status, time.Now().Format(time.RFC3339Nano), id)
	if err != nil {
		return err
	}
	n, _ := r.RowsAffected()
	if n == 0 {
		return errors.New("没有找到知识条目")
	}
	return nil
}
func (s KnowledgeStore) SaveAnalysisSession(x AnalysisSession) error {
	ctx := context.Background()
	db, err := s.open(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	if x.ID == "" {
		x.ID = fmt.Sprintf("analysis-%d", time.Now().UnixNano())
	}
	if x.CreatedAt.IsZero() {
		x.CreatedAt = time.Now()
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO analysis_sessions(id,project,status,prompt_version,prompt_digest,prompt_text,result_text,error_text,created_at,finished_at)VALUES(?,?,?,?,?,?,?,?,?,?)`, x.ID, x.Project, x.Status, x.PromptVersion, x.PromptDigest, x.Prompt, x.Result, x.Error, x.CreatedAt.Format(time.RFC3339Nano), formatTime(x.FinishedAt))
	if err != nil {
		return err
	}
	for i, key := range unique(x.FlowKeys) {
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO analysis_session_flows(session_id,flow_key,position) VALUES(?,?,?)`, x.ID, key, i); err != nil {
			return err
		}
	}
	return tx.Commit()
}
func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339Nano)
}
func unique(v []string) []string {
	m := map[string]bool{}
	o := []string{}
	for _, x := range v {
		x = strings.TrimSpace(x)
		if x != "" && !m[x] {
			m[x] = true
			o = append(o, x)
		}
	}
	sort.Strings(o)
	return o
}
func (s KnowledgeStore) Recall(project string, tags []string, query string, limit int) ([]KnowledgeCandidate, error) {
	es, err := s.Load()
	if err != nil {
		return nil, err
	}
	query = strings.ToLower(strings.TrimSpace(query))
	tm := map[string]bool{}
	for _, t := range tags {
		tm[strings.ToLower(strings.TrimSpace(t))] = true
	}
	var out []KnowledgeCandidate
	for _, e := range es {
		if e.Status != KnowledgeApproved {
			continue
		}
		c := KnowledgeCandidate{Entry: e}
		projectMatched := project != "" && strings.EqualFold(strings.TrimSpace(e.Project), strings.TrimSpace(project))
		tagMatched := false
		for _, t := range e.Tags {
			if tm[strings.ToLower(strings.TrimSpace(t))] {
				tagMatched = true
				break
			}
		}
		queryMatched := query != "" && strings.Contains(strings.ToLower(e.Title+" "+e.Content), query)
		c.Score, c.Reasons = scoreKnowledge(e, projectMatched, tagMatched, queryMatched)
		if c.Score > 0 {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b KnowledgeCandidate) int {
		if a.Score > b.Score {
			return -1
		}
		if a.Score < b.Score {
			return 1
		}
		return strings.Compare(a.Entry.UpdatedAt.String(), b.Entry.UpdatedAt.String())
	})
	if limit <= 0 || len(out) <= limit {
		return out, nil
	}
	return out[:limit], nil
}

// scoreKnowledge is the single business weighting formula used by recall and
// audit. Relevance gates are boolean so repeated tags cannot inflate a score:
//
//	relevance = project*4 + anyTag*2 + query*3
//	trust = evidenceLevel*1.5 + confidence*0.01 + min(reuse,5)*0.2 - conflicts*2
//	score = relevance + trust
//
// An entry with no relevance signal is never a candidate, even when its trust
// counters are high. Reasons include the matching signals and quality factors
// so an audit can explain why a candidate ranked where it did.
func scoreKnowledge(e KnowledgeEntry, projectMatched, tagMatched, queryMatched bool) (float64, []string) {
	relevance := 0.0
	var reasons []string
	if projectMatched {
		relevance += knowledgeProjectWeight
		reasons = append(reasons, "项目匹配")
	}
	if tagMatched {
		relevance += knowledgeTagWeight
		reasons = append(reasons, "标签匹配")
	}
	if queryMatched {
		relevance += knowledgeQueryWeight
		reasons = append(reasons, "关键词匹配")
	}
	if len(reasons) == 0 {
		return 0, nil
	}
	if e.Evidence > 0 {
		reasons = append(reasons, fmt.Sprintf("证据 +%.1f", float64(e.Evidence)*knowledgeEvidenceUnit))
	}
	if e.Confidence > 0 {
		reasons = append(reasons, fmt.Sprintf("置信度 +%.2f", float64(e.Confidence)*knowledgeConfidenceUnit))
	}
	if reuse := minInt(e.ReuseCount, knowledgeMaxReuse); reuse > 0 {
		reasons = append(reasons, fmt.Sprintf("复用 +%.1f", float64(reuse)*knowledgeReuseUnit))
	}
	if e.ConflictCount > 0 {
		reasons = append(reasons, fmt.Sprintf("冲突 −%.1f", float64(e.ConflictCount)*knowledgeConflictPenalty))
	}
	return relevance + float64(e.Evidence)*knowledgeEvidenceUnit + float64(e.Confidence)*knowledgeConfidenceUnit + float64(minInt(e.ReuseCount, knowledgeMaxReuse))*knowledgeReuseUnit - float64(e.ConflictCount)*knowledgeConflictPenalty, reasons
}

func (s KnowledgeStore) RecordRetrieval(sessionID string, candidates []KnowledgeCandidate, selectedIDs []string) error {
	ctx := context.Background()
	db, err := s.open(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().Format(time.RFC3339Nano)
	selected := map[string]bool{}
	for _, id := range selectedIDs {
		selected[id] = true
	}
	for _, candidate := range candidates {
		reason := strings.Join(candidate.Reasons, "、")
		if _, err := tx.ExecContext(ctx, `INSERT INTO retrieval_events(session_id,entry_id,score,reason,selected,created_at) VALUES(?,?,?,?,?,?)`, sessionID, candidate.Entry.ID, candidate.Score, reason, boolInt(selected[candidate.Entry.ID]), now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func (s KnowledgeStore) RecordAudit(sessionID string, findings []AuditFinding) error {
	ctx := context.Background()
	db, err := s.open(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, finding := range findings {
		sources, _ := json.Marshal(finding.Sources)
		if _, err := tx.ExecContext(ctx, `INSERT INTO audit_criteria(session_id,criterion_key,text,status,score,reason,sources) VALUES(?,?,?,?,?,?,?)`, sessionID, finding.Criterion.ID, finding.Criterion.Text, finding.Status, finding.Score, finding.Reason, string(sources)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s KnowledgeStore) DatabaseStats() (map[string]int64, error) {
	ctx := context.Background()
	db, err := s.open(ctx)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	stats := map[string]int64{}
	for _, table := range []string{"knowledge_entries", "knowledge_tags", "knowledge_sources", "analysis_sessions", "analysis_session_flows", "retrieval_events", "audit_criteria"} {
		var n int64
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&n); err != nil {
			return nil, err
		}
		stats[table] = n
	}
	return stats, nil
}
func (s KnowledgeStore) AuditCriteria(cs []AuditCriterion, limit int) ([]AuditFinding, error) {
	var out []AuditFinding
	for _, c := range cs {
		xs, err := s.Recall(c.Project, c.Tags, c.Text, limit)
		if err != nil {
			return nil, err
		}
		f := AuditFinding{Criterion: c, Status: "insufficient", Reason: "没有找到已批准且有足够相关性的业务知识"}
		for _, x := range xs {
			if x.Entry.ConflictCount > 0 {
				f.Status = "conflict"
				f.Reason = "召回到存在冲突记录的知识条目"
			} else if f.Status != "conflict" && x.Score >= knowledgeAuditThreshold {
				f.Status = "supported"
				f.Reason = strings.Join(x.Reasons, "、")
			}
			if x.Score > f.Score {
				f.Score = x.Score
			}
			f.Sources = append(f.Sources, x.Entry.ID)
		}
		out = append(out, f)
	}
	return out, nil
}
func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
