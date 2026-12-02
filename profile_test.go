package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"chandao/zentaotray/internal/domain"
	"chandao/zentaotray/internal/infrastructure/zentao"
)

// fixedGateway 只返回固定数据，供跨层测试演练控制器 + 存储 + 报表库。
type fixedGateway struct {
	items   []domain.Item
	delta   []domain.Item
	actions []string
}

func (g *fixedGateway) Login(context.Context) error { return nil }

func (g *fixedGateway) FetchAssignedItems(context.Context) ([]domain.Item, error) {
	return g.items, nil
}

func (g *fixedGateway) FetchAssignedItemsUpdatedSince(context.Context, time.Time) ([]domain.Item, error) {
	return g.delta, nil
}

func (g *fixedGateway) DownloadAttachment(context.Context, string, int64) ([]byte, error) {
	return nil, nil
}

func (g *fixedGateway) AddComment(context.Context, domain.ItemType, string, string) error {
	return nil
}

func (g *fixedGateway) RunItemAction(_ context.Context, itemType domain.ItemType, id, action string, _ map[string]string) error {
	g.actions = append(g.actions, string(itemType)+":"+id+":"+action)
	return nil
}

type memoryCredentials struct{ values map[string]string }

func (m *memoryCredentials) Get(key string) (string, bool, error) {
	value, found := m.values[key]
	return value, found, nil
}

func (m *memoryCredentials) Set(key, value string) error {
	m.values[key] = value
	return nil
}

func (m *memoryCredentials) Delete(key string) error {
	delete(m.values, key)
	return nil
}

// 同一数据目录下的不同账号互不共享快照、历史与保存的凭据。
func TestAccountSessionsIsolateSnapshotsAndHistory(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	const server = "http://zentao.example/biz/"

	aliceItem := domain.Item{ID: "1", Type: domain.ItemTask, Title: "Alice 的任务", Status: "wait"}
	bobItem := domain.Item{ID: "5", Type: domain.ItemBug, Title: "Bob 的缺陷", Status: "active"}

	aliceGateway := &fixedGateway{
		items: []domain.Item{aliceItem},
		delta: []domain.Item{{ID: "1", Type: domain.ItemTask, Title: "Alice 的任务", Status: "doing"}, {ID: "2", Type: domain.ItemTask, Title: "Alice 的新任务", Status: "wait"}},
	}
	alice, err := openAccountSession(ctx, root, server, "alice", aliceGateway, nil, nil)
	if err != nil {
		t.Fatalf("open alice: %v", err)
	}
	defer alice.close()
	if _, err := alice.controller.Refresh(ctx); err != nil {
		t.Fatalf("alice baseline: %v", err)
	}
	if _, err := alice.controller.Refresh(ctx); err != nil {
		t.Fatalf("alice delta: %v", err)
	}

	bob, err := openAccountSession(ctx, root, server, "bob", &fixedGateway{items: []domain.Item{bobItem}, delta: []domain.Item{bobItem}}, nil, nil)
	if err != nil {
		t.Fatalf("open bob: %v", err)
	}
	defer bob.close()
	if _, err := bob.controller.Refresh(ctx); err != nil {
		t.Fatalf("bob baseline: %v", err)
	}

	// 快照隔离：Bob 的首轮基线不能带出 Alice 的任务。
	for key, item := range bob.controller.CurrentSnapshot().Items {
		if item.Title != bobItem.Title {
			t.Fatalf("bob snapshot leaked %q from another account", item.Title)
		}
		_ = key
	}
	if len(bob.controller.CurrentSnapshot().Items) != 1 {
		t.Fatalf("bob items = %v", bob.controller.CurrentSnapshot().Items)
	}

	// 历史隔离：Alice 的变化写入自己的库，Bob 的库为空。
	at := time.Time{}
	aliceEntries, err := alice.history.Recent(ctx, 10)
	if err != nil {
		t.Fatalf("alice history: %v", err)
	}
	if len(aliceEntries) == 0 {
		t.Fatal("alice change history is empty")
	}
	bobEntries, err := bob.history.Recent(ctx, 10)
	if err != nil {
		t.Fatalf("bob history: %v", err)
	}
	if len(bobEntries) != 0 {
		t.Fatalf("bob history contains %d entries from another account", len(bobEntries))
	}
	_ = at

	// 报表快照来自真实刷新：Alice 的总量从 1 变到 2。
	points, err := alice.history.Snapshots(ctx, time.Time{}, 10)
	if err != nil {
		t.Fatalf("alice snapshots: %v", err)
	}
	if len(points) < 2 {
		t.Fatalf("alice snapshots = %v, want one per distinct total", points)
	}
	if points[len(points)-1].Total != 2 || points[len(points)-1].TasksTotal != 2 {
		t.Fatalf("latest snapshot = %+v, want 2 tasks", points[len(points)-1])
	}
	if points, err := bob.history.Snapshots(ctx, time.Time{}, 10); err != nil || len(points) == 0 || points[0].BugsActive != 1 {
		t.Fatalf("bob snapshots = %v, %v", points, err)
	}
}

