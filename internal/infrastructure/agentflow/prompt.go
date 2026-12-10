package agentflow

import (
	"fmt"
	"strings"

	"chandao/zentaotray/internal/domain"
)

const (
	maxAnalysisRecords     = 24
	maxAnalysisPromptBytes = 64 << 10
)

const maxKnowledgeContextBytes = 12000

func KnowledgePromptContext(ctx KnowledgeContext) string {
	text, _ := renderKnowledgeContext(ctx)
	return text
}

func renderKnowledgeContext(ctx KnowledgeContext) (string, []string) {
	var selected []string
	var b strings.Builder
	b.WriteString("## 已审核业务知识（仅作当前版本的业务约束与证据参考）\n\n")
	const omittedNote = "（部分规则因长度限制省略。）\n"
	omitted := false
	written := false
	write := func(title string, items []KnowledgeCandidate) {
		header := fmt.Sprintf("### %s\n\n", title)
		for _, item := range items {
			e := item.Entry
			var card strings.Builder
			fmt.Fprintf(&card, "- [%s] %s（ID：%s；适用版本：%s）\n", e.Kind, e.Title, e.ID, knowledgeValue(e.VersionScope, "待核实"))
			if e.Invariants != "" {
				fmt.Fprintf(&card, "  - 规则：%s\n", e.Invariants)
			} else if e.Content != "" {
				fmt.Fprintf(&card, "  - 正文：%s\n", e.Content)
			}
			if e.Preconditions != "" {
				fmt.Fprintf(&card, "  - 前置条件：%s\n", e.Preconditions)
			}
			if e.Actions != "" {
				fmt.Fprintf(&card, "  - 动作/结果：%s\n", e.Actions)
			}
			if e.Exceptions != "" {
				fmt.Fprintf(&card, "  - 例外：%s\n", e.Exceptions)
			}
			if len(e.SourceKeys) > 0 {
				fmt.Fprintf(&card, "  - 证据：%s\n", strings.Join(e.SourceKeys, "、"))
			}
			if b.Len()+len(header)+card.Len()+len(omittedNote) > maxKnowledgeContextBytes {
				omitted = true
				continue
			}
			b.WriteString(header)
			header = ""
			b.WriteString(card.String())
			written = true
			selected = append(selected, e.ID)
		}
	}
	write("风险、冲突与待核实项", ctx.Risks)
	write("硬约束与状态规则", ctx.HardConstraints)
	write("参考规则与接口口径（请核对版本与源码）", ctx.ReferenceRules)
	if omitted {
		b.WriteString(omittedNote)
	}
	if !written && !omitted {
		return "", nil
	}
	return b.String(), selected
}

func knowledgeValue(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return strings.TrimSpace(value)
}

// AnalysisPrompt 组装多条流程的只读业务分析提示词。输入只取流程记录里的
// 结构化摘要，避免把完整 CLI 输出无界地拼进新提示词。
func AnalysisPrompt(records []Record) string {
	var b strings.Builder
	b.WriteString("请对下面选中的多条处理流程做只读的业务分析，不修改任何文件，不运行会改变环境的命令。\n\n")
	b.WriteString("输出四个小节：业务共性、业务规则、重复问题与风险、下一步建议。每个结论尽量引用事项编号、项目和流程阶段；不确定的地方写明依据不足。\n\n")
	for index, record := range records {
		if index >= maxAnalysisRecords || b.Len() >= maxAnalysisPromptBytes {
			break
		}
		fmt.Fprintf(&b, "## 流程 %d\n\n", index+1)
		fmt.Fprintf(&b, "- 项目：%s\n- 事项：%s #%s\n- 标题：%s\n- 阶段：%s\n", record.Project, record.ItemType, record.ItemID, record.Title, record.Stage.Label())
		if text := strings.TrimSpace(record.Report.Section("问题")); text != "" {
			b.WriteString("- 问题：" + clipAnalysis(text, 1200) + "\n")
		}
		if text := strings.TrimSpace(record.Report.Section("方案")); text != "" {
			b.WriteString("- 方案：" + clipAnalysis(text, 1600) + "\n")
		}
		if text := strings.TrimSpace(record.Report.Section("验收标准")); text != "" {
			b.WriteString("- 验收标准：" + clipAnalysis(text, 1000) + "\n")
		}
		if outcome := record.LastOutcome(); outcome.Done != "" || outcome.Verified != "" {
			b.WriteString("- 执行结论：" + clipAnalysis(outcome.Done, 1400) + "\n- 验证结论：" + clipAnalysis(outcome.Verified, 1000) + "\n")
		}
		files, added, deleted := changeStats(record)
		fmt.Fprintf(&b, "- 改动规模：%d 个文件，+%d / -%d\n\n", files, added, deleted)
	}
	text := b.String()
	if len(text) > maxAnalysisPromptBytes {
		text = text[:maxAnalysisPromptBytes]
		text += "\n\n（流程分析输入已达到上限，剩余流程需分批分析。）\n"
	}
	return text
}

