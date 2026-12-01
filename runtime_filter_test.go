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
