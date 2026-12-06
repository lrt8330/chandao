package ui

import (
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"chandao/zentaotray/internal/domain"
	"github.com/nsgo-dev/nsgo/core"
)

// 备注框里粘贴截图：文字照常进输入框，图片接成附件（名字自动起、内容原样）；
// 文件管理器里复制的文件也接成附件。随后随备注一起提交。
func TestItemCommentDialogAttachesPastedImagesAndFiles(t *testing.T) {
	items := []domain.Item{
		{ID: "7", Type: domain.ItemTask, Title: "补充接口文档", Project: "开放平台", Status: "wait"},
	}
	var gotComment string
	var gotFiles []core.File
	var commentDone func(string)
	props := WorkbenchProps{Data: WorkbenchData{Connected: true, Items: items}}
	props.OnAddItemComment = func(_ domain.Item, comment string, files []core.File, done func(string)) {
		gotComment, gotFiles, commentDone = comment, files, done
	}
	app := startWorkbench(t, props)

	log := filepath.Join(t.TempDir(), "服务日志.txt")
	if err := os.WriteFile(log, []byte("第一行\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// 文件管理器里「复制」的文件：剪贴板里是 file:///C:/… 形式的本地地址。
	logURL := (&url.URL{Scheme: "file", Path: "/" + filepath.ToSlash(log)}).String()

	app.Press("id:item-list >> text:补充接口文档")
	app.Settle()
	app.Press("id:add-item-comment")
	app.Settle()

	png := []byte("\x89PNG\r\n\x1a\n实机回归的截图")
	app.Paste("id:item-comment-text", core.PasteEvent{Text: "看截图", Files: []core.PastedFile{{MIME: "image/png", Data: png}}})
	app.Settle()
	app.Find("id:comment-attachment-0")
	// 只粘贴文字（没有图片）不添附件。
	app.Paste("id:item-comment-text", core.PasteEvent{Text: "，另有日志"})
	app.Settle()
	if app.Exists("id:comment-attachment-1") {
		t.Fatal("pasting plain text added an attachment")
	}
	app.Paste("id:item-comment-text", core.PasteEvent{URIs: []string{logURL}})
	app.Settle()
	app.Find("id:comment-attachment-1")
	app.Find("text:服务日志.txt")

	app.Press("id:submit-item-comment")
	app.Settle()
	if gotComment != "看截图，另有日志" {
		t.Fatalf("comment = %q, want the pasted text", gotComment)
	}
	if len(gotFiles) != 2 {
		t.Fatalf("files = %#v, want the pasted image and the copied file", gotFiles)
	}
	if name := gotFiles[0].Name; !strings.HasPrefix(name, "粘贴图片-") || !strings.HasSuffix(name, ".png") {
		t.Fatalf("pasted image name = %q", name)
	}
	for index, want := range [][]byte{png, []byte("第一行\n")} {
		opened, err := gotFiles[index].Open()
		if err != nil {
			t.Fatalf("open attachment %d: %v", index, err)
		}
		content, _ := io.ReadAll(opened)
		opened.Close()
		if string(content) != string(want) {
			t.Fatalf("attachment %d = %q, want %q", index, content, want)
		}
	}
	commentDone("")
	app.WaitForGone("id:item-comment", time.Second)
}

// 没名字的粘贴内容按 MIME 起名；有名字的原样用。
func TestPastedFileName(t *testing.T) {
	if got := pastedFileName("", "image/jpeg"); !strings.HasSuffix(got, ".jpg") || !strings.HasPrefix(got, "粘贴图片-") {
		t.Fatalf("jpeg name = %q", got)
	}
	if got := pastedFileName("", ""); !strings.HasSuffix(got, ".png") {
		t.Fatalf("name without MIME = %q, want a .png", got)
	}
	if got := pastedFileName("  截图.png ", "image/png"); got != "截图.png" {
		t.Fatalf("named paste = %q", got)
	}
	first, second := pastedFileName("", "image/png"), pastedFileName("", "image/png")
	if first == second {
		t.Fatalf("two pastes in a second got the same name %q", first)
	}
}

// 禅道的操作页带附件栏时，操作表单里给附件入口：选的文件与备注框里粘贴的
// 截图随表单一起提交，走带附件的回调。
func TestItemActionFormSubmitsAttachments(t *testing.T) {
	items := []domain.Item{
		{ID: "108", Type: domain.ItemTask, Title: "并发压测-任务", Project: "示例项目", Status: "doing", URL: "https://zentao.example.invalid/biz/task-view-108.html"},
	}
	var (
		plainRuns  int
		gotAction  string
		gotFields  map[string][]string
		gotFiles   []core.File
		actionDone func(string)
	)
	props := WorkbenchProps{Data: WorkbenchData{Connected: true, Items: items}}
	props.OnLoadItemActionForm = func(_ domain.Item, action, _ string, done func(domain.ActionForm, string)) {
		done(domain.ActionForm{Action: action, Attachments: true, Fields: []domain.ActionField{
			{Name: "comment", Label: "备注", Kind: domain.ActionFieldTextarea},
		}}, "")
	}
	props.OnRunItemAction = func(domain.Item, string, map[string][]string, string, string, func(string)) { plainRuns++ }
	props.OnRunItemActionWithFiles = func(_ domain.Item, action string, fields map[string][]string, files []core.File, _ string, _ string, done func(string)) {
		gotAction, gotFields, gotFiles, actionDone = action, fields, files, done
	}
	app := startWorkbench(t, props)
	previous := pickCommentFiles
	pickCommentFiles = func(cx *core.Scope, done func([]core.File, error)) {
		done([]core.File{{Name: "压测报告.txt", Size: 91}}, nil)
	}
	t.Cleanup(func() { pickCommentFiles = previous })

	app.Press("id:item-list >> text:并发压测-任务")
	app.Settle()
	app.Press("id:item-action-finish")
	app.Settle()
	app.Find("id:item-action-form")
	app.Find("id:add-comment-attachment")

	app.Type("id:action-field-comment", "压测通过")
	app.Settle()
	app.Paste("id:action-field-comment", core.PasteEvent{Files: []core.PastedFile{{Name: "曲线.png", MIME: "image/png", Data: []byte("png")}}})
	app.Settle()
	app.Find("id:comment-attachment-0")
	app.Find("text:曲线.png")
	app.Press("id:add-comment-attachment")
	app.Settle()
	app.Find("id:comment-attachment-1")
	app.Press("id:confirm-item-action")
	app.Settle()

	if plainRuns != 0 {
		t.Fatalf("an action with attachments went through the plain runner %d times", plainRuns)
	}
	if gotAction != "finish" || len(gotFields["comment"]) != 1 || gotFields["comment"][0] != "压测通过" {
		t.Fatalf("action = %q, comment = %v", gotAction, gotFields["comment"])
	}
	if len(gotFiles) != 2 || gotFiles[0].Name != "曲线.png" || gotFiles[0].Size != 3 || gotFiles[1].Name != "压测报告.txt" {
		t.Fatalf("files = %#v", gotFiles)
	}
	actionDone("")
	app.WaitForGone("id:item-action-form", time.Second)

	// 没带附件时照常走原来的回调：再开一次表单直接提交。
	app.Press("id:item-action-finish")
	app.Settle()
	app.Find("id:item-action-form")
	app.Press("id:confirm-item-action")
	app.Settle()
	if plainRuns != 1 {
		t.Fatalf("plain runs = %d, want 1 once the form has no attachments", plainRuns)
	}
}

// 禅道的操作页不带附件栏、或运行时没配带附件的回调时，操作表单里没有附件
// 入口，备注框里粘贴图片也不添附件。
func TestItemActionFormWithoutAttachmentSupport(t *testing.T) {
	items := []domain.Item{
		{ID: "108", Type: domain.ItemTask, Title: "并发压测-任务", Project: "示例项目", Status: "doing", URL: "https://zentao.example.invalid/biz/task-view-108.html"},
	}
	for _, tc := range []struct {
		name        string
		attachments bool
		withFiles   bool
	}{
		{"页面没有附件栏", false, true},
		{"没配带附件的回调", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			props := WorkbenchProps{Data: WorkbenchData{Connected: true, Items: items}}
			props.OnLoadItemActionForm = func(_ domain.Item, action, _ string, done func(domain.ActionForm, string)) {
				done(domain.ActionForm{Action: action, Attachments: tc.attachments, Fields: []domain.ActionField{
					{Name: "comment", Label: "备注", Kind: domain.ActionFieldTextarea},
				}}, "")
			}
			props.OnRunItemAction = func(domain.Item, string, map[string][]string, string, string, func(string)) {}
			if tc.withFiles {
				props.OnRunItemActionWithFiles = func(domain.Item, string, map[string][]string, []core.File, string, string, func(string)) {}
			}
			app := startWorkbench(t, props)
			app.Press("id:item-list >> text:并发压测-任务")
			app.Settle()
			app.Press("id:item-action-finish")
			app.Settle()
			app.Find("id:item-action-form")
			if app.Exists("id:add-comment-attachment") {
				t.Fatal("the action form offers attachments it cannot submit")
			}
			app.Paste("id:action-field-comment", core.PasteEvent{Files: []core.PastedFile{{MIME: "image/png", Data: []byte("png")}}})
			app.Settle()
			if app.Exists("id:comment-attachment-0") {
				t.Fatal("a pasted image became an attachment the form cannot submit")
			}
		})
	}
}

// 「我的」页与「待我评审」页的详情同样认只读：禅道只读时不给禅道操作与
// 备注，换成说明。
func TestMyAndReviewPagesRespectReadOnly(t *testing.T) {
	story := domain.Item{ID: "2340", Type: domain.ItemStory, Title: "登录流程改版", Project: "示例项目", Status: "reviewing"}
	detail := func(item domain.Item, done func(domain.ItemDetail, string)) {
		done(domain.ItemDetail{Main: "正文", ActionLinks: map[string]string{"review": "story-review-" + item.ID + "-product-story.html"}}, "")
	}
	t.Run("待我评审", func(t *testing.T) {
		app := startPage(t, func(cx *core.Scope) core.Node {
			return reviewBody(cx, func(done func([]domain.Item, string)) { done([]domain.Item{story}, "") }, ReviewCallbacks{
				LoadDetail:     detail,
				LoadActionForm: func(domain.Item, string, string, func(domain.ActionForm, string)) {},
				RunAction:      func(domain.Item, string, map[string][]string, string, string, func(string)) {},
				AddComment:     func(domain.Item, string, []core.File, func(string)) {},
				ReadOnly:       func() bool { return true },
			})
		})
		app.Press("id:review-item-story-2340")
		app.Settle()
		app.Find("id:item-readonly")
		for _, id := range []string{"item-action-review", "add-item-comment"} {
			if app.Exists("id:" + id) {
				t.Fatalf("read-only review detail still offers %s", id)
			}
		}
	})
	t.Run("我的", func(t *testing.T) {
		task := domain.Item{ID: "2339", Type: domain.ItemTask, Title: "分给我的任务", Project: "企业管理系统", Status: "doing"}
		views := myListViews{
			Load:           func(_ domain.MyListView, done func([]domain.Item, string)) { done([]domain.Item{task}, "") },
			LoadActionForm: func(domain.Item, string, string, func(domain.ActionForm, string)) {},
			RunAction:      func(domain.Item, string, map[string][]string, string, string, func(string)) {},
			AddComment:     func(domain.Item, string, []core.File, func(string)) {},
			ReadOnly:       func() bool { return true },
		}
		app := startMyDashboard(t, views.Load, detail, views)
		app.Press("id:my-tab-task")
		app.Settle()
		app.Press("id:my-dashboard-table >> text:分给我的任务")
		app.Settle()
		app.Find("id:item-readonly")
		for _, id := range []string{"item-action-finish", "add-item-comment"} {
			if app.Exists("id:" + id) {
				t.Fatalf("read-only my-page detail still offers %s", id)
			}
		}
	})
}
