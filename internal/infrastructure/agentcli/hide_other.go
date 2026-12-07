//go:build !windows

package agentcli

import "os/exec"

// hideWindow 在别的平台上没有事可做。
func hideWindow(*exec.Cmd) {}
