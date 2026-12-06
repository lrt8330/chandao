package main

import (
	"os"
	"path/filepath"
	"testing"

	"chandao/zentaotray/internal/ui"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// 测试进程的程序目录里没有安装程序留下的 Uninstall.exe：启动时的桌面图标检查
// 什么都不做，也不写「建过」标记，免得以后安装版被当成用户删过图标。
func TestRuntimeDesktopShortcutLeavesUninstalledBuildsAlone(t *testing.T) {
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		runtime := newWorkbenchRuntime(cx,
			core.NewSignalFunc(cx, ui.WorkbenchData{NeedsLogin: true}, nil),
			core.NewSignal(cx, ""), func() {})
		runtime.ensureDesktopShortcut()

		marker := filepath.Join(runtime.dataDir, "desktop-shortcut.created")
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Errorf("非安装版写了标记 %s（stat 错误 = %v）", marker, err)
		}
		return core.View{}
	})
}
