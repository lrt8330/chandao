// Package agentflow 编排「事项 → 梳理 → 方案待确认 → 执行 → 验证 → 结果待确认
// → 人工写回」。
//
// 四条硬约束（设计见 docs/plans/2026-12-06-agent-flow-design.md）：
//   - 人定标准：方案与验收标准经人批准才执行，状态机里没有绕过「方案待确认」
//     的路；
//   - 证据说话：每一步的差异和验证命令由工具执行并存档，不听 CLI 的自述；
//   - 就地、不越权：改动直接发生在工作目录里，工具不建分支、不提交、不合并、
//     不推送；
//   - 写回由人：包里没有写禅道的代码，写回由界面在人工确认后逐项触发，这里
//     只记账。
package agentflow

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// ConfigFileName 是项目目录里处理配置的文件名。
	ConfigFileName = "处理配置.json"
	// DefaultVerifyTimeout 是一次验证命令的默认用时上限。
	DefaultVerifyTimeout = 20 * time.Minute
	// MaxVerifyTimeout 是一次验证命令允许设置的最长用时。
	MaxVerifyTimeout = 12 * time.Hour
	// DefaultAutoRepairLimit 是验证失败后默认允许的自动修复轮数。
	DefaultAutoRepairLimit = 2
	// MaxAutoRepairLimit 防止项目配置把自动修复变成无界循环。
	MaxAutoRepairLimit = 5
)

var (
	// ErrNoRepo 表示处理配置里没有填代码目录。
	ErrNoRepo = errors.New("处理配置里没有填代码目录（repo）")
	// ErrNoVerify 表示处理配置里没有填验证命令。
	ErrNoVerify = errors.New("处理配置里没有填验证命令（verify）")
)

// Config 是一个项目的处理配置，放在应用自己的项目目录里：
// projects/<项目名>/处理配置.json。
type Config struct {
	TargetVersion string `json:"targetVersion,omitempty"`
	// Repo 是代码目录。必填：CLI 就在这个目录里改代码。
	Repo string `json:"repo"`
	// Verify 是验证命令，由工具在代码目录里执行。必填：没有它就没有客观的
	// 「做完了」。
	Verify string `json:"verify"`
	// VerifyTimeoutMinutes 限制一次验证的用时；不填或超出范围用默认值。
	VerifyTimeoutMinutes int `json:"verifyTimeoutMinutes"`
	// AutoRepairLimit 限制一次流程在验证失败后自动修复的轮数；不填使用默认值。
	AutoRepairLimit int `json:"autoRepairLimit"`
	// ProtectedPaths 是不允许改动的路径前缀（相对仓库根，斜杠分隔）。
	ProtectedPaths []string `json:"protectedPaths"`
	// Model、ReviewModel 覆盖设置里的执行模型与审核模型。
	Model       string `json:"model"`
	ReviewModel string `json:"reviewModel"`
}

// LoadConfig 读取 projectDir 里的处理配置。文件不存在、不是合法的 JSON 或
// 缺必填项时返回错误，错误信息直接给界面。
func LoadConfig(projectDir string) (Config, error) {
	path := filepath.Join(projectDir, ConfigFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Config{}, fmt.Errorf("项目目录里没有 %s：%s", ConfigFileName, projectDir)
		}
		return Config{}, fmt.Errorf("读取 %s 失败: %w", path, err)
	}
	var config Config
	if err := json.Unmarshal(data, &config); err != nil {
		return Config{}, fmt.Errorf("%s 不是合法的 JSON：%v", path, err)
	}
	return config.Normalized()
}

// Normalized 去掉空白、补默认值，并校验必填项。
func (c Config) Normalized() (Config, error) {
	c.Repo = strings.TrimSpace(c.Repo)
	c.Verify = strings.TrimSpace(c.Verify)
	c.Model = strings.TrimSpace(c.Model)
	c.ReviewModel = strings.TrimSpace(c.ReviewModel)
	if c.Repo == "" {
		return Config{}, fmt.Errorf("%w：%s 里没有填 repo", ErrNoRepo, ConfigFileName)
	}
	if c.Verify == "" {
		return Config{}, fmt.Errorf("%w：%s 里没有填 verify", ErrNoVerify, ConfigFileName)
	}
	c.ProtectedPaths = normalizePaths(c.ProtectedPaths)
	return c, nil
}

// VerifyTimeout 是一次验证命令的用时上限。
func (c Config) VerifyTimeout() time.Duration {
	if c.VerifyTimeoutMinutes <= 0 {
		return DefaultVerifyTimeout
	}
	return min(time.Duration(c.VerifyTimeoutMinutes)*time.Minute, MaxVerifyTimeout)
}

func (c Config) AutoRepairLimitValue() int {
	if c.AutoRepairLimit <= 0 {
		return DefaultAutoRepairLimit
	}
	return min(c.AutoRepairLimit, MaxAutoRepairLimit)
}

func normalizePaths(paths []string) []string {
	var kept []string
	for _, path := range paths {
		path = strings.Trim(strings.ReplaceAll(strings.TrimSpace(path), "\\", "/"), "/")
		if path != "" {
			kept = append(kept, path)
		}
	}
	return kept
}
