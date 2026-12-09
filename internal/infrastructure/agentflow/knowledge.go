package agentflow

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"go/version"
	_ "modernc.org/sqlite"
	"os"
	"path/filepath"
	"regexp"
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

const (
	KnowledgeLifecycleCurrent    = "current"
	KnowledgeLifecycleHistorical = "historical"
	KnowledgeLifecycleSuperseded = "superseded"
	KnowledgeLifecycleUnknown    = "unknown"
)

// Recall scoring deliberately keeps relevance and trust separate. Relevance
// decides whether an entry is a candidate at all; these weights only rank
// candidates that match the requested project, tags, or text.
const (
	knowledgeProjectWeight     = 2.0
	knowledgeDomainWeight      = 4.0
	knowledgeKindWeight        = 2.5
	knowledgeTagWeight         = 2.0
	knowledgeQueryWeight       = 4.0
	knowledgeAuthorityUnit     = 1.2
	knowledgeEvidenceUnit      = 1.2
	knowledgeConfidenceUnit    = 0.02
	knowledgeSuccessRateUnit   = 1.5
	knowledgeReuseUnit         = 0.1
	knowledgePriorityUnit      = 0.8
	knowledgeConflictPenalty   = 4.0
	knowledgeHistoricalPenalty = 5.0
	knowledgeMaxReuse          = 10
	knowledgeAuditThreshold    = 8.0
)

