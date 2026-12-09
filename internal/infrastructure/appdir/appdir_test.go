package appdir

import (
	"os"
	"path/filepath"
	"testing"
)

// isolate 把系统默认目录换到临时目录，并清掉数据目录相关的环境变量，
// 免得测试读到开发机上的真实配置。
func isolate(t *testing.T) string {
	t.Helper()
	base := t.TempDir()
	t.Setenv("APPDATA", base)
	t.Setenv("XDG_CONFIG_HOME", base)
	t.Setenv("HOME", base)
	t.Setenv("LOCALAPPDATA", base)
	t.Setenv(DataDirEnv, "")
	t.Setenv(LocalDirEnv, "")
	return base
}

func TestDataDirDefaultsToSystemDirectory(t *testing.T) {
	isolate(t)
	want, err := DefaultDataDir()
	if err != nil {
		t.Fatalf("DefaultDataDir: %v", err)
	}
	got, err := DataDir()
	if err != nil {
		t.Fatalf("DataDir: %v", err)
	}
	if got != want {
		t.Fatalf("DataDir = %q, want %q", got, want)
	}
	if Root() != "" {
		t.Fatalf("Root = %q, want empty", Root())
	}
}

func TestSetRootMovesDataAndLocalDir(t *testing.T) {
	isolate(t)
	root := filepath.Join(t.TempDir(), "ChandaoData")
	if err := SetRoot(root); err != nil {
		t.Fatalf("SetRoot: %v", err)
	}
	got, err := DataDir()
	if err != nil {
		t.Fatalf("DataDir: %v", err)
	}
	if got != root {
		t.Fatalf("DataDir = %q, want %q", got, root)
	}
	if local := LocalDir(); local != filepath.Join(root, "local") {
		t.Fatalf("LocalDir = %q, want %q", local, filepath.Join(root, "local"))
	}
	// 配置写在默认目录里，换过目录之后仍然找得到。
	if Root() != root {
		t.Fatalf("Root = %q, want %q", Root(), root)
	}
	if err := SetRoot(""); err != nil {
		t.Fatalf("SetRoot empty: %v", err)
	}
	if Root() != "" {
		t.Fatalf("Root = %q after clearing, want empty", Root())
	}
	want, _ := DefaultDataDir()
	if dir, _ := DataDir(); dir != want {
		t.Fatalf("DataDir = %q after clearing, want %q", dir, want)
	}
}

func TestSetRootRejectsRelativePath(t *testing.T) {
	isolate(t)
	if err := SetRoot("relative/dir"); err == nil {
		t.Fatal("SetRoot accepted a relative path")
	}
}

func TestEnvOverridesPointer(t *testing.T) {
	isolate(t)
	pointer := filepath.Join(t.TempDir(), "from-pointer")
	if err := SetRoot(pointer); err != nil {
		t.Fatalf("SetRoot: %v", err)
	}
	env := filepath.Join(t.TempDir(), "from-env")
	t.Setenv(DataDirEnv, env)
	if got, _ := DataDir(); got != env {
		t.Fatalf("DataDir = %q, want the environment's %q", got, env)
	}
}

func TestMigrateDefaultsCopiesMissingFilesOnly(t *testing.T) {
	base := isolate(t)
	from, err := DefaultDataDir()
	if err != nil {
		t.Fatalf("DefaultDataDir: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(from, "logs"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(from, "logs", "app.log"), "旧日志")
	write(filepath.Join(from, "profiles", "base.json"), "旧配置")
	write(filepath.Join(from, lockFileName), "1234")
	write(filepath.Join(from, apiFileName), `{"pid":1234}`)

	root := filepath.Join(base, "moved")
	if err := SetRoot(root); err != nil {
		t.Fatalf("SetRoot: %v", err)
	}
	// 目标里已经有同名文件时不能被旧副本盖掉。
	if err := os.MkdirAll(filepath.Join(root, "profiles"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(root, "profiles", "base.json"), "新配置")

	if err := MigrateDefaults(); err != nil {
		t.Fatalf("MigrateDefaults: %v", err)
	}
	if content, err := os.ReadFile(filepath.Join(root, "logs", "app.log")); err != nil || string(content) != "旧日志" {
		t.Fatalf("logs/app.log = %q, %v", content, err)
	}
	if content, _ := os.ReadFile(filepath.Join(root, "profiles", "base.json")); string(content) != "新配置" {
		t.Fatalf("profiles/base.json = %q, want the existing copy", content)
	}
	for _, name := range []string{lockFileName, apiFileName} {
		if _, err := os.Stat(filepath.Join(root, name)); err == nil {
			t.Fatalf("%s was copied; it should stay with the running process", name)
		}
	}
	// 重复调用不报错，也不重复搬。
	if err := MigrateDefaults(); err != nil {
		t.Fatalf("second MigrateDefaults: %v", err)
	}
}

func TestMigrateDefaultsIsNoopWithoutRoot(t *testing.T) {
	isolate(t)
	if err := MigrateDefaults(); err != nil {
		t.Fatalf("MigrateDefaults: %v", err)
	}
}
