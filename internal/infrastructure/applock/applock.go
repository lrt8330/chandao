// Package applock 提供单实例锁。
//
// 判定「是否已有实例在运行」由操作系统级独占锁负责（Windows: LockFileEx，
// 其他平台: O_EXCL 文件锁）：锁随进程退出自动释放，不存在「先判断、再创建」
// 之间的竞态，也不会因为 PID 被复用而误判。锁文件里的 PID 只用于诊断。
package applock

import (
	"os"
	"path/filepath"
	"strconv"
	"sync"
)

// lockFileName 是数据目录下的锁文件名。
const lockFileName = "app.lock"

// Acquire 尝试获取 dir 下的单实例锁。返回：
//   - acquired=true：获得锁，release 由调用方在退出时调用；
//   - acquired=false：已有存活实例持有锁。
func Acquire(dir string) (release func(), acquired bool, err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, false, err
	}
	return acquireOS(dir)
}

// lockPath 返回锁文件路径。
func lockPath(dir string) string {
	return filepath.Join(dir, lockFileName)
}

// writeOwner 把当前进程号写进已持锁的文件，供排障时确认持有者。
// 写入失败不影响持锁语义。
func writeOwner(file *os.File) {
	if err := file.Truncate(0); err != nil {
		return
	}
	if _, err := file.WriteAt([]byte(strconv.Itoa(os.Getpid())+"\n"), 0); err != nil {
		return
	}
}

// releaseOnce 把「解锁 + 关文件」包装成幂等的 release。
func releaseOnce(unlock func()) func() {
	var once sync.Once
	return func() { once.Do(unlock) }
}