// KnowledgeStore persists the shared business knowledge database. ProjectDir
// remains supported for tests and legacy callers; DBPath is preferred by the
// application so all projects can use one database in the local app data dir.
type KnowledgeStore struct {
	ProjectDir string
	DBPath     string
}
type KnowledgeEntry struct {
	ID, Title, Content, Project, Kind, Status                                          string
	CanonicalKey, Domain, Scenario                                                     string
	Actors, Trigger, Preconditions, Invariants, Actions, Exceptions                    string
	StateFrom, StateTo, AppliesTo, VersionScope, Lifecycle                             string
	ConflictGroup                                                                      string
	SourceKeys, Tags                                                                   []string
	Evidence, Confidence, Authority, Priority, ReuseCount, SuccessCount, ConflictCount int
	CreatedAt, UpdatedAt                                                               time.Time
}
type KnowledgeCandidate struct {
	stateMatched bool
	Entry        KnowledgeEntry
	Score        float64
	Reasons      []string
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

type KnowledgeQuery struct {
	TargetVersion                   string
	forPrompt                       bool
	Project, Domain, Kind, Scenario string
	Tags                            []string
	Query                           string
}

type KnowledgeContext struct {
	HardConstraints []KnowledgeCandidate
	ReferenceRules  []KnowledgeCandidate
	Risks           []KnowledgeCandidate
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
	if e.Authority < 0 || e.Authority > 5 {
		return errors.New("权威等级必须在 0 到 5 之间")
	}
	if e.Priority < 0 || e.Priority > 5 {
		return errors.New("业务优先级必须在 0 到 5 之间")
	}
	return nil
}

func validateKnowledgeApproval(e KnowledgeEntry) error {
	if err := validateKnowledgeEntry(e); err != nil {
		return err
	}
	if strings.TrimSpace(e.CanonicalKey) == "" {
		return errors.New("批准前必须填写规范化知识键")
	}
	if strings.TrimSpace(e.Domain) == "" || strings.TrimSpace(e.Domain) == "待分类" {
		return errors.New("批准前必须完成业务域分类")
	}
	if len(e.SourceKeys) == 0 {
		return errors.New("批准前必须保留证据来源")
	}
	if e.Kind == "business_rule" || e.Kind == "state_machine" || e.Kind == "data_contract" || e.Kind == "integration_contract" {
		if strings.TrimSpace(e.Invariants) == "" {
			return errors.New("批准前必须填写硬约束或状态规则")
		}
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
	if _, err = db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_meta(key TEXT PRIMARY KEY,value TEXT NOT NULL);CREATE TABLE IF NOT EXISTS knowledge_entries(id TEXT PRIMARY KEY,project TEXT NOT NULL,title TEXT NOT NULL,content TEXT NOT NULL,kind TEXT NOT NULL DEFAULT 'business_rule',status TEXT NOT NULL,evidence_level INTEGER NOT NULL DEFAULT 0,confidence INTEGER NOT NULL DEFAULT 0,authority INTEGER NOT NULL DEFAULT 0,priority INTEGER NOT NULL DEFAULT 0,canonical_key TEXT NOT NULL DEFAULT '',domain TEXT NOT NULL DEFAULT '',scenario TEXT NOT NULL DEFAULT '',actors TEXT NOT NULL DEFAULT '',trigger_text TEXT NOT NULL DEFAULT '',preconditions TEXT NOT NULL DEFAULT '',invariants TEXT NOT NULL DEFAULT '',actions TEXT NOT NULL DEFAULT '',exceptions TEXT NOT NULL DEFAULT '',state_from TEXT NOT NULL DEFAULT '',state_to TEXT NOT NULL DEFAULT '',applies_to TEXT NOT NULL DEFAULT '',version_scope TEXT NOT NULL DEFAULT '',lifecycle TEXT NOT NULL DEFAULT 'unknown',conflict_group TEXT NOT NULL DEFAULT '',reuse_count INTEGER NOT NULL DEFAULT 0,success_count INTEGER NOT NULL DEFAULT 0,conflict_count INTEGER NOT NULL DEFAULT 0,created_at TEXT NOT NULL,updated_at TEXT NOT NULL);CREATE TABLE IF NOT EXISTS knowledge_tags(entry_id TEXT NOT NULL,tag TEXT NOT NULL,PRIMARY KEY(entry_id,tag));CREATE TABLE IF NOT EXISTS knowledge_sources(entry_id TEXT NOT NULL,source_key TEXT NOT NULL,PRIMARY KEY(entry_id,source_key));CREATE TABLE IF NOT EXISTS analysis_sessions(id TEXT PRIMARY KEY,project TEXT NOT NULL,status TEXT NOT NULL,prompt_version TEXT NOT NULL,prompt_digest TEXT NOT NULL,prompt_text TEXT NOT NULL,result_text TEXT NOT NULL,error_text TEXT NOT NULL,created_at TEXT NOT NULL,finished_at TEXT NOT NULL);CREATE TABLE IF NOT EXISTS analysis_session_flows(session_id TEXT NOT NULL,flow_key TEXT NOT NULL,position INTEGER NOT NULL,PRIMARY KEY(session_id,flow_key));CREATE TABLE IF NOT EXISTS retrieval_events(id INTEGER PRIMARY KEY AUTOINCREMENT,session_id TEXT NOT NULL,entry_id TEXT NOT NULL,score REAL NOT NULL,reason TEXT NOT NULL,selected INTEGER NOT NULL,created_at TEXT NOT NULL);CREATE TABLE IF NOT EXISTS audit_criteria(id INTEGER PRIMARY KEY AUTOINCREMENT,session_id TEXT NOT NULL,criterion_key TEXT NOT NULL,text TEXT NOT NULL,status TEXT NOT NULL,score REAL NOT NULL,reason TEXT NOT NULL,sources TEXT NOT NULL);CREATE INDEX IF NOT EXISTS idx_knowledge_project_status ON knowledge_entries(project,status,updated_at DESC);CREATE INDEX IF NOT EXISTS idx_knowledge_confidence ON knowledge_entries(status,confidence DESC,evidence_level DESC);CREATE INDEX IF NOT EXISTS idx_retrieval_session ON retrieval_events(session_id,score DESC);CREATE INDEX IF NOT EXISTS idx_audit_session ON audit_criteria(session_id,id);`); err != nil {
		db.Close()
		return nil, err
	}
	if err := ensureKnowledgeColumns(ctx, db); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_knowledge_canonical ON knowledge_entries(canonical_key,status,authority DESC);CREATE INDEX IF NOT EXISTS idx_knowledge_domain ON knowledge_entries(domain,status,updated_at DESC);`); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func ensureKnowledgeColumns(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, `PRAGMA table_info(knowledge_entries)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	known := map[string]bool{}
	for rows.Next() {
		var cid int
		var name, typ string
		var notNull, pk int
		var def any
		if err := rows.Scan(&cid, &name, &typ, &notNull, &def, &pk); err != nil {
			return err
		}
		known[name] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	columns := map[string]string{
		"authority": "INTEGER NOT NULL DEFAULT 0", "priority": "INTEGER NOT NULL DEFAULT 0",
		"canonical_key": "TEXT NOT NULL DEFAULT ''", "domain": "TEXT NOT NULL DEFAULT ''", "scenario": "TEXT NOT NULL DEFAULT ''",
		"actors": "TEXT NOT NULL DEFAULT ''", "trigger_text": "TEXT NOT NULL DEFAULT ''", "preconditions": "TEXT NOT NULL DEFAULT ''",
		"invariants": "TEXT NOT NULL DEFAULT ''", "actions": "TEXT NOT NULL DEFAULT ''", "exceptions": "TEXT NOT NULL DEFAULT ''",
		"state_from": "TEXT NOT NULL DEFAULT ''", "state_to": "TEXT NOT NULL DEFAULT ''", "applies_to": "TEXT NOT NULL DEFAULT ''",
		"version_scope": "TEXT NOT NULL DEFAULT ''", "lifecycle": "TEXT NOT NULL DEFAULT 'unknown'", "conflict_group": "TEXT NOT NULL DEFAULT ''",
	}
	for name, definition := range columns {
		if !known[name] {
			if _, err := db.ExecContext(ctx, `ALTER TABLE knowledge_entries ADD COLUMN `+name+` `+definition); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s KnowledgeStore) AddDraft(e KnowledgeEntry) error {
	return s.addDrafts([]KnowledgeEntry{e}, false)
}

func (s KnowledgeStore) addDrafts(entries []KnowledgeEntry, skipExisting bool) error {
	if len(entries) == 0 {
		return nil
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
	for _, e := range entries {
		if err := insertDraft(ctx, tx, e, skipExisting); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func insertDraft(ctx context.Context, tx *sql.Tx, e KnowledgeEntry, skipExisting bool) error {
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
	query := `INSERT INTO knowledge_entries(id,project,title,content,kind,status,evidence_level,confidence,authority,priority,canonical_key,domain,scenario,actors,trigger_text,preconditions,invariants,actions,exceptions,state_from,state_to,applies_to,version_scope,lifecycle,conflict_group,reuse_count,success_count,conflict_count,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`
	if skipExisting {
		query += " ON CONFLICT(id) DO NOTHING"
	}
	result, err := tx.ExecContext(ctx, query, e.ID, e.Project, e.Title, e.Content, e.Kind, e.Status, e.Evidence, e.Confidence, e.Authority, e.Priority, e.CanonicalKey, e.Domain, e.Scenario, e.Actors, e.Trigger, e.Preconditions, e.Invariants, e.Actions, e.Exceptions, e.StateFrom, e.StateTo, e.AppliesTo, e.VersionScope, e.Lifecycle, e.ConflictGroup, e.ReuseCount, e.SuccessCount, e.ConflictCount, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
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
	return nil
}

// sqlExecer 是一次写入需要的能力：*sql.DB 与 *sql.Tx 都满足，播种时才能
// 把所有卡片放进同一个事务，而不是每张卡开关一次数据库。
type sqlExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func (s KnowledgeStore) UpsertApproved(e KnowledgeEntry) error {
	ctx := context.Background()
	db, err := s.open(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	return upsertApproved(ctx, db, e)
}

// upsertApproved 写一张已审核卡片。调用方负责连接与事务：单条写入自己开库，
// 播种则共用一个事务，避免每条语句各自提交一次。
func upsertApproved(ctx context.Context, db sqlExecer, e KnowledgeEntry) error {
	e.Status = KnowledgeApproved
	if e.Lifecycle == "" {
		e.Lifecycle = KnowledgeLifecycleCurrent
	}
	if strings.TrimSpace(e.Content) == "" {
		e.Content = strings.TrimSpace(strings.Join([]string{e.Invariants, e.Actions, e.Exceptions}, "\n"))
	}
	if err := validateKnowledgeEntry(e); err != nil {
		return err
	}
	now := time.Now().Format(time.RFC3339Nano)
	_, err := db.ExecContext(ctx, `INSERT INTO knowledge_entries(id,project,title,content,kind,status,evidence_level,confidence,authority,priority,canonical_key,domain,scenario,actors,trigger_text,preconditions,invariants,actions,exceptions,state_from,state_to,applies_to,version_scope,lifecycle,conflict_group,reuse_count,success_count,conflict_count,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET project=excluded.project,title=excluded.title,content=excluded.content,kind=excluded.kind,status=excluded.status,evidence_level=excluded.evidence_level,confidence=excluded.confidence,authority=excluded.authority,priority=excluded.priority,canonical_key=excluded.canonical_key,domain=excluded.domain,scenario=excluded.scenario,actors=excluded.actors,trigger_text=excluded.trigger_text,preconditions=excluded.preconditions,invariants=excluded.invariants,actions=excluded.actions,exceptions=excluded.exceptions,state_from=excluded.state_from,state_to=excluded.state_to,applies_to=excluded.applies_to,version_scope=excluded.version_scope,lifecycle=excluded.lifecycle,conflict_group=excluded.conflict_group,updated_at=excluded.updated_at`, e.ID, e.Project, e.Title, e.Content, e.Kind, e.Status, e.Evidence, e.Confidence, e.Authority, e.Priority, e.CanonicalKey, e.Domain, e.Scenario, e.Actors, e.Trigger, e.Preconditions, e.Invariants, e.Actions, e.Exceptions, e.StateFrom, e.StateTo, e.AppliesTo, e.VersionScope, e.Lifecycle, e.ConflictGroup, e.ReuseCount, e.SuccessCount, e.ConflictCount, now, now)
	if err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM knowledge_tags WHERE entry_id=?`, e.ID); err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM knowledge_sources WHERE entry_id=?`, e.ID); err != nil {
		return err
	}
	for _, tag := range unique(e.Tags) {
		if _, err := db.ExecContext(ctx, `INSERT OR REPLACE INTO knowledge_tags(entry_id,tag) VALUES(?,?)`, e.ID, tag); err != nil {
			return err
		}
	}
	for _, source := range unique(e.SourceKeys) {
		if _, err := db.ExecContext(ctx, `INSERT OR REPLACE INTO knowledge_sources(entry_id,source_key) VALUES(?,?)`, e.ID, source); err != nil {
			return err
		}
	}
	return nil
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
	var currentStatus string
	if err := tx.QueryRowContext(ctx, `SELECT status FROM knowledge_entries WHERE id=?`, e.ID).Scan(&currentStatus); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errors.New("没有找到知识条目")
		}
		return err
	}
	if currentStatus == KnowledgeApproved {
		e.Status = KnowledgeDraft
	}
	now := time.Now().Format(time.RFC3339Nano)
	result, err := tx.ExecContext(ctx, `UPDATE knowledge_entries SET project=?,title=?,content=?,kind=?,status=?,evidence_level=?,confidence=?,authority=?,priority=?,canonical_key=?,domain=?,scenario=?,actors=?,trigger_text=?,preconditions=?,invariants=?,actions=?,exceptions=?,state_from=?,state_to=?,applies_to=?,version_scope=?,lifecycle=?,conflict_group=?,updated_at=? WHERE id=?`, e.Project, e.Title, e.Content, e.Kind, e.Status, e.Evidence, e.Confidence, e.Authority, e.Priority, e.CanonicalKey, e.Domain, e.Scenario, e.Actors, e.Trigger, e.Preconditions, e.Invariants, e.Actions, e.Exceptions, e.StateFrom, e.StateTo, e.AppliesTo, e.VersionScope, e.Lifecycle, e.ConflictGroup, now, e.ID)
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
	rows, err := db.QueryContext(ctx, `SELECT id,project,title,content,kind,status,evidence_level,confidence,authority,priority,canonical_key,domain,scenario,actors,trigger_text,preconditions,invariants,actions,exceptions,state_from,state_to,applies_to,version_scope,lifecycle,conflict_group,reuse_count,success_count,conflict_count,created_at,updated_at FROM knowledge_entries ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []KnowledgeEntry
	for rows.Next() {
		var e KnowledgeEntry
		var c, u string
		if err := rows.Scan(&e.ID, &e.Project, &e.Title, &e.Content, &e.Kind, &e.Status, &e.Evidence, &e.Confidence, &e.Authority, &e.Priority, &e.CanonicalKey, &e.Domain, &e.Scenario, &e.Actors, &e.Trigger, &e.Preconditions, &e.Invariants, &e.Actions, &e.Exceptions, &e.StateFrom, &e.StateTo, &e.AppliesTo, &e.VersionScope, &e.Lifecycle, &e.ConflictGroup, &e.ReuseCount, &e.SuccessCount, &e.ConflictCount, &c, &u); err != nil {
			return nil, err
		}
		e.CreatedAt, _ = time.Parse(time.RFC3339Nano, c)
		e.UpdatedAt, _ = time.Parse(time.RFC3339Nano, u)
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Load the many-to-many data in two passes. The old per-entry queries made
	// opening the 3k+ item knowledge page an N+1 SQLite workload.
	if err := loadKnowledgeStrings(ctx, db, out, "knowledge_tags", "tag", func(e *KnowledgeEntry, value string) { e.Tags = append(e.Tags, value) }); err != nil {
		return nil, err
	}
	if err := loadKnowledgeStrings(ctx, db, out, "knowledge_sources", "source_key", func(e *KnowledgeEntry, value string) { e.SourceKeys = append(e.SourceKeys, value) }); err != nil {
		return nil, err
	}
	return out, nil
}

func loadKnowledgeStrings(ctx context.Context, db *sql.DB, entries []KnowledgeEntry, table, column string, add func(*KnowledgeEntry, string)) error {
	if len(entries) == 0 {
		return nil
	}
	rows, err := db.QueryContext(ctx, "SELECT entry_id,"+column+" FROM "+table)
	if err != nil {
		return err
	}
	defer rows.Close()
	byID := make(map[string]*KnowledgeEntry, len(entries))
	for i := range entries {
		byID[entries[i].ID] = &entries[i]
	}
	for rows.Next() {
		var id, value string
		if err := rows.Scan(&id, &value); err != nil {
			return err
		}
		if entry := byID[id]; entry != nil {
			add(entry, value)
		}
	}
	return rows.Err()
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
		var e KnowledgeEntry
		if err := db.QueryRowContext(ctx, `SELECT project,title,content,kind,status,evidence_level,confidence,authority,priority,canonical_key,domain,scenario,actors,trigger_text,preconditions,invariants,actions,exceptions,state_from,state_to,applies_to,version_scope,lifecycle,conflict_group,conflict_count FROM knowledge_entries WHERE id=?`, id).Scan(&e.Project, &e.Title, &e.Content, &e.Kind, &e.Status, &e.Evidence, &e.Confidence, &e.Authority, &e.Priority, &e.CanonicalKey, &e.Domain, &e.Scenario, &e.Actors, &e.Trigger, &e.Preconditions, &e.Invariants, &e.Actions, &e.Exceptions, &e.StateFrom, &e.StateTo, &e.AppliesTo, &e.VersionScope, &e.Lifecycle, &e.ConflictGroup, &e.ConflictCount); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return errors.New("没有找到知识条目")
			}
			return err
		}
		e.Status = status
		var sourceErr error
		e.SourceKeys, sourceErr = queryStrings(ctx, db, `SELECT source_key FROM knowledge_sources WHERE entry_id=?`, id)
		if sourceErr != nil {
			return sourceErr
		}
		if e.Lifecycle == KnowledgeLifecycleHistorical || e.Lifecycle == KnowledgeLifecycleSuperseded {
			return errors.New("批准前校验失败：历史或已被替代的知识不能重新生效")
		}
		if err := validateKnowledgeApproval(e); err != nil {
			return errors.New("批准前校验失败：" + err.Error())
		}
	}
	updated := time.Now().Format(time.RFC3339Nano)
	update := `UPDATE knowledge_entries SET status=?,updated_at=? WHERE id=?`
	args := []any{status, updated, id}
	if status == KnowledgeApproved {
		update = `UPDATE knowledge_entries SET status=?,lifecycle=?,updated_at=? WHERE id=?`
		args = []any{status, KnowledgeLifecycleCurrent, updated, id}
	}
	r, err := db.ExecContext(ctx, update, args...)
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
	if _, err := tx.ExecContext(ctx, `DELETE FROM analysis_session_flows WHERE session_id=?`, x.ID); err != nil {
		return err
	}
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
	return s.RecallQuery(KnowledgeQuery{Project: project, Tags: tags, Query: query}, limit)
}

func (s KnowledgeStore) RecallQuery(q KnowledgeQuery, limit int) ([]KnowledgeCandidate, error) {
	es, err := s.Load()
	if err != nil {
		return nil, err
	}
	query := strings.ToLower(strings.TrimSpace(q.Query))
	var requestedStates []string
	if q.forPrompt {
		requestedStates = namedStateCodes(query)
	}
	tm := map[string]bool{}
	for _, t := range q.Tags {
		term := strings.ToLower(strings.TrimSpace(t))
		if !q.forPrompt || isPromptTopic(term) {
			tm[term] = true
		}
	}
	var out []KnowledgeCandidate
	for _, e := range es {
		if e.Status != KnowledgeApproved || e.Lifecycle == KnowledgeLifecycleHistorical || e.Lifecycle == KnowledgeLifecycleSuperseded {
			continue
		}
		c := KnowledgeCandidate{Entry: e}
		projectMatched := q.Project != "" && strings.EqualFold(strings.TrimSpace(e.Project), strings.TrimSpace(q.Project))
		domainMatched := q.Domain != "" && strings.EqualFold(strings.TrimSpace(e.Domain), strings.TrimSpace(q.Domain))
		kindMatched := q.Kind != "" && strings.EqualFold(strings.TrimSpace(e.Kind), strings.TrimSpace(q.Kind))
		scenarioMatched := q.Scenario != "" && strings.Contains(strings.ToLower(e.Scenario), strings.ToLower(strings.TrimSpace(q.Scenario)))
		tagMatched := false
		for _, t := range e.Tags {
			if tm[strings.ToLower(strings.TrimSpace(t))] {
				tagMatched = true
				break
			}
		}
		var queryMatched bool
		if q.forPrompt {
			queryMatched = promptTopicMatches(e, query, requestedStates)
			if q.Project != "" && e.Project != "" && !projectMatched {
				continue
			}
			if !queryMatched && !tagMatched && !domainMatched && !scenarioMatched {
				continue
			}
			if scopeMatch(e.VersionScope, q.TargetVersion) < 0 {
				continue
			}
			if len(requestedStates) > 0 {
				states := namedStateCodes(strings.Join([]string{e.Invariants, e.Content}, "\n"))
				states = append(states, stateNumber.FindAllString(e.StateFrom+" "+e.StateTo, -1)...)
				if len(states) > 0 {
					c.stateMatched = slices.ContainsFunc(states, func(code string) bool { return slices.Contains(requestedStates, code) })
					if !c.stateMatched {
						continue
					}
				}
			}
		} else {
			queryMatched = knowledgeQueryMatches(e, query)
		}
		c.Score, c.Reasons = scoreKnowledgeDetailed(e, projectMatched, domainMatched, kindMatched, scenarioMatched, tagMatched, queryMatched)
		if c.stateMatched {
			c.Reasons = append(c.Reasons, "明确状态匹配，优先于通用卡")
		}
		if c.Score > 0 {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b KnowledgeCandidate) int {
		if a.stateMatched != b.stateMatched {
			if a.stateMatched {
				return -1
			}
			return 1
		}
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

func (s KnowledgeStore) BuildContext(q KnowledgeQuery, limit int) (KnowledgeContext, error) {
	q.forPrompt = true
	items, err := s.RecallQuery(q, limit)
	if err != nil {
		return KnowledgeContext{}, err
	}
	ctx := KnowledgeContext{}
	for _, item := range items {
		if item.Entry.ConflictCount > 0 {
			ctx.Risks = append(ctx.Risks, item)
			continue
		}
		if scopeMatch(item.Entry.VersionScope, q.TargetVersion) == 0 && item.Entry.Kind != "risk" {
			ctx.ReferenceRules = append(ctx.ReferenceRules, item)
			continue
		}
		switch item.Entry.Kind {
		case "risk":
			ctx.Risks = append(ctx.Risks, item)
		case "business_rule", "state_machine", "data_contract", "integration_contract":
			if item.Entry.Priority >= 4 || item.Entry.Kind == "state_machine" || item.Entry.Invariants != "" {
				ctx.HardConstraints = append(ctx.HardConstraints, item)
			} else {
				ctx.ReferenceRules = append(ctx.ReferenceRules, item)
			}
		default:
			ctx.ReferenceRules = append(ctx.ReferenceRules, item)
		}
	}
	return ctx, nil
}

// scopeMatch returns 1 for a confirmed version, -1 for a mismatch and 0
// for scopes requiring source verification (including a bare "current").
func scopeMatch(scope, target string) int {
	normalize := func(s string) string {
		s = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(s)), "v")
		if strings.Trim(s, "0123456789.") != "" {
			return ""
		}
		if strings.Count(s, ".") == 1 {
			s += ".0"
		}
		return "go" + s
	}
	scope = strings.TrimSpace(scope)
	base, minimum := strings.CutSuffix(scope, "+")
	a, b := normalize(target), normalize(base)
	if !version.IsValid(a) || !version.IsValid(b) {
		return 0
	}
	cmp := version.Compare(a, b)
	if cmp == 0 || minimum && cmp > 0 {
		return 1
	}
	return -1
}

// scoreKnowledge is the single business weighting formula used by recall and
// audit. Relevance gates are boolean so repeated tags cannot inflate a score;
// trust then ranks evidence-backed rules and penalizes stale or conflicting
// cards. An entry with no relevance signal is never a candidate.
func scoreKnowledge(e KnowledgeEntry, projectMatched, tagMatched, queryMatched bool) (float64, []string) {
	return scoreKnowledgeDetailed(e, projectMatched, false, false, false, tagMatched, queryMatched)
}

// Prompt selection uses named topics. Words in a card's evidence, instructions
// and internal identifiers can also occur in unrelated tasks on the same page.
var stateNumber = regexp.MustCompile(`[0-9]+`)
var namedStates = regexp.MustCompile(`(?i)(?:状态(?:码)?|\bstatus)\s*[:：=]?\s*([0-9]+(?:(?:\s*[/、,，和与或]\s*|\s+(?:and|or)\s+)[0-9]+)*)`)

func namedStateCodes(value string) []string {
	var codes []string
	for _, match := range namedStates.FindAllStringSubmatch(value, -1) {
		codes = append(codes, stateNumber.FindAllString(match[1], -1)...)
	}
	return codes
}

func isPromptTopic(term string) bool {
	switch term {
	case "", "验收", "回归", "流程提炼", "task", "bug", "story", "testcase", "todo", "doing", "done", "wait", "active", "resolved", "closed", "cancel", "pause":
		return false
	}
	return true
}

func promptTopicMatches(e KnowledgeEntry, query string, states []string) bool {
	if query == "" {
		return false
	}
	for _, topic := range append([]string{e.Title, e.Scenario, e.Domain}, e.Tags...) {
		term := strings.ToLower(strings.TrimSpace(topic))
		if len([]rune(term)) < 2 {
			continue
		}
		// Delivery vocabulary on its own does not identify a business topic.
		if !isPromptTopic(term) {
			continue
		}
		if strings.Trim(term, "0123456789") == "" {
			if slices.Contains(states, term) {
				return true
			}
			continue
		}
		if strings.Contains(query, term) {
			return true
		}
	}
	return false
}

// knowledgeQueryMatches handles the free-form title/body query assembled by a
// flow. Requiring the entire body as one substring made recall nearly empty;
// matching meaningful labels keeps the query precise without requiring a
// tokenizer for mixed Chinese and English text.
func knowledgeQueryMatches(e KnowledgeEntry, query string) bool {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return false
	}
	searchable := strings.ToLower(strings.Join([]string{
		e.Title, e.Content, e.Domain, e.Scenario, e.Trigger, e.Invariants,
		e.Actions, e.AppliesTo, e.CanonicalKey, strings.Join(e.Tags, " "),
	}, " "))
	if strings.Contains(query, searchable) || strings.Contains(searchable, query) {
		return true
	}
	parts := strings.FieldsFunc(searchable, func(r rune) bool {
		switch r {
		case ' ', '\t', '\r', '\n', '/', '\\', ':', '：', '-', '_', '.', ',', '，', '。', '(', ')', '（', '）', '[', ']', '【', '】', '|', '、':
			return true
		default:
			return false
		}
	})
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if len([]rune(part)) < 2 {
			continue
		}
		if strings.Contains(query, part) {
			return true
		}
	}
	return false
}

