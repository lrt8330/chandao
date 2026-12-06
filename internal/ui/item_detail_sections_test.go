package ui

import (
	"slices"
	"testing"
	"time"

	"chandao/zentaotray/internal/domain"
)

// structuredDetail 是一条带分组的事项详情（22.7 的详情页解析出来的样子）。
func structuredDetail() domain.ItemDetail {
	base := "https://zentao.example.invalid/biz/"
	return domain.ItemDetail{
		Main: "正文",
		// 旧版页面才有整段文字：有分组时界面不显示它。
		Side: "所属执行 企业网站第一期 任务状态 进行中",
		Sections: []domain.DetailSection{
			{Title: "父任务", Links: []domain.DetailLink{{Label: "父任务甲", Kind: "task", ID: "28", URL: base + "index.php?m=task&f=view&taskID=28"}}},
			{Title: "子任务", Links: []domain.DetailLink{
				{Label: "子任务乙", Meta: "进行中 · 产品经理", Kind: "task", ID: "29", URL: base + "index.php?m=task&f=view&taskID=29"},
				{Label: "所属执行", Kind: "execution", ID: "3", URL: base + "index.php?m=execution&f=view&executionID=3"},
			}},
			{Title: "基本信息", Fields: []domain.DetailField{
				{Label: "所属执行", Value: "企业网站第一期", URL: base + "index.php?m=execution&f=view&executionID=3"},
				{Label: "任务状态", Value: "进行中"},
				{Label: "优先级", Value: "3"},
				// 没填的字段不占一行。
				{Label: "抄送给", Value: ""},
			}},
			{Title: "任务的一生", Fields: []domain.DetailField{{Label: "由谁创建", Value: "产品经理 于 2026-12-06 02:49:51"}}},
			{Title: "工时信息", Fields: []domain.DetailField{{Label: "最初预计", Value: "1 h"}, {Label: "总计消耗", Value: "3.5 h"}}},
			{Title: "相关Bug", Count: 0, Counted: true},
			{Title: "相关用例", Count: 0, Counted: true},
		},
		Attachments: []domain.DetailAttachment{
			{Name: "截图.png", Size: "80 B", URL: base + "index.php?m=file&f=download&fileID=7"},
			{Name: "说明.txt", Size: "48B", URL: base + "index.php?m=file&f=download&fileID=8"},
		},
		History: []string{"最早的一条", "第二条", "第三条", "第四条", "第五条", "最近一条"},
		Workhours: []domain.WorkhourEntry{
			{Date: "2026-12-06 03:04:34", Account: "产品经理", Hours: "0.5", Work: "实机回归：记录工时"},
			{Date: "2026-12-06 03:10:25", Account: "产品经理", Hours: "2", Work: ""},
		},
	}
}

