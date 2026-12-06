//go:build windows

package agentflow

import (
	"context"
	"os/exec"
	"strconv"
	"syscall"
	"time"
)

// shellCommand 准备用 cmd.exe 执行一条命令。命令行自己拼成
// cmd.exe /S /C "<命令>"：/S 让 cmd 去掉最外层一对引号、把中间的内容原样当
// 命令，命令里再带引号也不会被拆坏（交给 Go 转义会变成 \" ，cmd 不认）。
func shellCommand(ctx context.Context, dir, command string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "cmd.exe")
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000, // CREATE_NO_WINDOW
		CmdLine:       `cmd.exe /S /C "` + command + `"`,
	}
	// 超时或被中断时连子进程一起结束：go test、npm 这类命令会再拉起别的进程，
	// 只结束 cmd.exe 的话它们还在跑，输出管道也关不掉。
	cmd.Cancel = func() error {
		return exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run()
	}
	cmd.WaitDelay = 5 * time.Second
	return cmd
}
