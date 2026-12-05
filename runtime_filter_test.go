package main

import (
	"reflect"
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

// 按页列表只并入本轮变化：页里的事项换成最新状态，新指派的按列表顺序接到
// 当前页后面；基线里其余的记录不进这个列表，归「其它」分类。
func TestMergeChangedItemsKeepsThePageAndAppendsNewItems(t *testing.T) {
	page := []domain.Item{
		{ID: "129", Type: domain.ItemBug, Title: "旧标题", Status: "active"},
		{ID: "128", Type: domain.ItemBug, Title: "另一条", Status: "active"},
	}
	changes := []domain.Change{
		{Kind: domain.ChangeStatus, Item: domain.Item{ID: "129", Type: domain.ItemBug, Title: "更新标题", Status: "resolved"}, Old: "active", New: "resolved"},
		{Kind: domain.ChangeNew, Item: domain.Item{ID: "130", Type: domain.ItemBug, Title: "新 Bug", Status: "active"}},
		{Kind: domain.ChangeNew, Item: domain.Item{ID: "5", Type: domain.ItemTask, Title: "新任务", Status: "wait"}},
	}
	got := mergeChangedItems(page, changes)
	want := []string{"bug:129", "bug:128", "bug:130", "task:5"}
	if len(got) != len(want) {
		t.Fatalf("merged = %#v, want keys %v", got, want)
	}
	for index, key := range want {
		if got[index].Key() != key {
			t.Fatalf("merged order = %#v, want %v", got, want)
		}
	}
	if got[0].Title != "更新标题" || got[0].Status != "resolved" {
		t.Fatalf("changed item was not refreshed: %#v", got[0])
	}

	// 没有变化时沿用原切片，页本身的顺序不动。
	if same := mergeChangedItems(page, nil); len(same) != len(page) || &same[0] != &page[0] {
		t.Fatalf("merge without changes = %#v, want the page slice itself", same)
	}

	// 页还没加载出来（空列表）时，变化里的事项先顶上，新来的在后面。
	fromEmpty := mergeChangedItems(nil, changes)
	if keys := itemKeys(fromEmpty); len(keys) != 3 || keys[0] != "bug:130" || keys[1] != "bug:129" || keys[2] != "task:5" {
		t.Fatalf("merge from empty = %v, want the changed items in list order", keys)
	}
}

// 本机基线排成列表顺序（类型 + 编号倒序）；基线没变时沿用旧切片。
func TestLocalSnapshotItemsSortsAndReuses(t *testing.T) {
	byKey := map[string]domain.Item{
		"story:17":  {ID: "17", Type: domain.ItemStory, Title: "需求", Status: "active"},
		"task:9":    {ID: "9", Type: domain.ItemTask, Title: "任务", Status: "wait"},
		"bug:74075": {ID: "74075", Type: domain.ItemBug, Title: "缺陷", Status: "active"},
	}
	got := localSnapshotItems(nil, byKey)
	if keys := itemKeys(got); !reflect.DeepEqual(keys, []string{"bug:74075", "story:17", "task:9"}) {
		t.Fatalf("local items = %v, want list order", keys)
	}
	if same := localSnapshotItems(got, byKey); &same[0] != &got[0] {
		t.Fatalf("unchanged baseline reallocated: %#v", same)
	}

	changed := map[string]domain.Item{
		"story:17":  byKey["story:17"],
		"task:9":    byKey["task:9"],
		"bug:74075": byKey["bug:74075"],
		"bug:74090": {ID: "74090", Type: domain.ItemBug, Title: "新缺陷", Status: "active"},
	}
	next := localSnapshotItems(got, changed)
	if keys := itemKeys(next); !reflect.DeepEqual(keys, []string{"bug:74090", "bug:74075", "story:17", "task:9"}) {
		t.Fatalf("changed baseline = %v, want list order", keys)
	}
	if got[0].Key() != "bug:74075" || len(got) != 3 {
		t.Fatalf("the previous slice was modified in place: %#v", got)
	}
	if empty := localSnapshotItems(nil, nil); len(empty) != 0 {
		t.Fatalf("empty baseline produced %d items", len(empty))
	}
}
