package autoflow

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 运行详情按分诊 → 执行 → 重做 → 审核的顺序返回，并读出命令与输出。
func TestLoadRunDetailReadsStepsInOrder(t *testing.T) {
	root := t.TempDir()
	record := Record{ID: "20261202-094934", ItemKey: "bug:312130"}
	dir := RunDir(root, record)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"review-cmd.txt":           "zcode review",
		"review-output.txt":        `{"approved":true}`,
		"execute-cmd.txt":          "zcode execute",
		"execute-output.txt":       "已修复",
		"triage-cmd.txt":           "zcode triage",
		"triage-output.txt":        `{"complexity":"simple"}`,
		"triage-prompt.md":         "请分诊",
		"execute-retry-cmd.txt":    "zcode retry",
		"execute-retry-output.txt": "第二次通过",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	detail, err := LoadRunDetail(root, record)
	if err != nil {
		t.Fatalf("LoadRunDetail: %v", err)
	}
	if detail.Dir != dir || detail.RunID != record.ID {
		t.Fatalf("detail = %#v", detail)
	}
	labels := make([]string, 0, len(detail.Steps))
	for _, step := range detail.Steps {
		labels = append(labels, step.Label)
	}
	want := []string{"triage", "execute", "execute-retry", "review"}
	if strings.Join(labels, ",") != strings.Join(want, ",") {
		t.Fatalf("labels = %v, want %v", labels, want)
	}
	if detail.Steps[0].Prompt != "请分诊" || detail.Steps[0].Command != "zcode triage" {
		t.Fatalf("triage = %#v", detail.Steps[0])
	}
	if detail.Steps[3].Output != `{"approved":true}` {
		t.Fatalf("review output = %q", detail.Steps[3].Output)
	}
}

// 超长输出截断并标记，完整内容仍留在磁盘。
func TestLoadRunDetailTruncatesLongOutput(t *testing.T) {
	root := t.TempDir()
	record := Record{ID: "20261202-100000", ItemKey: "task:1"}
	dir := RunDir(root, record)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("结果", maxArtifactRunes)
	if err := os.WriteFile(filepath.Join(dir, "execute-output.txt"), []byte(long), 0o600); err != nil {
		t.Fatal(err)
	}
	detail, err := LoadRunDetail(root, record)
	if err != nil {
		t.Fatalf("LoadRunDetail: %v", err)
	}
	if len(detail.Steps) != 1 || !detail.Steps[0].Truncated {
		t.Fatalf("steps = %#v", detail.Steps)
	}
	if got := len([]rune(detail.Steps[0].Output)); got != maxArtifactRunes {
		t.Fatalf("output runes = %d, want %d", got, maxArtifactRunes)
	}
}
