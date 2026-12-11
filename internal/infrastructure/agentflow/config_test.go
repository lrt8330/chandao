package agentflow

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"chandao/zentaotray/internal/domain"
)

func writeConfig(t *testing.T, dir, body string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, ConfigFileName)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadConfig(t *testing.T) {
	dir := t.TempDir()
	if _, err := LoadConfig(dir); err == nil || !strings.Contains(err.Error(), ConfigFileName) {
		t.Errorf("没有配置文件时应当说明在哪找：%v", err)
	}
	writeConfig(t, dir, "{ 不是 JSON")
	if _, err := LoadConfig(dir); err == nil || !strings.Contains(err.Error(), "JSON") {
		t.Errorf("不是 JSON 时应当报出来：%v", err)
	}
	writeConfig(t, dir, `{"repo":"D:\\code","verify":"   "}`)
	if _, err := LoadConfig(dir); !errors.Is(err, ErrNoVerify) {
		t.Errorf("没填验证命令应当报 ErrNoVerify：%v", err)
	}
	writeConfig(t, dir, `{"repo":"  ","verify":"go test"}`)
	if _, err := LoadConfig(dir); !errors.Is(err, ErrNoRepo) {
		t.Errorf("没填代码目录应当报 ErrNoRepo：%v", err)
	}
	writeConfig(t, dir, `{"repo":" D:\\code\\demo ","verify":" go test ./... ","protectedPaths":[" docs/ ","\\src\\gen","/",""],"verifyTimeoutMinutes":5,"model":" m1 "}`)
	config, err := LoadConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	if config.Repo != `D:\code\demo` || config.Verify != "go test ./..." || config.Model != "m1" {
		t.Errorf("首尾空白没去掉：%+v", config)
	}
	if strings.Join(config.ProtectedPaths, "|") != "docs|src/gen" {
		t.Errorf("保护的路径应当归一成斜杠、去掉首尾斜杠和空项：%v", config.ProtectedPaths)
	}
	if config.VerifyTimeout() != 5*time.Minute {
		t.Errorf("用时上限应当按配置：%s", config.VerifyTimeout())
	}
	// 注入一段配置正文，验证 JSON 标签名。
	data, _ := json.Marshal(config)
	for _, tag := range []string{`"repo"`, `"verify"`, `"verifyTimeoutMinutes"`, `"protectedPaths"`, `"model"`, `"reviewModel"`} {
		if !strings.Contains(string(data), tag) {
			t.Errorf("配置的 JSON 里缺 %s", tag)
		}
	}
}

func TestVerifyTimeoutBounds(t *testing.T) {
	if got := (Config{}).VerifyTimeout(); got != DefaultVerifyTimeout {
		t.Errorf("不填时用默认值，实际 %s", got)
	}
	if got := (Config{VerifyTimeoutMinutes: -5}).VerifyTimeout(); got != DefaultVerifyTimeout {
		t.Errorf("负数用默认值，实际 %s", got)
	}
	if got := (Config{VerifyTimeoutMinutes: 9999}).VerifyTimeout(); got != MaxVerifyTimeout {
		t.Errorf("超出范围用上限，实际 %s", got)
	}
	if got := (Config{}).AutoRepairLimitValue(); got != DefaultAutoRepairLimit {
		t.Errorf("自动修复不填时用默认值，实际 %d", got)
	}
	if got := (Config{AutoRepairLimit: 999}).AutoRepairLimitValue(); got != MaxAutoRepairLimit {
		t.Errorf("自动修复上限应被截断，实际 %d", got)
	}
}

func TestPlanNormalizeAndValidate(t *testing.T) {
	plan := Plan{Text: "  改一下  ", Acceptance: []string{" 一 ", "", " 二 "}, Constraints: " 别动测试 ",
		ProtectedPaths: []string{" Docs/ ", "\\src\\gen"}, Answers: []QA{{Question: " 兼容吗 ", Answer: " 兼容 "}, {Question: "   ", Answer: "没有问题"}}}.Normalized()
	if plan.Text != "改一下" || strings.Join(plan.Acceptance, "|") != "一|二" || plan.Constraints != "别动测试" || len(plan.Answers) != 1 || plan.Answers[0].Question != "兼容吗" {
		t.Errorf("归一化不对：%+v", plan)
	}
	if strings.Join(plan.ProtectedPaths, "|") != "Docs|src/gen" {
		t.Errorf("方案里追加的路径也要归一：%v", plan.ProtectedPaths)
	}
	if err := plan.Validate(); err != nil {
		t.Errorf("合格的方案不应当报错：%v", err)
	}
	if err := (Plan{Acceptance: []string{"一"}}).Validate(); err == nil || !strings.Contains(err.Error(), "正文") {
		t.Errorf("没有正文应当报错：%v", err)
	}
	if err := (Plan{Text: "改"}).Validate(); err == nil || !strings.Contains(err.Error(), "验收标准") {
		t.Errorf("没有验收标准应当报错：%v", err)
	}
}