// 详情按组显示（22.7 的详情页）：基本信息展开、没填的字段不占行；其余页签
// 折叠着，点标题展开；侧栏的整段文字不再显示。
func TestDetailShowsStructuredSections(t *testing.T) {
	var openedKind domain.ItemType
	var openedID string
	var openedURLs, loadedImages []string
	app := startWorkbench(t, WorkbenchProps{
		Data:             WorkbenchData{Connected: true, Items: []domain.Item{{ID: "30", Type: domain.ItemTask, Title: "子任务丙", Project: "示例项目", Status: "doing"}}},
		OnLoadItemDetail: func(_ domain.Item, done func(domain.ItemDetail, string)) { done(structuredDetail(), "") },
		OnOpenItemByID:   func(kind domain.ItemType, id string, _ func(domain.Item, string)) { openedKind, openedID = kind, id },
		OnOpenURL:        func(url string) { openedURLs = append(openedURLs, url) },
		OnLoadImage: func(url string, done func([]byte, string)) {
			loadedImages = append(loadedImages, url)
			done(nil, "not found")
		},
	})
	text := func(testID string) string { return app.Find("id:" + testID).Text }

	app.Press("id:item-list >> text:子任务丙")
	app.Settle()
	app.Find("id:detail-sections")
	app.Find("id:detail-main")

	// 基本信息展开：填了的字段在，没填的不占行，整段文字不再显示。
	app.Find("id:detail-field-0-0 >> text:企业网站第一期")
	if got := text("detail-field-0-1"); got != "进行中" {
		t.Fatalf("任务状态 = %q", got)
	}
	if got := text("detail-field-0-2"); got != "3" {
		t.Fatalf("优先级 = %q", got)
	}
	if app.Exists("id:detail-field-0-3") || app.Exists("id:detail-side") {
		t.Fatal("empty fields take a row, or the side text blob is still shown next to the groups")
	}
	// 值是链接的字段：点了在浏览器里打开。
	app.Press("id:detail-field-0-0")
	app.Settle()
	if !slices.Contains(openedURLs, "https://zentao.example.invalid/biz/index.php?m=execution&f=view&executionID=3") {
		t.Fatalf("pressing a linked field opened %v", openedURLs)
	}

	// 其余页签折叠着，点标题才展开。
	if app.Exists("id:detail-field-1-0") {
		t.Fatal("任务的一生 is expanded by default")
	}
	app.Press("id:detail-fields-toggle-1")
	app.Settle()
	app.WaitFor("id:detail-field-1-0", time.Second)
	if got := text("detail-field-1-0"); got != "产品经理 于 2026-12-06 02:49:51" {
		t.Fatalf("由谁创建 = %q", got)
	}

	// 工时明细从历史记录里挑出来，折叠着，新的在上。
	app.Find("text:工时明细")
	if app.Exists("id:detail-workhour-0") {
		t.Fatal("work hours are expanded by default")
	}
	app.Press("id:detail-workhours")
	app.Settle()
	app.WaitFor("id:detail-workhour-0", time.Second)
	if got := text("detail-workhour-0"); got != "2026-12-06 03:10:25" {
		t.Fatalf("newest work hour = %q", got)
	}
	app.Find("id:detail-workhours-group >> text:2 h")
	app.Find("id:detail-workhours-group >> text:实机回归：记录工时")

	// 关联记录：任务、需求、Bug 在这边按编号打开；别的对象交给浏览器。
	app.Find("id:detail-link-0-0 >> text:父任务甲")
	app.Find("id:detail-link-1-0 >> text:子任务乙")
	app.Find("id:detail-link-1-0 >> text:进行中 · 产品经理")
	app.Press("id:detail-link-0-0")
	app.Settle()
	if openedKind != domain.ItemTask || openedID != "28" {
		t.Fatalf("opened %s #%s, want task #28", openedKind, openedID)
	}
	app.Press("id:detail-link-1-1")
	app.Settle()
	if !slices.Contains(openedURLs, "https://zentao.example.invalid/biz/index.php?m=execution&f=view&executionID=3") || len(openedURLs) != 2 {
		t.Fatalf("a link to another kind of object opened %v", openedURLs)
	}
	// 没有记录的相关项并成一行。
	if got := text("detail-empty-groups"); got != "暂无记录：相关Bug 0 · 相关用例 0" {
		t.Fatalf("empty groups = %q", got)
	}

	// 附件：名字与大小分开，点了下载；图片用会话取缩略图。
	app.Find("id:detail-attachment-0 >> text:截图.png")
	app.Find("id:detail-attachment-1 >> text:48B")
	app.Press("id:detail-attachment-1")
	app.Settle()
	if !slices.Contains(openedURLs, "https://zentao.example.invalid/biz/index.php?m=file&f=download&fileID=8") {
		t.Fatalf("pressing an attachment opened %v", openedURLs)
	}
	if !slices.Contains(loadedImages, "https://zentao.example.invalid/biz/index.php?m=file&f=download&fileID=7") || len(loadedImages) != 1 {
		t.Fatalf("image thumbnails loaded for %v, want only the png", loadedImages)
	}

	// 历史记录：新的在上，最近几条一直看得见，更早的折叠。
	if got := text("detail-history-0"); got != "最近一条" {
		t.Fatalf("newest history line = %q", got)
	}
	app.Find("text:历史记录 · 最近 6 条")
	app.Find("id:detail-history-3")
	if app.Exists("id:detail-history-4") {
		t.Fatal("older history is expanded by default")
	}
	app.Press("id:detail-history")
	app.Settle()
	app.WaitFor("id:detail-history-5", time.Second)
	if got := text("detail-history-5"); got != "最早的一条" {
		t.Fatalf("oldest history line = %q", got)
	}
}

// 旧版禅道的详情页没有分组：还是显示侧栏的整段文字。
func TestDetailFallsBackToSideTextWithoutSections(t *testing.T) {
	app := startWorkbench(t, WorkbenchProps{
		Data: WorkbenchData{Connected: true, Items: []domain.Item{{ID: "30", Type: domain.ItemTask, Title: "旧版任务", Project: "示例项目", Status: "doing"}}},
		OnLoadItemDetail: func(_ domain.Item, done func(domain.ItemDetail, string)) {
			done(domain.ItemDetail{Main: "正文", Side: "所属执行 企业网站第一期"}, "")
		},
	})
	app.Press("id:item-list >> text:旧版任务")
	app.Settle()
	app.Find("id:detail-side")
	if app.Exists("id:detail-sections") {
		t.Fatal("the grouped view is shown for a detail without sections")
	}
}
