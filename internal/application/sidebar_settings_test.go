package application_test

import (
	"context"
	"reflect"
	"testing"

	"chandao/zentaotray/internal/application"
)

// SidebarSettings 归一化去空白、去重并保持顺序；Toggle 增删标识。
func TestSidebarSettingsNormalizedAndToggle(t *testing.T) {
	settings := application.SidebarSettings{Projects: []string{" 智慧停车云平台 ", "", "充电桩管理", "智慧停车云平台"}}.Normalized()
	if want := []string{"智慧停车云平台", "充电桩管理"}; !reflect.DeepEqual(settings.Projects, want) {
		t.Fatalf("normalized = %v, want %v", settings.Projects, want)
	}
	if !settings.Marked("充电桩管理") || settings.Marked("") || settings.Marked("别的") {
		t.Fatal("Marked does not follow the normalized list")
	}

	added := settings.Toggle("开放平台", true)
	want := []string{"智慧停车云平台", "充电桩管理", "开放平台"}
	if !reflect.DeepEqual(added.Projects, want) {
		t.Fatalf("toggle on = %v, want %v", added.Projects, want)
	}
	if again := added.Toggle("开放平台", true); !reflect.DeepEqual(again.Projects, want) {
		t.Fatalf("toggling a marked project on again = %v, want %v", again.Projects, want)
	}
	removed := added.Toggle("充电桩管理", false)
	if want := []string{"智慧停车云平台", "开放平台"}; !reflect.DeepEqual(removed.Projects, want) {
		t.Fatalf("toggle off = %v, want %v", removed.Projects, want)
	}
	if emptied := removed.Toggle("智慧停车云平台", false).Toggle("开放平台", false); emptied.Projects != nil {
		t.Fatalf("removing every project = %v, want an empty setting", emptied.Projects)
	}
}

// UpdateSidebarSettings 保存前归一化，并落盘到快照。
func TestUpdateSidebarSettingsNormalizesAndPersists(t *testing.T) {
	store := &fakeStore{snapshot: application.DefaultSnapshot()}
	controller := newTestController(t, &fakeGateway{}, store, &fakeNotifier{})

	if err := controller.UpdateSidebarSettings(context.Background(), application.SidebarSettings{Projects: []string{" 充电桩管理", "", "开放平台", "开放平台"}}); err != nil {
		t.Fatalf("UpdateSidebarSettings: %v", err)
	}
	want := application.SidebarSettings{Projects: []string{"充电桩管理", "开放平台"}}
	if got := controller.CurrentSnapshot().Sidebar; !reflect.DeepEqual(got, want) {
		t.Fatalf("snapshot sidebar = %+v, want %+v", got, want)
	}
	if got := store.snapshot.Sidebar; !reflect.DeepEqual(got, want) {
		t.Fatalf("saved sidebar = %+v, want %+v", got, want)
	}

	// 清空也要能落盘：之后导航栏回到「未标识」的状态。
	if err := controller.UpdateSidebarSettings(context.Background(), application.SidebarSettings{}); err != nil {
		t.Fatalf("UpdateSidebarSettings(empty): %v", err)
	}
	if got := controller.CurrentSnapshot().Sidebar.Projects; got != nil {
		t.Fatalf("snapshot sidebar after clearing = %v, want empty", got)
	}
}
