// Package gitrepo 是处理流程对 git 的最小封装：拍快照、算差异、看状态。
//
// 快照用一份临时的索引文件记下工作目录当前的样子，不动暂存区，也不动工作
// 目录：两次快照之间的差异，就是这一段时间里发生的改动。
package gitrepo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	// commandTimeout 限制单条 git 命令的用时；拍大仓库的快照会慢一些。
	commandTimeout = 5 * time.Minute
	// maxOutputBytes 限制一次 git 输出读进内存的量。
	maxOutputBytes = 32 << 20
	// maxErrorBytes 是出错时保留的标准错误长度。
	maxErrorBytes = 16 << 10
)

// ErrNotRepo 表示目录不在 git 仓库里。
var ErrNotRepo = errors.New("目录不在 git 仓库里")

// Repo 是一个 git 仓库，命令都在 Dir 里执行。
type Repo struct {
	// Dir 是工作目录（仓库根或它下面的子目录）。快照与差异只覆盖这棵子树。
	Dir string
}

// Open 确认 dir 在 git 仓库里。
func Open(dir string) (*Repo, error) {
	repo := &Repo{Dir: dir}
	if _, err := repo.Command(context.Background(), nil, "rev-parse", "--show-toplevel"); err != nil {
		return nil, fmt.Errorf("%w：%s", ErrNotRepo, dir)
	}
	return repo, nil
}

// Command 在仓库里执行一条 git 命令，返回标准输出；出错时错误里带标准错误的
// 末尾。extraEnv 追加在现有环境变量之后。
func (r *Repo) Command(ctx context.Context, extraEnv []string, args ...string) (string, error) {
	out, _, err := r.run(ctx, extraEnv, maxOutputBytes, args...)
	return out, err
}

func (r *Repo) run(ctx context.Context, extraEnv []string, limit int, args ...string) (out string, truncated bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	command := exec.CommandContext(ctx, "git", args...)
	command.Dir = r.Dir
	command.Env = append(os.Environ(), extraEnv...)
	hideWindow(command)
	stdout := &limitedBuffer{limit: limit}
	stderr := &limitedBuffer{limit: maxErrorBytes}
	command.Stdout, command.Stderr = stdout, stderr
	if err := command.Run(); err != nil {
		message := strings.TrimSpace(stderr.String())
		if len(message) > 400 {
			message = "…" + message[len(message)-400:]
		}
		return "", false, fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, message)
	}
	return stdout.String(), stdout.truncated, nil
}

