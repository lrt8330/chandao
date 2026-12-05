package ui

import (
	"strings"
	"testing"
	"time"

	"chandao/zentaotray/internal/domain"
	"github.com/nsgo-dev/nsgo/core"
)

// 备注可以带附件：选中的文件列在备注框里，可以单独移除，随文字一起提交；
// 数量与大小超限的原因写在备注框里，超限的文件一个都不加。
func TestItemCommentDialogAttachesFiles(t *testing.T) {
	items := []domain.Item{
		{ID: "109", Type: domain.ItemBug, Title: "登录页样式错乱", Project: "示例项目", Status: "active", URL: "https://zentao.example.invalid/biz/bug-view-109.html"},
	}
	var (
		gotComment  string
		gotFiles    []core.File
		commentDone func(string)
	)
	props := WorkbenchProps{Data: WorkbenchData{Connected: true, Items: items}}
	props.OnAddItemComment = func(item domain.Item, comment string, files []core.File, done func(string)) {
		gotComment, gotFiles, commentDone = comment, files, done
	}
	app := startWorkbench(t, props)

	picked := []core.File{}
	previous := pickCommentFiles
	pickCommentFiles = func(cx *core.Scope, done func([]core.File, error)) { done(picked, nil) }
	t.Cleanup(func() { pickCommentFiles = previous })

	app.Press("id:item-list >> text:登录页样式错乱")
	app.Settle()
	app.Press("id:add-item-comment")
	app.Settle()
	app.Find("id:item-comment")
	app.Type("id:item-comment-text", "附上日志")
	app.Settle()

	picked = []core.File{{Name: "日志.txt", Size: 812}, {Name: "截图.png", Size: 2*1<<20 + 200*1<<10}}
	app.Press("id:add-comment-attachment")
	app.Settle()
	app.Find("id:comment-attachment-0")
	app.Find("text:日志.txt")
	app.Find("text:812 B")
	app.Find("id:comment-attachment-1")
	app.Find("text:2.2 MB")
	app.Press("id:remove-comment-attachment-0")
	app.Settle()
	app.WaitForGone("id:comment-attachment-1", time.Second)
	if app.Exists("id:comment-attachment-0") == false || app.Exists("text:日志.txt") {
		t.Fatal("the removed attachment is still listed")
	}

	// 单个文件超限：说明原因，已有的附件不动。
	picked = []core.File{{Name: "录像.mp4", Size: domain.MaxCommentAttachmentBytes + 1}}
	app.Press("id:add-comment-attachment")
	app.Settle()
	app.Find("id:item-comment-error")
	app.Find("text:「录像.mp4」超过单个附件 20 MB 的上限。")
	app.Find("text:截图.png")

	picked = []core.File{{Name: "补充说明.md", Size: 40}}
	app.Press("id:add-comment-attachment")
	app.Settle()
	if app.Exists("id:item-comment-error") {
		t.Fatal("the limit message stays after a valid pick")
	}
	app.Find("id:comment-attachment-1")

	app.Press("id:submit-item-comment")
	app.Settle()
	if gotComment != "附上日志" {
		t.Fatalf("comment = %q", gotComment)
	}
	if len(gotFiles) != 2 || gotFiles[0].Name != "截图.png" || gotFiles[1].Name != "补充说明.md" {
		t.Fatalf("files = %#v", gotFiles)
	}
	commentDone("")
	app.Settle()
	app.WaitForGone("id:item-comment", time.Second)
}

// 只传附件不写文字也能提交；文字和附件都为空时提交按钮不可用。
func TestItemCommentDialogSubmitsAttachmentsOnly(t *testing.T) {
	items := []domain.Item{
		{ID: "7", Type: domain.ItemTask, Title: "补充接口文档", Project: "开放平台", Status: "wait"},
	}
	var gotFiles []core.File
	var commentDone func(string)
	props := WorkbenchProps{Data: WorkbenchData{Connected: true, Items: items}}
	props.OnAddItemComment = func(item domain.Item, comment string, files []core.File, done func(string)) {
		gotFiles, commentDone = files, done
	}
	app := startWorkbench(t, props)
	previous := pickCommentFiles
	pickCommentFiles = func(cx *core.Scope, done func([]core.File, error)) {
		done([]core.File{{Name: "接口文档.pdf", Size: 1<<20 + 512*1<<10}}, nil)
	}
	t.Cleanup(func() { pickCommentFiles = previous })

	app.Press("id:item-list >> text:补充接口文档")
	app.Settle()
	app.Press("id:add-item-comment")
	app.Settle()
	if app.Enabled("id:submit-item-comment") {
		t.Fatal("submit is enabled without text or attachments")
	}
	app.Press("id:add-comment-attachment")
	app.Settle()
	app.Find("id:comment-attachment-0")
	app.Find("text:1.5 MB")
	if !app.Enabled("id:submit-item-comment") {
		t.Fatal("submit stays disabled with an attachment and no text")
	}
	app.Press("id:submit-item-comment")
	app.Settle()
	if len(gotFiles) != 1 || gotFiles[0].Name != "接口文档.pdf" {
		t.Fatalf("files = %#v", gotFiles)
	}
	commentDone("")
}

func TestAddCommentAttachmentsLimits(t *testing.T) {
	if next, message := addCommentAttachments(nil, []core.File{{Name: "a", Size: 1}}); len(next) != 1 || message != "" {
		t.Fatalf("first attachment: %#v, %q", next, message)
	}
	tooMany := make([]core.File, domain.MaxCommentAttachments+1)
	for index := range tooMany {
		tooMany[index] = core.File{Name: "a", Size: 1}
	}
	if _, message := addCommentAttachments(nil, tooMany); !strings.Contains(message, "最多带 10 个附件") {
		t.Fatalf("count limit message = %q", message)
	}
	current := []core.File{{Name: "已有", Size: domain.MaxCommentUploadBytes - 1}}
	if next, message := addCommentAttachments(current, []core.File{{Name: "新", Size: 2}}); len(next) != 1 || !strings.Contains(message, "合计不能超过 50 MB") {
		t.Fatalf("total limit: %#v, %q", next, message)
	}
	for _, tc := range []struct {
		size int64
		want string
	}{{812, "812 B"}, {356 * 1 << 10, "356 KB"}, {1<<20 + 512*1<<10, "1.5 MB"}, {20 << 20, "20 MB"}, {domain.MaxCommentAttachmentBytes + 1, "20 MB"}} {
		if got := attachmentSize(tc.size); got != tc.want {
			t.Errorf("attachmentSize(%d) = %q, want %q", tc.size, got, tc.want)
		}
	}
	if next, message := addCommentAttachments(nil, nil); next != nil || message != "" {
		t.Fatalf("nothing picked: %#v, %q", next, message)
	}
}