func changeStats(record Record) (files, added, deleted int) {
	seen := map[string]bool{}
	for _, step := range record.Steps {
		for _, change := range step.Changes {
			seen[change.Path] = true
			added += change.Added
			deleted += change.Deleted
		}
	}
	return len(seen), added, deleted
}

func clipAnalysis(text string, limit int) string {
	text = strings.TrimSpace(text)
	if len([]rune(text)) <= limit {
		return text
	}
	return string([]rune(text)[:limit]) + "…"
}

// Attachment 是一个已下载到流程目录的事项附件。
type Attachment struct {
	Name string
	Path string
}

// typeLabel 是事项类型在提示词与备注里的叫法。
func typeLabel(kind domain.ItemType) string {
	switch kind {
	case domain.ItemBug:
		return "Bug"
	case domain.ItemTask:
		return "任务"
	case domain.ItemStory:
		return "需求"
	}
	return string(kind)
}

// StartLabel 是事项详情页那个按钮上的字。
func StartLabel(kind domain.ItemType) string {
	if kind == domain.ItemBug {
		return "生成修复方案"
	}
	return "生成实现方案"
}

// itemBlock 是梳理与执行两类提示词共用的事项数据区：标题、正文、备注历史、
// 附件与禅道链接。不带禅道会话参数。
func itemBlock(item domain.Item, detail domain.ItemDetail, attachments []Attachment) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## 事项（禅道%s #%s，项目 %s）\n\n### %s\n\n", typeLabel(item.Type), item.ID, strings.TrimSpace(item.Project), strings.TrimSpace(item.Title))
	if body := strings.TrimSpace(detail.Main); body != "" {
		b.WriteString("正文：\n\n")
		b.WriteString(body)
		b.WriteString("\n\n")
	}
	if side := strings.TrimSpace(detail.Side); side != "" {
		b.WriteString("侧栏信息：\n\n")
		b.WriteString(side)
		b.WriteString("\n\n")
	}
	if len(detail.History) > 0 {
		b.WriteString("禅道里的备注与操作历史（从早到晚）：\n\n")
		for _, entry := range detail.History {
			fmt.Fprintf(&b, "- %s\n", strings.TrimSpace(entry))
		}
		b.WriteString("\n")
	}
	if len(attachments) > 0 {
		b.WriteString("附件（已下载到本地，可以打开看）：\n\n")
		for _, attachment := range attachments {
			fmt.Fprintf(&b, "- %s：%s\n", attachment.Name, attachment.Path)
		}
		b.WriteString("\n")
	}
	if url := strings.TrimSpace(item.URL); url != "" {
		fmt.Fprintf(&b, "禅道链接：%s\n\n", url)
	}
	return b.String()
}

