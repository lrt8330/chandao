package agentflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"chandao/zentaotray/internal/domain"
	"chandao/zentaotray/internal/infrastructure/agentcli"
	"chandao/zentaotray/internal/infrastructure/gitrepo"
)

// Stage 是流程所处阶段。
type Stage string

const (
	StageInvestigating  Stage = "investigating"   // 梳理中
	StagePlanReview     Stage = "plan_review"     // 方案待确认（等人）
	StageBaseline       Stage = "baseline"        // 基线验证中
	StageBaselineFailed Stage = "baseline_failed" // 基线验证未通过（等人）
	StageExecuting      Stage = "executing"       // 执行中
	StageVerifying      Stage = "verifying"       // 整体验证中
	StageExecFailed     Stage = "exec_failed"     // 执行失败（等人）
	StageResultReview   Stage = "result_review"   // 结果待确认（等人）
	StageWriteback      Stage = "writeback"       // 写回待定（等人）
	StageArchived       Stage = "archived"        // 已归档
	StageRejected       Stage = "rejected"        // 方案已驳回
	StageAbandoned      Stage = "abandoned"       // 已放弃
)

// Waiting 报告这个阶段是不是在等人。
func (s Stage) Waiting() bool {
	switch s {
	case StagePlanReview, StageBaselineFailed, StageExecFailed, StageResultReview, StageWriteback:
		return true
	}
	return false
}

// Finished 报告流程是不是已经停下，不会再推进。
func (s Stage) Finished() bool {
	switch s {
	case StageArchived, StageRejected, StageAbandoned:
		return true
	}
	return false
}

// Busy 报告工具是不是正在推进。
func (s Stage) Busy() bool {
	switch s {
	case StageInvestigating, StageBaseline, StageExecuting, StageVerifying:
		return true
	}
	return false
}

// Label 是阶段在界面上的叫法。
func (s Stage) Label() string {
	switch s {
	case StageInvestigating:
		return "梳理中"
	case StagePlanReview:
		return "方案待确认"
	case StageBaseline:
		return "基线验证中"
	case StageBaselineFailed:
		return "基线验证未通过"
	case StageExecuting:
		return "执行中"
	case StageVerifying:
		return "整体验证中"
	case StageExecFailed:
		return "执行失败"
	case StageResultReview:
		return "结果待确认"
	case StageWriteback:
		return "写回待定"
	case StageArchived:
		return "已归档"
	case StageRejected:
		return "方案已驳回"
	case StageAbandoned:
		return "已放弃"
	}
	return string(s)
}

var (
	// ErrWrongStage 表示这个动作在当前阶段做不了。
	ErrWrongStage = errors.New("流程当前不在这个阶段")
	// ErrLimit 表示重查、重试或重做的次数已用完。
	ErrLimit = errors.New("已达到次数上限")
	// ErrInvalidPlan 表示批准方案缺少可执行的业务决策或证据。
	ErrInvalidPlan = errors.New("方案确认不完整")
	// ErrInvalidOutcome 表示 CLI 的结构化执行回报不完整或包含未决事项。
	ErrInvalidOutcome = errors.New("输出不合规")
	// ErrResultBlocked 表示结果还没有满足客观证据闸门。
	ErrResultBlocked = errors.New("结果不能接受")
	// ErrInvalidWriteback 表示写回记录缺少可审计的动作与结果。
	ErrInvalidWriteback = errors.New("写回记录不完整")
)

const (
	AutoRecoveryStateNone       = "none"
	AutoRecoveryStateRecovering = "recovering"
	AutoRecoveryStateRecovered  = "recovered"
	AutoRecoveryStateExhausted  = "exhausted"
	AutoRecoveryStateFailed     = "failed"
)

// Lease 是正在运行的本地步骤租约。它独立于 flow.json 存储，心跳不会覆盖
// CLI 执行期间刚写入的流程状态。
type Lease struct {
	ID            string    `json:"id"`
	Stage         Stage     `json:"stage"`
	StartedAt     time.Time `json:"startedAt"`
	HeartbeatAt   time.Time `json:"heartbeatAt"`
	Active        bool      `json:"active"`
	StopRequested bool      `json:"stopRequested,omitempty"`
}

const (
	// maxOutputInRecord 是写进 flow.json 的输出末尾长度；全文另存。
	maxOutputInRecord = 6000
	// maxPatchBytes 是存盘的差异上限。
	maxPatchBytes = 8 << 20
	// maxVerifyBytes 是读进内存的验证输出上限。
	maxVerifyBytes = 8 << 20
)

// 失败发生的位置（Record.FailedAt），也是重试回到的位置。
const (
	// FailedAtInvestigate：梳理这一步没走完。
	FailedAtInvestigate = "investigate"
	// FailedAtExecute：执行这一步没走完。
	FailedAtExecute = "execute"
	// FailedAtVerify：整体验证没跑完。
	FailedAtVerify = "verify"
)

const (
	// QAUnresolved 表示问题还没有得到人的决定。
	QAUnresolved = "unresolved"
	// QAAnswered 表示人给出了明确回答。
	QAAnswered = "answered"
	// QANotApplicable 表示人明确确认该问题不适用。
	QANotApplicable = "not_applicable"

	// AssumptionUnresolved 表示假设还没有被人处理。
	AssumptionUnresolved = "unresolved"
	// AssumptionConfirmed 表示人确认假设成立。
	AssumptionConfirmed = "confirmed"
	// AssumptionRejected 表示人确认假设不成立，方案必须重新梳理。
	AssumptionRejected = "rejected"
)

// QA 是「需要你确认」里的一问一答。即使答案为空也要保留，避免
// 未回答的问题在提交方案时静默消失。
type QA struct {
	Question string `json:"question"`
	Answer   string `json:"answer,omitempty"`
	Status   string `json:"status"`
}

// AssumptionDecision 是人对梳理报告中一条假设的处置。
type AssumptionDecision struct {
	Assumption string `json:"assumption"`
	Status     string `json:"status"`
	Note       string `json:"note,omitempty"`
}

const (
	AcceptanceUnresolved = "unresolved"
	AcceptancePassed     = "passed"
	AcceptancePartial    = "partial"
	AcceptanceFailed     = "failed"
)

// AcceptanceResult 记录一条验收标准的人工判定及其可复核证据。
type AcceptanceResult struct {
	Criterion string `json:"criterion"`
	Status    string `json:"status"`
	Evidence  string `json:"evidence"`
}

// Plan 是人批准的方案。
type Plan struct {
	// Text 是方案正文（人可以改过）。
	Text string `json:"text"`
	// Acceptance 是验收标准，每条一行。
	Acceptance []string `json:"acceptance"`
	// Constraints 是人追加的约束。
	Constraints string `json:"constraints,omitempty"`
	// ProtectedPaths 是人在方案里追加的不许改动的路径，和项目配置里的一起
	// 机械检查。
	ProtectedPaths []string `json:"protectedPaths,omitempty"`
	// Answers 是人对「需要你确认」各条的回答，包含未决条目。
	Answers []QA `json:"answers,omitempty"`
	// Assumptions 是人对报告中假设的逐条处置。
	Assumptions []AssumptionDecision `json:"assumptions,omitempty"`
}

// Normalized 去掉空白与空条目，并为旧记录补出可推断的状态。
func (p Plan) Normalized() Plan {
	p.Text = strings.TrimSpace(p.Text)
	p.Constraints = strings.TrimSpace(p.Constraints)
	p.Acceptance = cleanLines(p.Acceptance)
	p.ProtectedPaths = normalizePaths(p.ProtectedPaths)
	var answers []QA
	for _, qa := range p.Answers {
		qa.Question, qa.Answer = strings.TrimSpace(qa.Question), strings.TrimSpace(qa.Answer)
		if qa.Question == "" {
			continue
		}
		qa.Status = normalizeQAStatus(qa.Status, qa.Answer)
		answers = append(answers, qa)
	}
	p.Answers = answers
	var assumptions []AssumptionDecision
	for _, decision := range p.Assumptions {
		decision.Assumption = strings.TrimSpace(decision.Assumption)
		decision.Status = strings.TrimSpace(decision.Status)
		decision.Note = strings.TrimSpace(decision.Note)
		if decision.Assumption == "" {
			continue
		}
		if decision.Status == "" {
			decision.Status = AssumptionUnresolved
		}
		if decision.Status != AssumptionConfirmed && decision.Status != AssumptionRejected {
			decision.Status = AssumptionUnresolved
		}
		assumptions = append(assumptions, decision)
	}
	p.Assumptions = assumptions
	return p
}

func normalizeQAStatus(status, answer string) string {
	switch strings.TrimSpace(status) {
	case QAAnswered:
		if strings.TrimSpace(answer) != "" {
			return QAAnswered
		}
	case QANotApplicable:
		return QANotApplicable
	}
	if strings.TrimSpace(answer) != "" {
		return QAAnswered
	}
	return QAUnresolved
}

// Validate 要求有方案正文和至少一条验收标准。
func (p Plan) Validate() error {
	if p.Text == "" {
		return errors.New("方案正文是空的")
	}
	if len(p.Acceptance) == 0 {
		return errors.New("至少要留一条验收标准")
	}
	return nil
}

