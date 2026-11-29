package agentdispatch

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Run 是一次调度的落盘记录：prompt.md、events.jsonl、result.md、status.json。
type Run struct {
	mu     sync.Mutex
	dir    string
	status runStatus
}

// CreateRun 建立 run 目录、起始事件与初始 status.json。
func CreateRun(root string, itemKey string, at time.Time) (*Run, error) {
	dir := filepath.Join(root, "runs", sanitizeDirName(itemKey), at.UTC().Format("20060102-150405"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("创建运行目录失败: %w", err)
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

// MarkInjected / MarkDegraded / Finish 更新 status.json。
func (r *Run) MarkInjected(message string) {
	r.transition("injected", message)
}

func (r *Run) MarkDegraded(message string) {
	r.transition("degraded", message)
}

// Finish 在发现 result.md 或超时时收尾；completion 为空表示未知。
func (r *Run) Finish(status, message, completion string, resultFound bool, at time.Time) {
	r.mu.Lock()
	r.status.Status = status
	r.status.Message = message
	r.status.Completion = completion
	r.status.ResultFound = resultFound
	r.status.FinishedAt = at
	_ = r.appendEvent(at, status, message)
	r.saveStatusLocked()
	r.mu.Unlock()
}

func (r *Run) transition(status, message string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.status.Status = status
	r.status.Message = message
	_ = r.appendEvent(time.Now(), status, message)
	r.saveStatusLocked()
}

func (r *Run) saveStatus() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.saveStatusLocked()
}

func (r *Run) saveStatusLocked() error {
	data, err := json.MarshalIndent(r.status, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(r.dir, "status.json"), data, 0o644)
}

// WaitForResult 轮询 result.md 直到出现正式回报或 ctx 结束。
func WaitForResult(ctx context.Context, run *Run, interval time.Duration, onTick func()) (string, bool) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return "", false
		case <-ticker.C:
			if onTick != nil {
				onTick()
			}
			data, err := os.ReadFile(run.ResultPath())
			if err != nil {
				continue
			}
			report, ok := ExtractReport(string(data))
			if !ok {
				continue
			}
			return report, true
		}
	}
}
