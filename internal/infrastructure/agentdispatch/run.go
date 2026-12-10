package agentdispatch

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Run 是一次调度的落盘记录：prompt.md、events.jsonl、result.md、status.json。
type Run struct {
	mu       sync.Mutex
	dir      string
	status   runStatus
	finished bool
}

// RunInfo 是对外展示的一次运行摘要（ListRuns 返回）。
type RunInfo struct {
	ItemKey     string
	ItemType    string
	ItemID      string
	Suggest     string
	Dir         string
	Status      string
	Completion  string
	Message     string
	StartedAt   time.Time
	FinishedAt  time.Time
	ResultFound bool
}

// ID 返回运行目录名，作为回传 API 的 runId。
func (r *Run) ID() string { return filepath.Base(r.dir) }

// ItemKey 返回 runs 目录里的事项键（type:id）。
func (r *Run) ItemKey() string {
	return filepath.Base(filepath.Dir(r.dir))
}

// CreateRun 建立 run 目录、起始事件与初始 status.json。
func CreateRun(root string, itemKey string, at time.Time) (*Run, error) {
	base := filepath.Join(root, "runs", sanitizeDirName(itemKey), at.UTC().Format("20060102-150405"))
	parent := filepath.Dir(base)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return nil, fmt.Errorf("创建运行目录父级失败: %w", err)
	}
	var dir string
	for suffix := 1; ; suffix++ {
		candidate := base
		if suffix > 1 {
			candidate = fmt.Sprintf("%s-%d", base, suffix)
		}
		// Mkdir is the ownership claim: an existing directory belongs to an
		// earlier run, including runs created by older versions without a marker.
		if err := os.Mkdir(candidate, 0o755); err == nil {
			dir = candidate
			break
		} else if !errors.Is(err, os.ErrExist) {
			return nil, fmt.Errorf("创建运行目录失败: %w", err)
		}
	}
	run := &Run{dir: dir, status: runStatus{Status: "launched", StartedAt: at}}
	if err := run.appendEvent(at, "started", "调度已创建"); err != nil {
		return nil, err
	}
	if err := run.saveStatus(); err != nil {
		return nil, err
	}
	return run, nil
}

// WritePrompt 把组装好的提示词写入 run 目录。
func (r *Run) WritePrompt(prompt string) error {
	if err := os.WriteFile(filepath.Join(r.dir, "prompt.md"), []byte(prompt), 0o644); err != nil {
		return fmt.Errorf("写入 prompt.md 失败: %w", err)
	}
	return nil
}

func (r *Run) Dir() string { return r.dir }

func (r *Run) ResultPath() string { return filepath.Join(r.dir, "result.md") }

// Event 记录一条过程事件：type = started/launched/injected/degraded/result/done/timeout/error。
func (r *Run) Event(at time.Time, kind, message string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.appendEvent(at, kind, message)
}

func (r *Run) appendEvent(at time.Time, kind, message string) error {
	entry, err := json.Marshal(map[string]string{
		"ts": at.UTC().Format(time.RFC3339Nano), "type": kind, "message": message,
	})
	if err != nil {
		return err
	}
	file, err := os.OpenFile(filepath.Join(r.dir, "events.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("写入事件失败: %w", err)
	}
	defer file.Close()
	if _, err := file.Write(append(entry, '\n')); err != nil {
		return fmt.Errorf("写入事件失败: %w", err)
	}
	return nil
}

// Status 返回当前状态副本。
func (r *Run) Status() runStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.status
}

// itemFields 从目录键解析 type:id。
func (r *Run) itemFields() (key, itemType, itemID string) {
	key = r.ItemKey()
	if parts := strings.SplitN(key, ":", 2); len(parts) == 2 {
		return key, parts[0], parts[1]
	}
	return key, "", ""
}

// WriteResult 覆盖写入 result.md（回传 API 的兜底落盘）。
func (r *Run) WriteResult(text string) error {
	return os.WriteFile(r.ResultPath(), []byte(text), 0o644)
}

