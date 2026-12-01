package ui

import (
	"strings"
	"testing"

	"chandao/zentaotray/internal/domain"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// 导出只给标题和正文：侧栏字段、历史、附件与链接都不进剪贴板。
func TestFormatItemExportKeepsOnlyTitleAndBody(t *testing.T) {
	item := domain.Item{ID: "7", Type: domain.ItemBug, Title: "登录异常", Project: "Web", Status: "active", UpdatedAt: "2026-11-29T10:00:00+08:00", URL: "https://zentao.example/biz/bug-view-7.html"}
	detail := domain.ItemDetail{
		Main:        "任务描述\n1、复现步骤：打开页面后白屏\n\n验收标准\n暂无",
		Side:        "严重程度\n高",
		History:     []string{"2026-11-29 10:00 已激活"},
		Images:      []string{"https://zentao.example/biz/data/upload/diagram.png"},
		Attachments: []domain.DetailAttachment{{Name: "日志.txt", Size: "12B", URL: "https://zentao.example/biz/index.php?m=file&f=download&fileID=9"}},
	}
	want := "# 登录异常\n\n任务描述\n1、复现步骤：打开页面后白屏\n\n验收标准\n暂无"
	if got := formatItemExport(item, detail); got != want {
		t.Fatalf("export text = %q, want %q", got, want)
	}
	for _, unwanted := range []string{"编号", "状态:", "严重程度", "已激活", "日志.txt", "fileID=9", "禅道链接"} {
		if strings.Contains(formatItemExport(item, detail), unwanted) {
			t.Errorf("export text should not contain %q", unwanted)
		}
	}
}

func TestFormatItemExportWithoutBodyKeepsTitle(t *testing.T) {
	item := domain.Item{ID: "7", Type: domain.ItemTask, Title: "只有标题"}
	if got := formatItemExport(item, domain.ItemDetail{}); got != "# 只有标题" {
		t.Fatalf("export text = %q", got)
	}
}

func TestItemExportWindowCopiesTitleAndBody(t *testing.T) {
	item := domain.Item{ID: "7", Type: domain.ItemTask, Title: "导出测试", Project: "Web", Status: "wait"}
	detail := domain.ItemDetail{Main: "完整正文", Images: []string{"https://zentao.example/image.png"}}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		data := core.NewSignalFunc(cx, itemExportViewData{Item: item, Detail: detail}, nil)
		return itemExportWindowBody(cx, data, func() {})
	}, workbenchTestOptions()...)
	app.Find("id:item-export-content")
	app.Press("id:copy-item-export")
	if app.Clipboard != formatItemExport(item, detail) {
		t.Fatalf("clipboard = %q, want title and body only", app.Clipboard)
	}
	if app.Clipboard != "# 导出测试\n\n完整正文" {
		t.Fatalf("clipboard = %q, want title and body only", app.Clipboard)
	}
	app.Find("text:复制成功")
	app.Find("text:标题与正文已复制到剪贴板")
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
