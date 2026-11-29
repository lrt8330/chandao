package applock

import (
	"os"
	"testing"
)

func TestAcquireReleaseAndSecondInstance(t *testing.T) {
	dir := t.TempDir()
	release, acquired, err := Acquire(dir)
	if err != nil {
		t.Fatalf("first Acquire: %v", err)
	}
	if !acquired {
		t.Fatal("first Acquire did not take the lock")
	}
	if _, acquired, _ := Acquire(dir); acquired {
		t.Fatal("second Acquire took a held lock")
	}
	release()
	if _, acquired, _ := Acquire(dir); !acquired {
		t.Fatal("lock not re-acquirable after release")
	}
}

func TestAcquireReclaimsStaleLockOfDeadProcess(t *testing.T) {
	dir := t.TempDir()
	stale := dir + "/app.lock"
	if err := os.WriteFile(stale, []byte("999999999\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, acquired, err := Acquire(dir)
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	if !acquired {
		t.Fatal("stale lock of a dead pid was not reclaimed")
	}
}

func TestAcquireHonoursLivePid(t *testing.T) {
	dir := t.TempDir()
	lock := dir + "/app.lock"
	if err := os.WriteFile(lock, []byte(itoa(os.Getpid())+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, acquired, _ := Acquire(dir); acquired {
		t.Fatal("lock of a live pid (this test process) was stolen")
	}
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	digits := ""
	for v > 0 {
		digits = string(rune('0'+v%10)) + digits
		v /= 10
	}
	return digits
}
