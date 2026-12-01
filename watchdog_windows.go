//go:build windows

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"chandao/zentaotray/internal/infrastructure/appdir"
)

const (
	watchdogFlag         = "--watchdog"
	watchdogPIDFlag      = "--watchdog-pid="
	watchdogDataFlag     = "--watchdog-data="
	watchdogMaxRestarts  = 3
	watchdogRestartLimit = 10 * time.Minute
	watchdogRestartDelay = 2 * time.Second
)

// runWatchdogIfRequested 在子进程模式里等待主进程退出并按需重启；正常启动
// 返回 false，继续走界面初始化。
func runWatchdogIfRequested(args []string) bool {
	requested := false
	pid, dataDir := 0, ""
	for _, arg := range args {
		switch {
		case arg == watchdogFlag:
			requested = true
		case strings.HasPrefix(arg, watchdogPIDFlag):
			pid, _ = strconv.Atoi(strings.TrimPrefix(arg, watchdogPIDFlag))
		case strings.HasPrefix(arg, watchdogDataFlag):
			dataDir = strings.TrimPrefix(arg, watchdogDataFlag)
		}
	}
	if !requested {
		return false
	}
	if pid <= 0 || dataDir == "" {
		return true
	}
	runWatchdog(pid, dataDir)
	return true
}

// startWatchdog 为当前进程拉起一个脱离会话的看护进程；测试进程与看护进程
// 自身不再重复拉起。
func startWatchdog(dataDir string) {
	if runningUnderTest() || dataDir == "" {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	command := exec.Command(exe, watchdogFlag,
		watchdogPIDFlag+strconv.Itoa(os.Getpid()),
		watchdogDataFlag+dataDir)
	command.Dir = filepath.Dir(exe)
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x00000008 | 0x00000200}
	if err := command.Start(); err != nil {
		watchdogLog(dataDir, "启动看护进程失败: %v", err)
	}
}

func runningUnderTest() bool {
	name := strings.ToLower(filepath.Base(os.Args[0]))
	return strings.HasSuffix(name, ".test") || strings.HasSuffix(name, ".test.exe")
}

func runWatchdog(pid int, dataDir string) {
	started := time.Now()
	handle, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		watchdogLog(dataDir, "无法打开进程 %d: %v", pid, err)
		return
	}
	defer windows.CloseHandle(handle)
	if _, err := windows.WaitForSingleObject(handle, windows.INFINITE); err != nil {
		watchdogLog(dataDir, "等待进程 %d 失败: %v", pid, err)
		return
	}
	var exitCode uint32
	if err := windows.GetExitCodeProcess(handle, &exitCode); err != nil {
		watchdogLog(dataDir, "读取进程 %d 退出码失败: %v", pid, err)
		return
	}
	crashDir := appdir.CrashDir()
	if crashDir == "" || !panicReportAfter(crashDir, started) {
		watchdogLog(dataDir, "进程退出 code=%d，未见 panic 报告，不重启", exitCode)
		return
	}
	if !takeRestartSlot(dataDir, time.Now()) {
		watchdogLog(dataDir, "进程退出 code=%d，10 分钟内已重启 %d 次，停止自启", exitCode, watchdogMaxRestarts)
		return
	}
	exe, err := os.Executable()
	if err != nil {
		watchdogLog(dataDir, "定位可执行文件失败: %v", err)
		return
	}
	watchdogLog(dataDir, "检测到崩溃 code=%d，%s 后重启", exitCode, watchdogRestartDelay)
	time.Sleep(watchdogRestartDelay)
	command := exec.Command(exe)
	command.Dir = filepath.Dir(exe)
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: false, CreationFlags: 0x00000008}
	if err := command.Start(); err != nil {
		watchdogLog(dataDir, "重启失败: %v", err)
	}
}

// panicReportAfter 只看看护开始之后新写入且包含 panic 的崩溃报告；安装器强
// 制结束进程产生的空报告不会触发重启。
func panicReportAfter(dir string, since time.Time) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.ModTime().Before(since.Add(-2*time.Second)) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			continue
		}
		if bytes.Contains(data, []byte("panic:")) {
			return true
		}
	}
	return false
}

type watchdogBudget struct {
	Restarts []time.Time `json:"restarts"`
}

// takeRestartSlot 在 10 分钟窗口内最多放行 3 次重启，防止崩溃循环。
func takeRestartSlot(dataDir string, now time.Time) bool {
	path := filepath.Join(dataDir, "watchdog.json")
	var budget watchdogBudget
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &budget)
	}
	kept := budget.Restarts[:0]
	for _, at := range budget.Restarts {
		if now.Sub(at) < watchdogRestartLimit {
			kept = append(kept, at)
		}
	}
	if len(kept) >= watchdogMaxRestarts {
		return false
	}
	budget.Restarts = append(kept, now)
	data, err := json.Marshal(budget)
	if err != nil {
		return false
	}
	temp := path + ".tmp"
	if err := os.WriteFile(temp, data, 0o600); err != nil {
		return false
	}
	return os.Rename(temp, path) == nil
}

func watchdogLog(dataDir, format string, args ...any) {
	path := filepath.Join(dataDir, "logs", "watchdog.log")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer file.Close()
	fmt.Fprintf(file, "%s %s\n", time.Now().Format("2006-01-02 15:04:05.000"), fmt.Sprintf(format, args...))
}