// CompleteFromReport 把一段回报文本（剪贴板导入或回传 API）记为完成：
// 写入 result.md、更新 status 并追加事件。已完成的 run 保持原状。
// 返回解析出的完成程度；文本没有正式回报标记时返回 false 且不动状态。
func (r *Run) CompleteFromReport(text, source string) (string, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.finished {
		return r.status.Completion, true, nil
	}
	report, ok := ExtractReport(text)
	if !ok {
		return "", false, nil
	}
	if err := os.WriteFile(r.ResultPath(), []byte(report), 0o644); err != nil {
		return "", false, fmt.Errorf("write agent result: %w", err)
	}
	completion := parseCompletion(report)
	now := time.Now()
	next := r.status
	next.Status = "done"
	next.Message = "已收到回报（来源：" + source + "）。"
	next.Completion = completion
	next.ResultFound = true
	next.Suggest = parseSuggestAction(report)
	next.ItemKey, next.ItemType, next.ItemID = r.itemFields()
	next.FinishedAt = now
	if err := r.appendEvent(now, "done", next.Message); err != nil {
		return "", false, fmt.Errorf("record completed agent result: %w", err)
	}
	if err := r.saveStatusValueLocked(next); err != nil {
		return "", false, fmt.Errorf("save completed agent status: %w", err)
	}
	r.status = next
	r.finished = true
	return completion, true, nil
}

// MarkInjected / MarkDegraded 更新 status.json。
func (r *Run) MarkInjected(message string) error {
	return r.transition("injected", message)
}

func (r *Run) MarkDegraded(message string) error {
	return r.transition("degraded", message)
}

// Finish 在发现 result.md、回传 API 或超时时收尾；已完成则保持原状。
func (r *Run) Finish(status, message, completion string, resultFound bool, at time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.finished {
		return nil
	}
	next := r.status
	next.Status = status
	next.Message = message
	next.Completion = completion
	next.ResultFound = resultFound
	next.FinishedAt = at
	if err := r.appendEvent(at, status, message); err != nil {
		return fmt.Errorf("record agent run finish: %w", err)
	}
	if err := r.saveStatusValueLocked(next); err != nil {
		return fmt.Errorf("save agent run finish: %w", err)
	}
	r.status = next
	r.finished = true
	return nil
}

func (r *Run) transition(status, message string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	next := r.status
	next.Status = status
	next.Message = message
	now := time.Now()
	if err := r.appendEvent(now, status, message); err != nil {
		return fmt.Errorf("record agent run transition: %w", err)
	}
	if err := r.saveStatusValueLocked(next); err != nil {
		return fmt.Errorf("save agent run transition: %w", err)
	}
	r.status = next
	return nil
}

func (r *Run) saveStatus() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.saveStatusLocked()
}

func (r *Run) saveStatusLocked() error {
	return r.saveStatusValueLocked(r.status)
}

func (r *Run) saveStatusValueLocked(status runStatus) error {
	data, err := json.MarshalIndent(status, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(r.dir, "status.json"), data, 0o644)
}

// ListRuns 扫描 runs 根目录下最近的运行记录（按开始时间倒序）。
func ListRuns(root string, limit int) []RunInfo {
	pattern := filepath.Join(root, "runs", "*", "*", "status.json")
	matches, _ := filepath.Glob(pattern)
	infos := make([]RunInfo, 0, len(matches))
	for _, m := range matches {
		data, err := os.ReadFile(m)
		if err != nil {
			continue
		}
		var st runStatus
		if json.Unmarshal(data, &st) != nil {
			continue
		}
		dir := filepath.Dir(m)
		itemKey := filepath.Base(filepath.Dir(dir))
		infos = append(infos, RunInfo{
			ItemKey: itemKey, ItemType: st.ItemType, ItemID: st.ItemID, Suggest: st.Suggest,
			Dir:    dir,
			Status: st.Status, Completion: st.Completion, Message: st.Message,
			StartedAt: st.StartedAt, FinishedAt: st.FinishedAt, ResultFound: st.ResultFound,
		})
	}
	sort.Slice(infos, func(i, j int) bool { return infos[i].StartedAt.After(infos[j].StartedAt) })
	if limit > 0 && len(infos) > limit {
		infos = infos[:limit]
	}
	return infos
}

