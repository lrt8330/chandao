package autoflow

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// maxArtifactRunes 限制单步回显的命令/输出长度：CLI 输出可能有几 MB，
// 全塞进界面会拖慢渲染；完整内容仍在运行目录里。
const maxArtifactRunes = 20000

// StepArtifact 是流程某一步落盘的命令、提示词与输出。
type StepArtifact struct {
	// Label 是产物前缀：triage / execute / execute-retry / review。
	Label   string
	Command string
	Prompt  string
	Output  string
	// Truncated 表示命令或输出超过回显上限，完整内容见运行目录。
	Truncated bool
}

// RunDetail 是一次运行的完整产物。
type RunDetail struct {
	Dir   string
	RunID string
	Steps []StepArtifact
}

// RunDir 返回某条记录对应的运行目录：<Root>/<type>-<id>/<runID>。
func RunDir(root string, record Record) string {
	if strings.TrimSpace(root) == "" {
		return ""
	}
	name := strings.ReplaceAll(record.ItemKey, ":", "-")
	return filepath.Join(root, name, record.ID)
}

// LoadRunDetail 读取运行目录里每一步的命令与输出。缺失的文件按空串处理，
// 目录不存在时报错，便于界面区分「没有产物」与「读不到」。
func LoadRunDetail(root string, record Record) (RunDetail, error) {
	dir := RunDir(root, record)
	if dir == "" {
		return RunDetail{}, fmt.Errorf("运行目录为空")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return RunDetail{}, fmt.Errorf("读取运行目录失败：%w", err)
	}
	labels := make(map[string]struct{})
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		for _, suffix := range []string{"-prompt.md", "-output.txt", "-cmd.txt"} {
			if strings.HasSuffix(name, suffix) {
				labels[strings.TrimSuffix(name, suffix)] = struct{}{}
				break
			}
		}
	}
	list := make([]string, 0, len(labels))
	for label := range labels {
		list = append(list, label)
	}
	sort.Slice(list, func(i, j int) bool {
		left, right := stepOrder(list[i]), stepOrder(list[j])
		if left != right {
			return left < right
		}
		return list[i] < list[j]
	})
	detail := RunDetail{Dir: dir, RunID: record.ID}
	for _, label := range list {
		step := StepArtifact{Label: label}
		step.Command, step.Truncated = readArtifact(dir, label+"-cmd.txt", false)
		step.Prompt, _ = readArtifact(dir, label+"-prompt.md", true)
		output, truncated := readArtifact(dir, label+"-output.txt", true)
		step.Output = output
		step.Truncated = step.Truncated || truncated
		detail.Steps = append(detail.Steps, step)
	}
	return detail, nil
}

// stepOrder 让分诊、执行、重做、审核按流程顺序排列，未知产物排在后面。
func stepOrder(label string) int {
	switch {
	case label == "triage":
		return 0
	case label == "execute":
		return 1
	case strings.HasPrefix(label, "execute-retry"):
		return 2
	case label == "review":
		return 3
	}
	return 4
}

// readArtifact 读取一个产物文件；clip 为 true 时按回显上限截断。
func readArtifact(dir, name string, clip bool) (string, bool) {
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return "", false
	}
	text := strings.TrimSpace(string(data))
	if !clip {
		return text, false
	}
	runes := []rune(text)
	if len(runes) <= maxArtifactRunes {
		return text, false
	}
	return string(runes[:maxArtifactRunes]), true
}
