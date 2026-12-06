//go:build !windows

package desktopshortcut

import "errors"

// 桌面图标只在 Windows 安装版上建；别的平台没有安装程序，Ensure 走不到这里。
var errUnsupported = errors.New("desktopshortcut: 桌面图标只在 Windows 上创建")

func systemDesktop() (string, error)             { return "", errUnsupported }
func writeShortcut(file, target string) error    { return errUnsupported }
func shortcutTarget(file string) (string, error) { return "", errUnsupported }
