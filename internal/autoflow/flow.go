// Package autoflow 编排「发现待办 → 分诊 → 执行/出方案 → 审核 → 写回禅道」。
//
// 分工：
//   - 分诊：让 CLI 判断这条事项是 simple（可直接修）还是 complex（先出方案）；
//   - 执行：把事项正文（和方案）交给 CLI，在项目代码目录里干活；
//   - 审核：换一次调用让 CLI 审自己的产出，输出结构化结论；
//   - 写回：审核通过后改状态并写备注。
//
// 每一步的提示词与输出都落在运行目录里，出问题可以照着复现。
package autoflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"chandao/zentaotray/internal/domain"
	"chandao/zentaotray/internal/infrastructure/agentcli"
)

// Gateway 是自动流程需要的禅道能力（zentao.Gateway 满足）。
type Gateway interface {
	FetchItemDetail(ctx context.Context, itemType domain.ItemType, id string) (domain.ItemDetail, error)
	RunItemAction(ctx context.Context, itemType domain.ItemType, id, action string, fields map[string]string) error
	AddComment(ctx context.Context, itemType domain.ItemType, id, comment string) error
}

// Runner 执行一次 CLI（agentcli.Runner 满足）。
type Runner interface {
	Run(ctx context.Context, spec agentcli.Spec, opts agentcli.Options, prompt, workdir string) (agentcli.Result, error)
}

// Stage 是流程所处阶段。
type Stage string

const (
	StageTriaging   Stage = "triaging"    // 分诊中
	StagePlanReview Stage = "plan_review" // 方案已出，等人工批准
	StageExecuting  Stage = "executing"   // 执行中
	StageReviewing  Stage = "reviewing"   // 审核中
	StageDone       Stage = "done"        // 审核通过并已写回
	StageFailed     Stage = "failed"      // 失败（分诊/执行/审核出错或重做超限）
	StageRejected   Stage = "rejected"    // 方案被人工驳回
)

// Complexity 是分诊结论。
const (
	ComplexitySimple  = "simple"
	ComplexityComplex = "complex"
)

// Config 是一条流程的运行参数。
type Config struct {
	Spec          agentcli.Spec
	Options       agentcli.Options
	ReviewOptions agentcli.Options
	// MaxRetries 审核不通过后自动重做的次数。
	MaxRetries int
	// Auto 为 true 时跳过方案审核：分诊后直接执行（项目在全自动白名单里）。
	Auto bool
	// Workdir 是智能体干活的项目代码目录。
	Workdir string
	// Root 是运行记录根目录。
	Root string
}

