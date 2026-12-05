package zentao

import (
	"context"
	"errors"
	"fmt"
	"io"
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

// 个人版/ZUI 详情页没有内联评论表单：回退到 action/comment 弹窗页提交。
func TestServiceAddCommentFallsBackToCommentDialog(t *testing.T) {
	var posted string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case isRefreshRandomRequest(r):
			fmt.Fprint(w, "123456")
		case isLoginRequest(r):
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"result":"success"}`)
		case r.Method == http.MethodGet && r.URL.Query().Get("f") == "view" && r.URL.Query().Get("bugID") == "312126":
			fmt.Fprint(w, `<div id="mainContent"><div class="detail-main">复现步骤</div></div>`)
		case r.Method == http.MethodGet && r.URL.Query().Get("m") == "action" && r.URL.Query().Get("f") == "comment":
			if r.URL.Query().Get("objectType") != "bug" || r.URL.Query().Get("objectID") != "312126" {
				t.Errorf("unexpected comment dialog query: %s", r.URL.RawQuery)
			}
			fmt.Fprint(w, `<form class="comment-form" id="zin_action_comment_form"
  action="/biz/index.php?m=action&amp;f=comment&amp;objectType=bug&amp;objectID=312126" method="post">
  <zen-editor initial-content></zen-editor><textarea rows="1"></textarea>
  <input type="hidden" name="uid" value="comment-token-9">
</form>`)
		case r.Method == http.MethodPost && r.URL.Query().Get("f") == "comment":
			if err := r.ParseForm(); err != nil {
				t.Errorf("ParseForm: %v", err)
			}
			if r.PostForm.Get("comment") == "" {
				t.Errorf("comment field missing: %v", r.PostForm)
			}
			posted = r.URL.RequestURI()
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"status":"success","closeModal":true}`)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.String())
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client, err := New(server.URL+"/biz/", "alice", "secret")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := client.Login(context.Background()); err != nil {
		t.Fatalf("Login: %v", err)
	}
	if err := NewService(client).AddComment(context.Background(), domain.ItemBug, "312126", "闭环结论"); err != nil {
		t.Fatalf("AddComment: %v", err)
	}
	if !strings.Contains(posted, "objectType=bug") || !strings.Contains(posted, "objectID=312126") {
		t.Fatalf("posted path = %q", posted)
	}
}

// 22.7 的备注表单是 HTML 编辑器：文字按 HTML 提交，换行才不会在禅道里
// 折成一行；附件是同一个表单里的 files[] 文件段。
func TestServiceAddCommentSendsHTMLAndAttachments(t *testing.T) {
	commentView := `<!DOCTYPE html><html><body><div id="mainContent"><div class="detail-main">任务 108</div>
<form class="comment-form" action="/biz/action-comment-task-108.html" method="post">
  <zen-editor></zen-editor><textarea rows="1"></textarea>
  <input type="hidden" name="uid" value="comment-token-9">
  <input type="file" name="files[]" multiple>
</form></div></body></html>`
	posts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case isRefreshRandomRequest(r):
			fmt.Fprint(w, "123456")
		case isLoginRequest(r):
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"result":"success"}`)
		case r.Method == http.MethodGet:
			fmt.Fprint(w, commentView)
		case r.Method == http.MethodPost && r.URL.Path == "/biz/action-comment-task-108.html":
			posts++
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				t.Errorf("ParseMultipartForm: %v (content type %q)", err, r.Header.Get("Content-Type"))
			}
			// 第二次只带附件：文字为空。
			want := "<p>第一行<br>第二行</p>"
			if posts > 1 {
				want = ""
			}
			if got := r.FormValue("comment"); got != want {
				t.Errorf("comment = %q, want %q", got, want)
			}
			if got := r.FormValue("uid"); got != "comment-token-9" {
				t.Errorf("hidden field uid = %q", got)
			}
			files := r.MultipartForm.File["files[]"]
			if len(files) != 2 {
				t.Fatalf("files[] = %d parts, want 2", len(files))
			}
			var names []string
			for _, header := range files {
				names = append(names, header.Filename)
				part, err := header.Open()
				if err != nil {
					t.Fatal(err)
				}
				content, _ := io.ReadAll(part)
				part.Close()
				if header.Filename == "日志.txt" && string(content) != "第一行\n第二行\n" {
					t.Errorf("attachment content = %q", content)
				}
				if header.Size == 0 {
					t.Errorf("attachment %q is empty", header.Filename)
				}
			}
			if strings.Join(names, ",") != "日志.txt,截图.png" {
				t.Errorf("attachments = %v", names)
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"status":"success","closeModal":true}`)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.String())
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client, err := New(server.URL+"/biz/", "alice", "secret")
	if err != nil {
		t.Fatal(err)
	}
	files := []domain.UploadFile{
		{Name: "日志.txt", Content: []byte("第一行\n第二行\n")},
		{Name: "截图.png", Content: []byte{0x89, 'P', 'N', 'G', 0, 1, 2}},
		{Name: "", Content: []byte("没有文件名的不发")},
	}
	if err := NewService(client).AddCommentWithFiles(context.Background(), domain.ItemTask, "108", "第一行\n第二行", files); err != nil {
		t.Fatalf("AddCommentWithFiles: %v", err)
	}

	// 只有附件没有文字也能提交：禅道用文件名当备注。
	if err := NewService(client).AddCommentWithFiles(context.Background(), domain.ItemTask, "108", "  ", files); err != nil {
		t.Fatalf("AddCommentWithFiles(attachments only): %v", err)
	}
	if posts != 2 {
		t.Fatalf("posts = %d, want 2", posts)
	}
}
