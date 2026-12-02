package agentcli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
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
	if strings.Contains(result.Command, "做点什么") || !strings.Contains(result.Command, "<prompt>") {
		t.Fatalf("command should elide the prompt: %q", result.Command)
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

// npm 的 .cmd 垫片会拆坏带引号/换行的提示词；能识别 node 入口时应直接起 node。
func TestResolveNodeShimRunsNodeEntry(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "node_modules", "demo", "bin", "cli.js")
	if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(script, []byte("// stub\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	node := filepath.Join(dir, "node.exe")
	if err := os.WriteFile(node, []byte("stub"), 0o600); err != nil {
		t.Fatal(err)
	}
	shim := filepath.Join(dir, "demo.cmd")
	content := "@ECHO off\n\"%dp0%\\node.exe\" \"%dp0%\\node_modules\\demo\\bin\\cli.js\" %*\n"
	if err := os.WriteFile(shim, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	gotNode, gotArgs, ok := resolveNodeShim(shim, []string{"-p", "长提示词", "--model", "p/m"})
	if !ok {
		t.Fatal("node shim not resolved")
	}
	if gotNode != node {
		t.Fatalf("node = %q, want %q", gotNode, node)
	}
	want := []string{script, "-p", "长提示词", "--model", "p/m"}
	if strings.Join(gotArgs, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("args = %v, want %v", gotArgs, want)
	}
}

// 普通批处理（不引用 node_modules）保持原调用方式。
func TestResolveNodeShimIgnoresPlainBatch(t *testing.T) {
	dir := t.TempDir()
	shim := filepath.Join(dir, "plain.cmd")
	if err := os.WriteFile(shim, []byte("@echo off\necho hi\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := resolveNodeShim(shim, []string{"x"}); ok {
		t.Fatal("plain batch should not be treated as a node shim")
	}
}