// InvestigatePrompt 让 CLI 只读地梳理事项，产出九个小节的报告。readOnly 说明
// 这个 CLI 在只读模式下能做什么（agentcli.Spec.ReadOnlyNote），留空用通用说法。
func InvestigatePrompt(facts ItemFacts, feedback, readOnly string, knowledge ...KnowledgeContext) string {
	var b strings.Builder
	fmt.Fprintf(&b, "你要帮我梳理一条禅道%s，产出一份我可以直接批准执行的方案。这一步只读：不要修改、新建或删除任何文件，不要运行会改动仓库或环境的命令（不格式化、不安装依赖、不生成文件）。%s\n\n", typeLabel(facts.Item.Type), readOnlyGuidance(readOnly))
	b.WriteString(itemBlock(facts.Item, facts.Detail, facts.Attachments))
	if len(knowledge) > 0 {
		if context := KnowledgePromptContext(knowledge[0]); context != "" {
			b.WriteString(context)
			b.WriteString("\n")
		}
	}
	b.WriteString("## 仓库现状\n\n")
	fmt.Fprintf(&b, "- 代码目录：%s\n", facts.Repo)
	if facts.Branch != "" {
		fmt.Fprintf(&b, "- 分支：%s（提交 %s）\n", facts.Branch, shortHash(facts.Commit))
	}
	if len(facts.Log) > 0 {
		b.WriteString("- 最近的提交：\n")
		for _, entry := range facts.Log {
			fmt.Fprintf(&b, "  - %s\n", entry)
		}
	}
	if len(facts.TopLevel) > 0 {
		fmt.Fprintf(&b, "- 顶层目录与文件：%s\n", strings.Join(facts.TopLevel, "、"))
	}
	if len(facts.Dirty) > 0 {
		b.WriteString("- 已经有的未提交改动（不是我这次造成的，不要动它们）：\n")
		for _, entry := range facts.Dirty {
			fmt.Fprintf(&b, "  - %s\n", entry)
		}
	} else {
		b.WriteString("- 工作目录是干净的，没有未提交的改动。\n")
	}
	fmt.Fprintf(&b, "- 验证命令：%s（批准后工具会先跑一遍基线验证；这一步只读，跑不了就不用跑，写清怎么验即可）\n", facts.Verify)
	if len(facts.Protected) > 0 {
		fmt.Fprintf(&b, "- 不允许改动的路径：%s\n", strings.Join(facts.Protected, "、"))
	}
	b.WriteString("\n## 项目约定\n\n")
	writeProjectNotes(&b, facts, "梳理前先读和这条事项相关的业务文档，再去看代码，不用全读；读不到就如实写进「假设」，不要猜")
	b.WriteString("\n\n## 梳理要求\n\n")
	b.WriteString("1. 实际打开相关文件再下结论；凡是对代码的判断都写成「文件:行」并贴出关键代码，路径相对仓库根，行号从文件开头数。引用业务文档和附件时同样写成「文件名:行」，放在反引号里，不要和前面的字连在一起写。\n")
	b.WriteString("2. 查相关文件最近的提交记录，判断问题是不是刚引入的。\n")
	b.WriteString("3. 找出同类问题以前是怎么修的、相近的功能是怎么做的。\n")
	b.WriteString("4. 找出所有会受影响的调用方、模块、接口和数据，不只有出错的那一处。\n")
	if facts.Item.Type == domain.ItemBug {
		b.WriteString("5. 根因把握不大就如实写「推测」，并写明还需要什么才能确认。\n")
	} else {
		b.WriteString("5. 先写清要做什么、不做什么，再写现有实现离目标差什么；把握不大就如实写「推测」。\n")
	}
	b.WriteString("6. 验收标准要能逐条检验，每条写明怎么验（看哪里、跑什么）。\n")
	b.WriteString("7. 事项没说、代码里也没有明确依据的地方，写进「假设」，不要自己补成规则；会影响方案选择的，写进「需要你确认」。\n")
	b.WriteString("8. 方案给 1–3 个候选并标出推荐项；推荐项写出分步清单：要改哪些文件、每步做什么、怎么验证。\n")
	b.WriteString("9. 不要提出范围以外的改动；想到了就写进「范围外」。\n")
	if feedback = strings.TrimSpace(feedback); feedback != "" {
		b.WriteString("\n## 上一轮意见（这一轮必须回应）\n\n")
		b.WriteString(feedback)
		b.WriteString("\n")
	}
	b.WriteString("\n## 输出格式（严格遵守）\n\n")
	b.WriteString("直接输出最终报告，不要开场白，不要思考过程。按下面的标题原样输出九个小节：标题单独成行，不加编号、不改字；每个小节都要有内容，确实没有的写「无」。\n\n")
	for _, title := range ReportSections {
		fmt.Fprintf(&b, "## %s\n\n", title)
		hint := map[string]string{
			"问题":    "Bug 用 2–4 句写期望行为与实际行为；任务、需求写要达成什么、范围到哪。",
			"现状":    "Bug：根因判断、证据（文件:行与代码片段）、把握程度（确定 / 较可能 / 推测）。任务、需求：现有实现离目标差什么，同样带证据和把握程度。",
			"影响面":   "受影响的调用方、模块、接口、数据。",
			"验证思路":  "Bug：能复现问题的测试或脚本；任务、需求：能体现验收标准的测试。写明它为什么能说明问题。",
			"方案":    "候选方案与推荐项的分步清单。",
			"验收标准":  "每条一行，以「- 」开头，可以逐条检验。",
			"假设":    "每条一行，以「- 」开头；没有就写「- 无」。",
			"需要你确认": "每条一行，以「- 」开头；没有就写「- 无」。",
			"范围外":   "明确不打算改的；没有就写「- 无」。",
		}[title]
		fmt.Fprintf(&b, "%s\n\n", hint)
	}
	return b.String()
}

