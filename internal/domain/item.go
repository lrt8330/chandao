package domain

import (
	"strconv"
	"strings"
	"time"
)

type ItemType string

const (
	ItemTask  ItemType = "task"
	ItemBug   ItemType = "bug"
	ItemStory ItemType = "story"
	// ItemTodo 是禅道待办（地盘 → 待办），ItemTestCase 是测试用例，ItemTestTask
	// 是测试单。它们只在「我的」页里出现，不进指派基线，不参与轮询与通知。
	ItemTodo     ItemType = "todo"
	ItemTestCase ItemType = "testcase"
	ItemTestTask ItemType = "testtask"
)

// AssignedKinds 是指派列表里的三类事项（轮询、通知与报表只看它们）。
func AssignedKinds() []ItemType { return []ItemType{ItemTask, ItemStory, ItemBug} }

// Known 表示这是应用认识的事项类型。
func (t ItemType) Known() bool {
	switch t {
	case ItemTask, ItemBug, ItemStory, ItemTodo, ItemTestCase, ItemTestTask:
		return true
	}
	return false
}

type Item struct {
	ID        string
	Type      ItemType
	Title     string
	Project   string
	Status    string
	UpdatedAt string
	URL       string
	// Deadline 是截止日期（DateLayout）；没填时为空。
	Deadline string
	// Pri 是优先级（禅道的 pri：1–4，数字越小越急）；行里没有这个字段、或是
	// 旧版页面的行时为 0。
	Pri int
	// Unconfirmed 标出还没确认的 Bug（禅道的 confirmed=0）：新报的 Bug 指派给谁
	// 就由谁确认。其余事项、旧版页面与旧快照里恒为 false。
	Unconfirmed bool
	// Private 标出私人事务的禅道待办（禅道的 private）：禅道不给这类待办「指派」
	// 的入口（todo::isClickable），界面照做。只有地盘列表的行里读得到；按编号
	// 打开的待办、其余事项与旧快照里恒为 false。
	Private bool
}

// DateLayout 是事项上日期字段的写法，与禅道列表行里的一致。
const DateLayout = "2006-01-02"

func (i Item) Key() string { return string(i.Type) + ":" + i.ID }

// PriorityLabel 返回优先级在界面上的写法（P1–P4）；行里没有优先级时为空。
func (i Item) PriorityLabel() string {
	if i.Pri < 1 || i.Pri > 4 {
		return ""
	}
	return "P" + strconv.Itoa(i.Pri)
}

// DueWeek 是「一周内到期」的天数。
const DueWeek = 7

// DueSoon 判断是否在一周内到期：截止日期落在今天到 today+DueWeek 之间（含
// 两端），已延期的另算，不在这里。
func (i Item) DueSoon(today time.Time) bool {
	if i.Deadline == "" || i.Overdue(today) {
		return false
	}
	return i.Deadline <= today.AddDate(0, 0, DueWeek).Format(DateLayout)
}

// Overdue 判断事项是否「已延期」：与禅道地盘欢迎总览的口径一致——截止日期
// 早于 today 的、指派给我的未开始/进行中的任务与激活的 Bug。暂停的任务、
// 已解决的 Bug 不算；需求没有截止日期。
func (i Item) Overdue(today time.Time) bool {
	switch i.Type {
	case ItemTask:
		if i.Status != "wait" && i.Status != "doing" {
			return false
		}
	case ItemBug:
		if i.Status != "active" {
			return false
		}
	default:
		return false
	}
	return i.Deadline != "" && i.Deadline < today.Format(DateLayout)
}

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
	// Sections 是详情页上分好组的内容，按页面顺序：侧栏各页签里「标签 → 值」
	// 的字段（基本信息、任务的一生、工时信息……），以及指向别的记录的链接
	// （父任务、相关需求、子任务、相关 Bug……）。22.7 的详情页才有；旧版页面
	// 为空，界面退回显示 Side 的整段文字。
	Sections []DetailSection
	// Workhours 是这条事项上登记过的工时（禅道的「记录工时」），从旧到新。
	// 22.7 只在历史记录里带着它们，页面又只带最近的操作记录，所以可能不全。
	Workhours []WorkhourEntry
	// EditableComment 是禅道允许当前账号修改的那条备注，没有则为 nil。禅道
	// 只允许改事项最后一条操作记录上、当前账号写的备注（纯备注，或完成、
	// 解决这类操作随手写的）；之后再有人操作就不能改了。禅道不支持删除备注。
	EditableComment *EditableComment
	// Scope 是事项的归属：任务所属的执行，需求与 Bug 所属的产品。详情里的
	// 转化（复制、Bug 转需求）按它打开新建页；页面上读不到时编号为空。
	Scope DetailScope
}

