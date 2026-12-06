// Package desktopshortcut 保证安装版的桌面上有「禅道助手」图标。
//
// NSGo 的安装程序只在交互安装勾选「Create a desktop shortcut」时才建桌面图标，
// 静默安装（install.ps1、应用内更新、/S）一律不建，也没有配置项能改这个默认值。
// 所以由应用自己补：安装版启动时桌面没有图标就建一个指向本程序。用户手动删过
// 的不再建——「建过」记在数据目录的标记文件里，标记在、图标不在就是不想要。
package desktopshortcut

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// markerName 记着图标已经建过；与 autostart.optout 一样放在数据目录顶层，
// 跟禅道账号无关。
const markerName = "desktop-shortcut.created"

// Options 是一次 Ensure 的输入。
type Options struct {
	// DataDir 是放标记文件的应用数据目录。
	DataDir string
	// ExePath 是当前程序，图标指向它。
	ExePath string
	// Name 是图标文件名（不含 .lnk），与安装程序建的开始菜单图标同名。
	Name string
	// DesktopDir 指定桌面目录；留空用系统桌面（它可能被重定向到别的盘）。
	DesktopDir string
}

// Result 是 Ensure 做了什么。
type Result int

const (
	// ResultNone：出错，桌面没有改动。
	ResultNone Result = iota
	// ResultSkipped：不是安装版（程序目录里没有安装程序放的 Uninstall.exe），
	// 开发调试与测试进程不动桌面。
	ResultSkipped
	// ResultCreated：桌面上原来没有，已新建。
	ResultCreated
	// ResultRepaired：图标还指着上一次的安装位置，或者已经读不出来，已重建。
	ResultRepaired
	// ResultKept：图标已在且指向正确，没动。
	ResultKept
	// ResultUserRemoved：建过又被删了，尊重用户，不再建。
	ResultUserRemoved
)

// Ensure 按需补建桌面图标，并说明这次做了什么；出错时桌面没有改动。
func Ensure(opts Options) (Result, error) {
	if opts.DataDir == "" || opts.ExePath == "" || opts.Name == "" {
		return ResultNone, errors.New("desktopshortcut: 数据目录、程序路径与图标名不能为空")
	}
	if !installed(opts.ExePath) {
		return ResultSkipped, nil
	}
	exe, err := filepath.Abs(opts.ExePath)
	if err != nil {
		return ResultNone, err
	}
	desktop := opts.DesktopDir
	if desktop == "" {
		if desktop, err = systemDesktop(); err != nil {
			return ResultNone, err
		}
	}
	link := filepath.Join(desktop, opts.Name+".lnk")
	marker := filepath.Join(opts.DataDir, markerName)
	exists, err := fileExists(link)
	if err != nil {
		return ResultNone, err
	}
	if !exists {
		created, err := fileExists(marker)
		if err != nil {
			return ResultNone, err
		}
		if created {
			return ResultUserRemoved, nil
		}
		if err := writeShortcut(link, exe); err != nil {
			return ResultNone, err
		}
		return ResultCreated, writeMarker(marker, exe)
	}
	target, err := shortcutTarget(link)
	if err == nil && samePath(target, exe) {
		return ResultKept, writeMarker(marker, exe)
	}
	// 安装程序勾选建的图标也走到这里认领：以后用户删掉它，同样不再建。
	if err := writeShortcut(link, exe); err != nil {
		return ResultNone, err
	}
	return ResultRepaired, writeMarker(marker, exe)
}

// installed 只认安装版：安装程序总在程序旁边留一份 Uninstall.exe。
func installed(exe string) bool {
	_, err := os.Stat(filepath.Join(filepath.Dir(exe), "Uninstall.exe"))
	return err == nil
}

// samePath 与安装程序卸载时比对快捷方式目标的规则一致。
func samePath(a, b string) bool {
	return a != "" && strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

func fileExists(path string) (bool, error) {
	_, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func writeMarker(path, exe string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(exe+"\n"), 0o644)
}
