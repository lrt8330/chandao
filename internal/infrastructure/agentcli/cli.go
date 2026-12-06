// Package agentcli 调用桌面智能体的命令行版本（workbuddy / zcode / qoder）。
//
// 三个产品的非交互参数并不统一，也不保证跨版本稳定，所以这里不把参数写死：
// 每个 CLI 有一个默认模板，用户可以在设置里改。模板里的占位符由本次调用的
// 配置填充，值留空的占位符会连同它前面的开关一起丢掉（例如没填模型时
// `--model {model}` 整段消失），避免把空值传给 CLI。
package agentcli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Kind 是受支持的 CLI 种类。
type Kind string

const (
	KindWorkBuddy Kind = "workbuddy"
	KindZCode     Kind = "zcode"
	KindQoder     Kind = "qoder"
)

// maxCaptureBytes 限制单次输出捕获量，避免 CLI 刷屏把内存吃满。
const maxCaptureBytes = 1 << 20

// ErrPromptRequired 表示模板里既没有 {prompt} 也没有 {promptFile}。
var ErrPromptRequired = errors.New("CLI 参数模板缺少 {prompt} 或 {promptFile}")

// Spec 描述一个 CLI 的默认调用方式。
type Spec struct {
	Kind       Kind
	Label      string
	Executable string
	// Args 是默认参数模板，支持的占位符见 Expand 的说明。
	Args []string
	// ReadOnlyArgs 是只读调用时追加在参数末尾的开关（见 Options.ReadOnly）；
	// CLI 没有只读模式时为空。
	ReadOnlyArgs []string
	// ModelHint 等只用于界面提示，不参与执行。
	ModelHint    string
	ThinkingHint string
	ContextHint  string
}

// Specs 返回内置的三个 CLI 定义。参数模板按「Claude Code 风格」的
// `-p <prompt>` 非交互模式给出，实际参数以各自 CLI 的 --help 为准，
// 用户可以在设置里覆盖。
func Specs() []Spec {
	return []Spec{
		{
			Kind: KindWorkBuddy, Label: "WorkBuddy CLI", Executable: "workbuddy",
			Args:         []string{"-p", "{prompt}", "--model", "{model}", "--thinking", "{thinking}", "--context", "{context}"},
			ModelHint:    "如 claude-sonnet-4.5 / glm-4.6，留空用 CLI 默认",
			ThinkingHint: "如 low / medium / high，留空用 CLI 默认",
			ContextHint:  "上下文大小或上下文文件，留空用 CLI 默认",
		},
		{
			Kind: KindZCode, Label: "ZCode CLI", Executable: "zcode",
			// ZCode CLI 用 --effort 控制推理强度，没有 --thinking/--context。
			Args:         []string{"-p", "{prompt}", "--model", "{model}", "--effort", "{thinking}"},
			ModelHint:    "如 provider/model，留空用 CLI 默认",
			ThinkingHint: "如 low / medium / high / xhigh / max，留空用 CLI 默认",
			ContextHint:  "ZCode CLI 不支持上下文参数，留空",
			// 只读用 --mode build：无界面（-p）模式下没有审批通道，改文件的工具
			// 和会改动东西的命令一律被 CLI 自己拒绝（实测 sed -i、git commit、
			// gofmt -w、go test 都跑不了），只读命令（git log、grep、读文件）
			// 照常可用。0.17.0 的 -p 模式不接受 --help 里列出的 plan（报
			// "Unsupported --mode value: plan"），而 --mode 的默认值是 yolo。
			ReadOnlyArgs: []string{"--mode", "build"},
		},
		{
			Kind: KindQoder, Label: "Qoder CLI", Executable: "qoder",
			Args:         []string{"-p", "{prompt}", "--model", "{model}", "--reasoning-effort", "{thinking}", "--context", "{context}"},
			ModelHint:    "如 qwen3-coder-plus，留空用 CLI 默认",
			ThinkingHint: "如 low / medium / high，留空用 CLI 默认",
			ContextHint:  "上下文大小，留空用 CLI 默认",
		},
	}
}