// DetailScope 是一条事项的归属范围，编号与名字都取自详情页的「基本信息」。
type DetailScope struct {
	// Execution 是任务所属的执行编号，ExecutionLabel 是它的名字。
	Execution      string
	ExecutionLabel string
	// Product 是需求 / Bug 所属的产品编号，ProductLabel 是它的名字。
	Product      string
	ProductLabel string
	// Branch 是 Bug 所在产品的分支编号，产品开了分支时才不是 0。
	Branch string
}

// DetailSection 是详情里的一组内容：要么是一页签「标签 → 值」的字段
// （Fields），要么是一组指向别的对象的链接（Links），如相关 Bug、子任务。
type DetailSection struct {
	Title string
	// Fields 是「标签 → 值」的字段，按页面顺序，值为空的也在（禅道把没填的
	// 字段也列出来）。
	Fields []DetailField
	// Links 是这组里指向别的对象的链接。
	Links []DetailLink
	// Count 是这组链接在禅道里显示的条数（相关 Bug 3 这类标题旁的数字）；
	// Counted 为 false 表示页面上没有这个数。
	Count   int
	Counted bool
}

// DetailField 是详情里的一个字段：标签与值。值本身是链接时（所属执行、相关
// 需求……）带着它的地址。
type DetailField struct {
	Label string
	Value string
	URL   string
}

// DetailLink 是详情里指向另一个对象的链接（父任务、相关需求、子任务、相关
// Bug……）。
type DetailLink struct {
	// Label 是显示的文字（标题或名称），Meta 是跟在后面的补充（状态、指派给）。
	Label string
	Meta  string
	// URL 是这个对象的详情页地址（绝对地址，去掉了会话参数）。
	URL string
	// Kind 与 ID 是链接指向的对象类型与编号（task、bug、story……）；页面上
	// 认不出对象时为空，只能按地址打开。
	Kind string
	ID   string
}

// WorkhourEntry 是一条登记过的工时。
type WorkhourEntry struct {
	// Date 是登记时间（YYYY-MM-DD HH:MM:SS）。
	Date string
	// Account 是登记人（禅道页面上的显示名）。
	Account string
	// Hours 是这次登记的耗时（小时），页面上读不出来时为空。
	Hours string
	// Work 是工作内容（登记时填的备注）。
	Work string
}

// EditableComment 是一条可以修改的备注。
type EditableComment struct {
	// ActionID 是这条操作记录（备注）在禅道里的编号，修改时按它找。
	ActionID string
	// Comment 是备注当前的文字（从禅道的 HTML 还原成的纯文本）。
	Comment string
}

// MyDashboard is the native summary of the Zentao /my dashboard.
type MyDashboard struct {
	Greeting   string
	Date       string
	TaskCount  int
	BugCount   int
	StoryCount int
	// Overdue 是「已延期」的数量（见 Item.Overdue）：延期的任务数加延期的
	// Bug 数。OverdueKnown 为 false 表示这个数数不出来，界面显示「—」而不是
	// 0——22 起欢迎总览不再给这一栏，要等三类列表都读到了才数得出来。
	Overdue      int
	OverdueKnown bool
	Projects     []DashboardProject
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
