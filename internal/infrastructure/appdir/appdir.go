// Package appdir 是应用数据目录的唯一来源。
//
// 数据目录由 NSGo 的 cx.DataDir() 决定，但 MCP 子进程、看护进程与日志读取
// 都在没有 Scope 的场景下运行，只能自己推导。把这些推导集中到一处，改应用
// ID 或换存储位置时只需要改这里，不会出现「GUI 在 A 目录、MCP 找 B 目录」。
//
// 默认位置在系统盘（%APPDATA%\<Name>）。C 盘紧张时可以换盘：设置页把选定的
// 目录写进默认目录下的 data-dir.txt，或者直接设环境变量 CHANDAO_DATA_DIR。
// 换过之后 DataDir / LocalDir 都跟着走，MCP 与看护进程读同一份配置。
package appdir

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Name 必须与 nsgo.yaml 里的 id 一致。
const Name = "dev.chandao.zentaotray"

// KnowledgeDBName is deliberately kept stable so a future migration can find
// the shared database without depending on the configured project directory.
const KnowledgeDBName = "业务知识库.sqlite"

// 数据目录的覆盖方式：环境变量优先（便于脚本与排障），其次是设置页写下的
// pointer 文件。两者都没有时用系统默认目录。
const (
	DataDirEnv  = "CHANDAO_DATA_DIR"
	LocalDirEnv = "CHANDAO_LOCAL_DIR"

	// pointerFileName 记在默认数据目录里，内容是用户选定的数据根目录。
	// 换过目录之后仍然能从固定位置找回它，不会因为搬走而失去线索。
	pointerFileName = "data-dir.txt"

	// 运行时诊断文件，跟着进程走，不参与迁移：搬过去的是别人的 PID。
	lockFileName = "app.lock"
	apiFileName  = "localapi.json"
)

// DefaultDataDir 返回系统默认的数据目录（Windows 下为 %APPDATA%\<Name>）。
func DefaultDataDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("定位数据目录失败: %w", err)
	}
	return filepath.Join(base, Name), nil
}

// DefaultLocalDir 返回系统默认的本机级目录（Windows 下为
// %LOCALAPPDATA%\<Name>）。拿不到环境变量时返回空串。
func DefaultLocalDir() string {
	if base := os.Getenv("LOCALAPPDATA"); base != "" {
		return filepath.Join(base, Name)
	}
	return ""
}

// Root 返回用户配置的数据根目录；没有配置时返回空串。
func Root() string {
	if dir := strings.TrimSpace(os.Getenv(DataDirEnv)); dir != "" {
		return filepath.Clean(dir)
	}
	return readPointer()
}

// DataDir 返回 GUI 使用的数据目录：配置过就用配置的，否则用系统默认目录。
func DataDir() (string, error) {
	if root := Root(); root != "" {
		return root, nil
	}
	return DefaultDataDir()
}

// LocalDir 返回本机级目录，用来放业务知识库这类不需要跨机器漫游的文件。
// 配置过数据目录时放在 <数据目录>\local 下，避免知识库继续占系统盘。
func LocalDir() string {
	if dir := strings.TrimSpace(os.Getenv(LocalDirEnv)); dir != "" {
		return filepath.Clean(dir)
	}
	if root := Root(); root != "" {
		return filepath.Join(root, "local")
	}
	return DefaultLocalDir()
}

// CrashDir 返回崩溃报告目录；无法定位时返回空串。
//
// 崩溃报告由 NSGo 自己写到 %LOCALAPPDATA%\<Name>\Logs\crashes，位置不随数据
// 目录变化，所以这里固定用默认本机目录，不能跟着 LocalDir 走。
func CrashDir() string {
	local := DefaultLocalDir()
	if local == "" {
		return ""
	}
	return filepath.Join(local, "Logs", "crashes")
}

// KnowledgeDBPath returns the single shared knowledge database location. It
// lives under LOCALAPPDATA so project repositories and their context folders
// remain free of mutable SQLite files.
func KnowledgeDBPath() string {
	local := LocalDir()
	if local == "" {
		return ""
	}
	return filepath.Join(local, KnowledgeDBName)
}

// SetRoot 记下新的数据目录；dir 为空表示恢复系统默认目录。
// 只写配置，不搬文件——搬迁在下次启动时由 MigrateDefaults 完成。
func SetRoot(dir string) error {
	base, err := DefaultDataDir()
	if err != nil {
		return err
	}
	path := filepath.Join(base, pointerFileName)
	dir = strings.TrimSpace(dir)
	if dir == "" || filepath.Clean(dir) == filepath.Clean(base) {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("清除数据目录配置失败: %w", err)
		}
		return nil
	}
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("数据目录需要绝对路径: %s", dir)
	}
	if err := os.MkdirAll(base, 0o755); err != nil {
		return fmt.Errorf("创建配置目录失败: %w", err)
	}
	if err := os.WriteFile(path, []byte(filepath.Clean(dir)+"\n"), 0o644); err != nil {
		return fmt.Errorf("保存数据目录配置失败: %w", err)
	}
	return nil
}

// MigrateDefaults 把系统默认目录里还缺的文件补到配置的数据目录，供换目录
// 之后的第一次启动调用。已经存在的文件一律不覆盖，所以重复调用是安全的，
// 用户手动搬过去的数据也不会被旧副本盖回来。
func MigrateDefaults() error {
	root := Root()
	if root == "" {
		return nil
	}
	data, err := DefaultDataDir()
	if err != nil {
		return err
	}
	if err := copyMissing(data, root); err != nil {
		return fmt.Errorf("迁移数据目录失败: %w", err)
	}
	if err := copyMissing(DefaultLocalDir(), filepath.Join(root, "local")); err != nil {
		return fmt.Errorf("迁移本机目录失败: %w", err)
	}
	return nil
}

// readPointer 读设置页写下的数据目录；没有配置、读不到或与默认目录相同都
// 按「没配置」处理。
func readPointer() string {
	base, err := DefaultDataDir()
	if err != nil {
		return ""
	}
	content, err := os.ReadFile(filepath.Join(base, pointerFileName))
	if err != nil {
		return ""
	}
	value := strings.TrimSpace(string(content))
	if value == "" {
		return ""
	}
	value = filepath.Clean(value)
	if value == filepath.Clean(base) {
		return ""
	}
	return value
}

// copyMissing 把 src 下目标里没有的文件补到 dst；src 不存在时什么都不做。
func copyMissing(src, dst string) error {
	if src == "" || dst == "" {
		return nil
	}
	src, dst = filepath.Clean(src), filepath.Clean(dst)
	if src == dst {
		return nil
	}
	info, err := os.Stat(src)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if !info.IsDir() {
		return nil
	}
	return filepath.WalkDir(src, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, relErr := filepath.Rel(src, path)
		if relErr != nil {
			return relErr
		}
		target := filepath.Join(dst, rel)
		if entry.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if rel == lockFileName || rel == apiFileName {
			return nil
		}
		if _, statErr := os.Stat(target); statErr == nil {
			return nil
		}
		return copyFile(path, target)
	})
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
