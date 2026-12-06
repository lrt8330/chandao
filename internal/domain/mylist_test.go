package domain

import (
	"encoding/json"
	"testing"
)

func TestMyListViewKeyAndValidate(t *testing.T) {
	for _, tc := range []struct {
		name   string
		view   MyListView
		want   string
		wantOK bool
	}{
		{"指派给我的任务", MyListView{Source: MyListWork, Kind: ItemTask, BrowseType: "assignedTo"}, "work/task/assignedTo", true},
		{"我创建的 Bug", MyListView{Source: MyListContribute, Kind: ItemBug, BrowseType: "openedBy"}, "contribute/bug/openedBy", true},
		{"需要我确认的 Bug", MyListView{Source: MyListWork, Kind: ItemBug, BrowseType: "assignedTo", Unconfirmed: true}, "work/bug/assignedTo?unconfirmed", true},
		{"筛选未确认只能用在待处理的 Bug 上", MyListView{Source: MyListWork, Kind: ItemTask, BrowseType: "assignedTo", Unconfirmed: true}, "", false},
		{"筛选未确认不能用在贡献里", MyListView{Source: MyListContribute, Kind: ItemBug, BrowseType: "openedBy", Unconfirmed: true}, "", false},
		{"栏目不对", MyListView{Source: "my", Kind: ItemTask, BrowseType: "assignedTo"}, "", false},
		{"类型不对", MyListView{Source: MyListWork, Kind: "case", BrowseType: "assignedTo"}, "", false},
		{"浏览方式为空", MyListView{Source: MyListWork, Kind: ItemTask}, "", false},
		{"浏览方式里不能有地址里的特殊字符", MyListView{Source: MyListWork, Kind: ItemTask, BrowseType: "assignedTo&x=1"}, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.view.Validate(); got != tc.wantOK {
				t.Fatalf("Validate() = %v, want %v", got, tc.wantOK)
			}
			if tc.wantOK && tc.view.Key() != tc.want {
				t.Fatalf("Key() = %q, want %q", tc.view.Key(), tc.want)
			}
		})
	}
}

// 范围表在 domain 里，界面与 MCP 共用：每个范围都翻成合法的列表定义，第一项
// 是默认范围；外部给的名字只认清单里有的。
func TestMyListScopesResolveToValidViews(t *testing.T) {
	for _, kind := range []ItemType{ItemTask, ItemStory, ItemBug, ItemTodo, ItemTestCase, ItemTestTask} {
		scopes := MyListScopes(kind)
		if len(scopes) == 0 {
			t.Fatalf("%s has no scopes", kind)
		}
		if MyListDefaultScope(kind) != scopes[0].ID {
			t.Errorf("%s default scope = %q, want %q", kind, MyListDefaultScope(kind), scopes[0].ID)
		}
		for _, scope := range scopes {
			if scope.Label == "" || scope.ID == "" {
				t.Errorf("%s has an incomplete scope %#v", kind, scope)
			}
			view := MyListViewFor(kind, scope.ID)
			if !view.Validate() {
				t.Errorf("%s/%s resolved to an invalid view %#v", kind, scope.ID, view)
			}
			if view.Source != scope.Source || view.Kind != kind {
				t.Errorf("%s/%s resolved to %#v, want source %s", kind, scope.ID, view, scope.Source)
			}
			if scope.ID == "unconfirmed" {
				if !view.Unconfirmed || view.BrowseType != "assignedTo" {
					t.Errorf("unconfirmed resolved to %#v", view)
				}
			} else if view.BrowseType != scope.ID || view.Unconfirmed {
				t.Errorf("%s/%s resolved to %#v", kind, scope.ID, view)
			}
			if found, ok := MyListScopeOf(kind, scope.ID); !ok || found != scope {
				t.Errorf("MyListScopeOf(%s, %s) = %#v, %v", kind, scope.ID, found, ok)
			}
		}
	}
	if _, ok := MyListScopeOf(ItemTodo, "UNDONE"); !ok {
		t.Error("scope names should match case-insensitively")
	}
	if _, ok := MyListScopeOf(ItemTodo, "../../x"); ok {
		t.Error("a made-up scope name was accepted")
	}
	if MyListScopes(ItemType("epic")) != nil || MyListDefaultScope(ItemType("epic")) != "assignedTo" {
		t.Errorf("an unknown kind has scopes: %v", MyListScopes(ItemType("epic")))
	}
}

// 旧快照里的事项没有 Unconfirmed 字段：读出来是 false，不影响已有的状态。
func TestItemUnconfirmedDefaultsFalseForOldSnapshots(t *testing.T) {
	var item Item
	if err := json.Unmarshal([]byte(`{"ID":"312132","Type":"bug","Title":"旧快照里的 Bug","Status":"active"}`), &item); err != nil {
		t.Fatal(err)
	}
	if item.Unconfirmed {
		t.Fatal("an item from an old snapshot was flagged unconfirmed")
	}
	encoded, err := json.Marshal(Item{ID: "312133", Type: ItemBug, Unconfirmed: true})
	if err != nil {
		t.Fatal(err)
	}
	var decoded Item
	if err := json.Unmarshal(encoded, &decoded); err != nil || !decoded.Unconfirmed || decoded.ID != "312133" {
		t.Fatalf("round trip = %#v, %v", decoded, err)
	}
}
