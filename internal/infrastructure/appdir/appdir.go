// Package appdir 是应用数据目录的唯一来源。
//
// 数据目录由 NSGo 的 cx.DataDir() 决定，但 MCP 子进程、看护进程与日志读取
// 都在没有 Scope 的场景下运行，只能自己推导。把这些推导集中到一处，改应用
// ID 或换存储位置时只需要改这里，不会出现「GUI 在 A 目录、MCP 找 B 目录」。
package appdir

import (
	"fmt"
	"os"
	"path/filepath"
)

// Name 必须与 nsgo.yaml 里的 id 一致。
const Name = "dev.chandao.zentaotray"

// KnowledgeDBName is deliberately kept stable so a future migration can find
// the shared database without depending on the configured project directory.
const KnowledgeDBName = "业务知识库.sqlite"

// DataDir 返回 GUI 使用的兼容数据目录（Windows 下为 %APPDATA%\<Name>）。
func DataDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("定位数据目录失败: %w", err)
	}
	return filepath.Join(base, Name), nil
}

// LocalDir 返回本机级目录（Windows 下为 %LOCALAPPDATA%\<Name>），NSGo 把
// 崩溃报告写在这里。拿不到环境变量时返回空串。
func LocalDir() string {
	if base := os.Getenv("LOCALAPPDATA"); base != "" {
		return filepath.Join(base, Name)
	}
	return ""
}

// CrashDir 返回崩溃报告目录；无法定位时返回空串。
func CrashDir() string {
	local := LocalDir()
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
