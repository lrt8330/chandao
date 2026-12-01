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
	secondRelease, acquired, err := Acquire(dir)
	if err != nil {
		t.Fatalf("re-Acquire: %v", err)
	}
	if !acquired {
		t.Fatal("lock not re-acquirable after release")
	}
	// 持锁期间锁文件被内核锁住，Windows 上无法删除，必须在清理前释放。
	secondRelease()
}

func TestAcquireReclaimsStaleLockOfDeadProcess(t *testing.T) {
	dir := t.TempDir()
	stale := dir + "/app.lock"
	if err := os.WriteFile(stale, []byte("999999999\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	release, acquired, err := Acquire(dir)
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	if !acquired {
		t.Fatal("stale lock of a dead pid was not reclaimed")
	}
	release()
}

// TestAcquireIgnoresStalePidOfReusedProcess 锁文件里残留的 PID 只作诊断：
// 判定单实例靠操作系统独占锁，因此 PID 被别的进程复用不会误判成「已有
// 实例在运行」而拒绝启动。
func TestAcquireIgnoresStalePidOfReusedProcess(t *testing.T) {
	dir := t.TempDir()
	lock := dir + "/app.lock"
	if err := os.WriteFile(lock, []byte(itoa(os.Getpid())+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	release, acquired, err := Acquire(dir)
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	if !acquired {
		t.Fatal("无人持锁时，残留 PID 不应阻止获取锁")
	}
	release()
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
