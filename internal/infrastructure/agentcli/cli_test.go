package agentcli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// 测试不依赖本机装了哪些 CLI：默认当作什么都找不到，个别测试自己换回真的。
func init() {
	lookPath = func(string) (string, error) { return "", exec.ErrNotFound }
}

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

// 只读调用把 Spec 的只读开关追加在参数末尾；普通调用不带。用户自己写了参数
// 模板时也照样追加。
func TestRunReadOnlyAppendsSpecFlags(t *testing.T) {
	t.Setenv("AGENTCLI_HELPER", "1")
	spec, _ := SpecFor(KindZCode)
	plain, err := helperRunner().Run(context.Background(), spec, Options{Model: "m"}, "正文", "")
	if err != nil {
		t.Fatalf("plain: %v", err)
	}
	// 带上空格比对：单独的 --mode 是 --model 的一部分。
	if strings.Contains(plain.Command, "--mode ") {
		t.Fatalf("普通调用不该带只读开关：%q", plain.Command)
	}
	for name, options := range map[string]Options{
		"默认模板": {Model: "m", ReadOnly: true},
		"自定义":  {Args: []string{"-p", "{prompt}"}, ReadOnly: true},
	} {
		result, err := helperRunner().Run(context.Background(), spec, options, "正文", "")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !strings.Contains(result.Command, "--mode build") {
			t.Errorf("%s：只读调用应带 --mode build：%q", name, result.Command)
		}
	}
	// 没有只读模式的 CLI 什么也不追加。
	workbuddy, _ := SpecFor(KindWorkBuddy)
	result, err := helperRunner().Run(context.Background(), workbuddy, Options{Args: []string{"-p", "{prompt}"}, ReadOnly: true}, "正文", "")
	if err != nil {
		t.Fatal(err)
	}
	if result.Command != "workbuddy -p <prompt>" {
		t.Fatalf("WorkBuddy 没有只读开关，命令应为 %q，得到 %q", "workbuddy -p <prompt>", result.Command)
	}
}

// ZCode 的只读开关必须是无界面模式认的那个：-p 模式不接受 --help 里列出的
// plan，填错了每次梳理都会直接失败。
func TestZCodeReadOnlyArgsUseHeadlessMode(t *testing.T) {
	spec, _ := SpecFor(KindZCode)
	if got := strings.Join(spec.ReadOnlyArgs, " "); got != "--mode build" {
		t.Fatalf("ZCode 只读开关 = %q，应为 --mode build", got)
	}
}

// CLI 失败时常在标准错误里刷一大段堆栈，末尾几行看不出原因：取第一行错误，
// 最后一行如果还是另一句错误就一并带上。
func TestFailureSummaryPicksTheFirstErrorLine(t *testing.T) {
	const cause = "APICallError [AI_APICallError]: Cannot connect to API: getaddrinfo ENOTFOUND sub.example.invalid"
	const stack = "    at handleFetchError (D:\\cli\\vendor\\zcode.cjs:2087:6018)\n    at async fn (D:\\cli\\vendor\\zcode.cjs:2165:964) {\n      [Object], [Object],\n              [Object]\n"
	stderr := cause + "\n" + stack + cause + "\n" + stack + "Error: Turn execution failed (traceId: 45d65e61)\n"
	got := failureSummary("", stderr)
	want := cause + "；Error: Turn execution failed (traceId: 45d65e61)"
	if got != want {
		t.Fatalf("failureSummary() = %q, want %q", got, want)
	}
	for name, tc := range map[string]struct{ stdout, stderr, want string }{
		"只有一句错误":   {"报告正文", "Error: 模型不存在\n", "Error: 模型不存在"},
		"中文错误":     {"", "执行失败：参数不对\n", "执行失败：参数不对"},
		"堆栈里的不算":   {"", "Error: x\n    at FetchError (a.js:1:1)", "Error: x"},
		"没有错误行取末行": {"报告正文", "警告: 已弃用\n用法见 --help", "用法见 --help"},
		"标准错误为空":   {"第一行\n最后一行\n", "", "最后一行"},
		"什么都没有":    {"\n", "\n", "无输出"},
	} {
		if got := failureSummary(tc.stdout, tc.stderr); got != tc.want {
			t.Errorf("%s: failureSummary() = %q, want %q", name, got, tc.want)
		}
	}
	if got := failureSummary("", "Error: "+strings.Repeat("长", 400)); len([]rune(got)) != 301 {
		t.Errorf("过长的错误没有截断：%d 个字符", len([]rune(got)))
	}
}

// 失败原因里不再出现整段堆栈。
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

// writeNodeShim 造一个 npm 风格的安装：.cmd 垫片引用 node_modules 里的入口，
// 旁边放一个假的 node.exe。
func writeNodeShim(t *testing.T) (shim, node, script string) {
	t.Helper()
	dir := t.TempDir()
	script = filepath.Join(dir, "node_modules", "demo", "bin", "cli.js")
	if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(script, []byte("// stub\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	node = filepath.Join(dir, "node.exe")
	if err := os.WriteFile(node, []byte("stub"), 0o600); err != nil {
		t.Fatal(err)
	}
	shim = filepath.Join(dir, "demo.cmd")
	content := "@ECHO off\n\"%dp0%\\node.exe\" \"%dp0%\\node_modules\\demo\\bin\\cli.js\" %*\n"
	if err := os.WriteFile(shim, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return shim, node, script
}

// npm 的 .cmd 垫片会拆坏带引号/换行的提示词；能识别 node 入口时应直接起 node。
func TestResolveNodeShimRunsNodeEntry(t *testing.T) {
	shim, node, script := writeNodeShim(t)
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

// 只写了名字（设置里没填可执行文件）时也要认出 PATH 上的 .cmd 垫片：否则
// 提示词要经 cmd.exe 转手，多行、引号都会被拆坏。
func TestRunResolvesBareNameToNodeShim(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("只有 Windows 上有 .cmd 垫片")
	}
	t.Setenv("AGENTCLI_HELPER", "1")
	shim, node, script := writeNodeShim(t)
	t.Setenv("PATH", filepath.Dir(shim))
	lookPath = exec.LookPath
	t.Cleanup(func() { lookPath = func(string) (string, error) { return "", exec.ErrNotFound } })

	spec := Spec{Kind: KindZCode, Executable: "demo", Args: []string{"-p", "{prompt}"}, ReadOnlyArgs: []string{"--mode", "build"}}
	prompt := "第一行 \"带引号\"\n第二行 --model 不是参数\n"
	result, err := helperRunner().Run(context.Background(), spec, Options{ReadOnly: true}, prompt, "")
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	want := node + " " + script + " -p <prompt> --mode build"
	if result.Command != want {
		t.Fatalf("command = %q, want %q", result.Command, want)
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
