package agentflow

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

const sampleReport = "我先看一下代码。\n\n## 问题\n\n期望 3，得到 -1。\n\n## 现状\n\n根因（确定）：写反了。\n\n```go\n// src/calc.go:4\nreturn a - b\n```\n\n### 把握程度\n\n确定。\n\n## 影响面\n\n- 调用方\n\n## 验证思路\n\n跑测试。\n\n## 方案\n\n### 方案一（推荐）\n\n改符号。\n\n## 验收标准\n\n- 测试通过\n- 结果为 3\n\n## 假设\n\n- 无\n\n## 需要你确认\n\n- 要不要兼容旧接口？\n\n## 范围外\n\n- 减法\n"

func TestParseReport(t *testing.T) {
	report := ParseReport(sampleReport)
	if missing := report.Missing(); len(missing) != 0 {
		t.Errorf("九个小节都齐，却报缺：%v", missing)
	}
	// 开场白不进任何小节。
	for title, body := range report.Sections {
		if strings.Contains(body, "我先看一下代码") {
			t.Errorf("开场白混进了「%s」", title)
		}
	}
	// 小节里的子标题留在正文里，不当成新的小节。
	if state := report.Section("现状"); !strings.Contains(state, "### 把握程度") || !strings.Contains(state, "src/calc.go:4") {
		t.Errorf("现状小节解析不对：%q", state)
	}
	if plan := report.Section("方案"); !strings.Contains(plan, "### 方案一（推荐）") {
		t.Errorf("方案里的子标题应当留在正文：%q", plan)
	}
	if got := report.List("验收标准"); strings.Join(got, "|") != "测试通过|结果为 3" {
		t.Errorf("验收标准列表不对：%v", got)
	}
	if got := report.List("需要你确认"); len(got) != 1 || !strings.Contains(got[0], "兼容旧接口") {
		t.Errorf("需要你确认列表不对：%v", got)
	}
}

func TestParseReportToleratesVariants(t *testing.T) {
	variant := "## 一、问题：\n有个问题。\n\n## 二、现状\n现状。\n\n## 三、影响面\n略。\n\n## 四、验证思路：\n略。\n\n## 五、推荐方案\n略。\n\n## 六、验收标准\n- 一条\n\n## 七、假设\n- 无\n\n## 八、需要你确认\n- 无\n\n## 九、范围外\n- 无\n\n"
	report := ParseReport(variant)
	if missing := report.Missing(); len(missing) != 0 {
		t.Errorf("带编号、冒号的标题也应当认出来，缺：%v", missing)
	}
	// 对不上任何小节的标题留在当前小节里，内容不丢。
	report = ParseReport("## 问题\n正文\n\n## 附：参考资料\n- 链接\n")
	if body := report.Section("问题"); !strings.Contains(body, "参考资料") {
		t.Errorf("不认识的标题所在内容应当留在当前小节：%q", body)
	}
	if report = ParseReport(""); len(report.Missing()) != len(ReportSections) {
		t.Error("空输出应当九个都缺")
	}
}

func TestParseOutcome(t *testing.T) {
	outcome := ParseOutcome("做完了。\n## 已完成\n- 改了 a.go\n\n## 验证结果\n- go test 通过\n\n## 偏离方案\n- 无\n\n## 需要你决定\n- 无\n")
	if !strings.Contains(outcome.Done, "改了 a.go") {
		t.Errorf("已完成解析不对：%q", outcome.Done)
	}
	if !strings.Contains(outcome.Verified, "go test 通过") || len(outcome.Missing) != 0 {
		t.Errorf("验证结果解析不对：%q，缺 %v", outcome.Verified, outcome.Missing)
	}
	if outcome.HasDecisions() || outcome.HasDeviations() {
		t.Error("「无」不算有事")
	}
	outcome = ParseOutcome("## 已完成\n- 改了 a.go\n\n## 验证结果\n- 测试没跑\n\n## 偏离方案\n- 顺手改了配置\n\n## 需要你决定\n- 要不要加索引？\n")
	if !outcome.HasDecisions() || !outcome.HasDeviations() {
		t.Errorf("真有事时应当标出来：%+v", outcome)
	}
	if outcome = ParseOutcome("我改好了。"); len(outcome.Missing) != 4 {
		t.Errorf("没有小节时四个都缺，实际 %v", outcome.Missing)
	}
}

func TestHasContent(t *testing.T) {
	for _, empty := range []string{"", "  \n", "- 无", "无。", "- 没有", "N/A", "none"} {
		if HasContent(empty) {
			t.Errorf("%q 应当算没有内容", empty)
		}
	}
	for _, filled := range []string{"- 要不要兼容旧接口？", "无。但有一个前提：先升级依赖"} {
		if !HasContent(filled) {
			t.Errorf("%q 应当算有内容", filled)
		}
	}
}

func TestCheckEvidence(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "src/calc.go", "a\nb\nc\nd\n")
	text := strings.Join([]string{
		"- src/calc.go:3 对得上",
		"- src/calc.go:99 超出行数",
		"- src/calc.go:3 重复的不重复记",
		"- src/nope.go:1 文件不存在",
		"- 文档在 http://localhost:8080/docs/readme.md:80 ，不是证据",
		"- 时间 12:30 和端口 :8080 都不算",
	}, "\n")
	evidence := CheckEvidence(context.Background(), text, dir)
	refs := make([]string, 0, len(evidence))
	for _, item := range evidence {
		refs = append(refs, item.Ref)
	}
	if strings.Join(refs, "|") != "src/calc.go:3|src/calc.go:99|src/nope.go:1|http://localhost:8080/docs/readme.md:80" {
		t.Fatalf("证据清单不对：%v", refs)
	}
	if !evidence[0].OK || evidence[1].OK || evidence[2].OK || !evidence[3].OK {
		t.Errorf("核对结果不对：%+v", evidence)
	}
	if !strings.Contains(evidence[1].Note, "只有 4 行") || evidence[2].Note != "文件不存在" || evidence[3].Note == "" {
		t.Errorf("指不到的原因没写清：%+v", evidence)
	}

	// CLI 在仓库子目录里工作时，会写成相对那个子目录的路径，也按仓库根再试一次。
	writeFile(t, dir, "src/inner.go", "1\n2\n3\n4\n5\n")
	gitAt(t, dir, "init", "-q")
	gitAt(t, dir, "add", "-A")
	gitAt(t, dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-qm", "base")
	evidence = CheckEvidence(context.Background(), "inner.go:5", filepath.Join(dir, "src"))
	if len(evidence) != 1 || !evidence[0].OK {
		t.Errorf("按仓库根解析的证据应当对得上：%+v", evidence)
	}
}