// SpecFor 按种类取内置定义；未知种类返回 false。
func SpecFor(kind Kind) (Spec, bool) {
	for _, spec := range Specs() {
		if spec.Kind == kind {
			return spec, true
		}
	}
	return Spec{}, false
}

// Options 是本次调用实际生效的配置；空字段回落到 Spec 的默认值。
type Options struct {
	ExePath  string
	Args     []string
	Model    string
	Thinking string
	Context  string
	Timeout  time.Duration
	// ReadOnly 表示这次调用只读不改：CLI 自己有只读模式时用 Spec.ReadOnlyArgs
	// 打开它。调用方仍要在调用后核对工作目录没有改动。
	ReadOnly bool
}

// Result 是一次 CLI 调用的结果，失败时也返回（便于界面展示命令与输出）。
type Result struct {
	Command  string
	Stdout   string
	Stderr   string
	ExitCode int
	Duration time.Duration
}

// Runner 执行 CLI；命令构造函数可替换，便于测试。
type Runner struct {
	// NewCommand 默认 exec.CommandContext。
	NewCommand func(ctx context.Context, name string, args ...string) *exec.Cmd
}

// lookPath 是 exec.LookPath；测试里替换，免得结果取决于本机装了哪些 CLI。
var lookPath = exec.LookPath

func (r Runner) command(ctx context.Context, name string, args ...string) *exec.Cmd {
	if r.NewCommand != nil {
		return r.NewCommand(ctx, name, args...)
	}
	return exec.CommandContext(ctx, name, args...)
}

// nodeShimScript 匹配 npm 生成的 .cmd/.bat 垫片里引用的 JS 入口。
var nodeShimScript = regexp.MustCompile(`(?i)([^\s"'<>|]+\.js)\b`)

// resolveNodeShim 识别 npm 的 .cmd/.bat 垫片，返回真正的 node 可执行文件
// 与「入口脚本 + 原参数」。识别不了时 ok=false，保持原来的调用方式。
//
// 必要性：Windows 批处理的 %* 不能可靠传递含引号、换行和大量中文的
// 单个参数（实测提示词里的 --model 会被吞掉，CLI 退回默认模型）。
func resolveNodeShim(exe string, args []string) (string, []string, bool) {
	ext := strings.ToLower(filepath.Ext(exe))
	if ext != ".cmd" && ext != ".bat" {
		return "", nil, false
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		return "", nil, false
	}
	content := string(data)
	if !strings.Contains(strings.ToLower(content), "node_modules") {
		return "", nil, false
	}
	dir := filepath.Dir(exe)
	script := ""
	for _, match := range nodeShimScript.FindAllStringSubmatch(content, -1) {
		candidate := match[1]
		candidate = strings.ReplaceAll(candidate, "%~dp0", dir)
		candidate = strings.ReplaceAll(candidate, "%dp0%", dir)
		if !filepath.IsAbs(candidate) {
			candidate = filepath.Join(dir, candidate)
		}
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			script = candidate
			break
		}
	}
	if script == "" {
		return "", nil, false
	}
	node := filepath.Join(dir, "node.exe")
	if info, err := os.Stat(node); err != nil || info.IsDir() {
		node, err = exec.LookPath("node")
		if err != nil || node == "" {
			return "", nil, false
		}
	}
	return node, append([]string{script}, args...), true
}

