package ui

import (
	"fmt"

	"chandao/zentaotray/internal/domain"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

func myDashboardDialog(cx *core.Scope, open *core.Signal[bool], data func() domain.MyDashboard, loading func() bool, errorMessage func() string) core.Node {
	colors := ui.ColorsOf(cx)
	close := func() { open.Set(false) }
	return ui.Dialog{
		TestID: "my-dashboard", Title: "我的概览", Description: "来自禅道 /my 的今日剩余工作与项目列表。",
		Open: open.Get,
		OnOpenChange: func(shown bool, _ base.Reason) {
			if !shown {
				close()
			}
		},
		Style: dialogChrome(cx),
		Children: []core.Node{
			ui.ScrollView{
				Style:        ui.FillRest,
				ContentStyle: core.Style{Gap: 12, Padding: core.Edges{Right: 4}},
				Children: []core.Node{
					core.Show{When: loading, Then: func(*core.Scope) core.Node {
						return core.Text{Content: "正在读取我的概览…", TestID: "my-dashboard-loading", Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)}
					}},
					core.Show{When: func() bool { return errorMessage() != "" }, Then: func(cx *core.Scope) core.Node {
						return settingsError(cx, errorMessage, "my-dashboard-error")
					}},
					myDashboardSummary(cx, data),
					core.Dynamic(func(cx *core.Scope) core.Node {
						return myDashboardProjects(cx, data().Projects)
					}),
				},
			},
		},
		Footer: []core.Node{
			ui.Button{Text: "关闭", TestID: "close-my-dashboard", Variant: ui.ButtonOutline, OnPress: close},
		},
	}
}

func myDashboardSummary(cx *core.Scope, data func() domain.MyDashboard) core.Node {
	colors := ui.ColorsOf(cx)
	return settingsGroup(cx, []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 12, Wrap: core.Wrap}, Children: []core.Node{
			core.Text{ContentFunc: func() string { return data().Greeting }, Role: core.RoleHeader, Style: ui.TypeHeading},
			core.Text{ContentFunc: func() string { return data().Date }, Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)},
		}},
		core.Text{Content: "今天剩余工作总计", Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Muted)},
		core.View{Style: core.Style{Display: core.DisplayGrid, Gap: 8}, StyleFunc: func() core.Style {
			return core.Style{GridTemplateColumns: core.GridTracks("repeat(2, minmax(0, 1fr))")}
		}, Children: []core.Node{
			dashboardTile(cx, "我的任务", func() string { return fmt.Sprint(data().TaskCount) }, "my-task-count"),
			dashboardTile(cx, "我的 Bug", func() string { return fmt.Sprint(data().BugCount) }, "my-bug-count"),
			dashboardTile(cx, "我的研发需求", func() string { return fmt.Sprint(data().StoryCount) }, "my-story-count"),
			dashboardTile(cx, "已延期", func() string {
				if data().Overdue == "" {
					return "0"
				}
				return data().Overdue
			}, "my-overdue"),
		}},
	})
}

func dashboardTile(cx *core.Scope, label string, value func() string, testID string) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{Style: core.Style{Padding: core.All(12), Gap: 4}, StyleFunc: func() core.Style {
		return core.Style{Background: colors.Surface(), BorderWidth: 1, BorderColor: colors.Border(), CornerRadius: 10}
	}, Children: []core.Node{
		core.Text{Content: label, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
		core.Text{ContentFunc: value, TestID: testID, Style: ui.TypeHeading.Merge(core.Style{FontSize: 26, LineHeight: 30}), StyleFunc: ui.Colored(colors.Text)},
	}}
}

func myDashboardProjects(cx *core.Scope, projects []domain.DashboardProject) core.Node {
	colors := ui.ColorsOf(cx)
	rows := []core.Node{core.Text{Content: "项目列表", Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Text)}}
	if len(projects) == 0 {
		rows = append(rows, core.Text{Content: "暂无项目统计", Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)})
	}
	for _, project := range projects {
		project := project
		rows = append(rows, core.View{
			TestID: "my-project-" + project.Name,
			Style:  core.Style{Padding: core.All(10), Gap: 6},
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Surface(), BorderWidth: 1, BorderColor: colors.Border(), CornerRadius: 10}
			},
			Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8}, Children: []core.Node{
					core.Text{Content: project.Name, Style: ui.TypeLabel.Merge(core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}), MaxLines: 1},
					core.Text{Content: project.Status, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Accent)},
				}},
				core.Text{Content: fmt.Sprintf("负责人 %s · %s人 · 消耗 %s", project.Owner, project.People, project.Consumed), Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
				core.Text{Content: fmt.Sprintf("剩余需求 %d · 剩余任务 %d · 剩余 Bug %d", project.RemainingStory, project.RemainingTask, project.RemainingBug), Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
			},
		})
	}
	return settingsGroup(cx, rows)
}