func TestRecordHelpers(t *testing.T) {
	record := Record{Stage: StageResultReview, FailedAt: FailedAtExecute, Retries: 1, Redos: 1, Steps: []Step{
		{Name: "investigate"}, {Name: "execute", Outcome: Outcome{Done: "第一次"}},
		{Name: "execute-retry", Outcome: Outcome{Done: "第二次", Decisions: "- 要不要加索引"}},
	}}
	if record.LastOutcome().Done != "第二次" || !record.LastOutcome().HasDecisions() {
		t.Errorf("应当取最近一次执行的结论：%+v", record.LastOutcome())
	}
	if last, ok := record.LastStep(); !ok || last.Name != "execute-retry" {
		t.Errorf("最近一步不对：%+v", last)
	}
	if _, ok := (Record{}).LastStep(); ok {
		t.Error("一步都没走时应当没有最近一步")
	}
	if !(Record{Stage: StageExecuting}).Active() || (Record{Stage: StagePlanReview}).Active() || (Record{Stage: StageResultReview}).Active() || (Record{Stage: StageArchived}).Active() {
		t.Error("Active 只对既没结束也不在等人的流程成立")
	}
	for stage, expect := range map[Stage][3]bool{
		StageInvestigating:  {false, false, true},
		StagePlanReview:     {true, false, false},
		StageBaseline:       {false, false, true},
		StageBaselineFailed: {true, false, false},
		StageExecuting:      {false, false, true},
		StageVerifying:      {false, false, true},
		StageExecFailed:     {true, false, false},
		StageResultReview:   {true, false, false},
		StageWriteback:      {true, false, false},
		StageArchived:       {false, true, false},
		StageRejected:       {false, true, false},
		StageAbandoned:      {false, true, false},
	} {
		if stage.Waiting() != expect[0] || stage.Finished() != expect[1] || stage.Busy() != expect[2] {
			t.Errorf("%s 的等待/结束/进行中判断不对", stage)
		}
	}
	// 时间、步骤、方案这些字段入库后名字是稳定的，旧记录读得回来。
	data, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	for _, tag := range []string{`"stage"`, `"attempts"`, `"retries"`, `"redos"`, `"plan"`, `"steps"`, `"failedAt"`} {
		if !strings.Contains(string(data), tag) {
			t.Errorf("记录的 JSON 里缺 %s", tag)
		}
	}
	if strings.Contains(string(data), `"dir"`) {
		t.Error("记录目录不入库")
	}
}

func TestTailKeepsWholeCharacters(t *testing.T) {
	text := strings.Repeat("中", 300)
	got, truncated := tail(text, 100)
	if !truncated || len(got) < 100 || len(got) > 130 {
		t.Errorf("截断后长度不对：%d", len(got))
	}
	for _, r := range got {
		if r == 0xFFFD {
			t.Fatal("截断把字切坏了")
		}
	}
	if got, truncated := tail("短", 100); truncated || got != "短" {
		t.Error("不超长时原样返回")
	}
	if got, _ := tail("a\nb\nc", 3); got != "…（前面已截断）\nc" {
		t.Errorf("应当从整行开始保留：%q", got)
	}
}

func TestDefaultWritebackComment(t *testing.T) {
	record := Record{
		Report: Report{Sections: map[string]string{"现状": "根因：加减号写反了。"}},
		Plan:   Plan{Acceptance: []string{"go test ./... 通过"}},
		Steps:  []Step{{Name: "execute", Outcome: Outcome{Done: "- 改了 calc.go", Verified: "- go test 通过"}}},
	}
	comment := DefaultWritebackComment(record)
	for _, want := range []string{"已人工确认", "根因：加减号写反了。", "改动：", "- 改了 calc.go", "验证：", "- go test 通过", "- go test ./... 通过"} {
		if !strings.Contains(comment, want) {
			t.Errorf("写回备注里没有 %q：\n%s", want, comment)
		}
	}
	// 没梳理出东西时也不报错。
	if comment := DefaultWritebackComment(Record{}); !strings.Contains(comment, "已人工确认") {
		t.Errorf("空记录也该有标题：%q", comment)
	}
}