// ValidateAgainst 校验方案是否完整覆盖梳理报告中的业务决策，并确认
// 梳理期间没有留下无效证据、缺失小节或只读改动。
func (p Plan) ValidateAgainst(report Report, evidence []Evidence, checks []Check) error {
	p = p.Normalized()
	if err := p.Validate(); err != nil {
		return err
	}
	if missing := report.Missing(); len(missing) > 0 {
		return fmt.Errorf("%w：梳理报告缺少「%s」小节", ErrInvalidPlan, strings.Join(missing, "、"))
	}
	for _, check := range checks {
		switch check.Kind {
		case "evidence", "readonly", "missing", "assumption":
			return fmt.Errorf("%w：%s", ErrInvalidPlan, check.Text)
		}
	}
	if len(evidence) == 0 {
		return fmt.Errorf("%w：梳理报告没有可核对的文件行证据", ErrInvalidPlan)
	}
	for _, item := range evidence {
		if !item.OK {
			return fmt.Errorf("%w：证据 %s 不可核对（%s）", ErrInvalidPlan, item.Ref, item.Note)
		}
	}
	for _, question := range meaningfulReportItems(report, "需要你确认") {
		decision, ok := findQA(p.Answers, question)
		if !ok || decision.Status == QAUnresolved {
			return fmt.Errorf("%w：问题「%s」还没有回答", ErrInvalidPlan, question)
		}
		if decision.Status == QAAnswered && strings.TrimSpace(decision.Answer) == "" {
			return fmt.Errorf("%w：问题「%s」的回答为空", ErrInvalidPlan, question)
		}
	}
	for _, assumption := range meaningfulReportItems(report, "假设") {
		decision, ok := findAssumption(p.Assumptions, assumption)
		if !ok || decision.Status == AssumptionUnresolved {
			return fmt.Errorf("%w：假设「%s」还没有处置", ErrInvalidPlan, assumption)
		}
		if decision.Status == AssumptionRejected {
			return fmt.Errorf("%w：假设「%s」不成立，请修改方案后重新梳理", ErrInvalidPlan, assumption)
		}
	}
	return nil
}

func meaningfulReportItems(report Report, title string) []string {
	var items []string
	for _, item := range report.List(title) {
		if HasContent(item) {
			items = append(items, strings.TrimSpace(item))
		}
	}
	return items
}

func findQA(items []QA, question string) (QA, bool) {
	for _, item := range items {
		if strings.TrimSpace(item.Question) == strings.TrimSpace(question) {
			return item, true
		}
	}
	return QA{}, false
}

func findAssumption(items []AssumptionDecision, assumption string) (AssumptionDecision, bool) {
	for _, item := range items {
		if strings.TrimSpace(item.Assumption) == strings.TrimSpace(assumption) {
			return item, true
		}
	}
	return AssumptionDecision{}, false
}

func cleanLines(lines []string) []string {
	var kept []string
	for _, line := range lines {
		if line = strings.TrimSpace(line); line != "" {
			kept = append(kept, line)
		}
	}
	return kept
}

// RunResult 是一次验证命令的结果。
type RunResult struct {
	Command  string `json:"command"`
	OK       bool   `json:"ok"`
	ExitCode int    `json:"exitCode"`
	// Output 是输出的末尾；全文在 File 里。
	Output    string `json:"output"`
	Truncated bool   `json:"truncated,omitempty"`
	// Err 是超时或没能启动时的说明。
	Err             string          `json:"err,omitempty"`
	Failure         FailureEvidence `json:"failure,omitempty"`
	FailureFile     string          `json:"failureFile,omitempty"`
	DurationSeconds int             `json:"durationSeconds"`
	At              time.Time       `json:"at"`
	File            string          `json:"file"`
}

