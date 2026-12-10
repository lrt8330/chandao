package agentflow

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"chandao/zentaotray/internal/infrastructure/gitrepo"
)

// ReportSections 是梳理报告必须有的小节，也是提示词里要求 CLI 原样输出的标题。
var ReportSections = []string{"问题", "现状", "影响面", "验证思路", "方案", "验收标准", "假设", "需要你确认", "范围外"}

// 执行结束时让 CLI 按原样输出的小节标题。
const (
	OutcomeDone      = "已完成"
	OutcomeVerified  = "验证结果"
	OutcomeDeviation = "偏离方案"
	OutcomeDecision  = "需要你决定"
)

var outcomeSections = []string{OutcomeDone, OutcomeVerified, OutcomeDeviation, OutcomeDecision}

// Report 是解析后的梳理报告：小节标题 → 正文。
type Report struct {
	Sections map[string]string `json:"sections"`
	// Raw 是 CLI 的原文，只在内存里留着给调用方用；全文在 steps/ 下，不入库。
	Raw string `json:"-"`
}

// Section 返回某个小节的正文；没有时为空。
func (r Report) Section(title string) string {
	return r.Sections[title]
}

// Missing 列出报告里缺的小节。
func (r Report) Missing() []string {
	var missing []string
	for _, title := range ReportSections {
		if strings.TrimSpace(r.Sections[title]) == "" {
			missing = append(missing, title)
		}
	}
	return missing
}

// List 取某个小节里的条目：每行一条，去掉行首的列表符号；没有列表符号时整节
// 按行算。
func (r Report) List(title string) []string {
	return bulletList(r.Section(title))
}

func bulletList(text string) []string {
	var items []string
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "-*•·")); line != "" {
			items = append(items, line)
		}
	}
	return items
}

var (
	headingLine   = regexp.MustCompile(`^#{1,6}\s*(.+?)\s*#*\s*$`)
	leadingNumber = regexp.MustCompile(`^(?:[一二三四五六七八九十]+[、.．]|[0-9]+[.、．)）]|[（(][0-9一二三四五六七八九十]+[)）])\s*`)
	closingPunct  = regexp.MustCompile(`[:：]\s*$`)
	fence         = "```"
)

// canonicalSection 把一行标题对到 ReportSections 里的小节；对不上返回空串。
// 标题里可以带编号、冒号和额外的字（「一、现状：」「## 推荐方案」），按包含
// 关系认。
func canonicalSection(heading string) string {
	heading = leadingNumber.ReplaceAllString(strings.TrimSpace(heading), "")
	heading = strings.TrimSpace(closingPunct.ReplaceAllString(heading, ""))
	for _, title := range ReportSections {
		if strings.Contains(heading, title) {
			return title
		}
	}
	return ""
}

// ParseReport 从 CLI 的输出里取出九个小节。第一个认得出的标题之前的内容
// （开场白、思考过程）忽略；小节内部再出现的子标题（「### 方案一」）留在正文
// 里；对不上任何小节的标题也留在当前小节的正文里，免得内容丢掉。代码围栏里
// 的 # 行是注释，不当标题。
func ParseReport(output string) Report {
	report := Report{Sections: map[string]string{}, Raw: output}
	current := ""
	var body strings.Builder
	flush := func() {
		if current != "" {
			report.Sections[current] = strings.TrimSpace(body.String())
			body.Reset()
		}
	}
	inFence := false
	scanner := bufio.NewScanner(strings.NewReader(output))
	scanner.Buffer(make([]byte, 0, 64<<10), 8<<20)
	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, fence) {
			inFence = !inFence
		}
		heading := headingLine.FindStringSubmatch(trimmed)
		if !inFence && heading != nil {
			if section := canonicalSection(heading[1]); section != "" && section != current {
				flush()
				current = section
				// 小节标题行本身不进正文。
				continue
			}
		}
		if current != "" {
			body.WriteString(line)
			body.WriteByte('\n')
		}
	}
	flush()
	return report
}

