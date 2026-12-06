//go:build windows

package main

import "os/exec"

// openDirectory 在资源管理器里打开一个目录。
func openDirectory(dir string) error {
	// explorer 即使打开成功退出码也是 1，所以不等它，只管能不能启动。
	command := exec.Command("explorer.exe", dir)
	if err := command.Start(); err != nil {
		return err
	}
	return command.Process.Release()
}
