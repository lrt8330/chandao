package agentflow

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const (
	// DocsDirName 是项目目录里放业务文档的子目录。项目说明每次调用都带，放不下
	// 的业务细节按主题拆在这里，梳理与执行时按需读。
	DocsDirName = "业务"
	// MaxProjectDocs 是索引里最多列多少份业务文档。
	MaxProjectDocs = 40
	// maxDocHeadBytes 是为了找标题和「什么时候读」最多读文件开头的字节数。
	maxDocHeadBytes = 8 << 10
	// maxDocLineRunes 是索引里标题和「什么时候读」各最多多少个字。
	maxDocLineRunes = 120
)

// ProjectDoc 是项目目录 业务/ 下的一份业务文档。
type ProjectDoc struct {
	// Title 取文件里第一个标题（以 # 开头的行），没有就用文件名。
	Title string
	// When 是「什么时候读它」：取文件里第一行引用（以 > 开头的行），没有就取
	// 第一段正文；都没有时为空。
	When string
	// Path 是绝对路径：CLI 的工作目录是代码目录，相对路径它对不上。
	Path string
}

// ProjectDocs 列出 projectDir/业务 里的业务文档，按文件名排序，只看这一层。
// 目录不存在或读不了时返回空。
func ProjectDocs(projectDir string) []ProjectDoc {
	if strings.TrimSpace(projectDir) == "" {
		return nil
	}
	entries, err := os.ReadDir(filepath.Join(projectDir, DocsDirName))
	if err != nil {
		return nil
	}
	var docs []ProjectDoc
	for _, entry := range entries {
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".md") {
			continue
		}
		docs = append(docs, describeDoc(filepath.Join(projectDir, DocsDirName, entry.Name()), entry.Name()))
		if len(docs) >= MaxProjectDocs {
			break
		}
	}
	return docs
}

// readDirs 列出只读梳理时 CLI 要读的代码目录之外的地方：下载好的附件所在的
// 目录，和放着业务文档的 业务/ 子目录。只给这两处，不给整个项目目录。
func (f *Flow) readDirs() []string {
	var dirs []string
	seen := map[string]bool{}
	add := func(dir string) {
		if dir = strings.TrimSpace(dir); dir != "" && !seen[dir] {
			seen[dir] = true
			dirs = append(dirs, dir)
		}
	}
	for _, attachment := range f.Attachments {
		add(filepath.Dir(attachment.Path))
	}
	if dir := filepath.Join(f.ProjectDir, DocsDirName); len(ProjectDocs(f.ProjectDir)) > 0 {
		add(dir)
	}
	return dirs
}

// outsideFiles 列出报告里可以引用、却在代码目录之外的文件：业务文档和附件。
// 提示词让 CLI 去读它们，读了的结论会写成「计算约定.md:7」这样的引用，核对
// 证据时也要找得到。附件按存下来的文件名和禅道里的原名各登记一次。
func (f *Flow) outsideFiles() []OutsideFile {
	var files []OutsideFile
	for _, doc := range ProjectDocs(f.ProjectDir) {
		files = append(files, OutsideFile{Name: filepath.Base(doc.Path), Path: doc.Path})
	}
	for _, attachment := range f.Attachments {
		if strings.TrimSpace(attachment.Path) == "" {
			continue
		}
		name := filepath.Base(attachment.Path)
		files = append(files, OutsideFile{Name: name, Path: attachment.Path})
		if name = strings.TrimSpace(attachment.Name); name != "" && name != filepath.Base(attachment.Path) {
			files = append(files, OutsideFile{Name: name, Path: attachment.Path})
		}
	}
	return files
}

// describeDoc 读文件的开头，取标题和「什么时候读」。
func describeDoc(path, name string) ProjectDoc {
	doc := ProjectDoc{Title: strings.TrimSuffix(name, filepath.Ext(name)), Path: path}
	file, err := os.Open(path)
	if err != nil {
		return doc
	}
	defer file.Close()
	head, _ := io.ReadAll(io.LimitReader(file, maxDocHeadBytes))
	title, when := "", ""
	for _, raw := range strings.Split(string(head), "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case line == "" || strings.HasPrefix(line, "```"):
			continue
		case strings.HasPrefix(line, "#"):
			if title == "" {
				title = oneLine(strings.TrimLeft(line, "#"))
			}
		case strings.HasPrefix(line, ">"):
			if when == "" {
				when = oneLine(strings.TrimPrefix(line, ">"))
			}
		default:
			if when == "" {
				when = oneLine(line)
			}
		}
	}
	if title != "" {
		doc.Title = title
	}
	doc.When = when
	return doc
}

// oneLine 把一段文字理成索引里的一行：去掉首尾空白，太长截到 maxDocLineRunes 个字。
func oneLine(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(text) <= maxDocLineRunes {
		return text
	}
	runes := []rune(text)
	return strings.TrimRight(string(runes[:maxDocLineRunes]), " ，,；;") + "…"
}
