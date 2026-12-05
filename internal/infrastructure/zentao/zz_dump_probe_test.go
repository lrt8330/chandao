package zentao

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"chandao/zentaotray/internal/domain"
)

// 临时排障用：对 CHANDAO_DUMP_PROBE 目录里的真实页面逐个跑解析器并打印结果。
// 页面里的链接是相对路径，CHANDAO_DUMP_BASE 只影响同源校验用的基准地址。
func TestZZDumpProbe(t *testing.T) {
	dir := os.Getenv("CHANDAO_DUMP_PROBE")
	if dir == "" {
		t.Skip("CHANDAO_DUMP_PROBE not set")
	}
	base := os.Getenv("CHANDAO_DUMP_BASE")
	if base == "" {
		base = "http://zentao.example.invalid/biz/"
	}
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		body, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			continue
		}
		name := entry.Name()
		t.Logf("===== %s (%d bytes)", name, len(body))
		probes := []struct {
			label string
			run   func() ([]domain.Item, int, error)
		}{
			{"ParseAssignedTasks", func() ([]domain.Item, int, error) { i, e := ParseAssignedTasks(body, base+"x.html"); return i, 0, e }},
			{"ParseAssignedTasksWithFinished", func() ([]domain.Item, int, error) {
				i, e := ParseAssignedTasksWithFinished(body, base+"x.html")
				return i, 0, e
			}},
			{"ParseAssignedBugs", func() ([]domain.Item, int, error) { i, e := ParseAssignedBugs(body, base+"x.html"); return i, 0, e }},
			{"ParseAssignedBugsWithFinished", func() ([]domain.Item, int, error) {
				i, e := ParseAssignedBugsWithFinished(body, base+"x.html")
				return i, 0, e
			}},
			{"ParseAssignedStoriesWithFinished", func() ([]domain.Item, int, error) {
				i, e := ParseAssignedStoriesWithFinished(body, base+"x.html")
				return i, 0, e
			}},
			{"ParseMyWorkTasks", func() ([]domain.Item, int, error) { i, e := ParseMyWorkTasks(body, base+"x.html"); return i, 0, e }},
			{"ParseMyWorkBugs", func() ([]domain.Item, int, error) { i, e := ParseMyWorkBugs(body, base+"x.html"); return i, 0, e }},
			{"ParseMyWorkStories", func() ([]domain.Item, int, error) { i, e := ParseMyWorkStories(body, base+"x.html"); return i, 0, e }},
		}
		for _, probe := range probes {
			items, _, err := probe.run()
			switch {
			case err == nil:
				t.Logf("  %-30s OK  rows=%d", probe.label, len(items))
			case errors.Is(err, ErrPaginationRequired):
				t.Logf("  %-30s OK(page) rows=%d", probe.label, len(items))
			default:
				t.Logf("  %-30s ERR %v", probe.label, err)
			}
		}
		total, err := AssignedPageTotal(body)
		t.Logf("  AssignedPageTotal = %d, %v", total, err)
		_ = domain.ItemBug
	}
}
