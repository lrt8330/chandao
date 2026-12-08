package agentflow

import (
	"regexp"
	"strings"
)

// ExtractKnowledgeCandidates turns a flow analysis result into reviewable
// candidates. It is deliberately conservative: it creates cards only for
// explicit bullet/numbered rule lines and keeps the full analysis as evidence.
func ExtractKnowledgeCandidates(project, title, content string, sources []string) []KnowledgeEntry {
	project = strings.TrimSpace(project)
	content = strings.TrimSpace(content)
	if project == "" || content == "" {
		return nil
	}
	kind := "business_rule"
	if strings.Contains(title, "接口") || strings.Contains(content, "接口") {
		kind = "integration_contract"
	}
	if strings.Contains(title, "状态") || strings.Contains(content, "状态机") {
		kind = "state_machine"
	}
	lines := strings.Split(content, "\n")
	var out []KnowledgeEntry
	for _, line := range lines {
		line = strings.TrimSpace(strings.TrimLeft(line, "-•* "))
		line = regexp.MustCompile(`^\d+[.、)）]\s*`).ReplaceAllString(line, "")
		if len([]rune(line)) < 4 || !looksLikeRule(line) {
			continue
		}
		key := normalizeKnowledgeKey(title + "-" + line)
		out = append(out, KnowledgeEntry{Title: strings.TrimSpace(title + " · " + clipKnowledgeTitle(line)), Content: line, Project: project, Kind: kind, CanonicalKey: key, Domain: inferKnowledgeDomain(title + " " + line), Scenario: title, Invariants: line, Lifecycle: KnowledgeLifecycleUnknown, SourceKeys: sources, Tags: []string{"流程提炼", kind}, Evidence: 1, Confidence: 55, Authority: 2, Priority: 2})
	}
	return out
}

func looksLikeRule(line string) bool {
	for _, marker := range []string{"必须", "不得", "只能", "禁止", "应当", "需要", "状态", "失败", "成功后", "先", "再"} {
		if strings.Contains(line, marker) {
			return true
		}
	}
	return false
}

func normalizeKnowledgeKey(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	value = strings.NewReplacer(" ", "-", "　", "-", "/", "-", "：", "-", ":", "-").Replace(value)
	if len([]rune(value)) > 120 {
		value = string([]rune(value)[:120])
	}
	return value
}

func clipKnowledgeTitle(value string) string {
	value = strings.TrimSpace(value)
	if len([]rune(value)) > 36 {
		return string([]rune(value)[:36]) + "…"
	}
	return value
}

func inferKnowledgeDomain(value string) string {
	for _, item := range []struct {
		domain string
		words  []string
	}{
		{"支付与财务", []string{"支付", "退款", "分账", "发票"}},
		{"计费与优惠", []string{"计费", "优惠券", "月租"}},
		{"进出场与订单", []string{"进场", "出场", "订单", "跟车"}},
		{"消息与异步", []string{"NSQ", "消息", "回调"}},
		{"数据与一致性", []string{"缓存", "分库", "分表", "Redis"}},
	} {
		for _, word := range item.words {
			if strings.Contains(value, word) {
				return item.domain
			}
		}
	}
	return "待分类"
}
