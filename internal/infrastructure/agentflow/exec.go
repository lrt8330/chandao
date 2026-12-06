package agentflow

import (
	"bytes"
	"context"
	"strings"
	"time"
)

// maxStderrBytes 是验证命令标准错误的保存上限；大部分工具把结果写在标准输出，
// 标准错误只留够看报错的量。
const maxStderrBytes = 256 << 10

// ShellCommand 用系统 shell 在 dir 里执行一条命令（验证命令用），输出最多
// 读 maxBytes。超时、被中断或没能启动时 error 非空；退出码非零不算，由调用方
// 看 ExitCode。
func ShellCommand(ctx context.Context, dir, command string, maxBytes int64) (RunResult, error) {
	if maxBytes <= 0 {
		maxBytes = maxVerifyBytes
	}
	stdout := &cappedWriter{limit: int(maxBytes)}
	stderr := &cappedWriter{limit: maxStderrBytes}
	cmd := shellCommand(ctx, dir, command)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	started := time.Now()
	result := RunResult{Command: command}
	if err := cmd.Start(); err != nil {
		result.Err = "命令没能启动：" + err.Error()
		return result, err
	}
	waitErr := cmd.Wait()
	result.DurationSeconds = int(time.Since(started).Round(time.Second) / time.Second)
	result.At = time.Now()
	if cmd.ProcessState != nil {
		result.ExitCode = cmd.ProcessState.ExitCode()
	}
	result.Output = stdout.String()
	if extra := strings.TrimSpace(stderr.String()); extra != "" {
		result.Output = strings.TrimRight(result.Output, "\r\n") + "\n[标准错误]\n" + extra + "\n"
	}
	if ctx.Err() != nil {
		if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
			result.Err = "验证超时"
		} else {
			result.Err = "验证被中断"
		}
		return result, ctx.Err()
	}
	if waitErr != nil && result.ExitCode == -1 {
		result.Err = "命令没能执行完：" + waitErr.Error()
		return result, waitErr
	}
	return result, nil
}

// cappedWriter 把输出留在内存里，超过上限就丢中间的一段：开头和结尾都保住。
type cappedWriter struct {
	limit int
	buf   bytes.Buffer
	// over 标出丢过内容。
	over bool
}

func (w *cappedWriter) Write(data []byte) (int, error) {
	w.buf.Write(data)
	if w.buf.Len() > 2*w.limit {
		kept := append([]byte(nil), w.buf.Bytes()[w.limit:]...)
		w.buf.Reset()
		w.buf.Write(kept)
		w.over = true
	}
	return len(data), nil
}

func (w *cappedWriter) String() string {
	if w.buf.Len() <= w.limit {
		return w.buf.String()
	}
	cut := w.buf.Bytes()[w.buf.Len()-w.limit:]
	for len(cut) > 0 && cut[0]&0xC0 == 0x80 {
		cut = cut[1:]
	}
	if index := bytes.Index(cut, []byte("\n")); index >= 0 {
		cut = cut[index+1:]
	}
	return "…（前面已截断）\n" + string(cut)
}
