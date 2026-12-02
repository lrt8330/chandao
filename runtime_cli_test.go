package main

import (
	"testing"

	"chandao/zentaotray/internal/autoflow"
	"chandao/zentaotray/internal/domain"
	"chandao/zentaotray/internal/ui"
)

// 待审方案必须停在人工确认，不能被下一轮自动扫描重新起一条流程。
func TestCLICandidatesSkipPlanReview(t *testing.T) {
	r := &workbenchRuntime{cliFlows: &cliFlowState{records: map[string]autoflow.Record{
		"bug:2": {ItemKey: "bug:2", Stage: autoflow.StagePlanReview},
		"bug:3": {ItemKey: "bug:3", Stage: autoflow.StageDone},
	}}}
	items := []domain.Item{
		{ID: "1", Type: domain.ItemBug, Title: "新 Bug", Status: "active"},
		{ID: "2", Type: domain.ItemBug, Title: "待审方案", Status: "active"},
		{ID: "3", Type: domain.ItemBug, Title: "已完成", Status: "active"},
		{ID: "4", Type: domain.ItemBug, Title: "已解决", Status: "resolved"},
	}
	got := r.cliCandidates(ui.WorkbenchData{Items: items})
	if len(got) != 1 || got[0].Key() != "bug:1" {
		t.Fatalf("candidates = %#v, want only bug:1", got)
	}
}
