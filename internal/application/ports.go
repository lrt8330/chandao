// Package application defines use-case ports independent of their implementations.
package application

import (
	"context"
	"time"

	"chandao/zentaotray/internal/domain"
)

// ItemPage is one server-side page of assigned records. Total includes all
// statuses because Zentao cannot cheaply count only unfinished assignments.
type ItemPage struct {
	Items    []domain.Item
	Total    int
	Page     int
	PageSize int
}

// RecentItems is the lightweight polling result used for change notifications.
type RecentItems struct {
	Items  []domain.Item
	Totals map[domain.ItemType]int
}

// DetailGateway fetches the full detail document for one assigned item.
type DetailGateway interface {
	FetchItemDetail(ctx context.Context, itemType domain.ItemType, id string) (domain.ItemDetail, error)
}

// RecentGateway fetches only the newest assigned records and per-type totals.
type RecentGateway interface {
	FetchRecentItems(ctx context.Context, limit int) (RecentItems, error)
}

// PageGateway fetches assigned records on demand. An empty kind means all types.
type PageGateway interface {
	FetchAssignedPage(ctx context.Context, kind domain.ItemType, page, pageSize int) (ItemPage, error)
}

// ZentaoGateway provides authenticated access to the current user's assigned items.
type ZentaoGateway interface {
	Login(ctx context.Context) error
	FetchAssignedItems(ctx context.Context) ([]domain.Item, error)
	// FetchAssignedItemsUpdatedSince 增量抓取 lastEditedDate 晚于 since 的
	// 事项（含已完成状态）。超出预算时返回 ErrIncrementalBudgetExceeded，
	// 调用方应回退全量抓取。
	FetchAssignedItemsUpdatedSince(ctx context.Context, since time.Time) ([]domain.Item, error)
	// RunItemAction 对一条事项执行生命周期操作（task: start/finish/pause/
	// cancel/close；bug: resolve/activate/close）。会话失效返回会话过期类
	// 错误，调用方可重新登录后重试。
	RunItemAction(ctx context.Context, itemType domain.ItemType, id, action string) error
	// AddComment 在事项详情页追加一条评论（备注）。会话失效返回会话过期
	// 类错误；评论不校验事项状态（完结事项也可备注）。
	AddComment(ctx context.Context, itemType domain.ItemType, id, comment string) error
	// DownloadAttachment 带会话下载同源附件，至多 maxBytes 字节。
	DownloadAttachment(ctx context.Context, rawURL string, maxBytes int64) ([]byte, error)
}

// ActionFormGateway 提供操作页字段描述与带字段的提交。网页通道实现它；
// 只有 API 通道的网关可以只实现 ZentaoGateway。
type ActionFormGateway interface {
	// FetchActionForm 读取操作页可编辑字段（只读）。pagePath 是详情页操作栏
	// 里该操作的链接（禅道按权限与状态生成，带执行、需求类型等参数），为空
	// 时按「对象-方法-ID」规则拼。
	FetchActionForm(ctx context.Context, itemType domain.ItemType, id, action, pagePath string) (domain.ActionForm, error)
	// RunItemActionWithFields 在页面预填值之上应用用户填写的字段再提交。
	RunItemActionWithFields(ctx context.Context, itemType domain.ItemType, id, action string, fields map[string][]string, pagePath string) error
}

// Notifier delivers changes detected by a successful refresh.
type Notifier interface {
	Notify(ctx context.Context, changes []domain.Change)
}

// DashboardGateway loads the current user's /my dashboard summary.
type DashboardGateway interface {
	FetchMyDashboard(ctx context.Context) (domain.MyDashboard, error)
}

// MyWorkGateway loads one of the clickable /my-work lists.
type MyWorkGateway interface {
	FetchMyWorkItems(ctx context.Context, kind domain.ItemType) ([]domain.Item, error)
}

// ReviewGateway loads the stories that wait for the current account's review.
type ReviewGateway interface {
	FetchReviewItems(ctx context.Context) ([]domain.Item, error)
}

// CreatedBugsGateway loads the bugs opened by the current account (ZenTao
// 「地盘 → 贡献 → Bug」, resolved and closed ones included). They sit outside
// the assigned baseline.
type CreatedBugsGateway interface {
	FetchCreatedBugs(ctx context.Context) ([]domain.Item, error)
}

// CommentFilesGateway 支持随备注上传附件：禅道 22.7 的备注表单带 files[]，
// 文字与附件在同一个表单里提交。
type CommentFilesGateway interface {
	AddCommentWithFiles(ctx context.Context, itemType domain.ItemType, id, comment string, files []domain.UploadFile) error
}

// SnapshotStore loads and saves the local application state.
type SnapshotStore interface {
	Load(ctx context.Context) (Snapshot, error)
	Save(ctx context.Context, snapshot Snapshot) error
}

// CredentialStore keeps account values in a secure store.
type CredentialStore interface {
	Get(account string) (string, bool, error)
	Set(account, value string) error
	Delete(account string) error
}
