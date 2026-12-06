package zentao

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"chandao/zentaotray/internal/domain"
)

// editCommentPage22 是 22.7「修改备注」页的骨架（取自实机）：表单目标是对这条
// 备注的 editComment，备注是 zen-editor（名字 lastComment，当前内容在
// article 里），另有隐藏域 uid 与附件栏。
const editCommentPage22 = `<!DOCTYPE html><html><body><div id="mainContent">
<form class="form load-indicator form-ajax no-morph form-horz comment-form is-edit" action="/biz/index.php?m=action&amp;f=editComment&amp;actionID=650" method="post" zui-create zui-create-ajaxForm>
<zen-editor class="form-control" name="lastComment" upload-url="/biz/index.php?m=file&amp;f=ajaxUpload&amp;uid=6b147f7932d16"><article slot="content">实机回归：关掉只读后恢复</article></zen-editor>
<textarea class="form-control" rows="1"></textarea><input class="form-control hidden" type="text" name="uid" value="6b147f7932d16" id="uid" />
<div zui-create zui-create-fileSelector="{&quot;name&quot;:&quot;files[]&quot;}"></div>
</form></div></body></html>`

// legacyEditCommentPage 是旧版的修改备注页：纯文本框 lastComment。
const legacyEditCommentPage = `<html><body><form action="/biz/index.php?m=action&amp;f=editComment&amp;actionID=650" method="post">
<textarea name="lastComment" rows="4">旧内容</textarea></form></body></html>`

// 详情页的历史里，禅道只把最后一条记录上、当前账号写的备注标成可修改
// （commentEditable）；其余备注不标。
func TestParseItemDetailReportsEditableComment(t *testing.T) {
	for _, tc := range []struct {
		name    string
		actions string
		want    *domain.EditableComment
	}{
		{"最后一条是自己写的备注", `[
			{"id":647,"action":"edited","comment":"实机回归：清掉截止日期","commentEditable":false,"historyChanges":"修改了 <strong><i>截止日期</i></strong>。","content":"2026-12-06 04:57:46, 由 <strong>产品经理</strong> 编辑。"},
			{"id":650,"action":"commented","comment":"<p>实机回归：<br>关掉只读后恢复</p>","commentEditable":true,"content":"2026-12-06 05:14:51, 由 <strong>产品经理</strong> 添加备注。"}]`,
			&domain.EditableComment{ActionID: "650", Comment: "实机回归：\n关掉只读后恢复"}},
		{"最后一条不是自己写的", `[{"id":647,"action":"commented","comment":"自己的旧备注","commentEditable":false},{"id":651,"action":"commented","comment":"别人的备注"}]`, nil},
		{"没有历史记录", `[]`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := fmt.Sprintf(`{"objectID":28,"objectType":"task","actions":%s}`, tc.actions)
			body := fmt.Sprintf(`<div id="mainContent"><div class="detail-main">任务 28</div>
<div zui-key="historyWrapper"><div zui-create-historyPanel="%s"></div></div></div>`, html.EscapeString(config))
			detail, err := ParseItemDetail([]byte(body), "https://zentao.example/biz/index.php?m=task&f=view&taskID=28", domain.ItemTask, "28")
			if err != nil {
				t.Fatalf("ParseItemDetail: %v", err)
			}
			got := detail.EditableComment
			if (got == nil) != (tc.want == nil) {
				t.Fatalf("EditableComment = %#v, want %#v", got, tc.want)
			}
			if got != nil && (got.ActionID != tc.want.ActionID || got.Comment != tc.want.Comment) {
				t.Fatalf("EditableComment = %#v, want %#v", got, tc.want)
			}
		})
	}
}

// 修改备注：先读修改页（按编号核对表单目标），再把新文字提交到同一个地址。
// 22.7 的备注框是 HTML 编辑器，文字转成 HTML；旧版的纯文本框按原文提交。
func TestServiceEditCommentSubmitsToItsOwnForm(t *testing.T) {
	for _, tc := range []struct {
		name, page, wantComment string
	}{
		{"22.7 的 HTML 编辑器", editCommentPage22, "<p>改好的备注</p>"},
		{"旧版的纯文本备注框", legacyEditCommentPage, "改好的备注"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests = append(requests, r.Method+" "+r.URL.RequestURI())
				switch {
				case r.Method == http.MethodGet && r.URL.RequestURI() == "/biz/index.php?m=action&f=editComment&actionID=650":
					fmt.Fprint(w, tc.page)
				case r.Method == http.MethodPost && r.URL.RequestURI() == "/biz/index.php?m=action&f=editComment&actionID=650":
					if err := r.ParseForm(); err != nil {
						t.Errorf("ParseForm: %v", err)
					}
					if got := r.PostFormValue("lastComment"); got != tc.wantComment {
						t.Errorf("lastComment = %q, want %q", got, tc.wantComment)
					}
					// 页面上的隐藏域原样带上；不带附件，也不删已有的附件。
					if got := r.PostFormValue("uid"); got != "6b147f7932d16" && tc.page == editCommentPage22 {
						t.Errorf("uid = %q", got)
					}
					if len(r.PostForm["deleteFiles"]) != 0 || (r.MultipartForm != nil && len(r.MultipartForm.File) != 0) {
						t.Errorf("editing the text must not touch the comment's files: %v", r.PostForm)
					}
					w.Header().Set("Content-Type", "application/json")
					fmt.Fprint(w, `{"status":"success","closeModal":true}`)
				default:
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.RequestURI())
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			client, err := New(server.URL+"/biz/", "test-user", "test-password")
			if err != nil {
				t.Fatal(err)
			}
			client.Edition = EditionStandard
			if err := NewService(client).EditComment(context.Background(), domain.ItemTask, "650", "改好的备注"); err != nil {
				t.Fatalf("EditComment: %v", err)
			}
			want := []string{"GET /biz/index.php?m=action&f=editComment&actionID=650", "POST /biz/index.php?m=action&f=editComment&actionID=650"}
			if strings.Join(requests, "|") != strings.Join(want, "|") {
				t.Fatalf("requests = %v, want %v", requests, want)
			}
		})
	}
}

