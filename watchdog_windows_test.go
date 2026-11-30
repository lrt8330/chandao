//go:build windows

package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPanicReportAfterIgnoresCleanReports(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "clean.log"), []byte(`{"kind":"go"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if panicReportAfter(dir, time.Now().Add(-time.Minute)) {
		t.Fatal("clean crash header must not trigger a restart")
	}
	if err := os.WriteFile(filepath.Join(dir, "panic.log"), []byte("panic: boom"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !panicReportAfter(dir, time.Now().Add(-time.Minute)) {
		t.Fatal("panic report should trigger a restart")
	}
}

func TestTakeRestartSlotCapsRestartsPerWindow(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	for i := 0; i < watchdogMaxRestarts; i++ {
		if !takeRestartSlot(dir, now.Add(time.Duration(i)*time.Second)) {
			t.Fatalf("restart %d rejected before reaching the cap", i+1)
		}
	}
	if takeRestartSlot(dir, now.Add(time.Minute)) {
		t.Fatal("restart beyond the cap was allowed")
	}
	if !takeRestartSlot(dir, now.Add(watchdogRestartLimit+time.Minute)) {
		t.Fatal("old restarts should expire from the window")
	}
}
