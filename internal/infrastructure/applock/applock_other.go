//go:build !windows

package applock

import (
	"errors"
	"os"
	"strconv"
	"strings"
)

// acquireOS 在非 Windows 平台用 O_EXCL 创建锁文件：创建成功即持锁。
// 持有进程崩溃会留下锁文件，因此仍按 PID 判断持有者是否存活后再回收。
func acquireOS(dir string) (func(), bool, error) {
	path := lockPath(dir)
	for attempt := 0; attempt < 2; attempt++ {
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			_, _ = file.WriteString(strconv.Itoa(os.Getpid()) + "\n")
			_ = file.Close()
			return releaseOnce(func() { _ = os.Remove(path) }), true, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, false, err
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil, false, readErr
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
