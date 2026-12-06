package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"chandao/zentaotray/internal/application"
	"chandao/zentaotray/internal/domain"
	"chandao/zentaotray/internal/infrastructure/notifyhistory"
	"chandao/zentaotray/internal/infrastructure/storage"
	"chandao/zentaotray/internal/infrastructure/zentao"
)

const (
	defaultZentaoBaseURL  = "http://192.168.2.225/biz/"
	zentaoServerFileName  = "server.txt"
	zentaoEditionFileName = "edition.txt"
)

func parseZentaoBaseURL(raw string) (*url.URL, error) {
	value := strings.TrimSpace(raw)
	parsed, err := url.Parse(value)
	if err != nil || !parsed.IsAbs() || parsed.Host == "" || parsed.Hostname() == "" ||
		parsed.User != nil || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" ||
		strings.Contains(value, "#") || (parsed.Scheme != "https" && parsed.Scheme != "http") {
		return nil, zentao.ErrInvalidBaseURL
	}
	return parsed, nil
}

func normalizeZentaoBaseURL(raw string) (string, error) {
	parsed, err := parseZentaoBaseURL(raw)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(parsed.String(), "/") + "/", nil
}

func zentaoServerPath(dataDir string) string {
	return filepath.Join(dataDir, zentaoServerFileName)
}

// loadSavedZentaoBaseURL falls back to the deployment default when the saved
// value is missing, unreadable, or invalid.
func loadSavedZentaoBaseURL(dataDir string) string {
	if dataDir != "" {
		if data, err := os.ReadFile(zentaoServerPath(dataDir)); err == nil {
			if normalized, err := normalizeZentaoBaseURL(string(data)); err == nil {
				return normalized
			}
		}
	}
	return defaultZentaoBaseURL
}

// resolveZentaoBaseURL applies startup precedence: environment, saved server,
// then the deployment default. An invalid environment override fails closed to
// the default rather than preventing the application from starting.
func resolveZentaoBaseURL(dataDir string) string {
	if value := strings.TrimSpace(os.Getenv("ZENTAO_BASE_URL")); value != "" {
		if normalized, err := normalizeZentaoBaseURL(value); err == nil {
			return normalized
		}
		return defaultZentaoBaseURL
	}
	return loadSavedZentaoBaseURL(dataDir)
}

func normalizeZentaoEdition(raw string) (string, error) {
	edition := strings.TrimSpace(raw)
	switch edition {
	case zentao.EditionAuto, zentao.EditionStandard, zentao.EditionEnterprise:
		return edition, nil
	default:
		return "", zentao.ErrInvalidEdition
	}
}

func zentaoEditionPath(dataDir string) string {
	return filepath.Join(dataDir, zentaoEditionFileName)
}

// resolveZentaoEdition applies startup precedence: environment, saved edition,
// then automatic detection. Invalid overrides fail closed to auto.
func resolveZentaoEdition(dataDir string) string {
	if value := strings.TrimSpace(os.Getenv("ZENTAO_EDITION")); value != "" {
		if edition, err := normalizeZentaoEdition(value); err == nil {
			return edition
		}
		return zentao.EditionAuto
	}
	if dataDir != "" {
		if data, err := os.ReadFile(zentaoEditionPath(dataDir)); err == nil {
			if edition, err := normalizeZentaoEdition(string(data)); err == nil {
				return edition
			}
		}
	}
	return zentao.EditionAuto
}

// saveZentaoEdition atomically replaces edition.txt with an owner-only file.
func saveZentaoEdition(dataDir, raw string) (string, error) {
	edition, err := normalizeZentaoEdition(raw)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(dataDir) == "" {
		return "", fmt.Errorf("zentao data directory is empty")
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return "", fmt.Errorf("create zentao data directory: %w", err)
	}
	path := zentaoEditionPath(dataDir)
	temp, err := os.CreateTemp(dataDir, "."+zentaoEditionFileName+".tmp-*")
	if err != nil {
		return "", fmt.Errorf("create temporary zentao edition file: %w", err)
	}
	tempPath := temp.Name()
	defer func() {
		_ = temp.Close()
		_ = os.Remove(tempPath)
	}()
	if err := temp.Chmod(0o600); err != nil {
		return "", fmt.Errorf("secure temporary zentao edition file: %w", err)
	}
	if _, err := temp.WriteString(edition); err != nil {
		return "", fmt.Errorf("write temporary zentao edition file: %w", err)
	}
	if err := temp.Sync(); err != nil {
		return "", fmt.Errorf("sync temporary zentao edition file: %w", err)
	}
	if err := temp.Close(); err != nil {
		return "", fmt.Errorf("close temporary zentao edition file: %w", err)
	}
	if err := os.Rename(tempPath, path); err != nil {
		return "", fmt.Errorf("replace zentao edition file: %w", err)
	}
	return edition, nil
}