// Check 是工具对梳理报告做的一条机械校验。
type Check struct {
	// Kind 是 missing（缺小节）、evidence（证据无效）、assumption（把握程度
	// 全是推测）、question（有要人回答的问题）、readonly（只读被违反）之一。
	Kind string `json:"kind"`
	// Text 是给界面看的一句话。
	Text string `json:"text"`
}

// Evidence 是报告里的一处「文件:行」，以及它指不指得到。
type Evidence struct {
	// Ref 是原文里的写法，如 src/a.go:12。
	Ref string `json:"ref"`
	OK  bool   `json:"ok"`
	// Note 是指不到的原因。
	Note string `json:"note,omitempty"`
}

var (
	// evidencePattern 匹配「路径.扩展名:行号」：路径里不能有空格和标点，扩展名
	// 1–6 个字母数字，避免把网址里的「:80」和时间当成证据。
	evidencePattern = regexp.MustCompile("([^\\s\"'`()（）\\[\\]{}<>，,；;：]+\\.[A-Za-z0-9]{1,6}):(\\d{1,6})")
)

// OutsideFile 是代码目录之外、报告里可以引用「文件:行」的文件：项目目录里的
// 业务文档、下载到记录目录的附件。Name 是报告里可能写的文件名。
type OutsideFile struct {
	Name string
	Path string
}

// CheckEvidence 核对正文里每一处「文件:行」：文件要在，行号不能超出文件的行数。
// 路径按仓库根解析；CLI 在仓库子目录里工作时写成的相对路径也试一次；仓库里
// 没有、文件名对得上 outside 里的某一份时按它算（提示词让 CLI 去读业务文档和
// 附件，读了的结论会写成「计算约定.md:7」这样的引用）。
func CheckEvidence(ctx context.Context, text, repoDir string, outside ...OutsideFile) []Evidence {
	seen := map[string]bool{}
	var result []Evidence
	for _, match := range evidencePattern.FindAllStringSubmatch(text, -1) {
		ref := match[1] + ":" + match[2]
		if seen[ref] {
			continue
		}
		seen[ref] = true
		result = append(result, checkOneEvidence(ctx, ref, match[1], match[2], repoDir, outside))
	}
	return result
}

func checkOneEvidence(ctx context.Context, ref, path, line, repoDir string, outside []OutsideFile) Evidence {
	evidence := Evidence{Ref: ref}
	if strings.Contains(path, "://") {
		evidence.Note, evidence.OK = "是网址，不是文件", true
		return evidence
	}
	full := filepath.FromSlash(path)
	if !filepath.IsAbs(full) {
		full = ""
		candidates := []string{filepath.Join(repoDir, filepath.FromSlash(path))}
		if top, err := gitrepo.Open(repoDir); err == nil {
			if root, err := top.TopLevel(ctx); err == nil {
				candidates = append(candidates, filepath.Join(root, filepath.FromSlash(path)))
			}
		}
		for _, candidate := range candidates {
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				full = candidate
				break
			}
		}
		if full == "" {
			full = outsidePath(path, outside)
		}
	}
	info, err := os.Stat(full)
	if full == "" || err != nil || info.IsDir() {
		evidence.Note = "文件不存在"
		return evidence
	}
	want, _ := strconv.Atoi(line)
	if count, err := countLines(full); err == nil && want > count {
		evidence.Note = fmt.Sprintf("文件只有 %d 行", count)
		return evidence
	}
	evidence.OK = true
	return evidence
}

// outsidePath 按文件名在代码目录之外的文件里找：报告里引用业务文档和附件时
// 通常只写文件名，或者写成相对项目目录的路径。中文行文里又常和前面的字连在
// 一起（「与计算约定.md:7 一致」），所以文件名前面只隔着汉字的也算。
func outsidePath(path string, outside []OutsideFile) string {
	base := filepath.Base(filepath.FromSlash(path))
	for _, file := range outside {
		name := filepath.Base(file.Name)
		if strings.EqualFold(base, name) {
			return file.Path
		}
		if prefix, ok := strings.CutSuffix(base, name); ok && onlyHan(prefix) {
			return file.Path
		}
	}
	return ""
}

