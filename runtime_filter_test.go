package main

import (
	"testing"

	"chandao/zentaotray/internal/domain"
)

// 全量筛选集要跟着轮询结果走：新事项进来、状态变了更新，完结的移除，
// 顺序保持「Bug、需求、任务 + 编号倒序」。
func TestMergeAllItemsAppliesChanges(t *testing.T) {
	items := []domain.Item{
		{ID: "10", Type: domain.ItemTask, Title: "旧标题", Status: "wait"},
		{ID: "9", Type: domain.ItemTask, Title: "要完成的任务", Status: "doing"},
		{ID: "3", Type: domain.ItemBug, Title: "缺陷", Status: "active"},
	}
	changes := []domain.Change{
		{Kind: domain.ChangeNew, Item: domain.Item{ID: "11", Type: domain.ItemTask, Title: "新任务", Status: "wait"}},
		{Kind: domain.ChangeStatus, Item: domain.Item{ID: "10", Type: domain.ItemTask, Title: "新标题", Status: "doing"}, Old: "wait", New: "doing"},
		{Kind: domain.ChangeStatus, Item: domain.Item{ID: "9", Type: domain.ItemTask, Title: "要完成的任务", Status: "done"}, Old: "doing", New: "done"},
	}
	got := mergeAllItems(items, changes)
	want := []string{"bug:3", "task:11", "task:10"}
	if len(got) != len(want) {
		t.Fatalf("merged = %#v, want keys %v", got, want)
	}
	for index, key := range want {
		if got[index].Key() != key {
			t.Fatalf("merged order = %#v, want %v", got, want)
		}
	}
	if got[2].Title != "新标题" || got[2].Status != "doing" {
		t.Fatalf("changed item was not updated: %#v", got[2])
	}

	// 没有变化时不重新分配，避免每轮轮询都复制整个列表。
	if same := mergeAllItems(items, nil); len(same) != len(items) {
		t.Fatalf("merge without changes = %#v", same)
	}

	// 全量集还没加载（空列表）时，变化里的未完成事项也要能补进来。
	fromEmpty := mergeAllItems(nil, changes)
	if len(fromEmpty) != 2 || fromEmpty[0].Key() != "task:11" || fromEmpty[1].Key() != "task:10" {
		t.Fatalf("merge from empty = %#v", fromEmpty)
	}
}

// 新指派的事项必须并入最近列表；否则工作台看不到，自动 CLI 也发现不了。
func TestMergeRecentItemsAddsNewItems(t *testing.T) {
	current := []domain.Item{{ID: "129", Type: domain.ItemBug, Title: "旧标题", Status: "active"}}
	recent := map[string]domain.Item{
		"bug:129": {ID: "129", Type: domain.ItemBug, Title: "更新标题", Status: "resolved"},
		"bug:130": {ID: "130", Type: domain.ItemBug, Title: "新 Bug", Status: "active"},
	}
	got := mergeRecentItems(current, recent)
	if len(got) != 2 {
		t.Fatalf("merged = %#v, want 2 items", got)
	}
	if got[0].Key() != "bug:129" || got[0].Title != "更新标题" || got[0].Status != "resolved" {
		t.Fatalf("existing item not refreshed: %#v", got[0])
	}
	if got[1].Key() != "bug:130" || got[1].Title != "新 Bug" {
		t.Fatalf("new item missing: %#v", got[1])
	}
}
