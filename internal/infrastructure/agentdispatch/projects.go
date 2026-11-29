// Package agentdispatch 把禅道事项交给本地桌面智能体客户端处理：
// 解析项目目录、组装提示词、把 prompt 注入客户端窗口并跟踪结果文件。
package agentdispatch

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// 项目目录里必须存在的两个上下文文件。
const (
	ProjectBriefFile = "项目说明.md"
	AgentGuideFile   = "Agent指引.md"
)

// ResolveProjectDir 在 root 下按禅道项目名定位项目目录（Windows 大小写
// 不敏感、非法字符替换为 -）。返回目录与两个上下文文件的内容。
func ResolveProjectDir(root, project string) (dir, brief, guide string, err error) {
	if strings.TrimSpace(root) == "" {
		return "", "", "", fmt.Errorf("未配置项目目录根路径，请先在设置中填写")
	}
	name, err := validProjectDir(root, project)
	if err != nil {
		return "", "", "", err
	}
	dir = filepath.Join(root, name)
	brief, err = readNonEmpty(filepath.Join(dir, ProjectBriefFile))
	if err != nil {
		return "", "", "", err
	}
	guide, err = readNonEmpty(filepath.Join(dir, AgentGuideFile))
	if err != nil {
		return "", "", "", err
	}
	return dir, brief, guide, nil
}

// validProjectDir 确认 root 下存在与 project 匹配的目录；大小写不敏感。
func validProjectDir(root, project string) (string, error) {
	want := sanitizeDirName(project)
	if want == "" {
		return "", fmt.Errorf("事项没有项目名，无法定位项目目录")
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", fmt.Errorf("读取项目目录 %s 失败: %w", root, err)
	}
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name() == "_template" {
			continue
		}
		if strings.EqualFold(entry.Name(), want) {
			return entry.Name(), nil
		}
	}
	return "", fmt.Errorf("projects 下没有与项目 %q 对应的目录，请先复制 _template 创建", project)
}

// sanitizeDirName 把禅道项目名转成文件系统安全的目录名。
func sanitizeDirName(name string) string {
	replacer := strings.NewReplacer(
		"\\", "-", "/", "-", ":", "-", "*", "-", "?", "-", "\"", "-",
		"<", "-", ">", "-", "|", "-",
	)
	return strings.TrimSpace(strings.Trim(replacer.Replace(name), "."))
}

func readNonEmpty(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("读取 %s 失败: %w", filepath.Base(path), err)
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return "", fmt.Errorf("%s 是空文件，请先补全项目上下文", filepath.Base(path))
	}
	return string(data), nil
}