// defaultReadOnlyGuidance 是通用说法：CLI 自己分得清只读命令和会改动环境的命令。
const defaultReadOnlyGuidance = "看代码用只读的办法：读文件、git log、git show、git blame、grep、find 这些只读命令都可以用；验证命令、构建、格式化、安装依赖这类会改动环境的会被拒绝，被拒绝了不要换办法重试，也不要交给子代理去做。"

// writeProjectNotes 写「项目约定」：每次调用都带的说明（项目说明.md、
// Agent指引.md），后面跟上业务文档的索引。lead 是让 CLI 按需去读业务文档的
// 一句话，梳理与执行各说各的。
func writeProjectNotes(b *strings.Builder, facts ItemFacts, lead string) {
	if notes := strings.TrimSpace(facts.ProjectNotes); notes != "" {
		b.WriteString(notes)
	} else {
		b.WriteString("（没有提供）")
	}
	if len(facts.ProjectDocs) == 0 {
		return
	}
	b.WriteString("\n\n### 业务文档（按需阅读）\n\n")
	b.WriteString(lead + "。每份的绝对路径和适用范围如下：\n\n")
	for _, doc := range facts.ProjectDocs {
		line := "- " + doc.Title + "：" + doc.Path
		if doc.When != "" {
			line += "（" + doc.When + "）"
		}
		b.WriteString(line + "\n")
	}
}

// readOnlyGuidance 取这个 CLI 的只读说明；没给就用通用说法。
func readOnlyGuidance(note string) string {
	if note = strings.TrimSpace(note); note != "" {
		return note
	}
	return defaultReadOnlyGuidance
}

// ExecutePrompt 让 CLI 按已批准的方案在代码目录里修改，并以四个小节结尾。
func ExecutePrompt(facts ItemFacts, plan Plan, feedback string, knowledge ...KnowledgeContext) string {
	var section string
	if len(knowledge) > 0 {
		section = KnowledgePromptContext(knowledge[0])
	}
	return executePrompt(facts, plan, feedback, section)
}

