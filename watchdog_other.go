//go:build !windows

package main

// 崩溃看护当前只在 Windows 安装版上启用。
func runWatchdogIfRequested([]string) bool { return false }

func startWatchdog(string) {}
