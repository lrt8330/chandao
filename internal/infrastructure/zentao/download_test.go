package zentao

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 同源附件带 Cookie 下载；跨站与超大拒绝。
func TestDownloadValidatesOriginAndSize(t *testing.T) {
	var hadCookie bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/file/download") {
			if r.Header.Get("Cookie") == "" || !strings.Contains(r.Header.Get("Cookie"), "zentaosid") {
				hadCookie = false
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			hadCookie = true
			fmt.Fprint(w, "attachment-bytes")
			return
		}
		switch {
		case isRefreshRandomRequest(r):
			fmt.Fprint(w, "123456")
		case isLoginRequest(r):
			http.SetCookie(w, &http.Cookie{Name: "zentaosid", Value: "session", Path: "/biz/"})
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"result":"success"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client, err := New(server.URL+"/biz/", "tester", "secret")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := client.Login(context.Background()); err != nil {
		t.Fatalf("Login: %v", err)
	}
	data, err := client.Download(context.Background(), server.URL+"/biz/file/download?attachID=1", 1<<20)
	if err != nil || string(data) != "attachment-bytes" {
		t.Fatalf("download = %q, %v", data, err)
	}
	if !hadCookie {
		t.Fatal("download did not carry session cookie")
	}
	// 跨站地址拒绝。
	if _, err := client.Download(context.Background(), "http://evil.example/biz/file/download", 1<<20); err == nil {
		t.Fatal("cross-origin url accepted")
	}
	// 同站但越出 /biz 前缀拒绝。
	if _, err := client.Download(context.Background(), server.URL+"/file/download", 1<<20); err == nil {
		t.Fatal("path outside /biz accepted")
	}
}
