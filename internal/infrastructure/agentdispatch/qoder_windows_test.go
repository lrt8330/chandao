//go:build windows

package agentdispatch

import (
	"os"
	"testing"
	"time"
)

// TestLiveQoderSession 会真的在 Qoder 里新建一个会话，默认跳过。
// 本机验证：CHANDAO_QODER_LIVE=1 go test ./internal/infrastructure/agentdispatch -run TestLiveQoderSession -v
func TestLiveQoderSession(t *testing.T) {
	if os.Getenv("CHANDAO_QODER_LIVE") != "1" {
		t.Skip("set CHANDAO_QODER_LIVE=1 to create a real Qoder session")
	}
	hwnd, ok := findWindowByTitle("Qoder", 5*time.Second)
	if !ok {
		t.Fatal("Qoder window not found")
	}
	name, err := prepareQoderSession(hwnd, `E:\1.1YPT\1Project\zhtc\webparkcore_v5.5.1`)
	if err != nil {
		t.Fatalf("prepareQoderSession: %v", err)
	}
	if name != "webparkcore_v5.5.1" {
		t.Fatalf("workspace = %q, want webparkcore_v5.5.1", name)
	}
}
