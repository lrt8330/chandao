package ui

import (
	"strings"
	"testing"

	"chandao/zentaotray/internal/domain"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestFormatItemExportIncludesAllContentAndURLs(t *testing.T) {
	item := domain.Item{ID: "7", Type: domain.ItemBug, Title: "登录异常", Project: "Web", Status: "active", UpdatedAt: "2026-11-29T10:00:00+08:00", URL: "https://zentao.example/biz/bug-view-7.html"}
	detail := domain.ItemDetail{
		Main:        "复现步骤\n打开页面后白屏",
		Side:        "严重程度\n高",
		History:     []string{"2026-11-29 10:00 已激活"},
		Images:      []string{"https://zentao.example/biz/data/upload/diagram.png"},
		Attachments: []domain.DetailAttachment{{Name: "日志.txt", Size: "12B", URL: "https://zentao.example/biz/index.php?m=file&f=download&fileID=9"}},
	}
	text := formatItemExport(item, detail)
	for _, want := range []string{"# 登录异常", "编号: #7", "复现步骤", "严重程度", "2026-11-29 10:00 已激活", "diagram.png", "日志.txt (12B)", "fileID=9"} {
		if !strings.Contains(text, want) {
			t.Errorf("export text missing %q:\n%s", want, text)
		}
	}
}

func TestItemExportWindowCopiesCompleteText(t *testing.T) {
	item := domain.Item{ID: "7", Type: domain.ItemTask, Title: "导出测试", Project: "Web", Status: "wait"}
	detail := domain.ItemDetail{Main: "完整正文", Images: []string{"https://zentao.example/image.png"}}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		data := core.NewSignalFunc(cx, itemExportViewData{Item: item, Detail: detail}, nil)
		return itemExportWindowBody(cx, data, func() {})
	}, workbenchTestOptions()...)
	app.Find("id:item-export-content")
	app.Press("id:copy-item-export")
	if app.Clipboard != formatItemExport(item, detail) {
		t.Fatalf("clipboard = %q, want complete export", app.Clipboard)
	}
	app.Find("text:复制成功")
	app.Find("text:完整导出内容已复制到剪贴板")
}

func TestWorkbenchExportButtonRequestsSelectedItem(t *testing.T) {
	var exported domain.Item
	app := startWorkbench(t, WorkbenchProps{
		Data: WorkbenchData{Connected: true, Items: testItems()},
		OnExportItem: func(item domain.Item, done func(domain.ItemDetail, string)) {
			exported = item
			done(domain.ItemDetail{Main: "完整正文"}, "")
		},
	})
	app.Press("label:修复登录页")
	app.Find("id:export-item")
	app.Press("id:export-item")
	if exported.Key() != "task:1" {
		t.Fatalf("exported item = %#v, want task:1", exported)
	}
}