// Snapshot 把工作目录当前的状态记成一个快照对象，返回它的编号。
//
// 做法是指定一份临时的索引文件：先按 HEAD 铺底，再把工作目录的现状盖上去，
// 最后写成快照。全程不读也不写你自己的暂存区（.git/index），所以你已经暂存
// 的、还没暂存的改动都原样保留；你原有的未提交改动会进入快照，算作基线的
// 一部分。
func (r *Repo) Snapshot(ctx context.Context) (string, error) {
	file, err := os.CreateTemp("", "agentflow-index-*")
	if err != nil {
		return "", err
	}
	index := file.Name()
	file.Close()
	// git 不接受空的索引文件：只借它的名字，删掉以后让 git 自己新建。
	remove := func() { _ = os.Remove(index) }
	remove()
	defer remove()
	env := []string{"GIT_INDEX_FILE=" + index}
	// 没有提交的仓库铺不了底，从空索引开始。
	_, _, _ = r.run(ctx, env, maxErrorBytes, "read-tree", "HEAD")
	if _, _, err := r.run(ctx, env, maxErrorBytes, "add", "-A", "--", "."); err != nil {
		return "", err
	}
	out, _, err := r.run(ctx, env, maxErrorBytes, "write-tree")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// Change 是两个快照之间一个文件的变化。
type Change struct {
	// Path 是相对仓库根的路径，斜杠分隔。
	Path string
	// Status 是 A（新增）/ M（修改）/ D（删除）。
	Status string
	// Added、Deleted 是增删的行数；二进制文件记 -1。
	Added, Deleted int
}

// Changes 列出两个快照之间变化的文件，按路径排序。
func (r *Repo) Changes(ctx context.Context, from, to string) ([]Change, error) {
	// -z 之后条目之间用 NUL 分隔，路径里有空格或中文也不用再解码引号。
	// 不做重命名识别：改名在快照之间就是一次删除加一次新增，逐个文件看得更清楚。
	numstat, _, err := r.run(ctx, nil, maxOutputBytes, "diff", "--numstat", "-z", "--no-renames", from, to)
	if err != nil {
		return nil, err
	}
	names, _, err := r.run(ctx, nil, maxOutputBytes, "diff", "--name-status", "-z", "--no-renames", from, to)
	if err != nil {
		return nil, err
	}
	statuses := map[string]string{}
	fields := splitNUL(names)
	for index := 0; index+1 < len(fields); index += 2 {
		statuses[fields[index+1]] = fields[index]
	}
	var changes []Change
	for _, entry := range splitNUL(numstat) {
		parts := strings.Split(entry, "\t")
		if len(parts) != 3 {
			continue
		}
		change := Change{Path: parts[2], Status: statuses[parts[2]], Added: -1, Deleted: -1}
		if parts[0] != "-" {
			change.Added, _ = strconv.Atoi(parts[0])
			change.Deleted, _ = strconv.Atoi(parts[1])
		}
		if change.Status == "" {
			change.Status = "M"
		}
		changes = append(changes, change)
	}
	return changes, nil
}

func splitNUL(text string) []string {
	return strings.Split(strings.TrimSuffix(text, "\x00"), "\x00")
}

// Patch 返回两个快照之间的完整差异（不含二进制内容）；超过 maxBytes 时截断。
func (r *Repo) Patch(ctx context.Context, from, to string, maxBytes int64) (string, bool, error) {
	return r.run(ctx, nil, int(maxBytes), "diff", "--no-color", "--no-ext-diff", from, to)
}

// FilePatch 返回两个快照之间某一个文件的差异；超过 maxBytes 时截断。
func (r *Repo) FilePatch(ctx context.Context, from, to, path string, maxBytes int64) (string, bool, error) {
	return r.run(ctx, nil, int(maxBytes), "diff", "--no-color", "--no-ext-diff", from, to, "--", path)
}

// Status 返回你此刻的未提交改动，每条一行（git status --porcelain 的原样）。
func (r *Repo) Status(ctx context.Context) ([]string, error) {
	out, _, err := r.run(ctx, nil, maxOutputBytes, "status", "--porcelain")
	if err != nil {
		return nil, err
	}
	// 逐行去掉行尾的回车；不能对整体 TrimSpace，那会吃掉第一行开头的状态列。
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	entries := make([]string, 0, len(lines))
	for _, line := range lines {
		if line = strings.TrimSuffix(line, "\r"); line != "" {
			entries = append(entries, line)
		}
	}
	return entries, nil
}

// Head 返回当前分支名与提交号；还没有提交时提交号为空。
func (r *Repo) Head(ctx context.Context) (branch, commit string, err error) {
	// symbolic-ref 在还没有提交的仓库里也认得出分支名；游离头指针没有分支名，
	// 用短提交号代替。
	branch, err = r.Command(ctx, nil, "symbolic-ref", "--short", "HEAD")
	if err != nil {
		if branch, err = r.Command(ctx, nil, "rev-parse", "--short", "HEAD"); err != nil {
			return "", "", err
		}
	}
	// 还没有任何提交时 --verify 失败，提交号留空。
	commit, _ = r.Command(ctx, nil, "rev-parse", "--verify", "HEAD")
	return strings.TrimSpace(branch), strings.TrimSpace(commit), nil
}

// Log 返回最近 n 条提交，每条「短提交号 日期 标题」。
func (r *Repo) Log(ctx context.Context, n int) ([]string, error) {
	out, err := r.Command(ctx, nil, "log", "--no-color", "--format=%h %ad %s", "--date=short", "-n", strconv.Itoa(n))
	if err != nil {
		return nil, err
	}
	out = strings.TrimSpace(out)
	if out == "" {
		return nil, nil
	}
	return strings.Split(out, "\n"), nil
}

// InProgress 报告仓库里有没有进行到一半的合并、变基、拣选或还原，有则返回
// 它的名字。
func (r *Repo) InProgress(ctx context.Context) (string, bool) {
	for _, name := range []string{"rebase-merge", "rebase-apply", "MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD"} {
		out, err := r.Command(ctx, nil, "rev-parse", "--git-path", name)
		if err != nil {
			continue
		}
		path := strings.TrimSpace(out)
		if path == "" {
			continue
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(r.Dir, path)
		}
		if _, err := os.Stat(path); err == nil {
			return name, true
		}
	}
	return "", false
}

// TopLevel 返回仓库根目录。
func (r *Repo) TopLevel(ctx context.Context) (string, error) {
	out, err := r.Command(ctx, nil, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// limitedBuffer 只保留最前面的 limit 字节，并记下是否装不下。
type limitedBuffer struct {
	// buf 是字段而不是内嵌的类型：内嵌的 bytes.Buffer 带 ReadFrom，io.Copy 会
	// 直接用它，绕过这里的 Write，截断就不起作用了。
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *limitedBuffer) Write(data []byte) (int, error) {
	if room := b.limit - b.buf.Len(); room > 0 {
		if len(data) > room {
			b.buf.Write(data[:room])
			b.truncated = true
		} else {
			b.buf.Write(data)
		}
	} else if len(data) > 0 {
		b.truncated = true
	}
	return len(data), nil
}

func (b *limitedBuffer) String() string { return b.buf.String() }
