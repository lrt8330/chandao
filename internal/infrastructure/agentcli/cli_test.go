package agentcli

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// helper 让测试用当前测试进程冒充 CLI：按环境变量输出并返回指定退出码。
func TestHelperProcess(t *testing.T) {
	if os.Getenv("AGENTCLI_HELPER") != "1" {
		return
	}
	if msg := os.Getenv("AGENTCLI_STDOUT"); msg != "" {
		os.Stdout.WriteString(msg)
	}
	if msg := os.Getenv("AGENTCLI_STDERR"); msg != "" {
		os.Stderr.WriteString(msg)
	}
	if code := os.Getenv("AGENTCLI_EXIT"); code == "1" {
		os.Exit(1)
	}
	if sleep := os.Getenv("AGENTCLI_SLEEP"); sleep != "" {
		d, _ := time.ParseDuration(sleep)
		time.Sleep(d)
	}
	os.Exit(0)
}

func helperRunner() Runner {
	return Runner{NewCommand: func(ctx context.Context, _ string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=TestHelperProcess", "--"}, args...)...)
	}}
}

func TestExpandDropsEmptyPlaceholdersWithTheirFlag(t *testing.T) {
	spec, ok := SpecFor(KindZCode)
	if !ok {
		t.Fatal("zcode spec missing")
	}
	args, useStdin, err := Expand(spec.Args, Values{Prompt: "正文", Model: "glm-4.6"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"-p", "正文", "--model", "glm-4.6"}
	if strings.Join(args, " ") != strings.Join(want, " ") {
		t.Fatalf("args = %v, want %v", args, want)
	}
	if useStdin {
		t.Fatal("stdin should not be used")
	}
}

func TestExpandRejectsTemplateWithoutPrompt(t *testing.T) {
	_, _, err := Expand([]string{"--model", "{model}"}, Values{Model: "x"})
	if err == nil {
		t.Fatal("template without prompt must fail")
	}
}

func TestExpandRequiresPromptValue(t *testing.T) {
	_, _, err := Expand([]string{"-p", "{prompt}"}, Values{})
	if err == nil {
		t.Fatal("empty prompt must fail")
	}
}

func TestExpandSupportsStdinPlaceholder(t *testing.T) {
	args, useStdin, err := Expand([]string{"-p", "-", "{stdin}"}, Values{Prompt: "正文"})
	if err != nil {
		t.Fatal(err)
	}
	if !useStdin || strings.Join(args, " ") != "-p -" {
		t.Fatalf("args = %v, useStdin = %v", args, useStdin)
	}
}

func TestRunCapturesOutputAndExitCode(t *testing.T) {
	t.Setenv("AGENTCLI_HELPER", "1")
	t.Setenv("AGENTCLI_STDOUT", "分析完成")
	spec, _ := SpecFor(KindWorkBuddy)
	result, err := helperRunner().Run(context.Background(), spec, Options{Args: []string{"-p", "{prompt}"}}, "做点什么", "")
	if err != nil {
		t.Fatalf("run: %v (%+v)", err, result)
	}
	if result.Stdout != "分析完成" || result.ExitCode != 0 {
		t.Fatalf("result = %+v", result)
	}
	if !strings.Contains(result.Command, "-p") {
		t.Fatalf("command = %q", result.Command)
	}
}

func TestRunReportsFailureWithStderr(t *testing.T) {
	t.Setenv("AGENTCLI_HELPER", "1")
	t.Setenv("AGENTCLI_STDERR", "模型不存在")
	t.Setenv("AGENTCLI_EXIT", "1")
	spec, _ := SpecFor(KindQoder)
	result, err := helperRunner().Run(context.Background(), spec, Options{Args: []string{"-p", "{prompt}"}}, "做点什么", "")
	if err == nil || !strings.Contains(err.Error(), "模型不存在") {
		t.Fatalf("err = %v", err)
	}
	if result.ExitCode != 1 {
		t.Fatalf("exit code = %d", result.ExitCode)
	}
}

func TestRunTimesOut(t *testing.T) {
	t.Setenv("AGENTCLI_HELPER", "1")
	t.Setenv("AGENTCLI_SLEEP", "2s")
	spec, _ := SpecFor(KindWorkBuddy)
	started := time.Now()
	_, err := helperRunner().Run(context.Background(), spec, Options{
		Args: []string{"-p", "{prompt}"}, Timeout: 100 * time.Millisecond,
	}, "慢任务", "")
	if err == nil || !strings.Contains(err.Error(), "超时") {
		t.Fatalf("err = %v", err)
	}
	if time.Since(started) > 1500*time.Millisecond {
		t.Fatalf("timeout took %s", time.Since(started))
	}
}

func TestRunRequiresExecutable(t *testing.T) {
	_, err := Runner{}.Run(context.Background(), Spec{}, Options{Args: []string{"-p", "{prompt}"}}, "x", "")
	if err == nil {
		t.Fatal("missing executable must fail")
	}
}