// saveZentaoBaseURL atomically replaces server.txt with an owner-only file.
func saveZentaoBaseURL(dataDir, raw string) (string, error) {
	normalized, err := normalizeZentaoBaseURL(raw)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(dataDir) == "" {
		return "", fmt.Errorf("zentao data directory is empty")
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return "", fmt.Errorf("create zentao data directory: %w", err)
	}
	path := zentaoServerPath(dataDir)
	temp, err := os.CreateTemp(dataDir, "."+zentaoServerFileName+".tmp-*")
	if err != nil {
		return "", fmt.Errorf("create temporary zentao server file: %w", err)
	}
	tempPath := temp.Name()
	defer func() {
		_ = temp.Close()
		_ = os.Remove(tempPath)
	}()
	if err := temp.Chmod(0o600); err != nil {
		return "", fmt.Errorf("secure temporary zentao server file: %w", err)
	}
	if _, err := temp.WriteString(normalized); err != nil {
		return "", fmt.Errorf("write temporary zentao server file: %w", err)
	}
	if err := temp.Sync(); err != nil {
		return "", fmt.Errorf("sync temporary zentao server file: %w", err)
	}
	if err := temp.Close(); err != nil {
		return "", fmt.Errorf("close temporary zentao server file: %w", err)
	}
	if err := os.Rename(tempPath, path); err != nil {
		return "", fmt.Errorf("replace zentao server file: %w", err)
	}
	return normalized, nil
}

// Preserve the deployment path and account case: one host may serve several instances.
func instanceID(raw string) (string, error) {
	u, err := parseZentaoBaseURL(raw)
	if err != nil {
		return "", err
	}
	host, port := strings.ToLower(u.Hostname()), u.Port()
	if port == "80" && u.Scheme == "http" || port == "443" && u.Scheme == "https" {
		port = ""
	}
	if port != "" {
		host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return profileHash(u.Scheme + "://" + host + strings.TrimRight(u.EscapedPath(), "/") + "/"), nil
}

func profileHash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

type loginSecret struct{ Account, Password string }

func saveLogin(store application.CredentialStore, server string, secret loginSecret) error {
	id, err := instanceID(server)
	if err != nil {
		return err
	}
	encoded, err := json.Marshal(secret)
	if err != nil {
		return err
	}
	return store.Set("login-v2:"+id, string(encoded))
}

func readLogin(store application.CredentialStore, server string) (loginSecret, bool, error) {
	id, err := instanceID(server)
	if err != nil {
		return loginSecret{}, false, err
	}
	value, found, err := store.Get("login-v2:" + id)
	if err != nil || !found {
		return loginSecret{}, false, err
	}
	var secret loginSecret
	err = json.Unmarshal([]byte(value), &secret)
	return secret, true, err
}

type accountSession struct {
	account    string
	gateway    application.ZentaoGateway
	controller *application.Controller
	history    *notifyhistory.Store
	mode       func() string
}

// syncMode 返回本次登录固定下来的数据通道；未探测时为空串。
func (s *accountSession) syncMode() string {
	if s == nil || s.mode == nil {
		return ""
	}
	return s.mode()
}

// setReadOnly 切换这个会话所在禅道的只读模式，立即生效。
func (s *accountSession) setReadOnly(readOnly bool) {
	if s == nil {
		return
	}
	if switchable, ok := s.gateway.(application.ReadOnlyGateway); ok {
		switchable.SetReadOnly(readOnly)
	}
}

// readOnly 表示这个会话当前是否只读；网关不支持开关的通道按可写处理。
func (s *accountSession) readOnly() bool {
	if s == nil {
		return false
	}
	switchable, ok := s.gateway.(application.ReadOnlyGateway)
	return ok && switchable.ReadOnly()
}

const zentaoReadOnlyFileName = "readonly.txt"

// instanceReadOnly 读某个禅道实例的只读开关：profiles/<实例>/readonly.txt 里
// 写着 1 就是只读，按实例保存，换账号也生效。只有明确写着 0 才算可写——文件
// 在却读不出来时按只读处理：这个文件只有打开开关时才会写，宁可拦住也不能
// 对着正式环境误写。
func instanceReadOnly(root, server string) bool {
	id, err := instanceID(server)
	if err != nil {
		return false
	}
	data, err := os.ReadFile(filepath.Join(root, "profiles", id, zentaoReadOnlyFileName))
	if errors.Is(err, fs.ErrNotExist) {
		return false
	}
	return err != nil || strings.TrimSpace(string(data)) != "0"
}

// saveInstanceReadOnly 记下某个禅道实例的只读开关，原子替换；写失败时原来
// 的开关不动。
func saveInstanceReadOnly(root, server string, readOnly bool) error {
	id, err := instanceID(server)
	if err != nil {
		return err
	}
	if strings.TrimSpace(root) == "" {
		return fmt.Errorf("zentao data directory is empty")
	}
	dir := filepath.Join(root, "profiles", id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create zentao instance directory: %w", err)
	}
	value := "0"
	if readOnly {
		value = "1"
	}
	path := filepath.Join(dir, zentaoReadOnlyFileName)
	temp, err := os.CreateTemp(dir, "."+zentaoReadOnlyFileName+".tmp-*")
	if err != nil {
		return fmt.Errorf("create temporary zentao read-only file: %w", err)
	}
	tempPath := temp.Name()
	defer func() {
		_ = temp.Close()
		_ = os.Remove(tempPath)
	}()
	if err := temp.Chmod(0o600); err != nil {
		return fmt.Errorf("secure temporary zentao read-only file: %w", err)
	}
	if _, err := temp.WriteString(value); err != nil {
		return fmt.Errorf("write temporary zentao read-only file: %w", err)
	}
	if err := temp.Sync(); err != nil {
		return fmt.Errorf("sync temporary zentao read-only file: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close temporary zentao read-only file: %w", err)
	}
	if err := os.Rename(tempPath, path); err != nil {
		return fmt.Errorf("replace zentao read-only file: %w", err)
	}
	return nil
}

// Legacy files have no owner metadata. Never claim them on first login.
func openAccountSession(ctx context.Context, root, server, account string, gateway application.ZentaoGateway, notifier application.Notifier, mode func() string) (*accountSession, error) {
	id, err := instanceID(server)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(root, "profiles", id, profileHash(account))
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, application.ErrStateLoad
	}
	// 只读开关按实例保存：新会话一建立就按它来，登录后到界面收到开关状态
	// 之间的这段时间里也不会有写请求发出去。
	if switchable, ok := gateway.(application.ReadOnlyGateway); ok {
		switchable.SetReadOnly(instanceReadOnly(root, server))
	}
	controller, err := application.NewController(ctx, gateway, storage.FileSnapshotStore{Path: filepath.Join(dir, "state.json")}, notifier)
	if err != nil {
		return nil, err
	}
	s := &accountSession{account: account, gateway: gateway, controller: controller, mode: mode}
	// If SQLite is unavailable, lists and popups remain usable.
	if history, err := notifyhistory.Open(filepath.Join(dir, "notify.db")); err == nil {
		s.history = history
		_ = history.Trim(ctx, 10000)
		controller.SetOnSnapshot(func(snapshot application.Snapshot) { recordSnapshot(ctx, history, snapshot) })
		controller.SetOnChanges(func(ctx context.Context, changes []domain.Change) { recordChanges(ctx, history, changes) })
	}
	return s, nil
}

