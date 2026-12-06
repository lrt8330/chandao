package ui

import (
	"testing"
	"time"

	"chandao/zentaotray/internal/domain"
)

// 「我的」页的表格带出优先级与截止日期：已延期的截止日期后面标出来；没有的
// 格子留空。
func TestMyDashboardTableShowsPriorityAndDeadline(t *testing.T) {
	yesterday := time.Now().AddDate(0, 0, -1).Format(domain.DateLayout)
	overdue := domain.Item{ID: "108", Type: domain.ItemTask, Title: "已延期的任务", Project: "示例项目", Status: "doing", Pri: 1, Deadline: yesterday}
	plain := domain.Item{ID: "107", Type: domain.ItemTask, Title: "常规任务", Project: "示例项目", Status: "doing", Pri: 3}
	views := myListViews{
		Load: func(view domain.MyListView, done func([]domain.Item, string)) {
			done([]domain.Item{overdue, plain}, "")
		},
	}
	app := startMyDashboard(t, views.Load, nil, views)
	app.Press("id:my-tab-task")
	app.Settle()
	app.Find("id:my-dashboard-table >> text:P1")
	app.Find("id:my-dashboard-table >> text:P3")
	app.Find("id:my-dashboard-table >> text:" + yesterday + " 已延期")
	if app.Exists("id:my-dashboard-table >> text:P2") {
		t.Fatal("a row without priority shows one")
	}
}