// onlyHan 报告 text 是不是只有汉字：没有字母、数字、标点，也没有路径分隔符。
func onlyHan(text string) bool {
	for _, r := range text {
		if r < 0x4E00 || r > 0x9FFF {
			return false
		}
	}
	return text != ""
}

func countLines(path string) (int, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	count := 0
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for scanner.Scan() {
		count++
	}
	return count, scanner.Err()
}

// Outcome 是执行步骤结尾的结构化结论。
type Outcome struct {
	// Done、Verified、Deviations、Decisions 是四个小节的正文。
	Done       string `json:"done,omitempty"`
	Verified   string `json:"verified,omitempty"`
	Deviations string `json:"deviations,omitempty"`
	Decisions  string `json:"decisions,omitempty"`
	// Missing 列出没输出的小节。
	Missing []string `json:"missing,omitempty"`
}

// ParseOutcome 从执行输出里取出结尾的四个小节。
func ParseOutcome(output string) Outcome {
	sections := map[string]string{}
	current := ""
	var body strings.Builder
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(strings.TrimRight(line, "\r"))
		if heading := headingLine.FindStringSubmatch(trimmed); heading != nil {
			name := strings.TrimSpace(closingPunct.ReplaceAllString(leadingNumber.ReplaceAllString(heading[1], ""), ""))
			matched := ""
			for _, known := range outcomeSections {
				if strings.Contains(name, known) {
					matched = known
					break
				}
			}
			if matched != "" {
				if current != "" {
					sections[current] = strings.TrimSpace(body.String())
				}
				current, body = matched, strings.Builder{}
				continue
			}
		}
		if current != "" {
			body.WriteString(trimmed)
			body.WriteByte('\n')
		}
	}
	if current != "" {
		sections[current] = strings.TrimSpace(body.String())
	}
	outcome := Outcome{
		Done: sections[OutcomeDone], Verified: sections[OutcomeVerified],
		Deviations: sections[OutcomeDeviation], Decisions: sections[OutcomeDecision],
	}
	for _, known := range outcomeSections {
		if sections[known] == "" {
			outcome.Missing = append(outcome.Missing, known)
		}
	}
	return outcome
}

// ValidationError 校验执行输出协议。四个小节都必须出现；空的小节要由 CLI
// 明确写「无」，而不是省略。偏离方案和需要人决定的内容必须先处理，不能直接接受。
func (o Outcome) ValidationError() error {
	if len(o.Missing) > 0 {
		return fmt.Errorf("缺少执行结果小节：%s", strings.Join(o.Missing, "、"))
	}
	if strings.TrimSpace(o.Done) == "" || !HasContent(o.Done) {
		return errors.New("「已完成」没有说明实际改动")
	}
	if strings.TrimSpace(o.Verified) == "" || !HasContent(o.Verified) {
		return errors.New("「验证结果」没有说明验证情况")
	}
	if o.HasDeviations() {
		return errors.New("「偏离方案」仍有未处理内容")
	}
	if o.HasDecisions() {
		return errors.New("「需要你决定」仍有未处理内容")
	}
	return nil
}

// HasDecisions 判断「需要你决定」里是不是真有事（不是「无」这类）。
func (o Outcome) HasDecisions() bool {
	return HasContent(o.Decisions)
}

// HasDeviations 判断「偏离方案」里是不是真有事。
func (o Outcome) HasDeviations() bool {
	return HasContent(o.Deviations)
}

// HasContent 判断一小节除了「无」之外有没有别的内容。
func HasContent(text string) bool {
	for _, line := range bulletList(text) {
		switch strings.ToLower(strings.Trim(strings.Trim(line, "。."), " `")) {
		case "", "无", "没有", "暂无", "n/a", "-", "none":
		default:
			return true
		}
	}
	return false
}
