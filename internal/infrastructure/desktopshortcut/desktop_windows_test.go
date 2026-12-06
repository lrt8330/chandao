//go:build windows

package desktopshortcut

import (
	"os"
	"path/filepath"
	"testing"
)

// newInstall 造出一个「安装目录」：程序旁边有安装程序留下的 Uninstall.exe，
// 再配上独立的数据目录与桌面目录，不碰真实的桌面。
func newInstall(t *testing.T) (opts Options, link, marker string) {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "Programs", "禅道助手")
	data := filepath.Join(root, "data")
	desktop := filepath.Join(root, "Desktop")
	for _, folder := range []string{dir, data, desktop} {
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	exe := filepath.Join(dir, "禅道助手.exe")
	for _, name := range []string{exe, filepath.Join(dir, "Uninstall.exe")} {
		if err := os.WriteFile(name, []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	opts = Options{DataDir: data, ExePath: exe, Name: "禅道助手", DesktopDir: desktop}
	return opts, filepath.Join(desktop, "禅道助手.lnk"), filepath.Join(data, markerName)
}

func ensure(t *testing.T, opts Options) Result {
	t.Helper()
	result, err := Ensure(opts)
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	return result
}

func assertTarget(t *testing.T, link, exe string) {
	t.Helper()
	target, err := shortcutTarget(link)
	if err != nil {
		t.Fatalf("读快捷方式 %s: %v", link, err)
	}
	if !samePath(target, exe) {
		t.Fatalf("快捷方式指向 %q，应为 %q", target, exe)
	}
}

func TestEnsureCreatesThenKeepsThenHonoursRemoval(t *testing.T) {
	opts, link, marker := newInstall(t)

	if result := ensure(t, opts); result != ResultCreated {
		t.Fatalf("首次结果 = %v，应为 ResultCreated", result)
	}
	assertTarget(t, link, opts.ExePath)
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("建过标记没有写入: %v", err)
	}

	if result := ensure(t, opts); result != ResultKept {
		t.Fatalf("第二次结果 = %v，应为 ResultKept", result)
	}

	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if result := ensure(t, opts); result != ResultUserRemoved {
		t.Fatalf("用户删掉后结果 = %v，应为 ResultUserRemoved", result)
	}
	if _, err := os.Stat(link); !os.IsNotExist(err) {
		t.Fatalf("用户删掉的图标又被建回来了（stat 错误 = %v）", err)
	}
}

// 用户删过图标后升级到新的安装位置：标记还在，照样不建。
func TestEnsureDoesNotResurrectAfterRelocation(t *testing.T) {
	opts, link, _ := newInstall(t)
	ensure(t, opts)
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	opts.ExePath = filepath.Join(filepath.Dir(filepath.Dir(opts.ExePath)), "禅道助手-新", "禅道助手.exe")
	if err := os.MkdirAll(filepath.Dir(opts.ExePath), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{opts.ExePath, filepath.Join(filepath.Dir(opts.ExePath), "Uninstall.exe")} {
		if err := os.WriteFile(name, []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if result := ensure(t, opts); result != ResultUserRemoved {
		t.Fatalf("换了安装位置后结果 = %v，应为 ResultUserRemoved", result)
	}
}

// 安装位置变了（重装到别的目录），桌面上还留着指向上一个位置的图标：改指过来。
func TestEnsureRepairsShortcutToPreviousLocation(t *testing.T) {
	opts, link, marker := newInstall(t)
	previous := filepath.Join(filepath.Dir(filepath.Dir(opts.ExePath)), "旧位置", "禅道助手.exe")
	if err := writeShortcut(link, previous); err != nil {
		t.Fatalf("预置旧图标: %v", err)
	}

	if result := ensure(t, opts); result != ResultRepaired {
		t.Fatalf("结果 = %v，应为 ResultRepaired", result)
	}
	assertTarget(t, link, opts.ExePath)
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("建过标记没有写入: %v", err)
	}
}

// 安装程序勾选建的图标：应用认领它（记下「建过」），之后用户删掉同样不再建。
func TestEnsureClaimsInstallerShortcut(t *testing.T) {
	opts, link, marker := newInstall(t)
	if err := writeShortcut(link, opts.ExePath); err != nil {
		t.Fatalf("预置安装程序建的图标: %v", err)
	}

	if result := ensure(t, opts); result != ResultKept {
		t.Fatalf("结果 = %v，应为 ResultKept", result)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("建过标记没有写入: %v", err)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if result := ensure(t, opts); result != ResultUserRemoved {
		t.Fatalf("用户删掉后结果 = %v，应为 ResultUserRemoved", result)
	}
}

// 开发调试、测试进程的程序目录里没有 Uninstall.exe：不动桌面，也不写标记。
func TestEnsureSkipsBuildsWithoutInstaller(t *testing.T) {
	opts, link, marker := newInstall(t)
	if err := os.Remove(filepath.Join(filepath.Dir(opts.ExePath), "Uninstall.exe")); err != nil {
		t.Fatal(err)
	}

	if result := ensure(t, opts); result != ResultSkipped {
		t.Fatalf("结果 = %v，应为 ResultSkipped", result)
	}
	if _, err := os.Stat(link); !os.IsNotExist(err) {
		t.Fatalf("非安装版也建了桌面图标（stat 错误 = %v）", err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("非安装版也写了标记（stat 错误 = %v）", err)
	}
}

func TestEnsureRequiresOptions(t *testing.T) {
	for name, opts := range map[string]Options{
		"没有数据目录": {ExePath: "a.exe", Name: "禅道助手"},
		"没有程序":   {DataDir: "data", Name: "禅道助手"},
		"没有图标名":  {DataDir: "data", ExePath: "a.exe"},
	} {
		if _, err := Ensure(opts); err == nil {
			t.Errorf("%s：应当报错", name)
		}
	}
}

// 桌面可能被重定向到别的盘（本机就是），必须问资源管理器而不是拼 %USERPROFILE%。
func TestSystemDesktopIsAFolder(t *testing.T) {
	desktop, err := systemDesktop()
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(desktop)
	if err != nil {
		t.Fatalf("桌面目录 %s: %v", desktop, err)
	}
	if !info.IsDir() {
		t.Fatalf("桌面目录 %s 不是文件夹", desktop)
	}
}
