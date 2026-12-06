package agentflow

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func sampleRecord(id string, at time.Time) Record {
	return Record{
		ID: id, ItemKey: "bug:312151", ItemType: "bug", ItemID: "312151", Title: "加法算成了减法",
		Stage: StagePlanReview, CreatedAt: at, UpdatedAt: at,
		Report: Report{Sections: map[string]string{"问题": "期望 3，得到 -1"}},
		Steps:  []Step{{Seq: 1, Name: "investigate", Label: "梳理"}},
	}
}

func TestStoreSaveAndList(t *testing.T) {
	store := Store{Root: t.TempDir()}
	base := time.Date(2026, 12, 6, 10, 0, 0, 0, time.Local)
	older := sampleRecord("20261206-090000", base)
	newer := sampleRecord("20261206-100000", base.Add(time.Hour))
	if err := store.Save(&newer); err != nil {
		t.Fatal(err)
	}
	if err := store.Save(&older); err != nil {
		t.Fatal(err)
	}
	if newer.Dir != filepath.Join(store.Root, "bug-312151", "20261206-100000") {
		t.Errorf("记录目录不对：%s", newer.Dir)
	}
	if _, err := os.Stat(filepath.Join(newer.Dir, "flow.json")); err != nil {
		t.Errorf("flow.json 没有落盘：%v", err)
	}
	records, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 || records[0].ID != "20261206-100000" || records[1].ID != "20261206-090000" {
		t.Fatalf("应当按更新时间从新到旧读回两条：%+v", records)
	}
	if records[0].Dir == "" || records[0].ItemKey != "bug:312151" || records[0].Report.Section("问题") == "" || len(records[0].Steps) != 1 {
		t.Errorf("读回的记录缺字段：%+v", records[0])
	}
	// 临时文件不留在记录目录里。
	entries, _ := os.ReadDir(records[0].Dir)
	if len(entries) != 1 {
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		t.Errorf("记录目录里应当只有 flow.json，实际 %v", names)
	}
}

func TestStoreListIgnoresJunkAndMissingRoot(t *testing.T) {
	root := t.TempDir()
	_ = os.MkdirAll(filepath.Join(root, "bug-1", "20261206-100000"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "bug-1", "20261206-100000", "flow.json"), []byte("{bad json"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "bug-2", "notes.txt"), []byte("x"), 0o644)
	_ = os.MkdirAll(filepath.Join(root, "flow.json"), 0o755)
	records, err := Store{Root: root}.List()
	if err != nil || len(records) != 0 {
		t.Errorf("残缺的记录应当被跳过：%v %+v", err, records)
	}
	records, err = Store{Root: filepath.Join(root, "nope")}.List()
	if err != nil || len(records) != 0 {
		t.Errorf("目录还不存在时应当返回空：%v %+v", err, records)
	}
	if err := (Store{Root: root}).Save(&Record{}); err == nil {
		t.Error("没有编号的记录不应当落盘")
	}
}

func TestStoreTimelineAndFiles(t *testing.T) {
	store := Store{Root: t.TempDir()}
	record := sampleRecord("20261206-100000", time.Now())
	at := time.Date(2026, 12, 6, 10, 0, 1, 0, time.Local)
	if err := store.Append(record, Event{At: at, Actor: "user", Event: "start", Detail: "加法算成了减法"}); err != nil {
		t.Fatal(err)
	}
	if err := store.Append(record, Event{At: at.Add(time.Second), Actor: "cli", Event: "investigate_start"}); err != nil {
		t.Fatal(err)
	}
	events, err := store.Timeline(record)
	if err != nil || len(events) != 2 || events[0].Event != "start" || events[0].Detail != "加法算成了减法" || events[1].At.Sub(events[0].At) != time.Second {
		t.Errorf("时间线读回不对：%v %+v", err, events)
	}
	if events, err := store.Timeline(sampleRecord("20261206-110000", time.Now())); err != nil || len(events) != 0 {
		t.Errorf("还没有时间线时应当返回空：%v %+v", err, events)
	}

	if err := store.Write(record, "steps/01-investigate.output.txt", []byte("第一次")); err != nil {
		t.Fatal(err)
	}
	// 再写一次覆盖旧内容。
	if err := store.Write(record, "steps/01-investigate.output.txt", []byte("第二次")); err != nil {
		t.Fatal(err)
	}
	data, err := store.Read(record, "steps/01-investigate.output.txt")
	if err != nil || string(data) != "第二次" {
		t.Errorf("写回读不对：%v %q", err, data)
	}
	if _, err := store.Read(record, "nope.txt"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("读不存在的文件应当报不存在：%v", err)
	}
}

func TestStoreRejectsPathsOutsideRecordDir(t *testing.T) {
	store := Store{Root: t.TempDir()}
	record := sampleRecord("20261206-100000", time.Now())
	for _, rel := range []string{"../../escape.txt", "steps/../../../escape.txt", "..\\..\\escape.txt"} {
		if _, err := store.Abs(record, rel); err == nil {
			t.Errorf("%q 应当被拒绝", rel)
		}
		if err := store.Write(record, rel, []byte("x")); err == nil {
			t.Errorf("%q 不应当写得进去", rel)
		}
	}
	if abs, err := store.Abs(record, "verify/final.txt"); err != nil || !strings.HasSuffix(abs, string(os.PathSeparator)+"verify"+string(os.PathSeparator)+"final.txt") {
		t.Errorf("记录目录里的相对路径应当放行：%v %s", err, abs)
	}
}
