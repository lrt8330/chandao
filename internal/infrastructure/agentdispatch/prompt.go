package agentdispatch

import (
	"fmt"
	"strings"
	"time"

	"chandao/zentaotray/internal/domain"
)

// CallbackInfo 是回传接口的连接信息；零值表示本次不启用。
type CallbackInfo struct {
	URL   string
	Token string
	RunID string
}

// BuildPrompt 组装交给桌面智能体的提示词：只有事项本身（标题、正文、禅道
// 链接，有附件时附本地目录）和回报要求。类型/编号/状态、侧栏字段、变更历史、
// 项目背景与工作规范都不再注入——智能体已经在该项目的代码目录里工作，这些
// 内容只会把正文淹掉。
func BuildPrompt(item domain.Item, detail domain.ItemDetail, resultPath string, callback CallbackInfo, attachmentsDir string) string {
	var b strings.Builder
	if title := strings.TrimSpace(item.Title); title != "" {
		fmt.Fprintf(&b, "# %s\n\n", title)
	}
	if body := strings.TrimSpace(detail.Main); body != "" {
		b.WriteString(body)
		b.WriteString("\n\n")
	}
	if url := strings.TrimSpace(item.URL); url != "" {
		fmt.Fprintf(&b, "链接：%s\n\n", url)
	}

	if len(detail.Attachments) > 0 {
		if attachmentsDir != "" {
			fmt.Fprintf(&b, "附件（已下载到本地目录 %s）：\n", attachmentsDir)
		} else {
			b.WriteString("附件（仅清单，内容未随附）：\n")
		}
		for _, att := range detail.Attachments {
			fmt.Fprintf(&b, "- %s %s %s\n", att.Name, att.Size, att.URL)
		}
		b.WriteString("\n")
	}

	b.WriteString("## 回报要求\n\n")
	// 回报格式直接写全：工作规范不再随提示词发送，而剪贴板导入与「建议的
	// 禅道操作」解析都依赖下面这些小节的标题，必须一字不差。
	b.WriteString("1. 最终回复以「## 问题分析」开头，按下面的小节完整输出（禅道助手按标题解析，标题须一字不差）：\n\n")
	b.WriteString("   ## 问题分析\n   <复述的问题 + 根因>\n\n")
	b.WriteString("   ## 已完成\n   - <改动文件与要点>\n\n")
	b.WriteString("   ## 验证结果\n   - <命令与输出摘要>\n\n")
	b.WriteString("   ## 完成程度\n   - 完全解决 / 部分解决（说明剩余部分）/ 无法解决（说明阻塞）\n\n")
	b.WriteString("   ## 建议的禅道操作\n   - <如：任务可标记为完成；Bug 可标记为已解决，解决方案=已修复>\n\n")
	fmt.Fprintf(&b, "2. 同时把同样的结论写入文件：%s\n", resultPath)
	if callback.URL != "" {
		fmt.Fprintf(&b, "3. 优先用回传接口上报（只在本机可达，curl 示例一行）：\n")
		fmt.Fprintf(&b, "   curl -s -X POST %s -H \"Content-Type: application/json\" -d \"{\\\"runId\\\":\\\"%s\\\",\\\"token\\\":\\\"%s\\\",\\\"type\\\":\\\"completed\\\",\\\"message\\\":\\\"结论摘要\\\",\\\"completion\\\":\\\"完全解决\\\"}\"\n",
			callback.URL, callback.RunID, callback.Token)
		b.WriteString("   type 也可用 progress / analysis 上报过程与问题分析；completion 取 完全解决 / 部分解决 / 无法解决。\n")
		b.WriteString("   该地址与 token 只对本次任务有效，不要写入任何文件或日志。\n")
	} else {
		b.WriteString("3. 本次未提供回传接口；无法写 result.md 时，把结论作为最终回复输出。\n")
	}
	b.WriteString("4. 不要把凭据、token 或禅道地址写入代码、提交信息或日志。\n")
	return b.String()
}

// finalizeMarker 是从剪贴板/结果文件里识别正式回报的起始标记。
const finalizeMarker = "## 问题分析"

// ExtractReport 从一段文本（剪贴板或 result.md）里截取正式回报：以
// finalizeMarker 起始；找不到标记时按原文返回并标记 ok=false。
func ExtractReport(text string) (report string, ok bool) {
	index := strings.Index(text, finalizeMarker)
	if index < 0 {
		return strings.TrimSpace(text), false
	}
	return strings.TrimSpace(text[index:]), true
}

// runStatus 是 run 目录下 status.json 的内容，供界面与排查读取。
type runStatus struct {
	Status      string    `json:"status"` // injected / degraded / done / timeout
	StartedAt   time.Time `json:"startedAt"`
	FinishedAt  time.Time `json:"finishedAt,omitempty"`
	Message     string    `json:"message,omitempty"`
	Completion  string    `json:"completion,omitempty"`
	ResultFound bool      `json:"resultFound,omitempty"`
	Suggest     string    `json:"suggest,omitempty"`
	ItemKey     string    `json:"itemKey,omitempty"`
	ItemType    string    `json:"itemType,omitempty"`
	ItemID      string    `json:"itemId,omitempty"`
}
