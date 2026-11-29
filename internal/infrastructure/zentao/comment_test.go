package zentao

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"chandao/zentaotray/internal/application"
	"chandao/zentaotray/internal/domain"
)

// commentViewPage 是任务详情页夹具：正文 + 评论表单（隐藏域 + 文本域）。
const commentViewPage = `<!DOCTYPE html>
<html><body>
<div class="detail-main"><h1>任务 108</h1></div>
<form method="post" action="index.php?m=action&f=comment&objectType=task&objectID=108" id="commentForm">
  <input type="hidden" name="uid" value="comment-token-1">
  <textarea name="comment" rows="5"></textarea>
  <button type="submit">保存</button>
</form>
</body></html>`

func commentFormServer(t *testing.T, posted *string, commentBody *string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case isRefreshRandomRequest(r):
			fmt.Fprint(w, "123456")
		case isLoginRequest(r):
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"result":"success"}`)
		case r.Method == http.MethodGet && r.URL.Query().Get("f") == "view" && r.URL.Query().Get("taskID") == "108":
			fmt.Fprint(w, commentViewPage)
		case r.Method == http.MethodPost && r.URL.Query().Get("f") == "comment":
			if err := r.ParseForm(); err != nil {
				t.Errorf("ParseForm: %v", err)
			}
			*posted = r.URL.RequestURI()
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, *commentBody)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.String())
			http.NotFound(w, r)
		}
	}))
}

func TestServiceAddCommentRoundTrip(t *testing.T) {
	var posted, body string
	body = `{"result":"success"}`
	server := commentFormServer(t, &posted, &body)
	defer server.Close()
	client, err := New(server.URL+"/biz/", "alice", "secret")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := client.Login(context.Background()); err != nil {
		t.Fatalf("Login: %v", err)
	}
	if err := NewService(client).AddComment(context.Background(), domain.ItemTask, "108", "智能体结论：已修复"); err != nil {
		t.Fatalf("AddComment: %v", err)
	}
	if !strings.Contains(posted, "f=comment") || !strings.Contains(posted, "objectID=108") {
		t.Fatalf("posted path = %q", posted)
	}
}

func TestServiceAddCommentClassifiesResponses(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want error
	}{
		{"json failure", `{"result":"fail","message":"内容为空"}`, ErrActionRejected},
		{"html without marker", `<html><body><p>处理中</p></body></html>`, ErrActionOutcomeUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var posted, body string
			body = tc.body
			server := commentFormServer(t, &posted, &body)
			defer server.Close()
			client, _ := New(server.URL+"/biz/", "alice", "secret")
			_ = client.Login(context.Background())
			err := NewService(client).AddComment(context.Background(), domain.ItemTask, "108", "备注")
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
		})
	}
}

// 详情页返回登录页 → 映射为应用层会话过期，控制器才能重登录重试。
func TestServiceAddCommentMapsSessionExpiry(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isRefreshRandomRequest(r) {
			fmt.Fprint(w, "123456")
			return
		}
		if isLoginRequest(r) {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"result":"success"}`)
			return
		}
		fmt.Fprint(w, `<html><body><form id="loginForm" action="/biz/user-login.html" method="post"><input name="account"><input name="password"></form></body></html>`)
	}))
	defer server.Close()
	client, _ := New(server.URL+"/biz/", "alice", "secret")
	_ = client.Login(context.Background())
	err := NewService(client).AddComment(context.Background(), domain.ItemTask, "108", "备注")
	if !errors.Is(err, application.ErrSessionExpired) {
		t.Fatalf("error = %v, want application session expiry", err)
	}
}