// Run 用 prompt 调用 CLI，返回它的输出。超时或退出码非零时 error 非空，
// 但 Result 仍然填好，界面可以展示命令、输出与耗时。
func (r Runner) Run(ctx context.Context, spec Spec, opts Options, prompt, workdir string) (Result, error) {
	started := time.Now()
	exe := strings.TrimSpace(opts.ExePath)
	if exe == "" {
		exe = spec.Executable
	}
	if exe == "" {
		return Result{}, errors.New("未配置 CLI 可执行文件")
	}
	// 只写了名字（zcode）时先找出它的完整路径：Windows 上 npm 装的 CLI 是
	// .cmd 垫片，交给 cmd.exe 转手会把多行的提示词拆坏，认出垫片才能直接起 node。
	if !filepath.IsAbs(exe) {
		if resolved, err := lookPath(exe); err == nil {
			exe = resolved
		}
	}
	promptFile, err := writePromptFile(prompt)
	if err != nil {
		return Result{}, err
	}
	defer os.Remove(promptFile)

	template := opts.Args
	if len(template) == 0 {
		template = spec.Args
	}
	args, useStdin, err := Expand(template, Values{
		Prompt: prompt, PromptFile: promptFile, Model: opts.Model,
		Thinking: opts.Thinking, Context: opts.Context, Workdir: workdir,
	})
	if err != nil {
		return Result{}, err
	}
	if opts.ReadOnly {
		args = append(args, spec.ReadOnlyArgs...)
	}

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Minute
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// npm 安装的 CLI 在 Windows 上是 .cmd 垫片，%* 会把带引号/换行的
	// 长提示词拆坏，后面的 --model 可能被忽略。能识别出 node 入口时直接
	// 起 node，参数原样传递。
	runExe, runArgs := exe, args
	if node, nodeArgs, ok := resolveNodeShim(exe, args); ok {
		runExe, runArgs = node, nodeArgs
	}
	cmd := r.command(runCtx, runExe, runArgs...)
	if workdir != "" {
		cmd.Dir = workdir
	}
	stdout := &limitedBuffer{limit: maxCaptureBytes}
	stderr := &limitedBuffer{limit: maxCaptureBytes}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if useStdin {
		cmd.Stdin = strings.NewReader(prompt)
	}

	// 展示用命令：提示词可能很长，替换成占位符，避免日志与界面被正文淹没。
	display := append([]string{runExe}, runArgs...)
	if strings.TrimSpace(prompt) != "" {
		for i, arg := range display {
			display[i] = strings.ReplaceAll(arg, prompt, "<prompt>")
		}
	}
	result := Result{Command: strings.Join(display, " ")}
	runErr := cmd.Run()
	result.Stdout = stdout.String()
	result.Stderr = stderr.String()
	result.Duration = time.Since(started)
	if cmd.ProcessState != nil {
		result.ExitCode = cmd.ProcessState.ExitCode()
	}
	if runErr != nil {
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return result, fmt.Errorf("CLI 超时（%s）：%s", timeout, failureSummary(result.Stdout, result.Stderr))
		}
		return result, fmt.Errorf("CLI 执行失败（退出码 %d）：%s", result.ExitCode, failureSummary(result.Stdout, result.Stderr))
	}
	return result, nil
}

// Values 是模板占位符的取值。
type Values struct {
	Prompt     string
	PromptFile string
	Model      string
	Thinking   string
	Context    string
	Workdir    string
}

// Expand 把参数模板里的占位符换成实际值，返回最终参数与是否需要通过
// stdin 传提示词。
//
// 支持的占位符：{prompt} 提示词文本、{promptFile} 提示词临时文件、
// {model}/{thinking}/{context} 模型相关、{workdir} 代码目录、{stdin}
// 表示「提示词从标准输入读」（该参数本身不产出）。
//
// 值留空的占位符会被丢弃；若它是独立的一个参数，且前一个参数是以 - 开头的
// 开关，则该开关一并丢弃，避免出现 `--model --thinking high` 这种残缺命令。
func Expand(template []string, values Values) ([]string, bool, error) {
	lookup := map[string]string{
		"{prompt}":     values.Prompt,
		"{promptFile}": values.PromptFile,
		"{model}":      strings.TrimSpace(values.Model),
		"{thinking}":   strings.TrimSpace(values.Thinking),
		"{context}":    strings.TrimSpace(values.Context),
		"{workdir}":    strings.TrimSpace(values.Workdir),
	}
	args := make([]string, 0, len(template))
	useStdin := false
	hasPrompt := false
	for _, arg := range template {
		if strings.TrimSpace(arg) == "{stdin}" {
			useStdin = true
			continue
		}
		if arg == "{prompt}" || arg == "{promptFile}" {
			hasPrompt = true
		}
		resolved, empty := expandArg(arg, lookup)
		if empty {
			if arg == "{prompt}" || arg == "{promptFile}" {
				return nil, false, ErrPromptRequired
			}
			// 丢掉孤立的空值占位符，并回收它前面的开关。
			if len(args) > 0 && strings.HasPrefix(args[len(args)-1], "-") {
				args = args[:len(args)-1]
			}
			continue
		}
		args = append(args, resolved)
	}
	if !hasPrompt && !useStdin {
		return nil, false, ErrPromptRequired
	}
	return args, useStdin, nil
}

