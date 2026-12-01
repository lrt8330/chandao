package autoflow

import (
	"encoding/json"
	"fmt"
	"strings"

	"chandao/zentaotray/internal/domain"
)

// triageVerdict 是分诊结论。
type triageVerdict struct {
	Complexity string `json:"complexity"`
	Plan       string `json:"plan"`
	Reason     string `json:"reason"`
}

// reviewVerdict 是审核结论。
type reviewVerdict struct {
	Approved bool   `json:"approved"`
	Summary  string `json:"summary"`
	Issues   string `json:"issues"`
}

// TriagePrompt 让 CLI 先判断这条事项该直接修还是先出方案。
func TriagePrompt(item domain.Item, detail domain.ItemDetail) string {
	var b strings.Builder
	b.WriteString("你在帮我分诊一条禅道事项。先只做判断，不要改代码。\n\n")
	b.WriteString(itemBlock(item, detail))
	b.WriteString("\n## 输出要求\n\n")
	b.WriteString("只输出一个 JSON 对象，不要加解释，不要用代码围栏以外的内容：\n\n")
	b.WriteString(`{"complexity":"simple|complex","reason":"一句话理由","plan":"complex 时给出实施方案：要改哪些文件、步骤、验证方式；simple 时留空"}`)
	b.WriteString("\n\n判断标准：改动范围明确、单点修复、不需要设计取舍 → simple；需要跨模块改动、涉及表结构/接口/流程或多种可选方案 → complex。\n")
	return b.String()
}

// ExecutePrompt 让 CLI 在项目代码目录里真正动手。
func ExecutePrompt(item domain.Item, detail domain.ItemDetail, plan, feedback string) string {
	var b strings.Builder
	b.WriteString("请处理下面这条禅道事项：在项目代码目录里定位并修改代码。\n\n")
	b.WriteString(itemBlock(item, detail))
	if strings.TrimSpace(plan) != "" {
		b.WriteString("\n## 已批准的方案\n\n")
		b.WriteString(strings.TrimSpace(plan))
		b.WriteString("\n\n")
	}
	if strings.TrimSpace(feedback) != "" {
		b.WriteString("\n## 上一轮审核意见（这次必须改掉）\n\n")
		b.WriteString(strings.TrimSpace(feedback))
		b.WriteString("\n\n")
	}
	b.WriteString("\n## 输出要求\n\n")
	b.WriteString("最后按下面的小节输出结论（标题一字不差）：\n\n")
	b.WriteString("## 问题分析\n<根因>\n\n")
	b.WriteString("## 已完成\n- <改了哪些文件、改了什么>\n\n")
	b.WriteString("## 验证结果\n- <跑过的命令与关键输出>\n\n")
	b.WriteString("## 完成程度\n- 完全解决 / 部分解决 / 无法解决\n")
	return b.String()
}

// ReviewPrompt 让 CLI 审核上一轮的执行产出。
func ReviewPrompt(item domain.Item, detail domain.ItemDetail, result string) string {
	var b strings.Builder
	b.WriteString("你在审核另一位工程师对下面这条禅道事项的改动。请挑问题，不要重写代码。\n\n")
	b.WriteString(itemBlock(item, detail))
	b.WriteString("\n## 待审核的执行结论\n\n")
	b.WriteString(strings.TrimSpace(result))
	b.WriteString("\n\n## 输出要求\n\n")
	b.WriteString("只输出一个 JSON 对象，不要加解释：\n\n")
	b.WriteString(`{"approved":true,"summary":"一句话结论","issues":"不通过时列出必须修的问题；通过时留空"}`)
	b.WriteString("\n\n审核标准：是否真正解决了事项描述的问题、改动是否越界、有没有明显遗漏或风险。\n")
	return b.String()
}

// itemBlock 是三类提示词共用的事项数据区。
func itemBlock(item domain.Item, detail domain.ItemDetail) string {
	var b strings.Builder
	fmt.Fprintf(&b, "### %s\n\n", strings.TrimSpace(item.Title))
	if body := strings.TrimSpace(detail.Main); body != "" {
		b.WriteString(body)
		b.WriteString("\n\n")
	}
	if url := strings.TrimSpace(item.URL); url != "" {
		fmt.Fprintf(&b, "链接：%s\n", url)
	}
	return b.String()
}

// parseTriage 从 CLI 输出里取出分诊 JSON；容忍代码围栏与前后废话。
func parseTriage(output string) (triageVerdict, bool) {
	var verdict triageVerdict
	if !decodeFirstJSON(output, &verdict) {
		return verdict, false
	}
	verdict.Complexity = strings.ToLower(strings.TrimSpace(verdict.Complexity))
	if verdict.Complexity != ComplexitySimple && verdict.Complexity != ComplexityComplex {
		return verdict, false
	}
	return verdict, true
}

// parseReview 从 CLI 输出里取出审核 JSON。
func parseReview(output string) (reviewVerdict, bool) {
	var verdict reviewVerdict
	if !decodeFirstJSON(output, &verdict) {
		return verdict, false
	}
	verdict.Summary = strings.TrimSpace(verdict.Summary)
	verdict.Issues = strings.TrimSpace(verdict.Issues)
	return verdict, true
}

// decodeFirstJSON 依次尝试输出里的每个 {...} 片段，第一个能解析成 target
// 的就采用：CLI 常在 JSON 前后带说明文字或 ```json 围栏。
func decodeFirstJSON(output string, target any) bool {
	for start := 0; start < len(output); start++ {
		if output[start] != '{' {
			continue
		}
		// 从后往前找配对的右括号，先试大的再试小的。
		for end := len(output); end > start; end-- {
			if output[end-1] != '}' {
				continue
			}
			if err := json.Unmarshal([]byte(output[start:end]), target); err == nil {
				return true
			}
			break
		}
	}
	return false
}