func executePrompt(facts ItemFacts, plan Plan, feedback, section string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "请按下面这份已批准的方案处理一条禅道%s，直接在当前的代码目录里修改。\n\n", typeLabel(facts.Item.Type))
	b.WriteString(itemBlock(facts.Item, facts.Detail, facts.Attachments))
	if section != "" {
		b.WriteString(section)
		b.WriteString("\n")
	}
	b.WriteString("## 已批准的方案\n\n")
	b.WriteString(plan.Text)
	b.WriteString("\n\n## 验收标准\n\n")
	for _, criterion := range plan.Acceptance {
		fmt.Fprintf(&b, "- %s\n", criterion)
	}
	b.WriteString("\n## 必须遵守的约束\n\n")
	b.WriteString("1. 只做方案里写的事。方案没写、又需要业务判断的地方不要自己定：停下来，在结尾的「需要你决定」里写清楚。\n")
	if len(facts.Protected) > 0 {
		fmt.Fprintf(&b, "2. 不要改这些路径：%s。\n", strings.Join(facts.Protected, "、"))
	}
	b.WriteString("3. 不要提交、不要推送、不要切换分支、不要安装全局软件、不要改代码目录之外的文件。\n")
	if len(facts.Dirty) > 0 {
		b.WriteString("4. 不要动这些原有的未提交改动：\n")
		for _, entry := range facts.Dirty {
			fmt.Fprintf(&b, "   - %s\n", entry)
		}
	}
	b.WriteString("5. 不要为了通过验证而删改测试或绕过检查，除非方案里明确要求。\n")
	if constraints := strings.TrimSpace(plan.Constraints); constraints != "" {
		b.WriteString("\n我另外要求的约束：\n\n")
		b.WriteString(constraints)
		b.WriteString("\n")
	}
	// 执行也要带着项目约定：写代码的那一次才用得上里面的规则。
	b.WriteString("\n## 项目约定\n\n")
	writeProjectNotes(&b, facts, "需要业务细节时先读相关的业务文档，再动手，不用全读；读不到就在「需要你决定」里写明，不要猜")
	b.WriteString("\n")
	if len(plan.Answers) > 0 {
		b.WriteString("\n## 我对方案的确认\n\n")
		for _, qa := range plan.Answers {
			answer := strings.TrimSpace(qa.Answer)
			if qa.Status == QANotApplicable {
				answer = "不适用"
			}
			fmt.Fprintf(&b, "- 问：%s\n  决定：%s\n  答：%s\n", qa.Question, qa.Status, answer)
		}
	}
	if len(plan.Assumptions) > 0 {
		b.WriteString("\n## 假设处置\n\n")
		for _, decision := range plan.Assumptions {
			fmt.Fprintf(&b, "- 假设：%s\n  处置：%s\n", decision.Assumption, decision.Status)
			if note := strings.TrimSpace(decision.Note); note != "" {
				fmt.Fprintf(&b, "  说明：%s\n", note)
			}
		}
	}
	if feedback = strings.TrimSpace(feedback); feedback != "" {
		b.WriteString("\n## 上一轮意见（这一轮必须解决）\n\n")
		b.WriteString(feedback)
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "\n## 验证\n\n改完后在代码目录里运行验证命令，把命令和关键输出写进「验证结果」：%s\n\n", facts.Verify)
	b.WriteString("## 输出格式（严格遵守）\n\n")
	b.WriteString("最后按下面的标题原样输出四个小节：标题单独成行、不改字；没有内容的小节写「- 无」。\n\n")
	b.WriteString("## 已完成\n- <改了哪些文件、每一处改了什么>\n\n")
	b.WriteString("## 验证结果\n- <跑过的命令与关键输出；没跑或失败要如实写>\n\n")
	b.WriteString("## 偏离方案\n- <和方案不一样的地方；没有就写「- 无」>\n\n")
	b.WriteString("## 需要你决定\n- <需要人来定的事；没有就写「- 无」>\n")
	return b.String()
}

// DefaultWritebackComment 组装写回禅道的备注：现状、改动、验证、验收标准，
// 并注明经过人工确认。内容由人改过再提交。
func DefaultWritebackComment(record Record) string {
	var b strings.Builder
	b.WriteString("禅道助手 · 处理流程（已人工确认）\n\n")
	if state := strings.TrimSpace(record.Report.Section("现状")); state != "" {
		b.WriteString("现状：\n" + clip(state, 800) + "\n\n")
	}
	if done := strings.TrimSpace(record.LastOutcome().Done); done != "" {
		b.WriteString("改动：\n" + clip(done, 2000) + "\n\n")
	}
	if verified := strings.TrimSpace(record.LastOutcome().Verified); verified != "" {
		b.WriteString("验证：\n" + clip(verified, 1200) + "\n\n")
	}
	if len(record.Plan.Acceptance) > 0 {
		b.WriteString("验收标准：\n")
		for _, criterion := range record.Plan.Acceptance {
			fmt.Fprintf(&b, "- %s\n", criterion)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func shortHash(commit string) string {
	if len(commit) > 10 {
		return commit[:10]
	}
	return commit
}

// clip 把一段文字限制在大约 max 字节以内（按行截断），免得提示词和备注被
// 长输出淹没。
func clip(text string, max int) string {
	if len(text) <= max {
		return text
	}
	cut := text[:max]
	if index := strings.LastIndex(cut, "\n"); index > max/2 {
		cut = cut[:index]
	}
	return strings.TrimRight(cut, "\n") + "\n…（已截断，完整内容见处理流程的记录）"
}