// 账号或实例不同就必须落在不同的状态目录。
func TestProfilePathsSeparateAccountsAndInstances(t *testing.T) {
	aliceID, err := instanceID("http://zentao.example/biz/")
	if err != nil {
		t.Fatalf("instanceID: %v", err)
	}
	otherID, err := instanceID("http://zentao.example/other/")
	if err != nil {
		t.Fatalf("instanceID: %v", err)
	}
	if aliceID == otherID {
		t.Fatal("different instances share a profile id")
	}
	// 同一实例、账号大小写不同也必须是不同目录（禅道账号区分大小写）。
	root := t.TempDir()
	a := filepath.Join(root, "profiles", aliceID, profileHash("alice"))
	b := filepath.Join(root, "profiles", aliceID, profileHash("Alice"))
	if a == b {
		t.Fatal("different accounts share a state directory")
	}
}

// 凭据按服务器绑定：同一账号换服务器不能复用旧密码。
func TestLoginSecretBindsToServer(t *testing.T) {
	store := &memoryCredentials{values: map[string]string{}}
	if err := saveLogin(store, "http://zentao.example/biz/", loginSecret{Account: "alice", Password: "one"}); err != nil {
		t.Fatalf("saveLogin: %v", err)
	}
	secret, found, err := readLogin(store, "http://zentao.example/biz/")
	if err != nil || !found || secret.Account != "alice" || secret.Password != "one" {
		t.Fatalf("readLogin = %+v, %v, %v", secret, found, err)
	}
	if _, found, _ := readLogin(store, "http://other.example/biz/"); found {
		t.Fatal("credentials leaked across servers")
	}
	if _, err := instanceID("ftp://zentao.example/biz/"); !errors.Is(err, zentao.ErrInvalidBaseURL) {
		t.Fatalf("invalid scheme error = %v", err)
	}
}

// 会话把网关模式提供给界面；未探测时为空串。
func TestAccountSessionSyncMode(t *testing.T) {
	session := &accountSession{}
	if got := session.syncMode(); got != "" {
		t.Fatalf("unprobed mode = %q, want empty", got)
	}
	session.mode = func() string { return "api" }
	if got := session.syncMode(); got != "api" {
		t.Fatalf("mode = %q, want api", got)
	}
}

func TestNormalizeZentaoBaseURL(t *testing.T) {
	valid := map[string]string{
		" http://example.com/biz ":       "http://example.com/biz/",
		"https://example.com":            "https://example.com/",
		"http://[::1]:8080/biz///":       "http://[::1]:8080/biz/",
		"https://example.com/a%20b/biz/": "https://example.com/a%20b/biz/",
	}
	for raw, want := range valid {
		got, err := normalizeZentaoBaseURL(raw)
		if err != nil || got != want {
			t.Errorf("normalizeZentaoBaseURL(%q) = %q, %v; want %q, nil", raw, got, err, want)
		}
	}

	invalid := []string{
		"", " ", "/biz/", "zentao.example/biz/", "ftp://example.com/biz/",
		"http:///biz/", "http://alice:secret@example.com/biz/",
		"http://example.com/biz/?token=secret", "http://example.com/biz/?",
		"http://example.com/biz/#fragment", "http://example.com/biz/#",
	}
	for _, raw := range invalid {
		if got, err := normalizeZentaoBaseURL(raw); !errors.Is(err, zentao.ErrInvalidBaseURL) || got != "" {
			t.Errorf("normalizeZentaoBaseURL(%q) = %q, %v; want empty, ErrInvalidBaseURL", raw, got, err)
		}
	}
}

