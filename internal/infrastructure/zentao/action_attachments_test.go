package zentao

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"chandao/zentaotray/internal/domain"
)

// finishPage22 是 22.7 任务完成页的骨架：备注是 zen-editor（HTML 编辑器），
// 另有隐藏域与附件栏（zui-create-fileSelector，提交名 files[]）。
const finishPage22 = `<!DOCTYPE html><html><body><div id="mainContent">
<form action="/biz/index.php?m=task&amp;f=finish&amp;taskID=28" id="zin_task_finish_28_form" class="form load-indicator form-ajax no-morph form-horz" method="post" zui-create zui-create-ajaxForm="{&quot;beforeSubmit&quot;:clickSubmit}">
<div class="form-row"><div class="form-group w-full" data-name="comment"><zen-editor class="form-control" name="comment" placeholder="可以在编辑器直接贴图。" upload-url="/biz/index.php?m=file&amp;f=ajaxUpload&amp;uid=kuid-77"></zen-editor><textarea class="form-control" rows="1"></textarea></div></div>
<div class="form-row"><div class="form-group w-full" data-name="files"><div zui-create zui-create-fileSelector="{&quot;name&quot;:&quot;files[]&quot;,&quot;mode&quot;:&quot;box&quot;,&quot;thumbnail&quot;:true,&quot;deleteName&quot;:&quot;deleteFiles&quot;,&quot;multiple&quot;:true}"></div></div></div>
<input type="hidden" name="uid" value="kuid-77">
<button type="submit" class="btn primary">完成</button>
</form></div></body></html>`

// legacyFinishPage 是旧版禅道的完成页：备注是纯文本框，附件是普通的文件框。
const legacyFinishPage = `<html><body><form action="/biz/index.php?m=task&amp;f=finish&amp;taskID=28" method="post">
<textarea name="comment" rows="1"></textarea><input type="file" name="files[]" multiple><input type="hidden" name="uid" value="kuid-77">
</form></body></html>`

// 操作页带附件栏（22.7 的 zui-create-fileSelector，提交名 files[]）或旧版的
// 文件框时，读出的表单标明可以带附件；没有附件栏的表单不标。
func TestParseActionFormFieldsReportsAttachments(t *testing.T) {
	for _, tc := range []struct {
		name string
		page string
		want bool
	}{
		{"22.7 的附件栏", finishPage22, true},
		// 实机上组件配置带着整个函数体（onAdd），不是严格 JSON，整体解析会失败。
		{"22.7 附件栏配置里带函数体", strings.Replace(finishPage22, `&quot;multiple&quot;:true}`, `&quot;multiple&quot;:true,&quot;maxFileSize&quot;:&quot;100MB&quot;,&quot;onAdd&quot;:function(file){
const dangerFileTypes = &quot;,php,jsp,py,html,htm,&quot;;
if(dangerFileTypes.indexOf(file.name) &gt; -1)
{
    zui.Modal.alert(&quot; 您选择的文件存在安全风险，系统将不予上传。&quot;);
    return false;
};
return true;
},&quot;fileActions&quot;:function(file){⏎return getFileActions(file);⏎}}`, 1), true},
		{"旧版文件框", legacyFinishPage, true},
		{"没有附件栏", `<form action="/biz/index.php?m=task&amp;f=finish&amp;taskID=28" method="post"><textarea name="comment"></textarea></form>`, false},
		{"别的上传控件不算", `<form action="/biz/index.php?m=task&amp;f=finish&amp;taskID=28" method="post"><input type="hidden" name="uid" value="1"><div zui-create zui-create-fileSelector="{&quot;name&quot;:&quot;avatar[]&quot;}"></div></form>`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			form, err := parseActionFormFields([]byte(tc.page), "task")
			if err != nil {
				t.Fatalf("parseActionFormFields: %v", err)
			}
			if form.Attachments != tc.want {
				t.Fatalf("Attachments = %v, want %v", form.Attachments, tc.want)
			}
		})
	}
}

// 读操作表单时把「可以带附件」一并告诉界面。
func TestServiceFetchActionFormReportsAttachments(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RequestURI() != "/biz/index.php?m=task&f=finish&taskID=28" {
			t.Errorf("unexpected request: %s", r.URL.RequestURI())
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, finishPage22)
	}))
	defer server.Close()
	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	client.Edition = EditionStandard
	form, err := NewService(client).FetchActionForm(context.Background(), domain.ItemTask, "28", "finish", "")
	if err != nil {
		t.Fatalf("FetchActionForm: %v", err)
	}
	if !form.Attachments || form.Action != "finish" || len(form.Fields) == 0 {
		t.Fatalf("form = %#v, want the finish form with an attachment field", form)
	}
}

