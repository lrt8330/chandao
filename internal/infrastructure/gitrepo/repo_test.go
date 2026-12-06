package gitrepo

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func gitAvailable() bool {
	_, err := exec.LookPath("git")
	return err == nil
}

// gitAt 在 dir 里执行一条 git 命令，失败即测试失败。
func gitAt(t *testing.T, dir string, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = dir
	out, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func writeFile(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// initRepo 建一个临时仓库：dir 为空时建新的；只做 init 和本地配置。
func initRepo(t *testing.T, dir string) string {
	t.Helper()
	if !gitAvailable() {
		t.Skip("本机没有 git")
	}
	if dir == "" {
		dir = t.TempDir()
	}
	gitAt(t, dir, "init", "-q")
	gitAt(t, dir, "config", "user.email", "test@example.invalid")
	gitAt(t, dir, "config", "user.name", "test")
	gitAt(t, dir, "config", "commit.gpgsign", "false")
	gitAt(t, dir, "config", "core.autocrlf", "false")
	return dir
}

// newRepo 建一个带一次提交的临时仓库。
func newRepo(t *testing.T) *Repo {
	t.Helper()
	dir := initRepo(t, "")
	writeFile(t, dir, "src/a.txt", "base\n")
	writeFile(t, dir, "src/b.txt", "keep\n")
	gitAt(t, dir, "add", "-A")
	gitAt(t, dir, "commit", "-qm", "base")
	repo, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return repo
}

func pathOf(changes []Change) []string {
	paths := make([]string, 0, len(changes))
	for _, change := range changes {
		paths = append(paths, change.Path)
	}
	sort.Strings(paths)
	return paths
}

func TestOpenRejectsDirectoryOutsideRepository(t *testing.T) {
	if !gitAvailable() {
		t.Skip("本机没有 git")
	}
	if _, err := Open(t.TempDir()); !errors.Is(err, ErrNotRepo) {
		t.Fatalf("Open 的错误 = %v，应为 ErrNotRepo", err)
	}
}

// 快照只反映工作目录的现状，并且不动暂存区：你自己的未提交改动算进基线，
// 不会混进之后那一步的差异里。
func TestSnapshotMeasuresOnlyNewChangesAndLeavesIndexAlone(t *testing.T) {
	repo := newRepo(t)
	ctx := context.Background()

	// 你自己：改了 b.txt 并暂存，另有一个没跟踪的 notes.txt。
	writeFile(t, repo.Dir, "src/b.txt", "keep\nmine\n")
	gitAt(t, repo.Dir, "add", "src/b.txt")
	writeFile(t, repo.Dir, "notes.txt", "note\n")
	before := gitAt(t, repo.Dir, "diff", "--cached", "--name-only")

	baseline, err := repo.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// 这一步：改 a.txt，新增 helper.go。
	writeFile(t, repo.Dir, "src/a.txt", "fixed\n")
	writeFile(t, repo.Dir, "src/helper.go", "package helper\n")
	after, err := repo.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}

	changes, err := repo.Changes(ctx, baseline, after)
	if err != nil {
		t.Fatal(err)
	}
	got := pathOf(changes)
	if len(got) != 2 || got[0] != "src/a.txt" || got[1] != "src/helper.go" {
		t.Fatalf("这一步的差异 = %v，应只有 src/a.txt 与 src/helper.go", got)
	}
	for _, change := range changes {
		switch change.Path {
		case "src/a.txt":
			if change.Status != "M" || change.Added != 1 || change.Deleted != 1 {
				t.Errorf("a.txt = %+v，应为 M +1 -1", change)
			}
		case "src/helper.go":
			if change.Status != "A" || change.Added != 1 || change.Deleted != 0 {
				t.Errorf("helper.go = %+v，应为 A +1 -0", change)
			}
		}
	}

	// 暂存区原样：还是只有你自己暂存的 b.txt；工作目录也没被改动。
	if staged := gitAt(t, repo.Dir, "diff", "--cached", "--name-only"); staged != before || !strings.Contains(staged, "src/b.txt") {
		t.Fatalf("拍快照动了暂存区：之前 %q，之后 %q", before, staged)
	}
	status, err := repo.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(status, "\n")
	for _, want := range []string{"M  src/b.txt", " M src/a.txt", "?? notes.txt", "?? src/helper.go"} {
		if !strings.Contains(joined, want) {
			t.Errorf("状态里缺少 %q：\n%s", want, joined)
		}
	}
}

func TestChangesDetectsDeleteAndPatch(t *testing.T) {
	repo := newRepo(t)
	ctx := context.Background()
	from, err := repo.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(repo.Dir, "src", "b.txt")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, repo.Dir, "src/a.txt", "fixed\n")
	to, err := repo.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	changes, err := repo.Changes(ctx, from, to)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 2 {
		t.Fatalf("差异文件数 = %d：%+v", len(changes), changes)
	}
	for _, change := range changes {
		if change.Path == "src/b.txt" && change.Status != "D" {
			t.Errorf("删除的 b.txt = %+v", change)
		}
	}
	patch, truncated, err := repo.Patch(ctx, from, to, 1<<20)
	if err != nil || truncated {
		t.Fatalf("Patch: %v（截断 = %v）", err, truncated)
	}
	for _, want := range []string{"src/a.txt", "src/b.txt", "-base", "+fixed"} {
		if !strings.Contains(patch, want) {
			t.Errorf("差异里缺少 %q：\n%s", want, patch)
		}
	}
	one, _, err := repo.FilePatch(ctx, from, to, "src/a.txt", 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(one, "+fixed") || strings.Contains(one, "src/b.txt") {
		t.Errorf("单个文件的差异不对：\n%s", one)
	}
	if _, truncated, err := repo.Patch(ctx, from, to, 16); err != nil || !truncated {
		t.Fatalf("超过上限应截断：截断 = %v，错误 = %v", truncated, err)
	}
}

func TestHeadLogAndInProgress(t *testing.T) {
	repo := newRepo(t)
	ctx := context.Background()
	branch, commit, err := repo.Head(ctx)
	if err != nil || branch == "" || len(commit) < 7 {
		t.Fatalf("Head = %q %q %v", branch, commit, err)
	}
	log, err := repo.Log(ctx, 5)
	if err != nil || len(log) != 1 || !strings.HasSuffix(log[0], " base") {
		t.Fatalf("Log = %v %v", log, err)
	}
	if name, ok := repo.InProgress(ctx); ok {
		t.Fatalf("没有进行中的操作，却报了 %q", name)
	}
	gitDir := strings.TrimSpace(gitAt(t, repo.Dir, "rev-parse", "--absolute-git-dir"))
	if err := os.WriteFile(filepath.Join(gitDir, "MERGE_HEAD"), []byte(commit+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if name, ok := repo.InProgress(ctx); !ok || name != "MERGE_HEAD" {
		t.Fatalf("合并进行中应报 MERGE_HEAD，得到 %q %v", name, ok)
	}
}

// 还没有提交的仓库也能拍快照、算差异。
func TestSnapshotWorksBeforeFirstCommit(t *testing.T) {
	dir := initRepo(t, "")
	repo, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	writeFile(t, dir, "a.txt", "one\n")
	from, err := repo.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "b.txt", "two\n")
	to, err := repo.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	changes, err := repo.Changes(ctx, from, to)
	if err != nil {
		t.Fatal(err)
	}
	if got := pathOf(changes); len(got) != 1 || got[0] != "b.txt" {
		t.Fatalf("差异 = %v，应只有 b.txt", got)
	}
	if branch, commit, err := repo.Head(ctx); err != nil || branch == "" || commit != "" {
		t.Fatalf("没有提交时 Head = %q %q %v", branch, commit, err)
	}
}
