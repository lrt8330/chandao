package agentflow

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"sort"
	"strings"
)

// FailureClass 是验证失败的保守分类。只有 code 才允许自动修复，
// environment、mixed 和 unknown 都交给人判断。
type FailureClass string

const (
	FailurePassed      FailureClass = "passed"
	FailureCode        FailureClass = "code"
	FailureEnvironment FailureClass = "environment"
	FailureMixed       FailureClass = "mixed"
	FailureUnknown     FailureClass = "unknown"
)

// FailureEvidence 是从验证输出中提取的、可比较的失败摘要。原始输出仍保存在
// verify/*.txt；这里只保存稳定的失败键和摘要，避免把模型建立在尾部文本上。
type FailureEvidence struct {
	Class       FailureClass `json:"class"`
	Keys        []string     `json:"keys,omitempty"`
	Fingerprint string       `json:"fingerprint,omitempty"`
	Summary     string       `json:"summary,omitempty"`
}

// FailureProgress 比较两次同一验证命令的失败集合。
type FailureProgress struct {
	Comparable bool     `json:"comparable"`
	Resolved   []string `json:"resolved,omitempty"`
	Persistent []string `json:"persistent,omitempty"`
	New        []string `json:"new,omitempty"`
	Reduction  int      `json:"reduction"`
	Reason     string   `json:"reason,omitempty"`
}

var (
	ansiPattern         = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)
	goFailurePattern    = regexp.MustCompile(`^---\s+FAIL:\s+([^\s(]+)`)
	timestampPattern    = regexp.MustCompile(`\b\d{4}[-/]\d{1,2}[-/]\d{1,2}[ T]\d{1,2}:\d{2}:\d{2}\b`)
	absolutePathPattern = regexp.MustCompile(`(?i)[A-Za-z]:[\\/][^\r\n\s]+`)
)

// AnalyzeVerification 从验证命令的结果中提取稳定失败键。它只对明确的测试、
// 断言、编译或 lint 失败建立 code 分类；超时、启动失败和网络/依赖错误不会
// 被自动修复循环误当成代码问题。
func AnalyzeVerification(command, output, runErr string, exitCode int) FailureEvidence {
	clean := normalizeFailureText(output)
	if strings.TrimSpace(runErr) != "" {
		class := FailureEnvironment
		if hasCodeFailureMarker(clean) {
			class = FailureMixed
		}
		return failureEvidence(class, nil, firstNonEmpty(runErr, clean))
	}
	if exitCode == 0 {
		return failureEvidence(FailurePassed, nil, "验证通过")
	}
	keys := failureKeys(clean)
	if len(keys) == 0 {
		return failureEvidence(FailureUnknown, nil, firstNonEmpty(clean, "验证退出码非零，但没有识别出稳定失败项"))
	}
	return failureEvidence(FailureCode, keys, fmtFailureSummary(keys))
}

func failureEvidence(class FailureClass, keys []string, summary string) FailureEvidence {
	keys = uniqueSorted(keys)
	evidence := FailureEvidence{Class: class, Keys: keys, Summary: strings.TrimSpace(summary)}
	if len(keys) > 0 {
		hash := sha256.Sum256([]byte(string(class) + "\n" + strings.Join(keys, "\n")))
		evidence.Fingerprint = hex.EncodeToString(hash[:])
	}
	return evidence
}

func failureKeys(output string) []string {
	var keys []string
	for _, raw := range strings.Split(output, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if match := goFailurePattern.FindStringSubmatch(line); match != nil {
			keys = append(keys, "go:test:"+match[1])
			continue
		}
		lower := strings.ToLower(line)
		if !hasCodeFailureMarker(lower) {
			continue
		}
		if strings.HasPrefix(lower, "fail") && len(strings.TrimSpace(line)) <= 8 {
			continue
		}
		key := normalizeFailureLine(line)
		if key != "" {
			keys = append(keys, key)
		}
	}
	return uniqueSorted(keys)
}

func hasCodeFailureMarker(text string) bool {
	lower := strings.ToLower(text)
	for _, marker := range []string{
		"--- fail:", "failed", "failure", "assertionerror", "assertion failed", "panic:",
		"undefined:", "cannot find module", "syntaxerror", "typeerror", "compile error",
		"build failed", "error:", " error ", "lint error", "test failed",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func normalizeFailureLine(line string) string {
	line = strings.TrimSpace(ansiPattern.ReplaceAllString(line, ""))
	line = absolutePathPattern.ReplaceAllString(line, "<path>")
	line = timestampPattern.ReplaceAllString(line, "<time>")
	line = strings.Join(strings.Fields(line), " ")
	if len(line) > 240 {
		line = line[:240]
	}
	return line
}

func normalizeFailureText(text string) string {
	text = ansiPattern.ReplaceAllString(text, "")
	return strings.ReplaceAll(text, "\r\n", "\n")
}

func uniqueSorted(values []string) []string {
	seen := make(map[string]bool, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" && !seen[value] {
			seen[value] = true
			result = append(result, value)
		}
	}
	sort.Strings(result)
	return result
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func fmtFailureSummary(keys []string) string {
	if len(keys) == 0 {
		return "没有识别到稳定失败项"
	}
	if len(keys) > 5 {
		return strings.Join(keys[:5], "；") + "；…"
	}
	return strings.Join(keys, "；")
}

// CompareFailureEvidence 只有两次结果都属于同一命令、同一类 code 失败时才
// 宣称“失败变少”。未知、环境和混合失败必须停给人，不能靠数量猜测进展。
func CompareFailureEvidence(commandBefore string, before, after RunResult) FailureProgress {
	if strings.TrimSpace(commandBefore) == "" || commandBefore != after.Command || before.Command != after.Command {
		return FailureProgress{Reason: "验证命令不一致，不能比较失败集合"}
	}
	if before.Failure.Class != FailureCode || after.Failure.Class != FailureCode {
		return FailureProgress{Reason: "验证失败类型不是可比较的代码失败"}
	}
	beforeSet := make(map[string]bool, len(before.Failure.Keys))
	afterSet := make(map[string]bool, len(after.Failure.Keys))
	for _, key := range before.Failure.Keys {
		beforeSet[key] = true
	}
	for _, key := range after.Failure.Keys {
		afterSet[key] = true
	}
	var progress FailureProgress
	progress.Comparable = true
	for key := range beforeSet {
		if afterSet[key] {
			progress.Persistent = append(progress.Persistent, key)
		} else {
			progress.Resolved = append(progress.Resolved, key)
		}
	}
	for key := range afterSet {
		if !beforeSet[key] {
			progress.New = append(progress.New, key)
		}
	}
	progress.Resolved = uniqueSorted(progress.Resolved)
	progress.Persistent = uniqueSorted(progress.Persistent)
	progress.New = uniqueSorted(progress.New)
	progress.Reduction = len(progress.Resolved) - len(progress.New)
	if progress.Reduction > 0 {
		progress.Reason = "失败项减少"
	} else if progress.Reduction == 0 {
		progress.Reason = "失败项没有减少"
	} else {
		progress.Reason = "新增失败多于已解决失败"
	}
	return progress
}
