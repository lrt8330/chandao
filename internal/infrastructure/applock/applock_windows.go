//go:build windows

package applock

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32         = windows.NewLazySystemDLL("kernel32.dll")
	procCreateMutexW = kernel32.NewProc("CreateMutexW")
)

// mutexName 按数据目录派生互斥体名：同一数据目录的实例互斥，不同数据目录
// （例如便携版与安装版）互不影响。Local\ 命名空间按登录会话隔离。
func mutexName(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = dir
	}
	sum := sha256.Sum256([]byte(strings.ToLower(abs)))
	return `Local\dev.chandao.zentaotray.lock.` + hex.EncodeToString(sum[:8])
}

// acquireOS 用命名互斥体实现单实例判定：互斥体对象只要还有句柄打开就存在，
// 第二个实例创建同名互斥体会拿到 ERROR_ALREADY_EXISTS。进程崩溃时句柄由内核
// 回收，既没有「过期锁」需要清理，也不存在两个实例互删对方锁的竞态，更不会
// 因为 PID 被复用而误判。
func acquireOS(dir string) (func(), bool, error) {
	name, err := windows.UTF16PtrFromString(mutexName(dir))
	if err != nil {
		return nil, false, err
	}
	handle, _, callErr := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(name)))
	if handle == 0 {
		return nil, false, fmt.Errorf("create single-instance mutex: %w", callErr)
	}
	if callErr == windows.ERROR_ALREADY_EXISTS {
		_ = windows.CloseHandle(windows.Handle(handle))
		return nil, false, nil
	}
	// 锁文件只用于排障：记录持有者 PID，不参与判定也不加锁，进程运行期间
	// 它仍可被删除或覆盖。
	writeOwnerFile(dir)
	return releaseOnce(func() {
		_ = windows.CloseHandle(windows.Handle(handle))
	}), true, nil
}

// writeOwnerFile 尽力把当前 PID 写进 app.lock；失败不影响持锁。
func writeOwnerFile(dir string) {
	file, err := os.OpenFile(lockPath(dir), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer file.Close()
	writeOwner(file)
}
