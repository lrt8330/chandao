// Package localapi 是禅道助手 GUI 进程内的本机 HTTP API：供 MCP 子进程
// （--mcp 模式）读取指派事项、详情并把智能体结论登记为运行记录。
// 仅绑定 127.0.0.1，使用每次启动随机 token；端点写入数据目录
// localapi.json 供子进程发现。
package localapi

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"chandao/zentaotray/internal/domain"
)

// EndpointFile 是发现文件：GUI 启动后写入，退出时删除。
const EndpointFile = "localapi.json"

// Backend 由运行时实现。
type Backend interface {
	// AssignedItems 返回当前指派事项；itemType/project 为空表示不过滤。
	AssignedItems(ctx context.Context, itemType, project string) ([]domain.Item, error)
	// ItemDetail 读取任意事项的完整详情（不要求在基线内）。
	ItemDetail(ctx context.Context, itemType domain.ItemType, id string) (domain.ItemDetail, error)
	// ReportResult 把外部智能体的结论登记为一条运行记录，返回 runID。
	ReportResult(ctx context.Context, itemType domain.ItemType, id, analysis, completion, result string) (string, error)
}

// Endpoint 是发现文件内容。
type Endpoint struct {
	URL   string `json:"url"`
	Token string `json:"token"`
	PID   int    `json:"pid"`
}

// Server 是运行中的本机 API。
type Server struct {
	backend  Backend
	listener net.Listener
	http     *http.Server
	token    string
	dir      string
	mu       sync.Mutex
	closed   bool
}

// Start 监听 127.0.0.1 随机端口并写入发现文件。
func Start(dir string, backend Backend) (*Server, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen local api: %w", err)
	}
	token, err := randomToken()
	if err != nil {
		_ = listener.Close()
		return nil, err
	}
	s := &Server{backend: backend, listener: listener, token: token, dir: dir}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/items", s.handleItems)
	mux.HandleFunc("/api/item", s.handleItem)
	mux.HandleFunc("/api/report", s.handleReport)
	s.http = &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = s.http.Serve(listener) }()
	endpoint := Endpoint{
		URL:   fmt.Sprintf("http://127.0.0.1:%d", listener.Addr().(*net.TCPAddr).Port),
		Token: token,
		PID:   os.Getpid(),
	}
	data, _ := json.MarshalIndent(endpoint, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, EndpointFile), data, 0o600); err != nil {
		s.Close()
		return nil, fmt.Errorf("write endpoint file: %w", err)
	}
	return s, nil
}

// Close 停止服务并移除发现文件。
func (s *Server) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	s.mu.Unlock()
	_ = os.Remove(filepath.Join(s.dir, EndpointFile))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = s.http.Shutdown(ctx)
}

type itemsRequest struct {
	Type    string `json:"type"`
	Project string `json:"project"`
}

type itemRequest struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

type reportRequest struct {
	Type       string `json:"type"`
	ID         string `json:"id"`
	Analysis   string `json:"analysis"`
	Completion string `json:"completion"`
	Result     string `json:"result"`
}

// maxBodyBytes 限制请求体大小：本机 API 只接收结构化小请求，超大请求体
// 没有正当用途，直接拒掉避免内存被灌满。
const maxBodyBytes = 1 << 20

func (s *Server) authorized(r *http.Request) bool {
	header := r.Header.Get("Authorization")
	token := strings.TrimPrefix(header, "Bearer ")
	if token == "" {
		return false
	}
	// 常量时间比较，避免按字节提前返回泄露 token 前缀。
	return subtle.ConstantTimeCompare([]byte(token), []byte(s.token)) == 1
}

// decodeBody 在限长后解析 JSON 请求体。
func decodeBody(w http.ResponseWriter, r *http.Request, target any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	return json.NewDecoder(r.Body).Decode(target)
}

func (s *Server) handleItems(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || !s.authorized(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var req itemsRequest
	if err := decodeBody(w, r, &req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	items, err := s.backend.AssignedItems(ctx, req.Type, req.Project)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	writeJSON(w, items)
}

func (s *Server) handleItem(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || !s.authorized(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var req itemRequest
	if err := decodeBody(w, r, &req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	itemType, err := parseItemType(req.Type)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	detail, err := s.backend.ItemDetail(ctx, itemType, req.ID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	writeJSON(w, detail)
}

func (s *Server) handleReport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || !s.authorized(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var req reportRequest
	if err := decodeBody(w, r, &req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	itemType, err := parseItemType(req.Type)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	runID, err := s.backend.ReportResult(ctx, itemType, req.ID, req.Analysis, req.Completion, req.Result)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	writeJSON(w, map[string]string{"runId": runID})
}

func parseItemType(raw string) (domain.ItemType, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "task":
		return domain.ItemTask, nil
	case "bug":
		return domain.ItemBug, nil
	case "story":
		return domain.ItemStory, nil
	default:
		return "", errors.New("type must be task, bug or story")
	}
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(value)
}