// Record 是一条自动处理记录，落在 Root/<itemKey>/<id>/flow.json。
type Record struct {
	ID         string    `json:"id"`
	ItemKey    string    `json:"itemKey"`
	ItemType   string    `json:"itemType"`
	ItemID     string    `json:"itemId"`
	Title      string    `json:"title"`
	Project    string    `json:"project"`
	Stage      Stage     `json:"stage"`
	Complexity string    `json:"complexity,omitempty"`
	Plan       string    `json:"plan,omitempty"`
	Result     string    `json:"result,omitempty"`
	Review     string    `json:"review,omitempty"`
	Attempts   int       `json:"attempts"`
	Error      string    `json:"error,omitempty"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

// Finished 表示流程已经停下（无论成败），不会再自动推进。
func (r Record) Finished() bool {
	switch r.Stage {
	case StageDone, StageFailed, StageRejected:
		return true
	}
	return false
}

// Flow 编排一条事项的自动处理。
type Flow struct {
	Gateway Gateway
	Runner  Runner
	Config  Config
	// OnUpdate 在阶段变化时回调，供界面刷新。
	OnUpdate func(Record)
}

// Start 分诊并推进：简单事项直接执行；复杂事项出方案后停在待审。
func (f *Flow) Start(ctx context.Context, item domain.Item) Record {
	record := Record{
		ID:        time.Now().Format("20060102-150405"),
		ItemKey:   item.Key(),
		ItemType:  string(item.Type),
		ItemID:    item.ID,
		Title:     item.Title,
		Project:   item.Project,
		Stage:     StageTriaging,
		CreatedAt: time.Now(),
	}
	f.emit(record)

	detail, err := f.Gateway.FetchItemDetail(ctx, item.Type, item.ID)
	if err != nil {
		return f.fail(record, "读取事项详情失败："+err.Error())
	}

	output, err := f.run(ctx, f.Config.Options, TriagePrompt(item, detail), "triage", f.dirFor(record))
	if err != nil {
		return f.fail(record, "分诊失败："+err.Error())
	}
	verdict, ok := parseTriage(output)
	if !ok {
		return f.fail(record, "分诊输出无法解析（需要包含 complexity 的 JSON）")
	}
	record.Complexity = verdict.Complexity
	record.Plan = verdict.Plan
	if record.Complexity == ComplexityComplex && !f.Config.Auto {
		// 复杂事项：先给方案，等人工批准。
		record.Stage = StagePlanReview
		record.UpdatedAt = time.Now()
		f.persist(record)
		f.emit(record)
		return record
	}
	return f.execute(ctx, record, item, detail, verdict.Plan, "")
}

// Approve 人工批准方案后继续执行。
func (f *Flow) Approve(ctx context.Context, record Record) Record {
	if record.Stage != StagePlanReview {
		return record
	}
	item := f.item(record)
	detail, err := f.Gateway.FetchItemDetail(ctx, item.Type, item.ID)
	if err != nil {
		return f.fail(record, "读取事项详情失败："+err.Error())
	}
	return f.execute(ctx, record, item, detail, record.Plan, "")
}

// Reject 驳回方案，流程结束。
func (f *Flow) Reject(record Record, reason string) Record {
	if record.Stage != StagePlanReview {
		return record
	}
	record.Stage = StageRejected
	record.Error = strings.TrimSpace(reason)
	record.UpdatedAt = time.Now()
	f.persist(record)
	f.emit(record)
	return record
}

// execute 调 CLI 干活，然后进入审核；审核不过按 MaxRetries 重做。
func (f *Flow) execute(ctx context.Context, record Record, item domain.Item, detail domain.ItemDetail, plan, feedback string) Record {
	record.Stage = StageExecuting
	record.UpdatedAt = time.Now()
	f.emit(record)

	output, err := f.run(ctx, f.Config.Options, ExecutePrompt(item, detail, plan, feedback), "execute", f.dirFor(record))
	if err != nil {
		return f.fail(record, "执行失败："+err.Error())
	}
	record.Result = output
	record.Attempts++

	for {
		record.Stage = StageReviewing
		record.UpdatedAt = time.Now()
		f.emit(record)

		reviewOutput, reviewErr := f.run(ctx, f.Config.ReviewOptions, ReviewPrompt(item, detail, output), "review", f.dirFor(record))
		if reviewErr != nil {
			return f.fail(record, "审核失败："+reviewErr.Error())
		}
		verdict, ok := parseReview(reviewOutput)
		if !ok {
			return f.fail(record, "审核输出无法解析（需要包含 approved 的 JSON）")
		}
		record.Review = verdict.Summary
		if verdict.Approved {
			return f.complete(record, item, verdict)
		}
		if record.Attempts > f.Config.MaxRetries {
			record.Stage = StageFailed
			record.Error = "审核未通过且已达重做上限：" + verdict.Summary
			record.UpdatedAt = time.Now()
			f.persist(record)
			f.emit(record)
			return record
		}
		// 带着审核意见重做一轮。
		record.Stage = StageExecuting
		record.UpdatedAt = time.Now()
		f.emit(record)
		output, err = f.run(ctx, f.Config.Options, ExecutePrompt(item, detail, plan, verdict.Issues), "execute-retry", f.dirFor(record))
		if err != nil {
			return f.fail(record, "重做失败："+err.Error())
		}
		record.Result = output
		record.Attempts++
	}
}

// complete 审核通过后写回禅道：先备注，再改状态（备注失败不影响状态）。
func (f *Flow) complete(record Record, item domain.Item, verdict reviewVerdict) Record {
	record.Stage = StageDone
	record.UpdatedAt = time.Now()
	f.persist(record)

	comment := WriteBackComment(record, verdict)
	if err := f.Gateway.AddComment(context.Background(), item.Type, item.ID, comment); err != nil {
		record.Error = "写备注失败：" + err.Error()
	}
	action := FinishAction(item.Type)
	if action != "" {
		if err := f.Gateway.RunItemAction(context.Background(), item.Type, item.ID, action, nil); err != nil {
			record.Error = strings.TrimSpace(record.Error + " 改状态失败：" + err.Error())
		}
	}
	f.persist(record)
	f.emit(record)
	return record
}

func (f *Flow) run(ctx context.Context, opts agentcli.Options, prompt, label, dir string) (string, error) {
	if f.Runner == nil {
		return "", errors.New("未配置 CLI 执行器")
	}
	result, err := f.Runner.Run(ctx, f.Config.Spec, opts, prompt, f.Config.Workdir)
	f.saveArtifact(dir, label, prompt, result.Stdout, result.Stderr)
	f.saveCommand(dir, label, result.Command)
	if err != nil {
		return result.Stdout, err
	}
	return result.Stdout, nil
}

func (f *Flow) fail(record Record, message string) Record {
	record.Stage = StageFailed
	record.Error = message
	record.UpdatedAt = time.Now()
	f.persist(record)
	f.emit(record)
	return record
}

func (f *Flow) emit(record Record) {
	if f.OnUpdate != nil {
		f.OnUpdate(record)
	}
}

// dirFor 返回某条记录的目录：<Root>/<type>-<id>/<id>。
func (f *Flow) dirFor(record Record) string {
	if strings.TrimSpace(f.Config.Root) == "" {
		return ""
	}
	name := strings.ReplaceAll(record.ItemKey, ":", "-")
	return filepath.Join(f.Config.Root, name, record.ID)
}

func (f *Flow) persist(record Record) {
	dir := f.dirFor(record)
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(dir, "flow.json"), data, 0o600)
}

// saveArtifact 把每一步的提示词与输出落盘，便于复现与排查。
func (f *Flow) saveArtifact(dir, label, prompt, stdout, stderr string) {
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(dir, label+"-prompt.md"), []byte(prompt), 0o600)
	_ = os.WriteFile(filepath.Join(dir, label+"-output.txt"), []byte(stdout+"\n"+stderr), 0o600)
}

// saveCommand 记录本次 CLI 实际命令（提示词用 <prompt> 代替），
// 排查「模型/参数没生效」时需要看到真正传给 CLI 的内容。
func (f *Flow) saveCommand(dir, label, command string) {
	if dir == "" || strings.TrimSpace(command) == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(dir, label+"-cmd.txt"), []byte(command), 0o600)
}

func (f *Flow) item(record Record) domain.Item {
	return domain.Item{Type: domain.ItemType(record.ItemType), ID: record.ItemID, Title: record.Title, Project: record.Project}
}

// FinishAction 返回「审核通过后」该执行的生命周期动作：任务完成、Bug 解决。
func FinishAction(itemType domain.ItemType) string {
	switch itemType {
	case domain.ItemTask:
		return "finish"
	case domain.ItemBug:
		return "resolve"
	}
	return ""
}

// WriteBackComment 组装写回禅道的备注：改动摘要 + 验证结果 + 审核结论。
func WriteBackComment(record Record, verdict reviewVerdict) string {
	var b strings.Builder
	b.WriteString("禅道助手 · CLI 自动处理\n\n")
	if summary := section(record.Result, "已完成"); summary != "" {
		b.WriteString("改动：\n" + summary + "\n\n")
	}
	if verify := section(record.Result, "验证结果"); verify != "" {
		b.WriteString("验证：\n" + verify + "\n\n")
	}
	if verdict.Summary != "" {
		b.WriteString("审核：" + verdict.Summary + "\n")
	}
	if record.Attempts > 1 {
		fmt.Fprintf(&b, "重做次数：%d\n", record.Attempts-1)
	}
	return strings.TrimSpace(b.String())
}

// section 取回报里某个「## 小节」的正文。
func section(text, title string) string {
	lines := strings.Split(text, "\n")
	start := -1
	for index, line := range lines {
		trimmed := strings.TrimSpace(line)
		if start < 0 {
			if strings.HasPrefix(trimmed, "## ") && strings.Contains(trimmed, title) {
				start = index + 1
			}
			continue
		}
		if strings.HasPrefix(trimmed, "## ") {
			return strings.TrimSpace(strings.Join(lines[start:index], "\n"))
		}
	}
	if start < 0 {
		return ""
	}
	return strings.TrimSpace(strings.Join(lines[start:], "\n"))
}
