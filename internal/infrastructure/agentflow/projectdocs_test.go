package agentflow

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// 业务文档的索引从项目目录的 业务/ 里来：标题取第一个标题，适用范围取第一行
// 引用，没有引用就取第一段正文；只看 .md、只看这一层，按文件名排序，路径是
// 绝对路径。
func TestProjectDocsFromDirectory(t *testing.T) {
	dir := t.TempDir()
	if docs := ProjectDocs(dir); len(docs) != 0 {
		t.Fatalf("没有 业务/ 子目录时不该有业务文档：%+v", docs)
	}
	if docs := ProjectDocs("  "); docs != nil {
		t.Fatalf("没有项目目录时不该有业务文档：%+v", docs)
	}
	writeFile(t, dir, DocsDirName+"/订单.md", "# 订单\n\n下单、拆单、取消都看这份。\n\n## 细则\n\n略。\n")
	writeFile(t, dir, DocsDirName+"/结算.md", "# 结算\r\n\r\n> 涉及结算、对账、发票时读\r\n\r\n正文。\r\n")
	writeFile(t, dir, DocsDirName+"/导入.md", "导入相关的都在这里。\n\n# 后面才有的标题\n")
	writeFile(t, dir, DocsDirName+"/草稿.txt", "# 不是 md，不列\n")
	writeFile(t, dir, DocsDirName+"/归档/旧.md", "# 子目录里的不列\n")
	docs := ProjectDocs(dir)
	if len(docs) != 3 {
		t.Fatalf("列出了 %d 份，应为 3 份：%+v", len(docs), docs)
	}
	want := map[string]ProjectDoc{
		"导入.md": {Title: "后面才有的标题", When: "导入相关的都在这里。"},
		"订单.md": {Title: "订单", When: "下单、拆单、取消都看这份。"},
		"结算.md": {Title: "结算", When: "涉及结算、对账、发票时读"},
	}
	for _, doc := range docs {
		name := filepath.Base(doc.Path)
		expected, ok := want[name]
		if !ok {
			t.Errorf("多出一份不该列的文档：%+v", doc)
			continue
		}
		if doc.Title != expected.Title || doc.When != expected.When {
			t.Errorf("%s = {%q %q}，应为 {%q %q}", name, doc.Title, doc.When, expected.Title, expected.When)
		}
		if wantPath := filepath.Join(dir, DocsDirName, name); doc.Path != wantPath || !filepath.IsAbs(doc.Path) {
			t.Errorf("%s 的路径 = %q，应为绝对路径 %q", name, doc.Path, wantPath)
		}
	}
	if !sort.SliceIsSorted(docs, func(i, j int) bool { return docs[i].Path < docs[j].Path }) {
		t.Errorf("应当按文件名排序：%+v", docs)
	}
}

// 索引有上限：太多只列前一部分，太长的一行截短，免得把提示词撑满。
func TestProjectDocsIndexIsBounded(t *testing.T) {
	dir := t.TempDir()
	long := strings.Repeat("长", maxDocLineRunes*2)
	writeFile(t, dir, DocsDirName+"/00长正文.md", long+"\n")
	writeFile(t, dir, DocsDirName+"/01长标题.md", "# "+long+"\n\n> 适用范围\n")
	for index := 0; index < MaxProjectDocs+5; index++ {
		writeFile(t, dir, DocsDirName+"/"+fmt.Sprintf("%02d.md", index+10), "# 标题\n\n> 适用范围\n")
	}
	docs := ProjectDocs(dir)
	if len(docs) != MaxProjectDocs {
		t.Fatalf("列出了 %d 份，应为 %d 份", len(docs), MaxProjectDocs)
	}
	if len(docs) < 2 || filepath.Base(docs[0].Path) != "00长正文.md" || filepath.Base(docs[1].Path) != "01长标题.md" {
		t.Fatalf("前两份应是文件名排在最前的：%+v", docs[:min(2, len(docs))])
	}
	for name, line := range map[string]string{"太长的标题": docs[1].Title, "太长的正文": docs[0].When} {
		if size := len([]rune(line)); size > maxDocLineRunes+1 {
			t.Errorf("%s 有 %d 个字，超过上限 %d", name, size, maxDocLineRunes)
		}
		if !strings.HasSuffix(line, "…") {
			t.Errorf("%s 应当截短并注明：%q", name, line)
		}
	}
	if docs[0].Title != "00长正文" || docs[1].When != "适用范围" {
		t.Errorf("没被截短的部分应保持原样：%+v %+v", docs[0], docs[1])
	}
}

// 业务目录读不了（不存在、或者 业务 是个文件）就当没有业务文档，不报错。
func TestProjectDocsTolerateMissingDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, DocsDirName), []byte("不是目录"), 0o644); err != nil {
		t.Fatal(err)
	}
	if docs := ProjectDocs(dir); docs != nil {
		t.Errorf("业务目录读不了时不该有业务文档：%+v", docs)
	}
}