func scoreKnowledgeDetailed(e KnowledgeEntry, projectMatched, domainMatched, kindMatched, scenarioMatched, tagMatched, queryMatched bool) (float64, []string) {
	relevance := 0.0
	var reasons []string
	if projectMatched {
		relevance += knowledgeProjectWeight
		reasons = append(reasons, "项目匹配")
	}
	if domainMatched {
		relevance += knowledgeDomainWeight
		reasons = append(reasons, "业务域匹配")
	}
	if kindMatched {
		relevance += knowledgeKindWeight
		reasons = append(reasons, "知识类型匹配")
	}
	if scenarioMatched {
		relevance += knowledgeQueryWeight
		reasons = append(reasons, "场景匹配")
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
	trust := float64(e.Authority)*knowledgeAuthorityUnit + float64(e.Evidence)*knowledgeEvidenceUnit + float64(e.Confidence)*knowledgeConfidenceUnit + float64(minInt(e.ReuseCount, knowledgeMaxReuse))*knowledgeReuseUnit + float64(e.Priority)*knowledgePriorityUnit
	if e.SuccessCount > 0 || e.ReuseCount > 0 {
		ratio := float64(e.SuccessCount) / float64(maxInt(e.ReuseCount, e.SuccessCount))
		trust += ratio * knowledgeSuccessRateUnit
		reasons = append(reasons, fmt.Sprintf("成功率 +%.2f", ratio*knowledgeSuccessRateUnit))
	}
	if e.Lifecycle == KnowledgeLifecycleHistorical {
		trust -= knowledgeHistoricalPenalty
		reasons = append(reasons, "历史版本降权")
	}
	if e.ConflictCount > 0 {
		trust -= float64(e.ConflictCount) * knowledgeConflictPenalty
		reasons = append(reasons, fmt.Sprintf("冲突 −%.1f", float64(e.ConflictCount)*knowledgeConflictPenalty))
	}
	return relevance + trust, reasons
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
		if selected[candidate.Entry.ID] {
			if _, err := tx.ExecContext(ctx, `UPDATE knowledge_entries SET reuse_count=reuse_count+1,updated_at=? WHERE id=?`, now, candidate.Entry.ID); err != nil {
				return err
			}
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

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
