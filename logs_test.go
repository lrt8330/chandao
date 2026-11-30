package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTailLogEntriesParsesTimeLevelAndMessage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	content := "2026-11-30 14:48:20.598 INFO 智能体调度开始 项目=示例 事项=story:1\n" +
		"2026-11-30 14:48:21.000 ERROR 智能体调度失败: 没有定位到项目\n" +
		"plain line without timestamp\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	entries := tailLogEntries(path, "应用", 10)
	if len(entries) != 3 {
		t.Fatalf("entries = %d, want 3", len(entries))
	}
	if entries[0].Time != "2026-11-30 14:48:20.598" || entries[0].Level != "INFO" || entries[0].Message != "智能体调度开始 项目=示例 事项=story:1" {
		t.Fatalf("first entry = %#v", entries[0])
	}
	if entries[2].Time != "" || entries[2].Message != "plain line without timestamp" {
		t.Fatalf("plain entry = %#v", entries[2])
	}
}

func TestPanicLineFindsCrashReason(t *testing.T) {
	report := "{\"kind\":\"go\"}\npanic: runtime error: invalid memory address\n\ngoroutine 1 [running]:"
	if got := panicLine(report); got != "panic: runtime error: invalid memory address" {
		t.Fatalf("panicLine() = %q", got)
	}
	if got := panicLine("{\"kind\":\"go\"}"); got != "" {
		t.Fatalf("panicLine(clean) = %q, want empty", got)
	}
}
