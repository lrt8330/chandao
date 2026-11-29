// Package applog 提供应用级滚动日志：单文件、超限轮转一份、互斥写入。
// 只记录操作结果与错误类别，不记录凭据、token 或完整页面内容。
package applog

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	// defaultMaxBytes 超限后把当前日志挪到 .1（只留一代）。
	defaultMaxBytes = 2 << 20 // 2 MiB
)

// Logger 是互斥安全的文件日志；nil Logger 的所有方法为空操作。
type Logger struct {
	mu   sync.Mutex
	path string
	max  int64
}

// Open 在 dir/logs/app.log 打开（必要时创建）日志；超过 max 字节时轮转。
// max<=0 取默认值。目录无法创建等错误不致命：返回的 Logger 仍可用
// （写入失败静默丢弃，应用功能不受影响）。
func Open(dir string, max int64) *Logger {
	if max <= 0 {
		max = defaultMaxBytes
	}
	logDir := filepath.Join(dir, "logs")
	_ = os.MkdirAll(logDir, 0o755)
	return &Logger{path: filepath.Join(logDir, "app.log"), max: max}
}

func (l *Logger) Infof(format string, args ...any)  { l.write("INFO", format, args...) }
func (l *Logger) Errorf(format string, args ...any) { l.write("ERROR", format, args...) }

func (l *Logger) write(level, format string, args ...any) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.rotateLocked()
	file, err := os.OpenFile(l.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer file.Close()
	line := fmt.Sprintf("%s %s %s\n", time.Now().Format("2006-01-02 15:04:05.000"), level, fmt.Sprintf(format, args...))
	_, _ = file.WriteString(line)
}

// rotateLocked 超限时把 app.log 轮转为 app.log.1（覆盖上一代）。
func (l *Logger) rotateLocked() {
	info, err := os.Stat(l.path)
	if err != nil || info.Size() < l.max {
		return
	}
	_ = os.Rename(l.path, l.path+".1")
}