// 操作表单带附件时改用 multipart 提交：字段、隐藏域与 files[] 文件段在同一个
// 请求里；没带附件时仍是普通的表单编码。22.7 的备注是 HTML 编辑器，文字先
// 转成 HTML；旧版的纯文本备注框按原文提交。
func TestServiceRunItemActionWithFilesUploadsAttachments(t *testing.T) {
	for _, tc := range []struct {
		name, page, wantComment string
	}{
		{"22.7 的 HTML 编辑器", finishPage22, "<p>第一行<br>第二行</p>"},
		{"旧版的纯文本备注框", legacyFinishPage, "第一行\n第二行"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var multipartPosts, formPosts atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodGet:
					fmt.Fprint(w, tc.page)
				case r.Method == http.MethodPost && r.URL.RequestURI() == "/biz/index.php?m=task&f=finish&taskID=28" && strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data"):
					multipartPosts.Add(1)
					if err := r.ParseMultipartForm(1 << 20); err != nil {
						t.Errorf("ParseMultipartForm: %v", err)
					}
					if got := r.FormValue("comment"); got != tc.wantComment {
						t.Errorf("comment = %q, want %q", got, tc.wantComment)
					}
					if got := r.FormValue("uid"); got != "kuid-77" {
						t.Errorf("hidden uid = %q", got)
					}
					files := r.MultipartForm.File["files[]"]
					if len(files) != 2 {
						t.Fatalf("files[] = %d parts, want 2", len(files))
					}
					for index, header := range files {
						want := []string{"压测通过", "png"}[index]
						if header.Filename != []string{"报告.txt", "曲线.png"}[index] {
							t.Errorf("files[%d] name = %q", index, header.Filename)
						}
						part, err := header.Open()
						if err != nil {
							t.Fatal(err)
						}
						content, _ := io.ReadAll(part)
						part.Close()
						if string(content) != want {
							t.Errorf("files[%d] = %q, want %q", index, content, want)
						}
					}
					w.Header().Set("Content-Type", "application/json")
					fmt.Fprint(w, `{"result":"success","closeModal":true}`)
				case r.Method == http.MethodPost:
					formPosts.Add(1)
					if err := r.ParseForm(); err != nil {
						t.Errorf("ParseForm: %v", err)
					}
					if got := r.FormValue("comment"); got != tc.wantComment {
						t.Errorf("comment = %q, want %q", got, tc.wantComment)
					}
					w.Header().Set("Content-Type", "application/json")
					fmt.Fprint(w, `{"result":"success","closeModal":true}`)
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
			service := NewService(client)
			fields := map[string][]string{"comment": {"第一行\n第二行"}}
			// 旧版页面没有附件栏：带附件也照常上传（服务端认 files[]）。
			files := []domain.UploadFile{
				{Name: "报告.txt", Content: []byte("压测通过")},
				{Name: "曲线.png", Content: []byte("png")},
				{Name: "", Content: []byte("没有文件名的不发")},
			}
			if err := service.RunItemActionWithFiles(context.Background(), domain.ItemTask, "28", "finish", fields, files, "", ""); err != nil {
				t.Fatalf("RunItemActionWithFiles: %v", err)
			}
			// 没带附件：与 RunItemActionWithFields 一样走表单编码。
			if err := service.RunItemActionWithFiles(context.Background(), domain.ItemTask, "28", "finish", fields, nil, "", ""); err != nil {
				t.Fatalf("RunItemActionWithFiles without files: %v", err)
			}
			if multipartPosts.Load() != 1 || formPosts.Load() != 1 {
				t.Fatalf("posts = %d multipart / %d form-encoded, want 1 / 1", multipartPosts.Load(), formPosts.Load())
			}
		})
	}
}

// 组件配置是 JS 对象字面量：name 按文本取，函数体、转义都不影响；取不到时为空。
func TestFileSelectorName(t *testing.T) {
	for _, tc := range []struct{ config, want string }{
		{`{"name":"files[]","mode":"box"}`, "files[]"},
		{`{ "name" : "files[]" , "onAdd":function(file){return "name"; } }`, "files[]"},
		{`{"name":"a\"b[]","label":"附件"}`, `a"b[]`},
		{`{"mode":"box","tip":"不超过 {maxFileSize}"}`, ""},
		{``, ""},
	} {
		if got := fileSelectorName(tc.config); got != tc.want {
			t.Errorf("fileSelectorName(`%s`) = %q, want %q", tc.config, got, tc.want)
		}
	}
}
