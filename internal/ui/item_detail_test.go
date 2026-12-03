package ui

import (
	"testing"

	"chandao/zentaotray/internal/domain"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestDetailLoadRequiresSelectionAndLatestRequest(t *testing.T) {
	var selectItem func(domain.Item)
	var reload *core.Signal[int]
	var detail func() domain.ItemDetail
	var loading func() bool
	var message func() string
	var requests []func(domain.ItemDetail, string)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		selected := core.NewSignal(cx, domain.Item{})
		selectItem = selected.Set
		reload = core.NewSignal(cx, 0)
		detail, loading, message = newDetailState(cx, selected.Get, func(_ domain.Item, done func(domain.ItemDetail, string)) {
			requests = append(requests, done)
		}, reload)
		return core.View{}
	})
	if len(requests) != 0 {
		t.Fatalf("empty selection issued %d detail requests", len(requests))
	}
	app.Post(func() { selectItem(domain.Item{ID: "1", Type: domain.ItemTask}) })
	app.Settle()
	app.Post(func() { reload.Set(1) })
	app.Settle()
	if len(requests) != 2 {
		t.Fatalf("selection and refresh issued %d requests, want 2", len(requests))
	}
	app.Post(func() {
		requests[1](domain.ItemDetail{Main: "刷新后的详情"}, "")
		requests[0](domain.ItemDetail{}, "旧请求超时")
	})
	app.Settle()
	if detail().Main != "刷新后的详情" || loading() || message() != "" {
		t.Fatalf("stale detail response affected refreshed view: %q, %v, %q", detail().Main, loading(), message())
	}
	app.Post(func() { selectItem(domain.Item{}) })
	app.Settle()
	if len(requests) != 2 || detail().Main != "" || loading() {
		t.Fatal("clearing the selection should clear the detail without a request")
	}
}