func (s *accountSession) close() {
	s.controller.Stop()
	if s.history != nil {
		_ = s.history.Close()
	}
}

// recordSnapshot 把一次成功刷新的总量快照写入该账号的报表库。
func recordSnapshot(parent context.Context, history *notifyhistory.Store, snapshot application.Snapshot) {
	if history == nil {
		return
	}
	point := notifyhistory.SnapshotPoint{}
	for _, item := range snapshot.Items {
		switch {
		case item.Type == domain.ItemTask:
			point.TasksTotal++
			switch strings.ToLower(item.Status) {
			case "doing":
				point.TasksDoing++
			case "wait":
				point.TasksWait++
			case "pause":
				point.TasksPause++
			}
		case item.Type == domain.ItemBug && strings.EqualFold(item.Status, "active"):
			point.BugsActive++
		}
	}
	if len(snapshot.Totals) > 0 {
		point.TasksTotal = snapshot.Totals[domain.ItemTask]
		point.BugsActive = snapshot.Totals[domain.ItemBug]
		point.Total = snapshot.Totals[domain.ItemTask] + snapshot.Totals[domain.ItemBug] + snapshot.Totals[domain.ItemStory]
	} else {
		point.TasksTotal = len(snapshot.Items)
		point.Total = len(snapshot.Items)
	}
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	_ = history.AppendSnapshot(ctx, snapshot.LastSuccess, point)
}

func recordChanges(ctx context.Context, history *notifyhistory.Store, changes []domain.Change) {
	at := time.Now()
	entries := make([]notifyhistory.Entry, 0, len(changes))
	for _, change := range changes {
		entries = append(entries, notifyhistory.Entry{Time: at, Kind: string(change.Kind), ItemType: string(change.Item.Type), ItemID: change.Item.ID, Title: change.Item.Title, Project: change.Item.Project, OldStatus: change.Old, NewStatus: change.New})
	}
	_ = history.Append(ctx, at, entries)
}
