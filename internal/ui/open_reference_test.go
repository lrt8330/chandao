package ui

import (
	"testing"

	"chandao/zentaotray/internal/domain"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// 搜索框写的是精确编号、列表里没有这条记录时，空状态里给出按编号直接打开
// 的入口。打开后详情按返回的标题显示；它算进操作基线，详情里有禅道操作。
func TestWorkbenchOpensItemByReferenceFromEmptyState(t *testing.T) {
	var selectedKey *core.Signal[string]
	var focused *core.Signal[domain.Item]
	var opened []domain.Item
	var gotType domain.ItemType
	var gotID string
	var formLoads int
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		selectedKey = core.NewSignal(cx, "")
		focused = core.NewSignal(cx, domain.Item{})
		return Workbench(cx, WorkbenchProps{
			Data:        WorkbenchData{Connected: true, Items: testItems()},
			SelectedKey: selectedKey,
			FocusItem:   focused.Get,
			OpenedItems: func() []domain.Item { return opened },
			OnOpenItemByID: func(itemType domain.ItemType, id string, done func(domain.Item, string)) {
				gotType, gotID = itemType, id
				item := domain.Item{ID: id, Type: itemType, Title: "登录后白屏（在别的页）", Status: "active", URL: "https://zentao.example/biz/bug-view-" + id + ".html"}
				// 运行时把打开的事项交给工作台：与消息弹窗点开的事项同一条路。
				opened = append(opened, item)
				focused.Set(item)
				selectedKey.Set(item.Key())
				done(item, "")
			},
			OnLoadItemDetail: func(item domain.Item, done func(domain.ItemDetail, string)) {
				done(domain.ItemDetail{Main: "正文"}, "")
			},
			OnLoadItemActionForm: func(item domain.Item, action, pagePath string, done func(domain.ActionForm, string)) {
				formLoads++
				done(domain.ActionForm{Action: action, Fields: []domain.ActionField{{Name: "comment", Label: "备注", Kind: domain.ActionFieldTextarea}}}, "")
			},
			OnRunItemAction: func(domain.Item, string, map[string][]string, string, func(string)) {},
		})
	}, workbenchTestOptions()...)

	// 普通搜索词、编号写法不完整时都没有这个入口。
	app.Type("id:local-query", "不存在的事项")
	app.Settle()
	app.Find("id:empty-state")
	for _, query := range []string{"不存在的事项", "bug:abc", "bug:", "bug:108x", "#108"} {
		app.Type("id:local-query", query)
		app.Settle()
		if app.Exists("id:open-item-by-id") {
			t.Fatalf("open-by-id offered for query %q", query)
		}
		app.Press("id:clear-local-query")
		app.Settle()
	}

	// 带类型前缀的写法不区分大小写，也不看当前的类型筛选。
	app.Type("id:local-query", "Bug:108")
	app.Settle()
	app.Find("id:open-item-by-id")
	app.Find("text:直接打开 Bug #108")
	if app.Exists("id:item-action-resolve") {
		t.Fatal("actions rendered before anything was opened")
	}
	app.Press("id:open-item-by-id")
	app.Settle()
	if gotType != domain.ItemBug || gotID != "108" {
		t.Fatalf("opened %s #%s, want bug #108", gotType, gotID)
	}
	if got := app.Find("id:detail-title").Text; got != "登录后白屏（在别的页）" {
		t.Fatalf("detail title = %q", got)
	}
	// 不在列表里的事项同样有操作：按它打开时读到的状态给按钮。
	app.Find("id:item-action-resolve")
	app.Find("id:item-action-close")
	app.Press("id:item-action-resolve")
	app.Settle()
	if formLoads != 1 {
		t.Fatalf("form loads = %d, want 1", formLoads)
	}
	app.Find("id:item-action-form")
}

// 只写 #编号 时类型取当前的类型筛选；「全部」下说不准是哪一类，不给入口。
func TestWorkbenchOpensHashReferenceUnderTypeFilter(t *testing.T) {
	opens := 0
	app := startWorkbench(t, WorkbenchProps{
		Data:           WorkbenchData{Connected: true, Items: testItems()},
		OnOpenItemByID: func(itemType domain.ItemType, id string, done func(domain.Item, string)) { opens++ },
	})
	app.Type("id:local-query", "#108")
	app.Settle()
	app.Find("id:empty-state")
	if app.Exists("id:open-item-by-id") {
		t.Fatal("open-by-id offered for #108 under the all filter")
	}
	app.Press("id:filter-bug")
	app.Settle()
	app.Find("id:open-item-by-id")
	app.Find("text:直接打开 Bug #108")
	// 列表里已有这条记录时走正常的选中，不需要按编号打开。
	app.Press("id:clear-local-query")
	app.Settle()
	app.Type("id:local-query", "#1")
	app.Settle()
	app.Find("label:登录后白屏")
	if app.Exists("id:open-item-by-id") {
		t.Fatal("open-by-id offered while the item is in the list")
	}
	if opens != 0 {
		t.Fatalf("open-by-id called %d times, want 0", opens)
	}
}

// 打开失败（事项不存在、没有权限）时原因显示在按钮下面，入口留着可以换编号再试。
func TestWorkbenchShowsOpenByReferenceError(t *testing.T) {
	var fail func(domain.Item, string)
	app := startWorkbench(t, WorkbenchProps{
		Data:           WorkbenchData{Connected: true, Items: testItems()},
		OnOpenItemByID: func(itemType domain.ItemType, id string, done func(domain.Item, string)) { fail = done },
	})
	app.Type("id:local-query", "task:57")
	app.Settle()
	app.Press("id:open-item-by-id")
	app.Settle()
	if fail == nil {
		t.Fatal("open-by-id was not requested")
	}
	app.Post(func() {
		fail(domain.Item{}, "禅道没有给出这条事项的详情：它可能已被删除，或者当前账号没有权限查看。")
	})
	app.Settle()
	app.Find("id:open-item-by-id-error")
	app.Find("text:禅道没有给出这条事项的详情：它可能已被删除，或者当前账号没有权限查看。")
	if app.Exists("id:item-detail") {
		t.Fatal("detail opened although the item could not be read")
	}
	app.Find("id:open-item-by-id")
}

func TestItemReferenceOf(t *testing.T) {
	for _, tc := range []struct {
		query  string
		filter itemFilter
		want   string
	}{
		{"bug:108", itemFilterAll, "bug:108"},
		{"story:2340", itemFilterTask, "story:2340"},
		{"task:57", itemFilterBug, "task:57"},
		{"#108", itemFilterBug, "bug:108"},
		{"#57", itemFilterTask, "task:57"},
		{"#108", itemFilterAll, ""},
		{"bug:0", itemFilterAll, ""},
		{"bug:-3", itemFilterAll, ""},
		{"bug:+3", itemFilterAll, ""},
		{"bug:3.5", itemFilterAll, ""},
		{"bug: 3", itemFilterAll, ""},
		{"execution:3", itemFilterAll, ""},
		{"", itemFilterBug, ""},
	} {
		reference, ok := itemReferenceOf(tc.query, tc.filter)
		if !ok {
			if tc.want != "" {
				t.Errorf("itemReferenceOf(%q, %s) rejected, want %s", tc.query, tc.filter, tc.want)
			}
			continue
		}
		if got := string(reference.itemType) + ":" + reference.id; got != tc.want {
			t.Errorf("itemReferenceOf(%q, %s) = %s, want %s", tc.query, tc.filter, got, tc.want)
		}
	}
}