func TestResolveZentaoBaseURLStartupPrecedence(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ZENTAO_BASE_URL", "")
	if got := resolveZentaoBaseURL(dir); got != defaultZentaoBaseURL {
		t.Fatalf("missing saved server = %q, want default %q", got, defaultZentaoBaseURL)
	}
	if err := os.WriteFile(zentaoServerPath(dir), []byte("not a url"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := resolveZentaoBaseURL(dir); got != defaultZentaoBaseURL {
		t.Fatalf("invalid saved server = %q, want default %q", got, defaultZentaoBaseURL)
	}
	if _, err := saveZentaoBaseURL(dir, " http://saved.example/biz "); err != nil {
		t.Fatalf("saveZentaoBaseURL: %v", err)
	}
	if got := resolveZentaoBaseURL(dir); got != "http://saved.example/biz/" {
		t.Fatalf("saved server = %q, want saved URL", got)
	}

	t.Setenv("ZENTAO_BASE_URL", " https://env.example/root/ ")
	if got := resolveZentaoBaseURL(dir); got != "https://env.example/root/" {
		t.Fatalf("environment override = %q, want normalized environment URL", got)
	}
	t.Setenv("ZENTAO_BASE_URL", "://invalid")
	if got := resolveZentaoBaseURL(dir); got != defaultZentaoBaseURL {
		t.Fatalf("invalid environment override = %q, want default %q", got, defaultZentaoBaseURL)
	}
}

func TestSaveZentaoBaseURLAtomicReplacement(t *testing.T) {
	dir := t.TempDir()
	first, err := saveZentaoBaseURL(dir, "http://first.example/biz")
	if err != nil {
		t.Fatalf("first save: %v", err)
	}
	second, err := saveZentaoBaseURL(dir, " https://second.example/root/ ")
	if err != nil {
		t.Fatalf("second save: %v", err)
	}
	if first != "http://first.example/biz/" || second != "https://second.example/root/" {
		t.Fatalf("save results = %q, %q", first, second)
	}
	data, err := os.ReadFile(zentaoServerPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != second {
		t.Fatalf("server.txt = %q, want %q", data, second)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "."+zentaoServerFileName+".tmp-") {
			t.Fatalf("temporary server file was not cleaned up: %s", entry.Name())
		}
	}

	if _, err := saveZentaoBaseURL(dir, "http://user:secret@example.com/biz/"); !errors.Is(err, zentao.ErrInvalidBaseURL) {
		t.Fatalf("invalid save error = %v, want ErrInvalidBaseURL", err)
	}
	data, err = os.ReadFile(zentaoServerPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != second {
		t.Fatalf("invalid save changed server.txt to %q", data)
	}
}

func TestSaveZentaoBaseURLCleansTempFileOnRenameFailure(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(zentaoServerPath(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := saveZentaoBaseURL(dir, "http://example.com/biz/"); err == nil {
		t.Fatal("save succeeded when server.txt was a directory")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "."+zentaoServerFileName+".tmp-") {
			t.Fatalf("temporary server file remained after failed rename: %s", entry.Name())
		}
	}
}

func TestSaveZentaoBaseURLUsesOwnerOnlyPermissionsWhereSupported(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not implement Unix file mode permissions")
	}
	dir := t.TempDir()
	if _, err := saveZentaoBaseURL(dir, "http://example.com/biz/"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(zentaoServerPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("server.txt permissions = %04o, want 0600", got)
	}
}

func TestNormalizeZentaoEdition(t *testing.T) {
	for _, edition := range []string{zentao.EditionAuto, zentao.EditionStandard, zentao.EditionEnterprise} {
		got, err := normalizeZentaoEdition(" \t" + edition + "\n")
		if err != nil || got != edition {
			t.Errorf("normalizeZentaoEdition(%q) = %q, %v; want %q, nil", edition, got, err, edition)
		}
	}
	for _, raw := range []string{"", " ", "community", "AUTO", "standard enterprise"} {
		if got, err := normalizeZentaoEdition(raw); !errors.Is(err, zentao.ErrInvalidEdition) || got != "" {
			t.Errorf("normalizeZentaoEdition(%q) = %q, %v; want empty, ErrInvalidEdition", raw, got, err)
		}
	}
}

func TestResolveZentaoEditionStartupPrecedence(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ZENTAO_EDITION", "")
	if got := resolveZentaoEdition(dir); got != zentao.EditionAuto {
		t.Fatalf("missing saved edition = %q, want auto", got)
	}
	if err := os.WriteFile(zentaoEditionPath(dir), []byte("invalid"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := resolveZentaoEdition(dir); got != zentao.EditionAuto {
		t.Fatalf("invalid saved edition = %q, want auto", got)
	}
	if _, err := saveZentaoEdition(dir, zentao.EditionStandard); err != nil {
		t.Fatalf("saveZentaoEdition: %v", err)
	}
	if got := resolveZentaoEdition(dir); got != zentao.EditionStandard {
		t.Fatalf("saved edition = %q, want standard", got)
	}

	t.Setenv("ZENTAO_EDITION", " \t"+zentao.EditionEnterprise+"\n")
	if got := resolveZentaoEdition(dir); got != zentao.EditionEnterprise {
		t.Fatalf("environment override = %q, want enterprise", got)
	}
	t.Setenv("ZENTAO_EDITION", "invalid")
	if got := resolveZentaoEdition(dir); got != zentao.EditionAuto {
		t.Fatalf("invalid environment override = %q, want auto", got)
	}
	t.Setenv("ZENTAO_EDITION", " \t ")
	if got := resolveZentaoEdition(dir); got != zentao.EditionStandard {
		t.Fatalf("blank environment override = %q, want saved standard", got)
	}
}

func TestSaveZentaoEditionAtomicReplacement(t *testing.T) {
	dir := t.TempDir()
	first, err := saveZentaoEdition(dir, " "+zentao.EditionStandard+" ")
	if err != nil {
		t.Fatalf("first save: %v", err)
	}
	second, err := saveZentaoEdition(dir, zentao.EditionEnterprise)
	if err != nil {
		t.Fatalf("second save: %v", err)
	}
	if first != zentao.EditionStandard || second != zentao.EditionEnterprise {
		t.Fatalf("save results = %q, %q", first, second)
	}
	data, err := os.ReadFile(zentaoEditionPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != second {
		t.Fatalf("edition.txt = %q, want %q", data, second)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "."+zentaoEditionFileName+".tmp-") {
			t.Fatalf("temporary edition file was not cleaned up: %s", entry.Name())
		}
	}

	if _, err := saveZentaoEdition(dir, "invalid"); !errors.Is(err, zentao.ErrInvalidEdition) {
		t.Fatalf("invalid save error = %v, want ErrInvalidEdition", err)
	}
	data, err = os.ReadFile(zentaoEditionPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != second {
		t.Fatalf("invalid save changed edition.txt to %q", data)
	}
}

func TestSaveZentaoEditionCleansTempFileOnRenameFailure(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(zentaoEditionPath(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := saveZentaoEdition(dir, zentao.EditionAuto); err == nil {
		t.Fatal("save succeeded when edition.txt was a directory")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "."+zentaoEditionFileName+".tmp-") {
			t.Fatalf("temporary edition file remained after failed rename: %s", entry.Name())
		}
	}
}

func TestSaveZentaoEditionUsesOwnerOnlyPermissionsWhereSupported(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not implement Unix file mode permissions")
	}
	dir := t.TempDir()
	if _, err := saveZentaoEdition(dir, zentao.EditionAuto); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(zentaoEditionPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("edition.txt permissions = %04o, want 0600", got)
	}
}
