//go:build !windows

package main

import (
	"os/exec"
	"runtime"
)

// openDirectory 在文件管理器里打开一个目录。
func openDirectory(dir string) error {
	tool := "xdg-open"
	if runtime.GOOS == "darwin" {
		tool = "open"
	}
	command := exec.Command(tool, dir)
	if err := command.Start(); err != nil {
		return err
	}
	return command.Process.Release()
}
