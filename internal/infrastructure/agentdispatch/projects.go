// Package agentdispatch 把禅道事项交给本地桌面智能体客户端处理：
// 解析项目目录、组装提示词、把 prompt 注入客户端窗口并跟踪结果文件。
package agentdispatch

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// 项目目录里必须存在的两个上下文文件；对照表把禅道项目名映射到本地目录。
const (
	ProjectBriefFile = "项目说明.md"
	AgentGuideFile   = "Agent指引.md"
	MappingFile      = "项目对照表.json"
)

// ResolveWorkdir 确定调度使用的工作目录与项目上下文：
//  1. 设置里的「禅道项目 → 代码路径」映射（绝对路径或相对项目根路径）——
//     优先，用于在真实代码仓库里新建智能体会话；
//  2. 项目根路径下按项目名/对照表定位的上下文目录（旧行为）。
//
// 映射目录里如果有 项目说明.md / Agent指引.md 就读取，没有则生成最小
// 上下文，避免要求每个代码仓库都放这两份文件。
func ResolveWorkdir(root, project string, paths map[string]string) (dir, brief, guide string, err error) {
	if target, ok := lookupProjectPath(paths, project); ok {
		if !filepath.IsAbs(target) {
			if strings.TrimSpace(root) == "" {
				return "", "", "", fmt.Errorf("项目 %q 的代码路径是相对路径，需要先配置项目根路径", project)
			}
			target = filepath.Join(root, target)
		}
		info, statErr := os.Stat(target)
		if statErr != nil || !info.IsDir() {
			return "", "", "", fmt.Errorf("项目 %q 配置的代码目录不存在：%s", project, target)
		}
		brief, guide, err = readProjectContextOptional(target)
		if err != nil {
			return "", "", "", err
		}
		if strings.TrimSpace(brief) == "" {
			brief = fmt.Sprintf("禅道项目：%s\n本地代码目录：%s\n", project, target)
		}
		if strings.TrimSpace(guide) == "" {
			guide = defaultAgentGuide
		}
		return target, brief, guide, nil
	}
	return ResolveProjectDir(root, project)
}

// lookupProjectPath 在「项目 → 代码路径」映射里找项目，项目名大小写不敏感，
// 空路径视为未配置。
func lookupProjectPath(paths map[string]string, project string) (string, bool) {
	project = strings.TrimSpace(project)
	if project == "" {
		return "", false
	}
	if path := strings.TrimSpace(paths[project]); path != "" {
		return path, true
	}
	for name, path := range paths {
		if strings.EqualFold(strings.TrimSpace(name), project) && strings.TrimSpace(path) != "" {
			return strings.TrimSpace(path), true
		}
	}
	return "", false
}

// defaultAgentGuide 是映射到代码目录但没有 Agent指引.md 时的最小工作规范。
const defaultAgentGuide = `1. 在本地代码目录中定位与问题相关的代码，先读后改。
2. 修改后说明改了哪些文件、为什么改、如何验证。
3. 不要提交代码或推送远端，除非用户另行要求。
`

// readProjectContextOptional 读取可选的上下文文件；文件不存在返回空串。
func readProjectContextOptional(dir string) (brief, guide string, err error) {
	read := func(name string) (string, error) {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return "", nil
			}
			return "", fmt.Errorf("读取 %s 失败: %w", name, err)
		}
		return string(data), nil
	}
	if brief, err = read(ProjectBriefFile); err != nil {
		return "", "", err
	}
	if guide, err = read(AgentGuideFile); err != nil {
		return "", "", err
	}
	return brief, guide, nil
}