func TestPromptsCarryFacts(t *testing.T) {
	facts := ItemFacts{
		Item:        domain.Item{ID: "7", Type: domain.ItemTask, Title: "导出报表", URL: "http://z/task-view-7.html"},
		Detail:      domain.ItemDetail{Main: "正文", Side: "指派给我", History: []string{"昨天 创建"}},
		Attachments: []Attachment{{Name: "截图.png", Path: `D:\flow\attachments\截图.png`}},
		Repo:        `D:\code\demo`, Branch: "main", Commit: "abc1234567890", Log: []string{"abc1234 2026-12-05 初始化"},
		Dirty: []string{" M a.go"}, TopLevel: []string{"src/", "go.mod"},
		ProjectNotes: "先写测试再改代码。", Verify: "go test ./...", Protected: []string{"internal/gen"},
		ProjectDocs: []ProjectDoc{{Title: "结算", When: "涉及结算、对账时读", Path: `D:\projects\演示项目\业务\结算.md`}, {Title: "没有写适用范围", Path: `D:\projects\演示项目\业务\导入.md`}},
	}
	investigate := InvestigatePrompt(facts, "影响面再看细一点", "")
	for _, want := range []string{"禅道任务 #7", "导出报表", "正文", "指派给我", "昨天 创建", "截图.png", "task-view-7.html", "D:\\code\\demo", "分支：main", "abc1234", " M a.go", "src/、go.mod", "go test ./...", "internal/gen", "先写测试再改代码。", "先写清要做什么、不做什么", "影响面再看细一点", "只读",
		// 业务文档只列索引：绝对路径和适用范围，让 CLI 按需去读。
		"### 业务文档（按需阅读）", "梳理前先读和这条事项相关的业务文档", "读不到就如实写进「假设」", "- 结算：D:\\projects\\演示项目\\业务\\结算.md（涉及结算、对账时读）", "- 没有写适用范围：D:\\projects\\演示项目\\业务\\导入.md"} {
		if !strings.Contains(investigate, want) {
			t.Errorf("梳理提示词里没有 %q", want)
		}
	}
	for _, title := range ReportSections {
		if !strings.Contains(investigate, "## "+title+"\n") {
			t.Errorf("梳理提示词里没有要求输出「%s」", title)
		}
	}
	bugPrompt := InvestigatePrompt(ItemFacts{Item: domain.Item{ID: "1", Type: domain.ItemBug}}, "", "")
	if !strings.Contains(bugPrompt, "如实写「推测」") || strings.Contains(bugPrompt, "先写清要做什么") {
		t.Error("Bug 与任务的梳理要求应当不同")
	}
	// CLI 给了自己的只读说明时用它：WorkBuddy Code CLI 只读时只能读和搜索，
	// 再说「git log 这些只读命令都可以用」就与事实不符。
	noted := InvestigatePrompt(ItemFacts{Item: domain.Item{ID: "1", Type: domain.ItemBug}}, "", "这次只能读文件和搜索。")
	if !strings.Contains(noted, "这次只能读文件和搜索。") || strings.Contains(noted, "git log") {
		t.Error("给了只读说明时应当用它，不再用通用说法")
	}
	if blank := InvestigatePrompt(ItemFacts{Item: domain.Item{ID: "1", Type: domain.ItemBug}}, "", "  "); !strings.Contains(blank, "git log") {
		t.Error("只读说明只有空白时应当用通用说法")
	}
	// 没有业务文档时不列索引；没有项目约定时明说，不留空白小节。
	if plain := InvestigatePrompt(ItemFacts{Item: domain.Item{ID: "1", Type: domain.ItemBug}}, "", ""); strings.Contains(plain, "业务文档（按需阅读）") {
		t.Error("没有业务文档时不该有业务文档的索引")
	} else if !strings.Contains(plain, "## 项目约定\n\n（没有提供）\n\n## 梳理要求") {
		t.Error("没有项目约定时应当写明「没有提供」")
	}

	plan := Plan{Text: "加一个导出接口。", Acceptance: []string{"导出 100 行不超过 3 秒"}, Constraints: "不要引入新依赖", Answers: []QA{{Question: "格式用 CSV 吗？", Answer: "用 CSV"}}}
	execute := ExecutePrompt(facts, plan, "")
	// 执行也带项目约定和业务文档的索引：写代码的那一次才用得上里面的规则。
	for _, want := range []string{"禅道任务 #7", "加一个导出接口。", "- 导出 100 行不超过 3 秒", "不要引入新依赖", "格式用 CSV 吗？", "用 CSV", "不要提交、不要推送、不要切换分支", "不要动这些原有的未提交改动", " M a.go", "不要改这些路径：internal/gen", "不要为了通过验证而删改测试", "## 已完成", "## 验证结果", "## 偏离方案", "## 需要你决定",
		"## 项目约定", "先写测试再改代码。", "### 业务文档（按需阅读）", "需要业务细节时先读相关的业务文档", "读不到就在「需要你决定」里写明", "D:\\projects\\演示项目\\业务\\结算.md"} {
		if !strings.Contains(execute, want) {
			t.Errorf("执行提示词里没有 %q", want)
		}
	}
	if plain := ExecutePrompt(ItemFacts{Item: domain.Item{ID: "1", Type: domain.ItemBug}}, plan, ""); strings.Contains(plain, "业务文档（按需阅读）") {
		t.Error("执行提示词里没有业务文档时不该有索引")
	}
	if strings.Contains(execute, "上一轮意见") {
		t.Error("没有意见时不该带「上一轮意见」")
	}
	if got := StartLabel(domain.ItemBug); got != "生成修复方案" {
		t.Errorf("Bug 的入口按钮文案不对：%s", got)
	}
	if got := StartLabel(domain.ItemStory); got != "生成实现方案" {
		t.Errorf("需求的入口按钮文案不对：%s", got)
	}
}
