package ui

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/datatable"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

type logFilter string

const (
	logFilterAll      logFilter = "all"
	logFilterApp      logFilter = "app"
	logFilterWatchdog logFilter = "watchdog"
	logFilterCrash    logFilter = "crash"
)

func logsDialog(cx *core.Scope, open *core.Signal[bool], load func(func([]LogEntryView, string)), toaster *ui.Toaster) core.Node {
	colors := ui.ColorsOf(cx)
	entries := core.NewSignal(cx, &[]LogEntryView{})
	loading := core.NewSignal(cx, false)
	errMessage := core.NewSignal(cx, "")
	filter := core.NewSignal(cx, logFilterAll)
	level := core.NewSignal(cx, "all")
	query := core.NewSignal(cx, "")
	filtered := func() []LogEntryView {
		value := entries.Get()
		if value == nil {
			return nil
		}
		wantSource := filter.Get()
		wantLevel := strings.ToUpper(strings.TrimSpace(level.Get()))
		wantText := strings.ToLower(strings.TrimSpace(query.Get()))
		out := make([]LogEntryView, 0, len(*value))
		for _, entry := range *value {
			if wantSource != logFilterAll && logFilterFor(entry.Source) != wantSource {
				continue
			}
			if wantLevel != "ALL" && strings.ToUpper(strings.TrimSpace(entry.Level)) != wantLevel {
				continue
			}
			if wantText != "" && !strings.Contains(strings.ToLower(entry.Time+" "+entry.Source+" "+entry.Level+" "+entry.Message), wantText) {
				continue
			}
			out = append(out, entry)
		}
		return out
	}
	refresh := func() {
		if load == nil {
			errMessage.Set("当前版本不支持读取日志。")
			return
		}
		loading.Set(true)
		errMessage.Set("")
		load(func(list []LogEntryView, message string) {
			loading.Set(false)
			if message != "" {
				errMessage.Set(message)
				return
			}
			entries.Set(&list)
		})
	}
	loaded := false
	cx.Effect(func() {
		if open.Get() && !loaded {
			loaded = true
			refresh()
		}
		if !open.Get() {
			loaded = false
		}
	})
	columns := func() []datatable.Column {
		return []datatable.Column{
			{Key: "time", Title: "时间", Width: 160, Fixed: true},
			{Key: "level", Title: "级别", Width: 80},
			{Key: "source", Title: "来源", Width: 80},
			{Key: "message", Title: "内容", Width: 560, MinWidth: 240},
		}
	}
	return ui.Dialog{
		TestID: "logs-dialog", Title: "运行日志", Label: "运行日志",
		Open: open.Get,
		OnOpenChange: func(shown bool, _ base.Reason) {
			if !shown {
				open.Set(false)
			}
		},
		StyleFunc: func() core.Style {
			window := cx.Env().Window()
			width := min(core.Points(1000), max(core.Points(360), window.Width-80))
			height := min(core.Points(660), max(core.Points(360), window.Height-80))
			return dialogChrome(cx).Merge(core.Style{Width: core.Pt(width), Height: core.Pt(height)})
		},
		Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 12, Wrap: core.Wrap}, Children: []core.Node{
				ui.Tabs[logFilter]{
					Label: "日志来源", Value: filter.Get, OnChange: filter.Set,
					Options: []ui.Option[logFilter]{
						{Value: logFilterAll, Label: "全部", TestID: "logs-filter-all"},
						{Value: logFilterApp, Label: "应用", TestID: "logs-filter-app"},
						{Value: logFilterWatchdog, Label: "看护", TestID: "logs-filter-watchdog"},
						{Value: logFilterCrash, Label: "崩溃", TestID: "logs-filter-crash"},
					},
				},
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
					core.Text{ContentFunc: func() string { return fmt.Sprintf("%d 条", len(filtered())) }, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
					ui.Button{Text: "刷新", TestID: "logs-refresh", Variant: ui.ButtonOutline, Icon: lucide.RefreshCw, OnPress: refresh},
				}},
			}},
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, Wrap: core.Wrap}, Children: []core.Node{
				ui.Tabs[string]{
					Label: "日志级别", Value: level.Get, OnChange: level.Set,
					Options: []ui.Option[string]{
						{Value: "all", Label: "全部级别", TestID: "logs-level-all"},
						{Value: "INFO", Label: "INFO", TestID: "logs-level-info"},
						{Value: "WARN", Label: "WARN", TestID: "logs-level-warn"},
						{Value: "ERROR", Label: "ERROR", TestID: "logs-level-error"},
						{Value: "PANIC", Label: "PANIC", TestID: "logs-level-panic"},
					},
				},
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}, Children: []core.Node{
					ui.Input{TestID: "logs-query", Placeholder: "筛选关键字：事项、错误、时间", Value: query.Get, OnChange: query.Set,
						ReturnKeyType: core.ReturnKeySearch, Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}},
					ui.Button{Text: "清除筛选", TestID: "logs-query-clear", Variant: ui.ButtonGhost,
						Disabled: func() bool { return strings.TrimSpace(query.Get()) == "" },
						OnPress:  func() { query.Set("") }},
				}},
			}},
			core.Show{When: loading.Get, Then: func(*core.Scope) core.Node {
				return core.Text{Content: "正在读取日志…", TestID: "logs-loading", Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)}
			}},
			core.Show{When: func() bool { return errMessage.Get() != "" }, Then: func(cx *core.Scope) core.Node {
				return settingsError(cx, errMessage.Get, "logs-error")
			}},
			datatable.DataTable{
				TestID: "logs-table", Label: "运行日志列表",
				Columns: columns, RowCount: func() int { return len(filtered()) },
				RowHeight: 30, FontSize: 12, NoRowHeader: true,
				Text: func(row, column int) string {
					list := filtered()
					if row < 0 || row >= len(list) {
						return ""
					}
					entry := list[row]
					switch column {
					case 0:
						return entry.Time
					case 1:
						return entry.Level
					case 2:
						return entry.Source
					case 3:
						return entry.Message
					}
					return ""
				},
				CellTooltip: func(row, column int) string {
					list := filtered()
					if row < 0 || row >= len(list) {
						return ""
					}
					return clipLogText(list[row].Message, 600)
				},
				Styles: func() datatable.Styles {
					styles := myDashboardTableStyles(colors)
					styles.CellTooltip = core.Style{
						Padding: core.Symmetric(6, 8), Width: core.Pt(520), MaxWidth: core.Pt(520),
						Background: colors.Surface(), BorderWidth: 1, BorderColor: colors.Border(),
						CornerRadius: 8, Color: colors.Text(), FontSize: 12, LineHeight: 18,
					}
					return styles
				}(),
				Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinHeight: core.Pt(0), BorderWidth: 1, BorderColor: colors.Border(), CornerRadius: 10},
				Empty: core.Text{Content: "暂无日志", Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)},
				OnRowPress: func(press datatable.Press) {
					list := filtered()
					if toaster == nil || press.Row < 0 || press.Row >= len(list) {
						return
					}
					entry := list[press.Row]
					cx.SetClipboard(entry.Time + " " + entry.Level + " " + entry.Source + " " + entry.Message)
					showFeedback(toaster, ui.ToastSuccess, "已复制日志", "可粘贴给开发排查")
				},
			},
		},
		Footer: []core.Node{
			ui.Button{Text: "关闭", TestID: "close-logs", Variant: ui.ButtonOutline, OnPress: func() { open.Set(false) }},
		},
	}
}

func clipLogText(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit]) + "…"
}

func logFilterFor(source string) logFilter {
	switch source {
	case "应用":
		return logFilterApp
	case "看护":
		return logFilterWatchdog
	case "崩溃":
		return logFilterCrash
	}
	return logFilterAll
}