// ResolveProjectDir 定位禅道项目对应的本地目录并读取两个上下文文件。
// 优先级：
//  1. 对照表（root 下的 项目对照表.json，键=禅道项目名，值=本地目录，
//     支持绝对路径或相对 root 的路径）——显式配置优先；
//  2. 智能判断——root 下与项目名大小写不敏感、非法字符替换后的同名目录。
func ResolveProjectDir(root, project string) (dir, brief, guide string, err error) {
	if strings.TrimSpace(root) == "" {
		return "", "", "", fmt.Errorf("未配置项目目录根路径，请先在设置中填写")
	}
	if mapped, ok, err := lookupMapping(root, project); err != nil {
		return "", "", "", err
	} else if ok {
		target := mapped
		if !filepath.IsAbs(target) {
			target = filepath.Join(root, target)
		}
		info, statErr := os.Stat(target)
		if statErr != nil || !info.IsDir() {
			return "", "", "", fmt.Errorf("对照表把项目 %q 指到 %s，但该目录不存在", project, target)
		}
		brief, guide, err := readProjectContext(target)
		if err != nil {
			return "", "", "", err
		}
		return target, brief, guide, nil
	}
	name, err := validProjectDir(root, project)
	if err != nil {
		return "", "", "", err
	}
	dir = filepath.Join(root, name)
	brief, guide, err = readProjectContext(dir)
	if err != nil {
		return "", "", "", err
	}
	return dir, brief, guide, nil
}

// ProjectContextDir 定位禅道项目在应用项目目录里的那一格，不要求里面已经有
// 说明文件：对照表优先，其次 root 下与项目同名的目录。处理配置这类新文件放
// 在这里。找不到时返回错误。
func ProjectContextDir(root, project string) (string, error) {
	if strings.TrimSpace(root) == "" {
		return "", fmt.Errorf("未配置项目目录根路径，请先在设置中填写")
	}
	if mapped, ok, err := lookupMapping(root, project); err != nil {
		return "", err
	} else if ok {
		if !filepath.IsAbs(mapped) {
			mapped = filepath.Join(root, mapped)
		}
		if info, err := os.Stat(mapped); err != nil || !info.IsDir() {
			return "", fmt.Errorf("对照表把项目 %q 指到 %s，但该目录不存在", project, mapped)
		}
		return mapped, nil
	}
	name, err := validProjectDir(root, project)
	if err != nil {
		return "", err
	}
	return filepath.Join(root, name), nil
}

// lookupMapping 读取对照表：项目名 → 目录。键支持大小写不敏感匹配。
// 文件不存在视为空表；存在但不是有效 JSON 则报错（不静默忽略笔误）。
func lookupMapping(root, project string) (string, bool, error) {
	data, err := os.ReadFile(filepath.Join(root, MappingFile))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("读取 %s 失败: %w", MappingFile, err)
	}
	var table map[string]string
	if err := json.Unmarshal(data, &table); err != nil {
		return "", false, fmt.Errorf("%s 不是有效的 JSON 对照表（应为 {\"禅道项目名\": \"目录\"}）: %w", MappingFile, err)
	}
	if dir, ok := table[project]; ok && strings.TrimSpace(dir) != "" {
		return dir, true, nil
	}
	for key, dir := range table {
		if strings.EqualFold(strings.TrimSpace(key), strings.TrimSpace(project)) && strings.TrimSpace(dir) != "" {
			return dir, true, nil
		}
	}
	return "", false, nil
}

// DirName 把禅道项目名转成文件系统安全的目录名，供调用方建目录时复用。
func DirName(project string) string {
	return sanitizeDirName(project)
}

// validProjectDir 智能判断：root 下与项目名匹配的目录；大小写不敏感。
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
	return "", fmt.Errorf("没有定位到项目 %q 的目录：请在 %s 的 %s 里配置映射，或创建同名目录并放入 %s 与 %s", project, root, MappingFile, ProjectBriefFile, AgentGuideFile)
}

// sanitizeDirName 把禅道项目名转成文件系统安全的目录名。
func sanitizeDirName(name string) string {
	replacer := strings.NewReplacer(
		"\\", "-", "/", "-", ":", "-", "*", "-", "?", "-", "\"", "-",
		"<", "-", ">", "-", "|", "-",
	)
	return strings.TrimSpace(strings.Trim(replacer.Replace(name), "."))
}

func readProjectContext(dir string) (brief, guide string, err error) {
	if brief, err = readNonEmpty(filepath.Join(dir, ProjectBriefFile)); err != nil {
		return "", "", err
	}
	if guide, err = readNonEmpty(filepath.Join(dir, AgentGuideFile)); err != nil {
		return "", "", err
	}
	return brief, guide, nil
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
