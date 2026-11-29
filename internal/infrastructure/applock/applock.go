// Package applock 提供单实例锁：锁文件记录持有进程 PID，二次启动检测到
// 存活实例即放弃（界面层负责把已有窗口带到前台）。
package applock

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// Acquire 尝试获取 dir/app.lock。返回：
//   - acquired=true：获得锁（release 由调用方在退出时调用，删除锁文件）
//   - acquired=false：已有存活实例持有锁（锁文件保留）
//
// 检测到过期锁（持有进程已不存在）时自动清理并重试一次。
func Acquire(dir string) (release func(), acquired bool, err error) {
	path := filepath.Join(dir, "app.lock")
	for attempt := 0; attempt < 2; attempt++ {
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			pid := os.Getpid()
			_, _ = file.WriteString(fmt.Sprintf("%d\n", pid))
			_ = file.Close()
			var once sync.Once
			return func() {
				once.Do(func() { _ = os.Remove(path) })
			}, true, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, false, fmt.Errorf("create lock %s: %w", path, err)
		}
		// 锁文件已存在：读取 PID，判断持有者是否存活。
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil, false, fmt.Errorf("read lock %s: %w", path, readErr)
		}
		pid, parseErr := strconv.Atoi(strings.TrimSpace(string(data)))
		if parseErr != nil || !processAlive(pid) {
			// 过期锁：清理后重试一次。
			_ = os.Remove(path)
			continue
		}
		return nil, false, nil
	}
	return nil, false, nil
}
