package agentflow

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// 各平台的样例命令：回显一段文字、回显带空格的带引号参数、输出很多行、
// 以非零退出、长时间不结束。
func shellSamples() map[string]string {
	if runtime.GOOS == "windows" {
		return map[string]string{
			"echo":   `echo hello`,
			"quoted": `echo "a b">out.txt && type out.txt`,
			"many":   `for /L %i in (1,1,400) do @echo line%i`,
			"fail":   `ver >nul & exit /b 7`,
			"sleep":  `ping -n 30 127.0.0.1 >nul`,
			"script": `go`,
		}
	}
	return map[string]string{
		"echo":   `echo hello`,
		"quoted": `echo "a b">out.txt && cat out.txt`,
		"many":   `for i in $(seq 1 400); do echo line$i; done`,
		"fail":   `exit 7`,
		"sleep":  `sleep 30`,
		"script": `sh`,
	}
}

func TestShellCommandRunsAndCapsOutput(t *testing.T) {
	samples := shellSamples()
	dir := t.TempDir()
	result, err := ShellCommand(context.Background(), dir, samples["echo"], 0)
	// 用时按整秒四舍五入：机器忙的时候 cmd.exe 起得慢，半秒以上就是 1 秒，
	// 所以只要求它很快跑完，不卡在「正好是 0」上。
	if err != nil || result.ExitCode != 0 || !strings.Contains(result.Output, "hello") || result.DurationSeconds > 5 {
		t.Fatalf("最简单的命令应当跑通：%+v %v", result, err)
	}
	if result.Err != "" || result.OK {
		t.Errorf("退出码为 0、没有出错时不该带说明；OK 由 verify 来填：%+v", result)
	}

	// 命令里带引号也不能被拆坏，工作目录也要对得上。
	result, err = ShellCommand(context.Background(), dir, samples["quoted"], 0)
	if err != nil || result.ExitCode != 0 || !strings.Contains(result.Output, "a b") {
		t.Errorf("带引号的命令跑不对：%+v %v", result, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "out.txt")); err != nil {
		t.Errorf("命令应当在给定目录里执行：%v", err)
	}

	// 输出太长时保住结尾（上限给得很小）。
	result, err = ShellCommand(context.Background(), dir, samples["many"], 2000)
	if err != nil || result.ExitCode != 0 || !strings.Contains(result.Output, "line400") || !strings.Contains(result.Output, "前面已截断") || len(result.Output) > 2600 {
		t.Errorf("截断后应当保住结尾并写明：%v %d 字节 %.200s", err, len(result.Output), result.Output)
	}

	// 退出码非零不算 error，由调用方看 ExitCode。
	result, err = ShellCommand(context.Background(), dir, samples["fail"], 0)
	if err != nil || result.ExitCode != 7 {
		t.Errorf("失败的命令应当带退出码返回：%+v %v", result, err)
	}
}

func TestShellCommandTimeout(t *testing.T) {
	samples := shellSamples()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	started := time.Now()
	result, err := ShellCommand(ctx, t.TempDir(), samples["sleep"], 0)
	if err == nil || result.Err != "验证超时" {
		t.Errorf("超时应当报出来：%+v %v", result, err)
	}
	if time.Since(started) > 20*time.Second {
		t.Errorf("超时后命令应当很快被结束，实际用了 %s", time.Since(started))
	}
	// 被中断也算没跑完。
	ctx, cancel = context.WithCancel(context.Background())
	cancel()
	if _, err := ShellCommand(ctx, t.TempDir(), samples["echo"], 0); err == nil {
		t.Error("上下文已取消时不应当跑成功")
	}
}
