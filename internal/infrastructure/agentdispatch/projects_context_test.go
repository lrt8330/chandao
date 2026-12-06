package agentdispatch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 处理流程只要求定位到项目的目录，不要求里面已经有说明文件。
func TestProjectContextDirDoesNotNeedContextFiles(t *testing.T) {
	root := t.TempDir()
	// 同名目录，大小写不敏感，里面是空的。
	if err := os.MkdirAll(filepath.Join(root, "Demo 项目"), 0o755); err != nil {
		t.Fatal(err)
	}
	dir, err := ProjectContextDir(root, "demo 项目")
	if err != nil || dir != filepath.Join(root, "Demo 项目") {
		t.Fatalf("同名目录：dir=%q err=%v", dir, err)
	}
	// 对照表优先，相对路径按项目根路径解析。
	if err := os.MkdirAll(filepath.Join(root, "repos", "demo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, MappingFile), []byte(`{"旧名": "repos/demo"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if dir, err = ProjectContextDir(root, "旧名"); err != nil || dir != filepath.Join(root, "repos", "demo") {
		t.Fatalf("对照表：dir=%q err=%v", dir, err)
	}
	// 对照表指到不存在的目录：报错，不回落到同名目录。
	if err := os.WriteFile(filepath.Join(root, MappingFile), []byte(`{"Demo 项目": "D:/no/such/dir"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err = ProjectContextDir(root, "Demo 项目"); err == nil || !strings.Contains(err.Error(), "对照表") {
		t.Fatalf("bad mapping error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, MappingFile), []byte("not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err = ProjectContextDir(root, "Demo 项目"); err == nil || !strings.Contains(err.Error(), MappingFile) {
		t.Fatalf("malformed mapping error = %v", err)
	}
	// 没有这个项目，或者没配根路径。
	if _, err = ProjectContextDir(root, "没有的项目"); err == nil {
		t.Fatal("missing project should fail")
	}
	if _, err = ProjectContextDir("", "Demo 项目"); err == nil {
		t.Fatal("empty root should fail")
	}
}
