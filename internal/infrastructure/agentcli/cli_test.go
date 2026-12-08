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
// 设了 AGENTCLI_ENV_REPORT 就把那个环境变量的值写到标准输出，用来核对传给
// 子进程的环境变量。
func TestHelperProcess(t *testing.T) {
	if os.Getenv("AGENTCLI_HELPER") != "1" {
		return
	}
	if name := os.Getenv("AGENTCLI_ENV_REPORT"); name != "" {
		os.Stdout.WriteString("env:" + os.Getenv(name) + "\n")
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
	// 用一份带模型/思考占位的模板：ZCode 自己的 Args 已经不含这些开关了。
	template := []string{"-p", "{prompt}", "--model", "{model}", "--effort", "{thinking}"}
	args, useStdin, err := Expand(template, Values{Prompt: "正文", Model: "glm-4.6"})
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

// ZCode 0.18.x 的 -p 模式不认 --model / --effort（实测报 Unknown option），
// spec 里不能再带这两个开关：填了模型会让整条命令直接失败。
func TestZCodeSpecHasNoUnsupportedFlags(t *testing.T) {
	spec, ok := SpecFor(KindZCode)
	if !ok {
		t.Fatal("zcode spec missing")
	}
	for _, arg := range spec.Args {
		if arg == "--model" || arg == "--effort" || arg == "--context" {
			t.Fatalf("ZCode 不支持 %s，不能写进 Args：%v", arg, spec.Args)
		}
	}
	args, _, err := Expand(spec.Args, Values{Prompt: "正文", Model: "glm-5.3", Thinking: "high", Context: "128k"})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(args, " "); got != "-p 正文" {
		t.Fatalf("args = %q, want %q", got, "-p 正文")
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
	t.Setenv("AGENTCLI_STDOUT", "完成")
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
	qoder, _ := SpecFor(KindQoder)
	result, err := helperRunner().Run(context.Background(), qoder, Options{Args: []string{"-p", "{prompt}"}, ReadOnly: true}, "正文", "")
	if err != nil {
		t.Fatal(err)
	}
	if result.Command != "qoder -p <prompt>" {
		t.Fatalf("Qoder 没有只读开关，命令应为 %q，得到 %q", "qoder -p <prompt>", result.Command)
	}
}

// WorkBuddy Code CLI 的国内版和国际版是同一条 codebuddy 命令，靠环境变量
// 区分；只读和执行的开关是实测出来的那两组。
func TestWorkBuddyEditionsShareCommandAndDifferByEnvironment(t *testing.T) {
	china, ok := SpecFor(KindWorkBuddy)
	if !ok {
		t.Fatal("workbuddy spec missing")
	}
	international, ok := SpecFor(KindWorkBuddyAI)
	if !ok {
		t.Fatal("workbuddy-ai spec missing")
	}
	for name, spec := range map[string]Spec{"国内版": china, "国际版": international} {
		if spec.Executable != "codebuddy" {
			t.Errorf("%s：可执行文件 = %q，应为 codebuddy", name, spec.Executable)
		}
		if got := strings.Join(spec.ReadOnlyArgs, " "); got != "--tools Read,Grep,Glob" {
			t.Errorf("%s：只读开关 = %q", name, got)
		}
		if got := strings.Join(spec.ExecuteArgs, " "); got != "-y" {
			t.Errorf("%s：执行开关 = %q", name, got)
		}
		// 只读时读代码目录之外的文件要预先放行：读文件 + 加目录，两个一起给。
		if got := strings.Join(spec.ReadDirsArgs, " "); got != "--allowedTools Read --add-dir" {
			t.Errorf("%s：额外可读目录的写法 = %q", name, got)
		}
		if spec.ReadOnlyNote == "" || spec.Setup == "" || spec.ModelHint == "" {
			t.Errorf("%s：给用户看的说明不全：%+v", name, spec)
		}
		args, useStdin, err := Expand(spec.Args, Values{Prompt: "正文", Model: "m", Thinking: "high", Context: "200k"})
		if err != nil || useStdin {
			t.Fatalf("%s：展开模板：%v", name, err)
		}
		// 没有 --thinking / --context：推理强度是 --effort，上下文是 --context-window。
		if want := "-p 正文 --model m --effort high --context-window 200k"; strings.Join(args, " ") != want {
			t.Errorf("%s：参数 = %q，应为 %q", name, strings.Join(args, " "), want)
		}
	}
	// 两个版本都必须显式带环境变量：CLI 会把上次带着它运行时的值记在配置
	// 目录里，之后不带变量的运行沿用它（实测国内版跑过一次以后就是国内版）。
	if strings.Join(china.Env, ",") != "CODEBUDDY_INTERNET_ENVIRONMENT=internal" {
		t.Errorf("国内版应带 CODEBUDDY_INTERNET_ENVIRONMENT=internal：%v", china.Env)
	}
	if strings.Join(international.Env, ",") != "CODEBUDDY_INTERNET_ENVIRONMENT=external" {
		t.Errorf("国际版应带 CODEBUDDY_INTERNET_ENVIRONMENT=external：%v", international.Env)
	}
	if china.ModelHint == international.ModelHint || !strings.Contains(china.Setup, "internal") {
		t.Errorf("两个版本的模型与登录说明应各说各的：%q / %q", china.ModelHint, international.ModelHint)
	}
	// 登录也要带着变量去，否则登错版本。
	if setup := international.Setup; !strings.Contains(setup, "CODEBUDDY_INTERNET_ENVIRONMENT=external") || strings.Contains(setup, "internal") {
		t.Errorf("国际版的登录说明应带 external、不提 internal：%q", setup)
	}
}

// 调用时把 Spec 的环境变量带给子进程；外层有同名的以 Spec 为准。
func TestRunPassesSpecEnvironment(t *testing.T) {
	t.Setenv("AGENTCLI_HELPER", "1")
	t.Setenv("AGENTCLI_ENV_REPORT", "CODEBUDDY_INTERNET_ENVIRONMENT")
	t.Setenv("CODEBUDDY_INTERNET_ENVIRONMENT", "ioa")
	china, _ := SpecFor(KindWorkBuddy)
	result, err := helperRunner().Run(context.Background(), china, Options{}, "正文", "")
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if result.Stdout != "env:internal\n" {
		t.Fatalf("子进程看到的环境变量 = %q，应为 internal", result.Stdout)
	}
	if !strings.HasPrefix(result.Command, "CODEBUDDY_INTERNET_ENVIRONMENT=internal ") {
		t.Errorf("记录下来的命令应带上环境变量：%q", result.Command)
	}
	// 外层留着国内版的值时，国际版不能沿用：不带变量的话 CLI 连的还是国内版。
	international, _ := SpecFor(KindWorkBuddyAI)
	result, err = helperRunner().Run(context.Background(), international, Options{}, "正文", "")
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if result.Stdout != "env:external\n" {
		t.Fatalf("子进程看到的环境变量 = %q，应为 external", result.Stdout)
	}
	if !strings.HasPrefix(result.Command, "CODEBUDDY_INTERNET_ENVIRONMENT=external ") {
		t.Errorf("记录下来的命令应带上环境变量：%q", result.Command)
	}
}

// 只读调用把代码目录之外可读的目录交给 CLI；不给目录、不是只读调用、CLI 没有
// 这种写法时都不带。
func TestRunReadOnlyPassesExtraReadDirs(t *testing.T) {
	t.Setenv("AGENTCLI_HELPER", "1")
	t.Setenv("AGENTCLI_STDOUT", "完成")
	china, _ := SpecFor(KindWorkBuddy)
	dirs := []string{`D:\flow\attachments`, `D:\projects\演示项目\业务`}
	result, err := helperRunner().Run(context.Background(), china, Options{ReadOnly: true, ExtraReadDirs: dirs}, "正文", "")
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if want := strings.Join(append([]string{"--tools", "Read,Grep,Glob", "--allowedTools", "Read", "--add-dir"}, dirs...), " "); !strings.HasSuffix(result.Command, want) {
		t.Errorf("只读调用应把目录跟在 --add-dir 后面：\n got %q\nwant …%s", result.Command, want)
	}
	for name, options := range map[string]Options{
		"只读但没有额外目录": {ReadOnly: true},
		"有目录但不是只读":  {ExtraReadDirs: dirs},
		"执行调用":      {Execute: true, ExtraReadDirs: dirs},
	} {
		got, err := helperRunner().Run(context.Background(), china, options, "正文", "")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if strings.Contains(got.Command, "--add-dir") || strings.Contains(got.Command, "--allowedTools") {
			t.Errorf("%s：不该带额外目录的写法：%q", name, got.Command)
		}
	}
	// ZCode 的只读模式本来就能读代码目录之外的文件，没有这种写法。
	zcode, _ := SpecFor(KindZCode)
	got, err := helperRunner().Run(context.Background(), zcode, Options{ReadOnly: true, ExtraReadDirs: dirs}, "正文", "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Command != "zcode -p <prompt> --mode build" {
		t.Errorf("ZCode 不该多带参数：%q", got.Command)
	}
}

// 人批准后的执行带执行开关；只读调用不带它，连通性自检两个都不带。
func TestRunExecuteAppendsExecuteArgs(t *testing.T) {
	t.Setenv("AGENTCLI_HELPER", "1")
	t.Setenv("AGENTCLI_STDOUT", "完成")
	china, _ := SpecFor(KindWorkBuddy)
	execute, err := helperRunner().Run(context.Background(), china, Options{Execute: true}, "正文", "")
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !strings.HasSuffix(execute.Command, "-p <prompt> -y") {
		t.Errorf("执行调用应以 -y 结尾：%q", execute.Command)
	}
	both, err := helperRunner().Run(context.Background(), china, Options{Execute: true, ReadOnly: true}, "正文", "")
	if err != nil {
		t.Fatalf("read-only: %v", err)
	}
	if !strings.HasSuffix(both.Command, "--tools Read,Grep,Glob") || strings.Contains(both.Command, " -y") {
		t.Errorf("只读优先于执行：%q", both.Command)
	}
	plain, err := helperRunner().Run(context.Background(), china, Options{}, "正文", "")
	if err != nil {
		t.Fatalf("plain: %v", err)
	}
	if plain.Command != "CODEBUDDY_INTERNET_ENVIRONMENT=internal codebuddy -p <prompt>" {
		t.Errorf("连通性自检不该带权限开关：%q", plain.Command)
	}
	// 默认就能改的 CLI 没有执行开关。
	zcode, _ := SpecFor(KindZCode)
	result, err := helperRunner().Run(context.Background(), zcode, Options{Execute: true}, "正文", "")
	if err != nil {
		t.Fatalf("zcode execute: %v", err)
	}
	if result.Command != "zcode -p <prompt>" {
		t.Errorf("ZCode 执行调用不该多带参数：%q", result.Command)
	}
}

// WorkBuddy Code CLI 没登录时退出码是 0、标准输出是空的，提示只写在标准错误
// 里：要按失败处理，并把那句提示当原因，不能让它走到「输出不合规」。
func TestRunTreatsEmptyOutputAsFailure(t *testing.T) {
	t.Setenv("AGENTCLI_HELPER", "1")
	t.Setenv("AGENTCLI_STDERR", "Authentication required. Please use /login command to sign in to your account")
	china, _ := SpecFor(KindWorkBuddy)
	result, err := helperRunner().Run(context.Background(), china, Options{}, "正文", "")
	if err == nil {
		t.Fatal("没有输出必须算失败")
	}
	if want := "CLI 没有输出（退出码 0）：Authentication required. Please use /login command to sign in to your account"; err.Error() != want {
		t.Fatalf("err = %q，应为 %q", err, want)
	}
	if result.ExitCode != 0 {
		t.Fatalf("exit code = %d", result.ExitCode)
	}
	t.Setenv("AGENTCLI_STDERR", "")
	_, err = helperRunner().Run(context.Background(), china, Options{}, "正文", "")
	if err == nil || err.Error() != "CLI 没有输出（退出码 0）" {
		t.Fatalf("什么都没有时 err = %v", err)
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
	t.Setenv("AGENTCLI_STDOUT", "完成")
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

// WorkBuddy Code CLI 的 npm 垫片引用的入口不带扩展名（bin\codebuddy，一个带
// shebang 的脚本），新版 npm 写 %dp0%、旧版写 %~dp0：两种都要认出来直接起 node，
// 否则多行的提示词又要经 cmd.exe 转手被拆坏。
func TestResolveNodeShimRunsExtensionlessEntry(t *testing.T) {
	shim, node, _ := writeNodeShim(t)
	dir := filepath.Dir(shim)
	entry := filepath.Join(dir, "node_modules", "demo", "bin", "codebuddy")
	if err := os.WriteFile(entry, []byte("#!/usr/bin/env node\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, reference := range map[string]string{
		"新版 npm": `"%dp0%\node_modules\demo\bin\codebuddy"`,
		"旧版 npm": `"%~dp0\node_modules\demo\bin\codebuddy"`,
	} {
		content := "@ECHO off\r\nSET _prog=node\r\nendLocal & \"%_prog%\"  " + reference + " %*\r\n"
		if err := os.WriteFile(shim, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		gotNode, gotArgs, ok := resolveNodeShim(shim, []string{"-p", "多行\n提示词"})
		if !ok {
			t.Fatalf("%s：没认出不带扩展名的入口", name)
		}
		if gotNode != node {
			t.Errorf("%s：node = %q，应为 %q", name, gotNode, node)
		}
		if want := []string{entry, "-p", "多行\n提示词"}; strings.Join(gotArgs, "\x00") != strings.Join(want, "\x00") {
			t.Errorf("%s：args = %v，应为 %v", name, gotArgs, want)
		}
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

// 可执行文件写错时要说清是「找不到这个命令」。早先这种情况 ProcessState 为
// nil、退出码停在 0，被报成「执行失败（退出码 0）：无输出」，再被上层映射成
// 「网络连接异常或禅道暂时不可用」，排查方向全错。
func TestRunReportsMissingExecutableByName(t *testing.T) {
	spec, ok := SpecFor(KindWorkBuddy)
	if !ok {
		t.Fatal("workbuddy spec missing")
	}
	const missing = "definitely-not-a-real-cli-xyz"
	result, err := (Runner{}).Run(context.Background(), spec, Options{
		ExePath: missing, Timeout: 10 * time.Second,
	}, "连通性自检", "")
	if err == nil {
		t.Fatal("不存在的可执行文件应当报错")
	}
	message := err.Error()
	if !strings.Contains(message, "找不到 CLI 命令") {
		t.Errorf("错误应说明找不到命令，得到 %q", message)
	}
	if !strings.Contains(message, missing) {
		t.Errorf("错误应点名命令 %q，得到 %q", missing, message)
	}
	if strings.Contains(message, "退出码 0") {
		t.Errorf("不该说成退出码 0 的执行失败，得到 %q", message)
	}
	if result.Command == "" {
		t.Error("失败时也应回填展示用命令，界面要能显示跑了什么")
	}
}