// expandArg 替换一个参数里的全部占位符；整个参数就是一个空值占位符时
// empty 为 true。
func expandArg(arg string, lookup map[string]string) (string, bool) {
	if value, ok := lookup[arg]; ok {
		return value, strings.TrimSpace(value) == ""
	}
	resolved := arg
	for placeholder, value := range lookup {
		resolved = strings.ReplaceAll(resolved, placeholder, value)
	}
	return resolved, strings.TrimSpace(resolved) == ""
}

func writePromptFile(prompt string) (string, error) {
	file, err := os.CreateTemp("", "chandao-cli-prompt-*.md")
	if err != nil {
		return "", fmt.Errorf("创建提示词文件失败: %w", err)
	}
	defer file.Close()
	if _, err := file.WriteString(prompt); err != nil {
		os.Remove(file.Name())
		return "", fmt.Errorf("写入提示词失败: %w", err)
	}
	return file.Name(), nil
}

// errorLine 匹配 CLI 输出里像一行错误的话：Error: … / error: … / TypeError … /
// APICallError …，名字里带 Error 的也算。调用前先滤掉堆栈帧（见 failureSummary）。
var errorLine = regexp.MustCompile(`(?i)(^|\s)[\w.:-]*(error|exception|failed|fatal|错误|失败)(\b|：|:)`)

// stackFrame 匹配 JS 堆栈的一帧（"    at fn (file:1:2)"），里面常有
// handleFetchError 这样的名字，不是错误本身。
var stackFrame = regexp.MustCompile(`^at\s`)

// failureSummary 从 CLI 的输出里挑出失败原因，错误信息里不塞整段日志。
//
// 取「第一行错误」而不是末尾几行：CLI 失败时常在标准错误里刷一大段堆栈
// （对象都印成 [Object]），末尾看不出原因，开头那行才是「连不上模型」
// 「参数不对」这类能照着处理的话。最后一行如果还是另一句错误（多数 CLI
// 把结论放在最后），一并带上。一行里连续的空白压成一个空格。
func failureSummary(stdout, stderr string) string {
	var cause, conclusion, seen string
	for _, line := range outputLines(stderr) {
		seen = line
		if stackFrame.MatchString(line) || !errorLine.MatchString(line) {
			continue
		}
		if cause == "" {
			cause = line
		}
		conclusion = line
	}
	if cause == "" {
		if seen == "" {
			for _, line := range outputLines(stdout) {
				seen = line
			}
		}
		if seen == "" {
			return "无输出"
		}
		return clipLine(seen, 300)
	}
	if conclusion != cause && !strings.Contains(conclusion, cause) {
		return clipLine(cause, 300) + "；" + clipLine(conclusion, 300)
	}
	return clipLine(cause, 300)
}

// outputLines 按行切开输出，去掉空行，把一行里连续的空白压成一个空格。
func outputLines(value string) []string {
	var lines []string
	for _, line := range strings.Split(value, "\n") {
		if line = strings.Join(strings.Fields(line), " "); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func clipLine(line string, limit int) string {
	runes := []rune(line)
	if len(runes) <= limit {
		return line
	}
	return string(runes[:limit]) + "…"
}

// limitedBuffer 是有上限的输出缓冲：超过上限后继续丢弃，但保留已写入内容。
type limitedBuffer struct {
	mu        sync.Mutex
	buffer    bytes.Buffer
	limit     int
	truncated bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	remaining := b.limit - b.buffer.Len()
	if remaining <= 0 {
		b.truncated = true
		return len(p), nil
	}
	if len(p) > remaining {
		b.buffer.Write(p[:remaining])
		b.truncated = true
		return len(p), nil
	}
	return b.buffer.Write(p)
}

func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.truncated {
		return b.buffer.String() + "\n…（输出已截断）"
	}
	return b.buffer.String()
}