// RunDetailEvent 是 events.jsonl 里的一行。
type RunDetailEvent struct {
	Time    time.Time
	Type    string
	Message string
}

// RunDetail 是一次运行的完整记录视图：事件时间线 + 回报全文。
type RunDetail struct {
	Events   []RunDetailEvent
	Result   string
	Suggest  string
	ItemType string
	ItemID   string
}

// Detail 读取该 run 的 events.jsonl 与 result.md；回报里的「建议的禅道
// 操作」一并解析出来供界面引导。
func (r *Run) Detail() (RunDetail, error) {
	detail := RunDetail{}
	data, err := os.ReadFile(filepath.Join(r.dir, "events.jsonl"))
	if err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			var entry struct {
				TS      string `json:"ts"`
				Type    string `json:"type"`
				Message string `json:"message"`
			}
			if json.Unmarshal([]byte(line), &entry) != nil {
				continue
			}
			at, _ := time.Parse(time.RFC3339Nano, entry.TS)
			detail.Events = append(detail.Events, RunDetailEvent{Time: at, Type: entry.Type, Message: entry.Message})
		}
	}
	if result, err := os.ReadFile(r.ResultPath()); err == nil {
		detail.Result = string(result)
		detail.Suggest = parseSuggestAction(detail.Result)
	}
	if key := r.ItemKey(); strings.Contains(key, ":") {
		parts := strings.SplitN(key, ":", 2)
		detail.ItemType, detail.ItemID = parts[0], parts[1]
	}
	return detail, nil
}

// DetailFromDir 从运行目录直接读取（界面不需要持有 *Run）。
func DetailFromDir(dir string) (RunDetail, error) {
	run := Run{dir: dir}
	return run.Detail()
}

// parseSuggestAction 提取回报里「## 建议的禅道操作」小节的首个要点行。
func parseSuggestAction(report string) string {
	lines := strings.Split(report, "\n")
	inSection := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "## ") {
			inSection = strings.Contains(trimmed, "建议的禅道操作")
			continue
		}
		if !inSection {
			continue
		}
		if trimmed == "" {
			continue
		}
		return strings.TrimPrefix(trimmed, "- ")
	}
	return ""
}

// CreateExternalRun 为「不经窗口注入」的智能体来源（如 MCP 直连）建立
// 运行记录：写入来源事件与回报全文，直接收尾为 done。
func CreateExternalRun(root, itemKey, source, result string) (*Run, error) {
	now := time.Now()
	run, err := CreateRun(root, itemKey, now)
	if err != nil {
		return nil, err
	}
	if err := run.WritePrompt("# 外部智能体来源\n\n来源：" + source + "\n事项：" + itemKey + "\n本运行由 MCP/外部通道上报，无注入提示词。\n"); err != nil {
		return nil, fmt.Errorf("write external run prompt: %w", err)
	}
	if err := run.Event(now, source+"-start", "外部来源开始"); err != nil {
		return nil, fmt.Errorf("record external run start: %w", err)
	}
	_, completed, err := run.CompleteFromReport(result, source)
	if err != nil {
		return nil, err
	}
	if !completed {
		// 回报没有正式标记时也接受：原文落盘并收尾。
		if err := run.WriteResult(result); err != nil {
			return nil, fmt.Errorf("write external run result: %w", err)
		}
		if err := run.Finish("done", "已收到外部回报（来源："+source+"）。", parseCompletion(result), true, time.Now()); err != nil {
			return nil, err
		}
	}
	return run, nil
}
