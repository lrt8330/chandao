package agentflow

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"strings"
)

// 归档只提炼已确认方案里的验收条目，命令输出和模型日志仅作证据。
func archiveDrafts(record Record) []KnowledgeEntry {
	sources := []string{record.Key()}
	if record.FinalVerify.File != "" && record.FinalVerify.Output != "" {
		sources = append(sources, record.Key()+"/"+record.FinalVerify.File)
	}
	var drafts []KnowledgeEntry
	seen := make(map[string]bool)
	for _, entry := range ExtractKnowledgeCandidates(record.Project, record.Title, strings.Join(record.Plan.Acceptance, "\n"), sources) {
		if seen[entry.Content] || strings.HasPrefix(entry.Content, "#") || !hasBusinessTag(entry.Tags) || deliveryCriterion(entry.Content) {
			continue
		}
		seen[entry.Content] = true
		hash := sha256.Sum256([]byte(record.Project + "\x00" + record.Key() + "\x00" + entry.Content))
		entry.ID = fmt.Sprintf("archive-%x", hash[:16])
		entry.VersionScope = record.TargetVersion
		drafts = append(drafts, entry)
	}
	return drafts
}

var numberedRule = regexp.MustCompile(`^\d+[.、)）]\s*`)

// 未收录业务域的规则也可提炼，审核人在批准前补全分类。
var ruleSubject = regexp.MustCompile(`^([\p{Han}A-Za-z0-9_]{2,16}?)(必须|不得|只能|禁止|应当|成功后|失败后)`)

func hasBusinessTag(tags []string) bool {
	for _, tag := range tags {
		if tag != "流程提炼" && tag != "integration_contract" && tag != "state_machine" && tag != "business_rule" {
			return true
		}
	}
	return false
}

func deliveryCriterion(line string) bool {
	for _, term := range []string{"构建通过", "编译通过", "测试通过", "构建成功", "测试必须", "构建必须", "编译必须", "运行测试", "添加用例", "执行命令", "提示词"} {
		if strings.Contains(line, term) {
			return true
		}
	}
	return false
}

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
		line = numberedRule.ReplaceAllString(line, "")
		if len([]rune(line)) < 4 || !looksLikeRule(line) {
			continue
		}
		key := normalizeKnowledgeKey(title + "-" + line)
		tags := []string{"流程提炼", kind}
		if subject := ruleSubject.FindStringSubmatch(line); len(subject) > 0 {
			tags = append(tags, subject[1])
		}
		for _, group := range knowledgeDomains {
			for _, term := range group.words {
				if strings.Contains(strings.ToLower(line), strings.ToLower(term)) {
					tags = append(tags, term)
				}
			}
		}
		out = append(out, KnowledgeEntry{Title: strings.TrimSpace(title + " · " + clipKnowledgeTitle(line)), Content: line, Project: project, Kind: kind, CanonicalKey: key, Domain: inferKnowledgeDomain(title + " " + line), Scenario: title, Invariants: line, Lifecycle: KnowledgeLifecycleUnknown, SourceKeys: sources, Tags: tags, Evidence: 1, Confidence: 55, Authority: 2, Priority: 2})
	}
	return out
}

func looksLikeRule(line string) bool {
	for _, marker := range []string{"必须", "不得", "只能", "禁止", "应当", "需要", "状态", "失败", "成功后", "先", "再", "单位", "按", "取", "显示为"} {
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

var knowledgeDomains = []struct {
	domain string
	words  []string
}{
	{"支付与财务", []string{"支付", "退款", "分账", "发票"}},
	{"计费与优惠", []string{"计费", "优惠券", "月租", "停车时长"}},
	{"进出场与订单", []string{"进场", "出场", "订单", "跟车"}},
	{"消息与异步", []string{"NSQ", "消息", "回调"}},
	{"数据与一致性", []string{"缓存", "分库", "分表", "Redis"}},
}

func inferKnowledgeDomain(value string) string {
	for _, item := range knowledgeDomains {
		for _, word := range item.words {
			if strings.Contains(value, word) {
				return item.domain
			}
		}
	}
	return "待分类"
}