// Step 是一次 CLI 调用（梳理、执行、重试、重做）的记录。
type Step struct {
	Seq     int    `json:"seq"`
	Name    string `json:"name"`
	Label   string `json:"label"`
	Command string `json:"command,omitempty"`
	// Output 是输出的末尾；全文、提示词、命令各自存在 steps/ 下。
	Output    string `json:"output,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
	ExitCode  int    `json:"exitCode"`
	// Err 是这次调用没跑完的原因。
	Err string `json:"err,omitempty"`
	// From、To 是这一步前后的快照编号，差异就从它们之间算。
	From      string           `json:"from,omitempty"`
	To        string           `json:"to,omitempty"`
	Changes   []gitrepo.Change `json:"changes,omitempty"`
	PatchFile string           `json:"patchFile,omitempty"`
	// Protected 是这一步碰到的不允许改动的路径。
	Protected []string `json:"protected,omitempty"`
	// Violations 是这一步违反硬约束的事实（提交被改了、切了分支）。
	Violations []string `json:"violations,omitempty"`
	// Outcome 是结尾的结构化结论（只有执行步骤有）。
	Outcome    Outcome   `json:"outcome"`
	StartedAt  time.Time `json:"startedAt"`
	FinishedAt time.Time `json:"finishedAt"`
}

// 写回的两类。
const (
	WritebackComment = "comment"
	WritebackStatus  = "status"
	WritebackLocal   = "local_only"
)

// Writeback 是一项人工触发的写回。
type Writeback struct {
	// Kind 是 WritebackComment（写备注）或 WritebackStatus（改状态）。
	Kind    string    `json:"kind"`
	Summary string    `json:"summary"`
	Err     string    `json:"err,omitempty"`
	At      time.Time `json:"at"`
}

// Record 是一条流程的完整记录，落在记录目录的 flow.json 里。
type AutoRepairAttempt struct {
	Number     int             `json:"number"`
	Trigger    string          `json:"trigger"`
	Before     FailureEvidence `json:"before"`
	After      FailureEvidence `json:"after"`
	Progress   FailureProgress `json:"progress"`
	StepSeq    int             `json:"stepSeq,omitempty"`
	Status     string          `json:"status"`
	Reason     string          `json:"reason,omitempty"`
	StartedAt  time.Time       `json:"startedAt"`
	FinishedAt time.Time       `json:"finishedAt"`
}

const (
	AutoRepairStateNone      = "none"
	AutoRepairStateRepairing = "repairing"
	AutoRepairStateRecovered = "recovered"
	AutoRepairStateBlocked   = "blocked"
	AutoRepairStateExhausted = "exhausted"
)

type Record struct {
	TargetVersion      string   `json:"targetVersion,omitempty"`
	KnowledgeDraftIDs  []string `json:"knowledgeDraftIds,omitempty"`
	KnowledgePrompt    *string  `json:"knowledgePrompt,omitempty"` // 精确保存本轮梳理看到的规则；空串表示没有入选项。
	KnowledgeReadError string   `json:"knowledgeReadError,omitempty"`
	ID                 string   `json:"id"`
	ItemKey            string   `json:"itemKey"`
	ItemType           string   `json:"itemType"`
	ItemID             string   `json:"itemId"`
	Title              string   `json:"title"`
	Project            string   `json:"project"`

	Repo           string   `json:"repo"`
	VerifyCommand  string   `json:"verifyCommand"`
	ProtectedPaths []string `json:"protectedPaths,omitempty"`

	Stage Stage `json:"stage"`
	// Error 是给界面看的说明：失败原因，或者驳回、放弃的理由。
	Error string `json:"error,omitempty"`
	// FailedAt 记最近一次失败发生在哪一步（investigate / execute / verify），
	// 重试据此回到正确的位置。
	FailedAt string `json:"failedAt,omitempty"`
	// Pending 是正在进行的那一步：CLI 开跑前就记下，程序中途退出后由 Recover
	// 收尾。
	Pending *Step `json:"pending,omitempty"`

	// Branch、BaseCommit、Dirty、Log 是起点；BaselineTree 是起点的工作目录快照。
	Branch       string   `json:"branch,omitempty"`
	BaseCommit   string   `json:"baseCommit,omitempty"`
	Dirty        []string `json:"dirty,omitempty"`
	BaselineTree string   `json:"baselineTree,omitempty"`
	Log          []string `json:"log,omitempty"`

	Investigations int    `json:"investigations"`
	Report         Report `json:"report"`
	// Evidence 是报告里核对过的「文件:行」。
	Evidence []Evidence `json:"evidence,omitempty"`
	Checks   []Check    `json:"checks,omitempty"`
	// ReadOnlyViolated 表示梳理期间工作目录出现过改动。
	ReadOnlyViolated bool `json:"readOnlyViolated,omitempty"`

	Plan              Plan               `json:"plan"`
	PlanApprovedAt    time.Time          `json:"planApprovedAt,omitempty"`
	AcceptanceResults []AcceptanceResult `json:"acceptanceResults,omitempty"`
	BaselineVerify    *RunResult         `json:"baselineVerify,omitempty"`
	FinalVerify       *RunResult         `json:"finalVerify,omitempty"`

	// Attempts 是执行的次数，Retries 是其中重试的次数，Redos 是其中重做的次数。
	Attempts           int                 `json:"attempts"`
	Retries            int                 `json:"retries,omitempty"`
	Redos              int                 `json:"redos,omitempty"`
	AutoRecoveryCount  int                 `json:"autoRecoveryCount,omitempty"`
	AutoRecoveryState  string              `json:"autoRecoveryState,omitempty"`
	AutoRecoveryReason string              `json:"autoRecoveryReason,omitempty"`
	AutoRepairCount    int                 `json:"autoRepairCount,omitempty"`
	AutoRepairState    string              `json:"autoRepairState,omitempty"`
	AutoRepairReason   string              `json:"autoRepairReason,omitempty"`
	AutoRepairHistory  []AutoRepairAttempt `json:"autoRepairHistory,omitempty"`
	Steps              []Step              `json:"steps,omitempty"`
	Writeback          []Writeback         `json:"writeback,omitempty"`

	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	// Dir 是记录目录，不入库。
	Dir string `json:"-"`
}

// Key 是一条流程的编号：事项目录加发起时间，也是它在记录根目录下的相对路径。
func (r Record) Key() string {
	return r.ItemType + "-" + r.ItemID + "/" + r.ID
}

// LastOutcome 返回最近一次执行的结构化结论。
func (r Record) LastOutcome() Outcome {
	for index := len(r.Steps) - 1; index >= 0; index-- {
		if strings.HasPrefix(r.Steps[index].Name, "execute") {
			return r.Steps[index].Outcome
		}
	}
	return Outcome{}
}

// LastStep 返回最近一步；一步都没走时 ok 为 false。
func (r Record) LastStep() (Step, bool) {
	if len(r.Steps) == 0 {
		return Step{}, false
	}
	return r.Steps[len(r.Steps)-1], true
}

// Active 报告这条流程是不是还在进行（既没结束，也不在等人）。
func (r Record) Active() bool {
	return !r.Stage.Finished() && !r.Stage.Waiting()
}

// Runner 执行一次 CLI（agentcli.Runner 满足）。
type Runner interface {
	Run(ctx context.Context, spec agentcli.Spec, opts agentcli.Options, prompt, workdir string) (agentcli.Result, error)
}

// CommandRunner 在 dir 里执行一条命令，返回输出（最多 maxBytes）与退出码；
// 超时或启动失败时 error 非空。
type CommandRunner func(ctx context.Context, dir, command string, maxBytes int64) (RunResult, error)

// Limits 是重查、重试、重做的次数上限。
type Limits struct {
	Reinvestigate int
	Retry         int
	Redo          int
	AutoRepair    int
}

// DefaultLimits 是默认的次数上限：重查 3、重试 3、重做 2、自动修复 2。
func DefaultLimits() Limits {
	return Limits{Reinvestigate: 3, Retry: 3, Redo: 2, AutoRepair: DefaultAutoRepairLimit}
}

// ItemFacts 是提示词里不靠模型去找的事实。
type ItemFacts struct {
	Item         domain.Item
	Detail       domain.ItemDetail
	Attachments  []Attachment
	Repo         string
	Branch       string
	Commit       string
	Log          []string
	Dirty        []string
	TopLevel     []string
	ProjectNotes string
	// ProjectDocs 是项目目录 业务/ 下的业务文档，提示词里只列索引，按需读。
	ProjectDocs []ProjectDoc
	Verify      string
	Protected   []string
}

// Flow 推进一条事项的处理流程。发起时要给全事项数据（Item、Detail）；之后的
// 动作用 LoadFacts 从记录目录读回发起时存的那份，提示词前后一致。
type Flow struct {
	TargetVersion string
	Store         Store
	Repo          *gitrepo.Repo
	Runner        Runner
	Spec          agentcli.Spec
	// Options 是执行步骤的 CLI 参数；梳理在它之上打开只读模式。
	Options        agentcli.Options
	VerifyCommand  string
	VerifyTimeout  time.Duration
	ProtectedPaths []string
	// ProjectNotes 是每次调用都带的项目约定（项目说明.md、Agent指引.md）。
	ProjectNotes string
	// ProjectDir 是应用这边的项目目录（projects/<项目名>/）：业务文档从它的
	// 业务/ 里找，只读梳理时也把这个子目录放给 CLI 读。留空就没有业务文档。
	ProjectDir string
	// KnowledgeStore is the shared, structured business knowledge source. It is
	// optional so isolated flow tests and legacy callers keep working.
	KnowledgeStore *KnowledgeStore
	Limits         Limits
	// FetchAttachments 在发起时把事项附件下载到给定目录，返回存下来的清单；
	// 留空或失败都不影响流程，只是提示词里没有附件。
	FetchAttachments func(dir string) ([]Attachment, error)
	// RunCommand 执行验证命令；留空用系统 shell。
	RunCommand CommandRunner
	Now        func() time.Time
	OnUpdate   func(Record)

	Item        domain.Item
	Detail      domain.ItemDetail
	Attachments []Attachment
}

func (f *Flow) knowledgeContext() (KnowledgeContext, error) {
	if f.KnowledgeStore == nil || f.Item.Project == "" {
		return KnowledgeContext{}, nil
	}
	query := strings.TrimSpace(f.Item.Title + " " + f.Detail.Main + " " + f.Detail.Side)
	return f.KnowledgeStore.BuildContext(KnowledgeQuery{Project: f.Item.Project, Query: query, TargetVersion: f.TargetVersion}, 24)
}

const leaseInterval = 5 * time.Second

type leaseHandle struct {
	flow   *Flow
	record Record
	lease  Lease
	done   chan struct{}
	once   sync.Once
}

func (f *Flow) startLease(record Record) (*leaseHandle, error) {
	now := f.now()
	handle := &leaseHandle{
		flow: f, record: record,
		lease: Lease{ID: fmt.Sprintf("%d", now.UnixNano()), Stage: record.Stage, StartedAt: now, HeartbeatAt: now, Active: true},
		done:  make(chan struct{}),
	}
	if err := f.Store.SaveLease(record, handle.lease); err != nil {
		return nil, err
	}
	go handle.loop()
	return handle, nil
}

func (h *leaseHandle) loop() {
	ticker := time.NewTicker(leaseInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if _, err := h.flow.Store.UpdateLease(h.record, func(lease *Lease) {
				if lease.Active {
					lease.HeartbeatAt = h.flow.now()
				}
			}); err != nil {
				// 下次心跳继续尝试；流程本身的执行结果不被记录目录短暂不可用阻塞。
				continue
			}
		case <-h.done:
			return
		}
	}
}

func (h *leaseHandle) finish() error {
	var err error
	h.once.Do(func() {
		close(h.done)
		_, err = h.flow.Store.UpdateLease(h.record, func(lease *Lease) {
			lease.Active = false
			lease.HeartbeatAt = h.flow.now()
		})
	})
	return err
}

// BeginLease 开始一条本地流程的心跳租约，返回关闭租约的函数。调用方应在
// 正常返回时调用它；如果执行协程发生 panic，应先重新抛出 panic，让租约
// 保持 active，交给运行时定时器识别为异常中断。
func (f *Flow) BeginLease(record Record) (func() error, error) {
	handle, err := f.startLease(record)
	if err != nil {
		return nil, err
	}
	return handle.finish, nil
}

// CloseLease 将异常流程的租约标为失效，供运行时恢复前调用。
func (f *Flow) CloseLease(record Record) error {
	_, err := f.Store.UpdateLease(record, func(lease *Lease) {
		lease.Active = false
		lease.HeartbeatAt = f.now()
	})
	return err
}

// SetAutoRecoveryState 保存自动恢复状态；increment 为 true 时增加一次自动恢复次数。
func (f *Flow) SetAutoRecoveryState(record Record, state string, increment bool) (Record, error) {
	if increment {
		record.AutoRecoveryCount++
	}
	record.AutoRecoveryState = state
	if err := f.emit(&record, "tool", "auto_recovery_"+state, ""); err != nil {
		return record, err
	}
	return record, nil
}

// EmitAutoRecoveryState 记录自动恢复状态变化。
func (f *Flow) EmitAutoRecoveryState(record *Record, state string) error {
	record.AutoRecoveryState = state
	return f.emit(record, "tool", "auto_recovery_"+state, "")
}

// itemFile 是发起时存下的事项数据（正文、历史、附件清单），之后每一步的
// 提示词都从这里读。
const itemFile = "item.json"

type itemFacts struct {
	Item        domain.Item       `json:"item"`
	Detail      domain.ItemDetail `json:"detail"`
	Attachments []Attachment      `json:"attachments"`
}

// LoadFacts 读回这条流程发起时的事项数据。记录目录读不到时返回错误。
func (f *Flow) LoadFacts(record Record) error {
	data, err := f.Store.Read(record, itemFile)
	if err != nil {
		return fmt.Errorf("读取事项数据失败: %w", err)
	}
	var facts itemFacts
	if err := json.Unmarshal(data, &facts); err != nil {
		return fmt.Errorf("%s 不是合法的 JSON: %w", itemFile, err)
	}
	f.Item, f.Detail, f.Attachments = facts.Item, facts.Detail, facts.Attachments
	return nil
}

func (f *Flow) now() time.Time {
	if f.Now != nil {
		return f.Now()
	}
	return time.Now()
}

func (f *Flow) limits() Limits {
	limits := f.Limits
	if limits.Reinvestigate <= 0 {
		limits.Reinvestigate = DefaultLimits().Reinvestigate
	}
	if limits.Retry <= 0 {
		limits.Retry = DefaultLimits().Retry
	}
	if limits.Redo <= 0 {
		limits.Redo = DefaultLimits().Redo
	}
	if limits.AutoRepair <= 0 {
		limits.AutoRepair = DefaultLimits().AutoRepair
	}
	return limits
}

// emit 保存记录、往时间线加一行，再通知界面。
func (f *Flow) emit(record *Record, actor, event, detail string) error {
	record.UpdatedAt = f.now()
	if err := f.Store.Save(record); err != nil {
		if record.Error == "" {
			record.Error = "保存记录失败：" + err.Error()
		}
		return err
	}
	if event != "" {
		if err := f.Store.Append(*record, Event{At: record.UpdatedAt, Actor: actor, Event: event, Detail: detail}); err != nil {
			return err
		}
	}
	if f.OnUpdate != nil {
		f.OnUpdate(*record)
	}
	return nil
}

func (f *Flow) fail(record Record, at, message string) Record {
	record.Stage, record.Error, record.FailedAt = StageExecFailed, message, at
	record.Pending = nil
	if err := f.emit(&record, "tool", "failed", message); err != nil {
		record.Error += "；保存失败记录失败：" + err.Error()
	}
	return record
}

// Start 发起流程：记下起点，然后只读地梳理，停在方案待确认。
func (f *Flow) Start(ctx context.Context, item domain.Item) (record Record, retErr error) {
	if f.Runner == nil || f.Repo == nil {
		return Record{}, errors.New("处理流程没有配置好：缺少 CLI 执行器或代码目录")
	}
	if len(f.Spec.ReadOnlyArgs) == 0 {
		return Record{}, errors.New("处理流程要求 CLI 提供可验证的只读模式")
	}
	if strings.TrimSpace(f.VerifyCommand) == "" {
		return Record{}, ErrNoVerify
	}
	if name, ok := f.Repo.InProgress(ctx); ok {
		return Record{}, fmt.Errorf("代码仓库里有进行到一半的%s，先处理完再来", progressLabel(name))
	}
	now := f.now()
	record = Record{
		ID: f.uniqueID(item, now), ItemKey: item.Key(), ItemType: string(item.Type), ItemID: item.ID,
		Title: item.Title, Project: item.Project, Repo: f.Repo.Dir, VerifyCommand: f.VerifyCommand, TargetVersion: f.TargetVersion,
		ProtectedPaths: f.ProtectedPaths, Stage: StageInvestigating, CreatedAt: now,
	}
	if err := f.emit(&record, "user", "start", item.Title); err != nil {
		return record, fmt.Errorf("保存处理流程记录失败：%w", err)
	}
	finishLease, err := f.BeginLease(record)
	if err != nil {
		return record, fmt.Errorf("启动处理流程心跳失败：%w", err)
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			panic(recovered)
		}
		if finishErr := finishLease(); finishErr != nil && retErr == nil {
			retErr = fmt.Errorf("关闭处理流程心跳失败：%w", finishErr)
		}
	}()

	branch, commit, err := f.Repo.Head(ctx)
	if err != nil {
		return f.fail(record, FailedAtInvestigate, "读取仓库状态失败："+err.Error()), nil
	}
	dirty, err := f.Repo.Status(ctx)
	if err != nil {
		return f.fail(record, FailedAtInvestigate, "读取未提交改动失败："+err.Error()), nil
	}
	tree, err := f.Repo.Snapshot(ctx)
	if err != nil {
		return f.fail(record, FailedAtInvestigate, "拍基线快照失败："+err.Error()), nil
	}
	log, _ := f.Repo.Log(ctx, 20)
	record.Branch, record.BaseCommit, record.Dirty, record.BaselineTree, record.Log = branch, commit, dirty, tree, log
	if err := f.Store.Write(record, "baseline.json", jsonBytes(map[string]any{
		"branch": branch, "commit": commit, "dirty": dirty, "tree": tree,
	})); err != nil {
		return f.fail(record, FailedAtInvestigate, "保存基线记录失败："+err.Error()), nil
	}
	if f.FetchAttachments != nil {
		attachments, err := f.FetchAttachments(filepath.Join(record.Dir, "attachments"))
		if err != nil {
			_ = f.Store.Append(record, Event{At: f.now(), Actor: "tool", Event: "attachment-error", Detail: err.Error()})
		}
		f.Attachments = append(attachments, f.Attachments...)
	}
	if err := f.Store.Write(record, itemFile, jsonBytes(itemFacts{Item: item, Detail: f.Detail, Attachments: f.Attachments})); err != nil {
		return f.fail(record, FailedAtInvestigate, "保存事项数据失败："+err.Error()), nil
	}
	if err := f.Store.Write(record, "item.md", []byte(itemMarkdown(item, f.Detail, f.Attachments))); err != nil {
		return f.fail(record, FailedAtInvestigate, "保存事项说明失败："+err.Error()), nil
	}
	if err := f.emit(&record, "tool", "baseline", fmt.Sprintf("分支 %s，提交 %s，原有未提交改动 %d 处，附件 %d 个", branch, shortHash(commit), len(dirty), len(f.Attachments))); err != nil {
		return f.fail(record, FailedAtInvestigate, "保存基线事件失败："+err.Error()), nil
	}
	return f.investigate(ctx, record, ""), nil
}

// uniqueID 是这次流程的编号：发起时间；同一事项在同一秒里再发起也不覆盖
// 上一次的记录。
func (f *Flow) uniqueID(item domain.Item, now time.Time) string {
	base := now.Format("20060102-150405")
	id := base
	for suffix := 2; ; suffix++ {
		_, err := os.Stat(filepath.Join(f.Store.Root, string(item.Type)+"-"+item.ID, id))
		if errors.Is(err, fs.ErrNotExist) {
			return id
		}
		id = base + "-" + strconv.Itoa(suffix)
	}
}

func jsonBytes(value any) []byte {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return []byte("{}\n")
	}
	return append(data, '\n')
}

func progressLabel(name string) string {
	switch name {
	case "rebase-merge", "rebase-apply":
		return "变基"
	case "MERGE_HEAD":
		return "合并"
	case "CHERRY_PICK_HEAD":
		return "拣选"
	case "REVERT_HEAD":
		return "还原"
	}
	return "操作"
}

// Reinvestigate 带着意见重新梳理。
func (f *Flow) Reinvestigate(ctx context.Context, record Record, feedback string) (Record, error) {
	switch {
	case record.Stage == StagePlanReview:
	case record.Stage == StageExecFailed && record.FailedAt == FailedAtInvestigate:
	default:
		return record, fmt.Errorf("%w：现在是 %s", ErrWrongStage, record.Stage)
	}
	if record.Investigations > f.limits().Reinvestigate {
		return record, fmt.Errorf("%w：已经梳理了 %d 次", ErrLimit, record.Investigations)
	}
	return f.investigate(ctx, record, feedback), nil
}

func (f *Flow) investigate(ctx context.Context, record Record, feedback string) Record {
	record.Stage, record.Error, record.FailedAt = StageInvestigating, "", ""
	before, err := f.Repo.Snapshot(ctx)
	if err != nil {
		return f.fail(record, FailedAtInvestigate, "拍快照失败："+err.Error())
	}
	facts := f.facts(record)
	knowledge, readErr := f.knowledgeContext()
	record.KnowledgeReadError = ""
	if readErr != nil {
		record.KnowledgeReadError = readErr.Error()
	}
	rendered, selected := renderKnowledgeContext(knowledge)
	record.KnowledgePrompt = &rendered
	candidates := slices.Concat(knowledge.HardConstraints, knowledge.ReferenceRules, knowledge.Risks)
	if len(candidates) > 0 {
		stepKey := fmt.Sprintf("%s/%s/%02d", record.ItemKey, record.ID, len(record.Steps)+1)
		if err := f.KnowledgeStore.RecordRetrieval(stepKey, candidates, selected); err != nil {
			return f.fail(record, FailedAtInvestigate, "保存知识检索记录失败："+err.Error())
		}
	}
	prompt := InvestigatePrompt(facts, feedback, f.Spec.ReadOnlyNote, knowledge)
	step, err := f.beginStepChecked(record, "investigate", "梳理", prompt, before)
	if err != nil {
		return f.fail(record, FailedAtInvestigate, "保存梳理提示词失败："+err.Error())
	}
	record.Pending = &step
	if err := f.emit(&record, "cli", "investigate_start", feedbackSummary(feedback)); err != nil {
		return f.fail(record, FailedAtInvestigate, "保存梳理开始事件失败："+err.Error())
	}

	options := f.Options
	options.ReadOnly = true
	// 业务文档和附件都在代码目录之外：有的 CLI 只读时读外面的文件要授权，
	// 把这两处交给它。
	options.ExtraReadDirs = f.readDirs()
	result, runErr := f.Runner.Run(ctx, f.Spec, options, prompt, f.Repo.Dir)
	if writeErr := f.endStep(record, &step, result, runErr); writeErr != nil {
		if runErr == nil {
			runErr = writeErr
		} else {
			runErr = errors.Join(runErr, writeErr)
		}
	}
	after, err := f.Repo.Snapshot(ctx)
	if err != nil {
		record.Steps = append(record.Steps, step)
		record.Pending = nil
		return f.fail(record, FailedAtInvestigate, "拍快照失败："+err.Error())
	}
	step.To = after
	if err := f.archiveDiff(ctx, record, &step); err != nil {
		record.Steps = append(record.Steps, step)
		record.Pending = nil
		return f.fail(record, FailedAtInvestigate, "算改动失败："+err.Error())
	}
	record.Steps = append(record.Steps, step)
	record.Pending = nil
	record.Investigations++
	record.ReadOnlyViolated = record.ReadOnlyViolated || len(step.Changes) > 0
	if runErr != nil {
		return f.fail(record, FailedAtInvestigate, "梳理失败："+runErr.Error())
	}

	report := ParseReport(result.Stdout)
	if len(report.Missing()) == len(ReportSections) {
		return f.fail(record, FailedAtInvestigate, "梳理输出里没有认得出的小节（需要「## 问题」这样的九个标题），原文见记录目录")
	}
	record.Report = report
	record.Evidence = nil
	record.Checks = f.checkReport(ctx, report, step.Changes, &record)
	if err := f.Store.Write(record, "plan/draft.md", []byte(draftMarkdown(report))); err != nil {
		return f.fail(record, FailedAtInvestigate, "保存方案草稿失败："+err.Error())
	}
	record.Stage = StagePlanReview
	if err := f.emit(&record, "cli", "plan_ready", fmt.Sprintf("梳理了 %d 次", record.Investigations)); err != nil {
		return f.fail(record, FailedAtInvestigate, "保存方案待确认事件失败："+err.Error())
	}
	return record
}

// checkReport 对梳理报告做机械校验，核对过的证据写进 record.Evidence，返回
// 要给人看的清单。
func (f *Flow) checkReport(ctx context.Context, report Report, changed []gitrepo.Change, record *Record) []Check {
	var checks []Check
	for _, title := range report.Missing() {
		checks = append(checks, Check{Kind: "missing", Text: "缺「" + title + "」小节"})
	}
	for _, title := range []string{"现状", "影响面", "验证思路", "方案"} {
		record.Evidence = append(record.Evidence, CheckEvidence(ctx, report.Section(title), f.Repo.Dir, f.outsideFiles()...)...)
	}
	for _, evidence := range record.Evidence {
		if !evidence.OK {
			checks = append(checks, Check{Kind: "evidence", Text: fmt.Sprintf("证据指不到：%s（%s）", evidence.Ref, evidence.Note)})
		}
	}
	if state := report.Section("现状"); strings.Contains(state, "推测") && !strings.Contains(state, "确定") && !strings.Contains(state, "较可能") {
		checks = append(checks, Check{Kind: "assumption", Text: "现状的把握程度全是「推测」：方案建立在未确认的判断上"})
	}
	if HasContent(report.Section("需要你确认")) {
		checks = append(checks, Check{Kind: "question", Text: fmt.Sprintf("有 %d 个问题需要你回答", len(report.List("需要你确认")))})
	}
	if len(changed) > 0 {
		checks = append(checks, Check{Kind: "readonly", Text: fmt.Sprintf("梳理期间工作目录出现了 %d 处改动（只读被违反），可能是 CLI 改的，也可能是你恰好改了文件；清单见这一步的记录", len(changed))})
	}
	return checks
}

// beginStep 在 CLI 开跑前就把这一步记下来并存下提示词：程序中途退出后也知道
// 它在进行、从哪个快照开始。
func (f *Flow) beginStep(record Record, name, label, prompt, from string) Step {
	step, _ := f.beginStepChecked(record, name, label, prompt, from)
	return step
}

func (f *Flow) beginStepChecked(record Record, name, label, prompt, from string) (Step, error) {
	step := Step{Seq: len(record.Steps) + 1, Name: name, Label: label, From: from, StartedAt: f.now()}
	if err := f.Store.Write(record, step.base()+".prompt.md", []byte(prompt)); err != nil {
		return step, err
	}
	return step, nil
}

// endStep 记下命令、输出与结果。
func (f *Flow) endStep(record Record, step *Step, result agentcli.Result, runErr error) error {
	output := result.Stdout
	if strings.TrimSpace(result.Stderr) != "" {
		output = strings.TrimSpace(output) + "\n[标准错误]\n" + result.Stderr
	}
	step.Command, step.ExitCode = result.Command, result.ExitCode
	step.FinishedAt = f.now()
	step.Output, step.Truncated = tail(output, maxOutputInRecord)
	if runErr != nil {
		step.Err = runErr.Error()
	}
	var writeErr error
	if step.Command != "" {
		if err := f.Store.Write(record, step.base()+".cmd.txt", []byte(step.Command)); err != nil {
			writeErr = fmt.Errorf("保存命令记录失败：%w", err)
		}
	}
	if err := f.Store.Write(record, step.base()+".output.txt", []byte(output)); err != nil {
		writeErr = errors.Join(writeErr, fmt.Errorf("保存 CLI 输出失败：%w", err))
	}
	if runErr == nil && writeErr != nil {
		step.Err = writeErr.Error()
	}
	return writeErr
}

// archiveDiff 算出这一步前后的差异，存成补丁文件并记下文件清单。
func (f *Flow) archiveDiff(ctx context.Context, record Record, step *Step) error {
	changes, err := f.Repo.Changes(ctx, step.From, step.To)
	if err != nil {
		return err
	}
	step.Changes = changes
	if len(changes) == 0 {
		return nil
	}
	patch, truncated, err := f.Repo.Patch(ctx, step.From, step.To, maxPatchBytes)
	if err != nil {
		return err
	}
	step.PatchFile = step.base() + ".diff.patch"
	step.Truncated = step.Truncated || truncated
	return f.Store.Write(record, step.PatchFile, []byte(patch))
}

func (s Step) base() string {
	return fmt.Sprintf("steps/%02d-%s", s.Seq, s.Name)
}

// Approve 记下人批准的方案，然后做基线验证、执行、整体验证，停在结果待确认。
func (f *Flow) Approve(ctx context.Context, record Record, plan Plan) (Record, error) {
	if record.Stage != StagePlanReview {
		return record, fmt.Errorf("%w：现在是 %s", ErrWrongStage, record.Stage)
	}
	plan = plan.Normalized()
	if err := plan.ValidateAgainst(record.Report, record.Evidence, record.Checks); err != nil {
		return record, err
	}
	record.Plan, record.PlanApprovedAt = plan, f.now()
	if err := f.Store.Write(record, "plan/approved.md", []byte(planMarkdown(plan))); err != nil {
		return record, err
	}
	if err := f.emit(&record, "user", "approve", fmt.Sprintf("验收标准 %d 条", len(plan.Acceptance))); err != nil {
		return record, fmt.Errorf("保存批准记录失败：%w", err)
	}
	return f.afterApproval(ctx, record), nil
}

// ContinueAfterBaseline 是基线验证没过、人选择带着已知失败继续。
func (f *Flow) ContinueAfterBaseline(ctx context.Context, record Record) (Record, error) {
	if record.Stage != StageBaselineFailed {
		return record, fmt.Errorf("%w：现在是 %s", ErrWrongStage, record.Stage)
	}
	if err := f.emit(&record, "user", "baseline_continue", "带着基线的已知失败继续"); err != nil {
		return record, fmt.Errorf("保存继续记录失败：%w", err)
	}
	return f.execute(ctx, record, "执行", ""), nil
}

func (f *Flow) afterApproval(ctx context.Context, record Record) Record {
	record.Stage, record.Error, record.FailedAt = StageBaseline, "", ""
	if err := f.emit(&record, "tool", "baseline_verify_start", record.VerifyCommand); err != nil {
		return f.fail(record, FailedAtVerify, "保存基线验证开始事件失败："+err.Error())
	}
	result := f.verify(ctx, record, "baseline")
	record.BaselineVerify = &result
	if !result.OK {
		record.Stage, record.Error = StageBaselineFailed, "基线验证没有通过：这些失败在改动之前就存在"
		if err := f.emit(&record, "tool", "baseline_verify_failed", result.Err); err != nil {
			record.Error += "；保存基线验证事件失败：" + err.Error()
		}
		return record
	}
	if err := f.emit(&record, "tool", "baseline_verify_ok", ""); err != nil {
		return f.fail(record, FailedAtVerify, "保存基线验证结果事件失败："+err.Error())
	}
	return f.execute(ctx, record, "执行", "")
}

// Execute 重试失败的那一步，或带着意见重做。梳理失败回到梳理，执行失败回到
// 执行，验证没跑完只补验证。
func (f *Flow) Execute(ctx context.Context, record Record, feedback string) (Record, error) {
	label := "重试"
	switch record.Stage {
	case StageExecFailed:
		switch record.FailedAt {
		case FailedAtInvestigate:
			return f.Reinvestigate(ctx, record, feedback)
		case FailedAtVerify:
			return f.reverify(ctx, record), nil
		default:
			if record.Retries >= f.limits().Retry {
				return record, fmt.Errorf("%w：已经重试了 %d 次", ErrLimit, record.Retries)
			}
			record.Retries++
			feedback = strings.TrimSpace("上一轮没有做完：" + record.Error + "\n工作目录里可能已经留着上一轮的改动，先看清现状，再按方案继续。\n\n" + feedback)
			if err := f.emit(&record, "user", "retry", feedbackSummary(feedback)); err != nil {
				return f.fail(record, FailedAtExecute, "保存重试记录失败："+err.Error()), nil
			}
		}
	case StageResultReview:
		if record.Redos >= f.limits().Redo {
			return record, fmt.Errorf("%w：已经重做了 %d 次", ErrLimit, record.Redos)
		}
		record.Redos++
		label = "重做"
		feedback = strings.TrimSpace(previousRound(record.LastOutcome()) + "\n" + feedback)
		if err := f.emit(&record, "user", "redo", feedbackSummary(feedback)); err != nil {
			return f.fail(record, FailedAtExecute, "保存重做记录失败："+err.Error()), nil
		}
	default:
		return record, fmt.Errorf("%w：现在是 %s", ErrWrongStage, record.Stage)
	}
	return f.execute(ctx, record, label, feedback), nil
}

// previousRound 把上一轮的结论交给下一轮，重做时不用从头再摸索。
func previousRound(outcome Outcome) string {
	var b strings.Builder
	b.WriteString("上一轮你已经做了下面这些，这一轮在它的基础上继续，不要从头再来：\n")
	for _, entry := range []struct{ title, body string }{
		{"已完成", outcome.Done}, {"验证结果", outcome.Verified},
		{"偏离方案", outcome.Deviations}, {"需要你决定", outcome.Decisions},
	} {
		if body := strings.TrimSpace(entry.body); body != "" && HasContent(body) {
			fmt.Fprintf(&b, "- %s：%s\n", entry.title, clip(body, 1500))
		}
	}
	return b.String()
}

func (f *Flow) execute(ctx context.Context, record Record, label, feedback string) Record {
	name := "execute"
	if record.Attempts > 0 {
		name = "execute-retry"
	}
	record.Stage, record.Error, record.FailedAt = StageExecuting, "", ""
	before, err := f.Repo.Snapshot(ctx)
	if err != nil {
		return f.fail(record, FailedAtExecute, "拍快照失败："+err.Error())
	}
	facts := f.facts(record)
	knowledge := ""
	if record.KnowledgePrompt != nil {
		knowledge = *record.KnowledgePrompt
	} else {
		// 旧流程沿用已保存的梳理提示词，避免在审批后引入新知识。
		for i := len(record.Steps) - 1; i >= 0; i-- {
			step := record.Steps[i]
			if step.Name != "investigate" {
				continue
			}
			data, err := f.Store.Read(record, step.base()+".prompt.md")
			if err != nil {
				break
			}
			_, section, ok := strings.Cut(string(data), "\n## 已审核业务知识")
			if ok {
				if body, _, found := strings.Cut(section, "\n## 仓库现状"); found {
					knowledge = "## 已审核业务知识" + strings.TrimRight(body, "\n") + "\n"
				}
			}
			break
		}
	}
	prompt := executePrompt(facts, record.Plan, feedback, knowledge)
	step, err := f.beginStepChecked(record, name, label, prompt, before)
	if err != nil {
		return f.fail(record, FailedAtExecute, "保存执行提示词失败："+err.Error())
	}
	record.Pending = &step
	if err := f.emit(&record, "cli", "execute_start", feedbackSummary(feedback)); err != nil {
		return f.fail(record, FailedAtExecute, "保存执行开始事件失败："+err.Error())
	}

	// 人批准后的执行：有的 CLI 在无界面模式下默认拒绝一切改动，要带上执行开关。
	options := f.Options
	options.Execute = true
	result, runErr := f.Runner.Run(ctx, f.Spec, options, prompt, f.Repo.Dir)
	if writeErr := f.endStep(record, &step, result, runErr); writeErr != nil {
		if runErr == nil {
			runErr = writeErr
		} else {
			runErr = errors.Join(runErr, writeErr)
		}
	}
	after, err := f.Repo.Snapshot(ctx)
	if err != nil {
		record.Steps = append(record.Steps, step)
		return f.fail(record, FailedAtExecute, "拍快照失败："+err.Error())
	}
	step.To = after
	if err := f.archiveDiff(ctx, record, &step); err != nil {
		record.Steps = append(record.Steps, step)
		return f.fail(record, FailedAtExecute, "算改动失败："+err.Error())
	}
	step.Protected = protectedHits(step.Changes, protectedPaths(f.ProtectedPaths, record.Plan.ProtectedPaths))
	step.Violations = f.repoViolations(ctx, record)
	step.Outcome = ParseOutcome(result.Stdout)
	record.Steps = append(record.Steps, step)
	record.Pending = nil
	record.Attempts++
	if err := f.emit(&record, "cli", "execute_done", fmt.Sprintf("%d 个文件改动", len(step.Changes))); err != nil {
		return f.fail(record, FailedAtExecute, "保存执行结果事件失败："+err.Error())
	}

	if runErr != nil {
		return f.fail(record, FailedAtExecute, "执行失败："+runErr.Error())
	}
	if outcomeErr := step.Outcome.ValidationError(); outcomeErr != nil {
		return f.fail(record, FailedAtExecute, ErrInvalidOutcome.Error()+"："+outcomeErr.Error())
	}
	if !hasExecutionChanges(record) {
		return f.fail(record, FailedAtExecute, "执行没有产生可追踪的代码改动，不能判定问题已处理")
	}
	if len(step.Protected) > 0 {
		return f.fail(record, FailedAtExecute, "执行改动了不允许修改的路径："+strings.Join(step.Protected, "、"))
	}
	if len(step.Violations) > 0 {
		return f.fail(record, FailedAtExecute, "执行违反了仓库约束："+strings.Join(step.Violations, "；"))
	}
	return f.reverify(ctx, record)
}

func (f *Flow) reverify(ctx context.Context, record Record) Record {
	record.Stage, record.Error, record.FailedAt = StageVerifying, "", ""
	if err := f.emit(&record, "tool", "verify_start", record.VerifyCommand); err != nil {
		return f.fail(record, FailedAtVerify, "保存验证开始事件失败："+err.Error())
	}
	name := "final"
	if record.FinalVerify != nil {
		name = fmt.Sprintf("final-%02d", len(record.AutoRepairHistory)+1)
	}
	final := f.verify(ctx, record, name)
	record.FinalVerify = &final
	record.Stage = StageResultReview
	if !final.OK {
		record.Error = "整体验证没有通过"
	}
	if err := f.emit(&record, "tool", "result_ready", finalSummary(final)); err != nil {
		record.Error = "保存验证结果事件失败：" + err.Error()
	}
	return record
}

// AutoRepairAfterVerify 判断当前最终验证失败是否具备有限自动修复条件。
// 它只允许明确的代码失败，并要求失败集合相对上一轮确实减少；环境、混合、
// 未知失败和重复失败都停在结果待确认，交给人决定。
func (f *Flow) AutoRepairAfterVerify(ctx context.Context, record Record) (Record, bool) {
	if record.Stage != StageResultReview || record.FinalVerify == nil || record.FinalVerify.OK {
		return record, false
	}
	if record.AutoRepairCount >= f.limits().AutoRepair {
		record.AutoRepairState = AutoRepairStateExhausted
		record.AutoRepairReason = fmt.Sprintf("自动修复已达到上限 %d 次", f.limits().AutoRepair)
		_ = f.emit(&record, "tool", "auto_repair_exhausted", record.AutoRepairReason)
		return record, false
	}
	current := record.FinalVerify.Failure
	if current.Class != FailureCode || len(current.Keys) == 0 {
		record.AutoRepairState = AutoRepairStateBlocked
		record.AutoRepairReason = "验证失败不可归类为稳定的代码失败，停止自动修复"
		_ = f.emit(&record, "tool", "auto_repair_blocked", record.AutoRepairReason)
		return record, false
	}
	if len(record.AutoRepairHistory) > 0 {
		last := record.AutoRepairHistory[len(record.AutoRepairHistory)-1]
		if last.After.Fingerprint == current.Fingerprint {
			record.AutoRepairState = AutoRepairStateBlocked
			record.AutoRepairReason = "失败集合与上一轮相同，自动修复没有进展"
			_ = f.emit(&record, "tool", "auto_repair_blocked", record.AutoRepairReason)
			return record, false
		}
	}
	before := *record.FinalVerify
	record.AutoRepairCount++
	record.AutoRepairState = AutoRepairStateRepairing
	record.AutoRepairReason = fmt.Sprintf("第 %d 次自动修复：失败项 %d 个", record.AutoRepairCount, len(current.Keys))
	attempt := AutoRepairAttempt{Number: record.AutoRepairCount, Trigger: "final_verify", Before: current, Status: AutoRepairStateRepairing, StartedAt: f.now()}
	record.AutoRepairHistory = append(record.AutoRepairHistory, attempt)
	if err := f.emit(&record, "tool", "auto_repair_start", record.AutoRepairReason); err != nil {
		return record, false
	}
	feedback := "上一轮最终验证失败。请只修复代码问题，不要猜测业务规则；先阅读验证失败摘要，再做最小改动。\n失败摘要：" + current.Summary
	next := f.execute(ctx, record, "自动修复", feedback)
	if next.Stage != StageResultReview || next.FinalVerify == nil {
		return next, false
	}
	after := next.FinalVerify.Failure
	progress := CompareFailureEvidence(before.Command, before, *next.FinalVerify)
	index := len(next.AutoRepairHistory) - 1
	if index >= 0 {
		next.AutoRepairHistory[index].After = after
		next.AutoRepairHistory[index].Progress = progress
		next.AutoRepairHistory[index].StepSeq = len(next.Steps)
		next.AutoRepairHistory[index].FinishedAt = f.now()
	}
	if next.FinalVerify.OK {
		next.AutoRepairState = AutoRepairStateRecovered
		next.AutoRepairReason = "自动修复后验证通过"
		if index >= 0 {
			next.AutoRepairHistory[index].Status = AutoRepairStateRecovered
		}
		_ = f.emit(&next, "tool", "auto_repair_done", next.AutoRepairReason)
		return next, false
	}
	if progress.Comparable && progress.Reduction > 0 {
		next.AutoRepairState = AutoRepairStateRecovered
		next.AutoRepairReason = fmt.Sprintf("失败项减少 %d 个，等待确认是否继续", progress.Reduction)
		if index >= 0 {
			next.AutoRepairHistory[index].Status = AutoRepairStateRecovered
		}
	} else {
		next.AutoRepairState = AutoRepairStateBlocked
		next.AutoRepairReason = "自动修复后失败集合没有减少，已停止并等待人工接管"
		if index >= 0 {
			next.AutoRepairHistory[index].Status = AutoRepairStateBlocked
		}
	}
	_ = f.emit(&next, "tool", "auto_repair_done", next.AutoRepairReason)
	return next, progress.Comparable && progress.Reduction > 0
}

func (f *Flow) verify(ctx context.Context, record Record, name string) RunResult {
	run := f.RunCommand
	if run == nil {
		run = ShellCommand
	}
	timeout := f.VerifyTimeout
	if timeout <= 0 {
		timeout = DefaultVerifyTimeout
	}
	verifyCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	result, err := run(verifyCtx, f.Repo.Dir, f.VerifyCommand, maxVerifyBytes)
	if err != nil && result.Err == "" {
		result.Err = err.Error()
	}
	result.OK = err == nil && result.ExitCode == 0
	result.Command, result.At = f.VerifyCommand, f.now()
	result.Failure = AnalyzeVerification(result.Command, result.Output, result.Err, result.ExitCode)
	result.File = "verify/" + name + ".txt"
	result.FailureFile = "verify/" + name + ".failures.json"
	if result.Output != "" {
		if writeErr := f.Store.Write(record, result.File, []byte(result.Output)); writeErr != nil {
			result.OK = false
			writeMessage := "保存验证输出失败：" + writeErr.Error()
			if result.Err == "" {
				result.Err = writeMessage
			} else {
				result.Err += "；" + writeMessage
			}
		}
	}
	if failureData, marshalErr := json.MarshalIndent(result.Failure, "", "  "); marshalErr == nil {
		if writeErr := f.Store.Write(record, result.FailureFile, failureData); writeErr != nil && result.Err == "" {
			result.Err = "保存验证失败摘要失败：" + writeErr.Error()
		}
	}
	if kept, truncated := tail(result.Output, maxOutputInRecord); truncated {
		result.Output = "（只保留末尾，完整输出见记录目录的 " + result.File + "）\n" + kept
		result.Truncated = true
	}
	return result
}

// Recover 收尾上次程序退出时还在进行的那一步：中断前后的差异照样算出来存档，
// 流程转到失败状态，由人决定重来还是放弃。不在进行中的流程原样返回。
func (f *Flow) Recover(ctx context.Context, record Record) Record {
	if !record.Stage.Busy() {
		return record
	}
	at := FailedAtExecute
	if record.Pending != nil {
		step := *record.Pending
		record.Pending = nil
		if strings.HasPrefix(step.Name, "investigate") {
			at = FailedAtInvestigate
		}
		if f.Repo == nil {
			step.Err = "代码目录不可用，这一步的差异没有算出来"
		} else if after, err := f.Repo.Snapshot(ctx); err == nil {
			step.To = after
			if err := f.archiveDiff(ctx, record, &step); err != nil {
				step.Err = "差异没算出来：" + err.Error()
			}
			record.ReadOnlyViolated = record.ReadOnlyViolated || (at == FailedAtInvestigate && len(step.Changes) > 0)
		} else {
			step.Err = "没拍到结束时的快照：" + err.Error()
		}
		if step.Err == "" {
			step.Err = "程序退出时这一步还在进行"
		}
		step.FinishedAt = f.now()
		record.Steps = append(record.Steps, step)
		if at == FailedAtInvestigate {
			record.Investigations++
		} else {
			record.Attempts++
		}
	}
	switch record.Stage {
	case StageBaseline:
		record.Stage, record.Error = StageBaselineFailed, "程序退出时基线验证没有跑完：不确定改动之前它能不能通过"
		record.FailedAt = ""
		if err := f.emit(&record, "tool", "recovered", record.Error); err != nil {
			record.Error += "；保存收尾记录失败：" + err.Error()
		}
		return record
	case StageVerifying:
		at = FailedAtVerify
	}
	return f.fail(record, at, "程序退出时这一步还在进行，结果未知；重来一遍，或者放弃")
}

// Reject 驳回方案，流程结束，不写回禅道。
func (f *Flow) Reject(record Record, reason string) (Record, error) {
	if record.Stage != StagePlanReview {
		return record, fmt.Errorf("%w：现在是 %s", ErrWrongStage, record.Stage)
	}
	record.Stage, record.Error = StageRejected, strings.TrimSpace(reason)
	if err := f.emit(&record, "user", "reject", record.Error); err != nil {
		return record, fmt.Errorf("保存驳回记录失败：%w", err)
	}
	return record, nil
}

// Abandon 放弃流程。改动留在工作目录里，工具不替人撤销。
func (f *Flow) Abandon(record Record, reason string) (Record, error) {
	if !record.Stage.Waiting() {
		return record, fmt.Errorf("%w：现在是 %s", ErrWrongStage, record.Stage)
	}
	record.Stage, record.Error = StageAbandoned, strings.TrimSpace(reason)
	if err := f.emit(&record, "user", "abandon", record.Error); err != nil {
		return record, fmt.Errorf("保存放弃记录失败：%w", err)
	}
	return record, nil
}

// AcceptWithResults 记录人对每条验收标准的判定，再进入写回待定。
func (f *Flow) AcceptWithResults(record Record, results []AcceptanceResult) (Record, error) {
	record.AcceptanceResults = normalizeAcceptanceResults(results)
	return f.Accept(record)
}

// Accept 是人接受了结果，进入写回待定。接受前再次执行客观证据闸门，避免
// 仅凭界面提示或其他调用方绕过验证。
func (f *Flow) Accept(record Record) (Record, error) {
	if record.Stage != StageResultReview {
		return record, fmt.Errorf("%w：现在是 %s", ErrWrongStage, record.Stage)
	}
	if blockers := resultBlockers(record); len(blockers) > 0 {
		return record, fmt.Errorf("%w：%s", ErrResultBlocked, strings.Join(blockers, "；"))
	}
	record.Stage, record.Error = StageWriteback, ""
	if err := f.emit(&record, "user", "accept", fmt.Sprintf("验收标准 %d 条", len(record.AcceptanceResults))); err != nil {
		return record, fmt.Errorf("保存接受记录失败：%w", err)
	}
	return record, nil
}

func normalizeAcceptanceResults(results []AcceptanceResult) []AcceptanceResult {
	cleaned := make([]AcceptanceResult, 0, len(results))
	for _, result := range results {
		result.Criterion = strings.TrimSpace(result.Criterion)
		result.Status = strings.TrimSpace(result.Status)
		result.Evidence = strings.TrimSpace(result.Evidence)
		if result.Criterion != "" {
			cleaned = append(cleaned, result)
		}
	}
	return cleaned
}

func acceptanceBlockers(record Record) []string {
	if len(record.Plan.Acceptance) == 0 {
		return []string{"没有验收标准"}
	}
	results := normalizeAcceptanceResults(record.AcceptanceResults)
	if len(results) != len(record.Plan.Acceptance) {
		return []string{fmt.Sprintf("验收记录不完整：需要 %d 条，已有 %d 条", len(record.Plan.Acceptance), len(results))}
	}
	var blockers []string
	for index, criterion := range record.Plan.Acceptance {
		result := results[index]
		if result.Criterion != strings.TrimSpace(criterion) {
			blockers = append(blockers, fmt.Sprintf("第 %d 条验收标准与方案不一致", index+1))
			continue
		}
		if result.Status != AcceptancePassed {
			status := result.Status
			if status == "" {
				status = AcceptanceUnresolved
			}
			blockers = append(blockers, fmt.Sprintf("第 %d 条验收标准未通过（%s）", index+1, status))
		}
		if result.Evidence == "" {
			blockers = append(blockers, fmt.Sprintf("第 %d 条验收标准没有证据", index+1))
		}
	}
	return blockers
}

// AcceptBlockersWithResults 返回使用候选验收记录时仍需处理的问题。
func AcceptBlockersWithResults(record Record, results []AcceptanceResult) []string {
	copy := record
	copy.AcceptanceResults = normalizeAcceptanceResults(results)
	return resultBlockers(copy)
}

// AcceptBlockers 返回结果进入写回前仍需处理的客观问题，供界面显示并由
// Accept 再次权威校验。
func AcceptBlockers(record Record) []string {
	return resultBlockers(record)
}

func hasExecutionChanges(record Record) bool {
	for _, step := range record.Steps {
		if strings.HasPrefix(step.Name, "execute") && len(step.Changes) > 0 {
			return true
		}
	}
	return false
}

func resultBlockers(record Record) []string {
	var blockers []string
	if record.FinalVerify == nil {
		blockers = append(blockers, "还没有最终验证结果")
	} else if !record.FinalVerify.OK {
		blockers = append(blockers, "最终验证未通过")
	}
	var execute *Step
	for index := len(record.Steps) - 1; index >= 0; index-- {
		if strings.HasPrefix(record.Steps[index].Name, "execute") {
			step := record.Steps[index]
			execute = &step
			break
		}
	}
	if execute == nil {
		blockers = append(blockers, "没有执行步骤")
		return blockers
	}
	if !hasExecutionChanges(record) {
		blockers = append(blockers, "没有可追踪的代码改动")
	}
	for _, step := range record.Steps {
		if !strings.HasPrefix(step.Name, "execute") {
			continue
		}
		if len(step.Protected) > 0 {
			blockers = append(blockers, "改动了不允许修改的路径")
		}
		if len(step.Violations) > 0 {
			blockers = append(blockers, "违反了仓库约束")
		}
	}
	if err := execute.Outcome.ValidationError(); err != nil {
		blockers = append(blockers, err.Error())
	}
	blockers = append(blockers, acceptanceBlockers(record)...)
	return blockers
}

// AddWriteback 记一项人工触发的写回（写禅道本身由调用方做）。
func (f *Flow) AddWriteback(record Record, entry Writeback) (Record, error) {
	if record.Stage != StageWriteback {
		return record, fmt.Errorf("%w：现在是 %s", ErrWrongStage, record.Stage)
	}
	entry.Kind = strings.TrimSpace(entry.Kind)
	entry.Summary = strings.TrimSpace(entry.Summary)
	if !validWritebackKind(entry.Kind) {
		return record, fmt.Errorf("%w：未知写回类型 %q", ErrInvalidWriteback, entry.Kind)
	}
	if entry.Summary == "" {
		return record, fmt.Errorf("%w：必须填写写回结果", ErrInvalidWriteback)
	}
	entry.At = f.now()
	record.Writeback = append(record.Writeback, entry)
	if err := f.Store.Write(record, "writeback.json", jsonBytes(record.Writeback)); err != nil {
		return record, fmt.Errorf("保存写回记录失败：%w", err)
	}
	if err := f.emit(&record, "user", "writeback", entry.Summary); err != nil {
		return record, fmt.Errorf("保存写回事件失败：%w", err)
	}
	return record, nil
}

func validWritebackKind(kind string) bool {
	return kind == WritebackComment || kind == WritebackStatus || kind == WritebackLocal
}

// FinishWriteback 结束流程，并保存有验证依据的待审规则。
func (f *Flow) FinishWriteback(record Record) (Record, error) {
	if record.Stage != StageWriteback {
		return record, fmt.Errorf("%w：现在是 %s", ErrWrongStage, record.Stage)
	}
	if len(record.Writeback) == 0 {
		return record, fmt.Errorf("%w：至少记录一项写回结果，或明确说明无需写回", ErrInvalidWriteback)
	}
	for index, entry := range record.Writeback {
		if !validWritebackKind(entry.Kind) || strings.TrimSpace(entry.Summary) == "" {
			return record, fmt.Errorf("%w：第 %d 项缺少类型或结果", ErrInvalidWriteback, index+1)
		}
	}
	if f.KnowledgeStore != nil && record.FinalVerify != nil && record.FinalVerify.OK {
		drafts := archiveDrafts(record)
		if err := f.KnowledgeStore.addDrafts(drafts, true); err != nil {
			return record, fmt.Errorf("保存待审核业务规则失败：%w", err)
		}
		for _, draft := range drafts {
			record.KnowledgeDraftIDs = append(record.KnowledgeDraftIDs, draft.ID)
		}
	}
	record.Stage, record.Error = StageArchived, ""
	if err := f.emit(&record, "user", "archive", fmt.Sprintf("写回 %d 项", len(record.Writeback))); err != nil {
		return record, fmt.Errorf("保存归档记录失败：%w", err)
	}
	return record, nil
}

func (f *Flow) facts(record Record) ItemFacts {
	return ItemFacts{
		Item: f.Item, Detail: f.Detail, Attachments: f.Attachments,
		Repo: f.Repo.Dir, Branch: record.Branch, Commit: record.BaseCommit, Log: record.Log, Dirty: record.Dirty,
		TopLevel: topLevel(f.Repo.Dir), ProjectNotes: f.ProjectNotes, ProjectDocs: ProjectDocs(f.ProjectDir),
		Verify: f.VerifyCommand, Protected: protectedPaths(f.ProtectedPaths, record.Plan.ProtectedPaths),
	}
}

// protectedPaths 合并项目配置里和人批准方案时追加的不许改动的路径，去掉重复。
func protectedPaths(config, plan []string) []string {
	seen := map[string]bool{}
	var merged []string
	for _, group := range [][]string{config, plan} {
		for _, path := range group {
			key := strings.ToLower(path)
			if path != "" && !seen[key] {
				seen[key] = true
				merged = append(merged, path)
			}
		}
	}
	return merged
}

func topLevel(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.Name() == ".git" {
			continue
		}
		if len(names) == 60 {
			names = append(names, "…")
			break
		}
		if entry.IsDir() {
			names = append(names, entry.Name()+"/")
		} else {
			names = append(names, entry.Name())
		}
	}
	return names
}

// protectedHits 找出改动里落在不允许路径上的文件。前缀按整个目录或整个文件
// 匹配，大小写不敏感。
func protectedHits(changes []gitrepo.Change, protected []string) []string {
	var hits []string
	for _, change := range changes {
		path := strings.ToLower(change.Path)
		for _, prefix := range protected {
			prefix = strings.ToLower(strings.Trim(prefix, "/"))
			if prefix != "" && (path == prefix || strings.HasPrefix(path, prefix+"/")) {
				hits = append(hits, change.Path)
				break
			}
		}
	}
	return hits
}

// repoViolations 核对硬约束里工具查得出来的两条：不提交（提交号没变）、
// 不切换分支。
func (f *Flow) repoViolations(ctx context.Context, record Record) []string {
	branch, commit, err := f.Repo.Head(ctx)
	if err != nil {
		return []string{"读不出当前的分支与提交：" + err.Error()}
	}
	var violations []string
	if commit != record.BaseCommit {
		violations = append(violations, fmt.Sprintf("提交变了：%s → %s（约束是不提交）", shortHash(record.BaseCommit), shortHash(commit)))
	}
	if branch != record.Branch {
		violations = append(violations, fmt.Sprintf("分支从「%s」切到了「%s」（约束是不切换分支）", record.Branch, branch))
	}
	return violations
}

func feedbackSummary(feedback string) string {
	feedback = strings.TrimSpace(feedback)
	if feedback == "" {
		return "没有附意见"
	}
	runes := []rune(feedback)
	if len(runes) > 120 {
		feedback = string(runes[:120]) + "…"
	}
	return feedback
}

// tail 取一段文字的末尾，不在一个字的中间切。
func tail(text string, max int) (string, bool) {
	if len(text) <= max {
		return text, false
	}
	cut := text[len(text)-max:]
	for len(cut) > 0 && cut[0]&0xC0 == 0x80 {
		cut = cut[1:]
	}
	if index := strings.Index(cut, "\n"); index >= 0 {
		cut = cut[index+1:]
	}
	return "…（前面已截断）\n" + cut, true
}

func finalSummary(result RunResult) string {
	if result.OK {
		return "验证通过"
	}
	return "验证未通过"
}

func itemMarkdown(item domain.Item, detail domain.ItemDetail, attachments []Attachment) string {
	return "# " + strings.TrimSpace(item.Title) + "\n\n" + typeLabel(item.Type) + " #" + item.ID + " · " + item.Project + "\n\n" + itemBlock(item, detail, attachments)
}

// draftMarkdown 是 CLI 提出、还没经人确认的方案与验收标准。
func draftMarkdown(report Report) string {
	return "## 方案\n\n" + strings.TrimSpace(report.Section("方案")) + "\n\n## 验收标准\n\n" + strings.TrimSpace(report.Section("验收标准")) + "\n"
}

func planMarkdown(plan Plan) string {
	var b strings.Builder
	b.WriteString("# 已批准的方案\n\n")
	b.WriteString(plan.Text)
	b.WriteString("\n\n## 验收标准\n\n")
	for _, criterion := range plan.Acceptance {
		fmt.Fprintf(&b, "- %s\n", criterion)
	}
	if plan.Constraints != "" {
		b.WriteString("\n## 追加的约束\n\n" + plan.Constraints + "\n")
	}
	if len(plan.ProtectedPaths) > 0 {
		b.WriteString("\n## 不许改动的路径\n\n")
		for _, path := range plan.ProtectedPaths {
			fmt.Fprintf(&b, "- %s\n", path)
		}
	}
	if len(plan.Answers) > 0 {
		b.WriteString("\n## 我对方案的确认\n\n")
		for _, qa := range plan.Answers {
			answer := strings.TrimSpace(qa.Answer)
			if qa.Status == QANotApplicable {
				answer = "不适用"
			}
			fmt.Fprintf(&b, "- 问：%s\n  决定：%s\n  答：%s\n", qa.Question, qa.Status, answer)
		}
	}
	if len(plan.Assumptions) > 0 {
		b.WriteString("\n## 假设处置\n\n")
		for _, decision := range plan.Assumptions {
			fmt.Fprintf(&b, "- 假设：%s\n  处置：%s\n", decision.Assumption, decision.Status)
			if note := strings.TrimSpace(decision.Note); note != "" {
				fmt.Fprintf(&b, "  说明：%s\n", note)
			}
		}
	}
	return b.String()
}
