package main

import (
	"bufio"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"chandao/zentaotray/internal/infrastructure/appdir"
	"chandao/zentaotray/internal/ui"
)

const (
	logTailApp         = 300
	logTailWatchdog    = 200
	logTailCrashes     = 40
	maxLogEntries      = 500
	logEntryTimeLayout = "2006-01-02 15:04:05.000"
)

// loadLogs 汇总应用日志、看护日志与崩溃报告，按时间倒序交给界面。
func (r *workbenchRuntime) loadLogs(done func([]ui.LogEntryView, string)) {
	go func() {
		defer r.guardPanic("读取日志")
		entries := make([]ui.LogEntryView, 0, maxLogEntries)
		logDir := filepath.Join(r.dataDir, "logs")
		entries = append(entries, tailLogEntries(filepath.Join(logDir, "app.log"), "应用", logTailApp)...)
		entries = append(entries, tailLogEntries(filepath.Join(logDir, "watchdog.log"), "看护", logTailWatchdog)...)
		entries = append(entries, crashEntries(logTailCrashes)...)
		sort.SliceStable(entries, func(i, j int) bool {
			return logEntryTime(entries[i]).After(logEntryTime(entries[j]))
		})
		if len(entries) > maxLogEntries {
			entries = entries[:maxLogEntries]
		}
		r.cx.Post(func() { done(entries, "") })
	}()
}

func tailLogEntries(path, source string, limit int) []ui.LogEntryView {
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	lines := make([]string, 0, limit)
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
		if len(lines) > limit*2 {
			lines = append(lines[:0], lines[len(lines)-limit:]...)
		}
	}
	if len(lines) > limit {
		lines = lines[len(lines)-limit:]
	}
	entries := make([]ui.LogEntryView, 0, len(lines))
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		entry := ui.LogEntryView{Source: source, Message: line}
		if fields := strings.SplitN(line, " ", 3); len(fields) == 3 {
			stamp := fields[0] + " " + fields[1]
			if !logStampValid(stamp) {
				entries = append(entries, entry)
				continue
			}
			entry.Time = stamp
			rest := fields[2]
			if level, message, ok := strings.Cut(rest, " "); ok {
				entry.Level = level
				entry.Message = message
			} else {
				entry.Level = rest
				entry.Message = ""
			}
		}
		entries = append(entries, entry)
	}
	return entries
}

func logStampValid(stamp string) bool {
	for _, layout := range []string{logEntryTimeLayout, "2006-01-02 15:04:05"} {
		if _, err := time.ParseInLocation(layout, stamp, time.Local); err == nil {
			return true
		}
	}
	return false
}

func crashEntries(limit int) []ui.LogEntryView {
	dir := appdir.CrashDir()
	if dir == "" {
		return nil
	}
	items, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	type report struct {
		name string
		at   time.Time
	}
	reports := make([]report, 0, len(items))
	for _, item := range items {
		if item.IsDir() || !strings.HasSuffix(strings.ToLower(item.Name()), ".log") {
			continue
		}
		info, err := item.Info()
		if err != nil {
			continue
		}
		reports = append(reports, report{name: item.Name(), at: info.ModTime()})
	}
	sort.Slice(reports, func(i, j int) bool { return reports[i].at.After(reports[j].at) })
	if len(reports) > limit {
		reports = reports[:limit]
	}
	entries := make([]ui.LogEntryView, 0, len(reports))
	for _, item := range reports {
		data, err := os.ReadFile(filepath.Join(dir, item.name))
		if err != nil || !strings.Contains(string(data), "panic:") {
			continue
		}
		message := panicLine(string(data))
		if message == "" {
			continue
		}
		entries = append(entries, ui.LogEntryView{
			Time: item.at.Format("2006-01-02 15:04:05"), Level: "PANIC", Source: "崩溃",
			Message: item.name + ": " + message,
		})
	}
	return entries
}

func panicLine(report string) string {
	for _, line := range strings.Split(report, "\n") {
		if strings.Contains(line, "panic:") {
			return strings.TrimSpace(line)
		}
	}
	return ""
}

func logEntryTime(entry ui.LogEntryView) time.Time {
	for _, layout := range []string{logEntryTimeLayout, "2006-01-02 15:04:05"} {
		if parsed, err := time.ParseInLocation(layout, entry.Time, time.Local); err == nil {
			return parsed
		}
	}
	return time.Time{}
}