// 修改页上没有对这条备注的表单（没权限时禅道回一段提示；或页面结构变了），
// 以及表单指向的是别的备注：都不提交。
func TestServiceEditCommentRefusesWithoutItsOwnForm(t *testing.T) {
	for _, tc := range []struct {
		name, page string
		wantErr    error
	}{
		{"没权限时的提示", `{"result":"fail","message":"抱歉，您无权进行该操作！"}`, ErrCommentFormNotFound},
		{"页面上没有表单", `<html><body><div id="mainContent">修改备注</div></body></html>`, ErrCommentFormNotFound},
		{"表单指向别的备注", strings.ReplaceAll(editCommentPage22, "actionID=650", "actionID=6501"), ErrCommentFormNotFound},
		{"表单越出当前实例", strings.ReplaceAll(editCommentPage22, "/biz/index.php?m=action", "https://evil.example/biz/index.php?m=action"), ErrActionFormTarget},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var posts atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					posts.Add(1)
				}
				fmt.Fprint(w, tc.page)
			}))
			defer server.Close()
			client, err := New(server.URL+"/biz/", "test-user", "test-password")
			if err != nil {
				t.Fatal(err)
			}
			client.Edition = EditionStandard
			err = NewService(client).EditComment(context.Background(), domain.ItemTask, "650", "改好的备注")
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("EditComment = %v, want %v", err, tc.wantErr)
			}
			if posts.Load() != 0 {
				t.Fatalf("the edit was submitted %d times without a matching form", posts.Load())
			}
		})
	}
}

// 只读模式下一个请求都不发；编号不对的备注也不发。
func TestServiceEditCommentRejectsReadOnlyAndBadID(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		fmt.Fprint(w, editCommentPage22)
	}))
	defer server.Close()
	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	service := NewService(client)
	client.SetReadOnly(true)
	if err := service.EditComment(context.Background(), domain.ItemTask, "650", "改好的备注"); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("EditComment in read-only mode = %v, want ErrReadOnly", err)
	}
	client.SetReadOnly(false)
	for _, id := range []string{"", "650x", "../650", "0"} {
		if err := service.EditComment(context.Background(), domain.ItemTask, id, "改好的备注"); err == nil {
			t.Errorf("EditComment accepted the action id %q", id)
		}
	}
	if err := service.EditComment(context.Background(), domain.ItemType("case"), "650", "改好的备注"); err == nil {
		t.Error("EditComment accepted an unsupported object type")
	}
	if requests.Load() != 0 {
		t.Fatalf("server received %d requests, want 0", requests.Load())
	}
}

// 企业版的修改页走伪静态地址，表单目标也按伪静态写法核对。
func TestServiceEditCommentUsesPrettyRouteOnEnterprise(t *testing.T) {
	var requests []string
	page := strings.ReplaceAll(editCommentPage22, "/biz/index.php?m=action&amp;f=editComment&amp;actionID=650", "/biz/action-editComment-650.html")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.RequestURI())
		if r.Method == http.MethodPost {
			if err := r.ParseForm(); err != nil {
				t.Errorf("ParseForm: %v", err)
			}
			if got := r.PostFormValue("lastComment"); got != "<p>改好的备注</p>" {
				t.Errorf("lastComment = %q", got)
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"result":"success","closeModal":true}`)
			return
		}
		fmt.Fprint(w, page)
	}))
	defer server.Close()
	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	client.Edition = EditionEnterprise
	if err := NewService(client).EditComment(context.Background(), domain.ItemTask, "650", "改好的备注"); err != nil {
		t.Fatalf("EditComment: %v", err)
	}
	want := []string{"GET /biz/action-editComment-650.html", "POST /biz/action-editComment-650.html"}
	if strings.Join(requests, "|") != strings.Join(want, "|") {
		t.Fatalf("requests = %v, want %v", requests, want)
	}
}
