// 回传 API：每次调度在本机 127.0.0.1 随机端口起一个 HTTP 服务，桌面端
// 智能体（模型可执行命令时）用它上报过程与结论。单 run 有效，run 收尾
// 即关闭。
package agentdispatch

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"time"
)

// callbackServer 是一次运行的回传服务。
type callbackServer struct {
	server *http.Server
	url    string
	token  string
	runID  string
	run    *Run
}

type callbackEvent struct {
	RunID      string `json:"runId"`
	Token      string `json:"token"`
	Type       string `json:"type"`
	Message    string `json:"message"`
	Detail     string `json:"detail"`
	Completion string `json:"completion"`
}

func newToken() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}

// startCallbackServer 监听 127.0.0.1 随机端口；失败返回 nil（调度继续，
// 退化为只靠 result.md / 剪贴板导入）。
func startCallbackServer(run *Run) *callbackServer {
	cs := &callbackServer{token: newToken(), runID: run.ID(), run: run}
	mux := http.NewServeMux()
	mux.HandleFunc("/agent/events", cs.handleEvent)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil
	}
	cs.server = &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	cs.url = fmt.Sprintf("http://127.0.0.1:%d/agent/events", listener.Addr().(*net.TCPAddr).Port)
	go func() { _ = cs.server.Serve(listener) }()
	return cs
}

// maxEventBytes 限制回传请求体：事件只携带文本结论，超限视为异常请求。
const maxEventBytes = 4 << 20

func (cs *callbackServer) handleEvent(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var event callbackEvent
	r.Body = http.MaxBytesReader(w, r.Body, maxEventBytes)
	if err := json.NewDecoder(r.Body).Decode(&event); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	// 常量时间比较 token，避免逐字节提前返回泄露前缀。
	if subtle.ConstantTimeCompare([]byte(event.Token), []byte(cs.token)) != 1 || event.RunID != cs.runID {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	message := event.Message
	if event.Detail != "" && event.Detail != event.Message {
		message = event.Message + "\n" + event.Detail
	}
	if message == "" {
		message = event.Type
	}
	now := time.Now()
	switch event.Type {
	case "completed", "result":
		text := event.Detail
		if text == "" {
			text = event.Message
		}
		// 无论回报是否带正式标记，都把内容落进 result.md，保证 run 目录自洽。
		_, completed, err := cs.run.CompleteFromReport(text, "回传 API")
		if err != nil {
			http.Error(w, "failed to persist agent result", http.StatusInternalServerError)
			return
		}
		if !completed {
			if err := cs.run.WriteResult(text); err != nil {
				http.Error(w, "failed to persist agent result", http.StatusInternalServerError)
				return
			}
			if err := cs.run.Finish("done", message, event.Completion, true, now); err != nil {
				http.Error(w, "failed to persist agent status", http.StatusInternalServerError)
				return
			}
		}
	default:
		_ = cs.run.Event(now, event.Type, message)
	}
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprint(w, `{"ok":true}`)
}

// close 停止服务；收尾阶段调用，等待在途请求处理完。
func (cs *callbackServer) close() {
	if cs == nil || cs.server == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = cs.server.Shutdown(ctx)
}
