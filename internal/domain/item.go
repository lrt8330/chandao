package domain

import "strings"

type ItemType string

const (
	ItemTask  ItemType = "task"
	ItemBug   ItemType = "bug"
	ItemStory ItemType = "story"
)

type Item struct {
	ID        string
	Type      ItemType
	Title     string
	Project   string
	Status    string
	UpdatedAt string
	URL       string
}

func (i Item) Key() string { return string(i.Type) + ":" + i.ID }

type DetailAttachment struct {
	Name string
	URL  string
	Size string
}

// UploadFile 是随备注一起上传的附件：文件名与内容。
type UploadFile struct {
	Name    string
	Content []byte
}

// 备注附件的上限：禅道按 upload_max_filesize 与 max_file_uploads 限制，这里
// 先在本地拦住明显超限的，免得整个备注（连文字）都提交失败。
const (
	MaxCommentAttachments     = 10
	MaxCommentAttachmentBytes = 20 << 20
	MaxCommentUploadBytes     = 50 << 20
)

type ItemDetail struct {
	Main        string
	Side        string
	History     []string
	Images      []string
	Attachments []DetailAttachment
	// ActionLinks 是详情页操作栏里该事项可用操作的链接（禅道操作方法名 →
	// 相对实例根的路径）。禅道按当前账号的权限和事项状态生成，地址带着执行、
	// 需求类型等参数；页面里读不到时为空。
	ActionLinks map[string]string
	// Title、Status 与 URL 来自详情页：按编号打开的事项没有列表行，界面靠
	// 这三项把它当成一条事项来显示和操作。Status 是状态码，页面里读不到时
	// 为空。
	Title  string
	Status string
	URL    string
}

// MyDashboard is the native summary of the Zentao /my dashboard.
type MyDashboard struct {
	Greeting   string
	Date       string
	TaskCount  int
	BugCount   int
	StoryCount int
	Overdue    string
	Projects   []DashboardProject
}

type DashboardProject struct {
	Name           string
	Owner          string
	Status         string
	People         string
	Consumed       string
	RemainingStory int
	RemainingTask  int
	RemainingBug   int
}

// Finished 判断状态是否已终结。终结中的事项会在增量同步时从指派列表
// 移除（与全量抓取「只保留未完成」的语义一致）。
func Finished(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "done", "cancel", "canceled", "cancelled", "closed", "resolved":
		return true
	}
	return false
}
