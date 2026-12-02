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

// ItemActionFormGateway reads the prefilled fields of a lifecycle action form
// (assignee, real start time, hours, comment), so the UI can present the same
// form Zentao shows before submitting.
type ItemActionFormGateway interface {
	FetchItemActionFields(ctx context.Context, itemType domain.ItemType, id, action string) (map[string]string, error)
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
	// cancel/close；bug: resolve/activate/close）。fields 是操作表单里用户
	// 编辑过的值（按禅道提交名，如 assignedTo/consumed/left/comment），
	// 为空表示沿用页面预填值。会话失效返回会话过期类错误，调用方可重新
	// 登录后重试。
	RunItemAction(ctx context.Context, itemType domain.ItemType, id, action string, fields map[string]string) error
	// AddComment 在事项详情页追加一条评论（备注）。会话失效返回会话过期
	// 类错误；评论不校验事项状态（完结事项也可备注）。
	AddComment(ctx context.Context, itemType domain.ItemType, id, comment string) error
	// DownloadAttachment 带会话下载同源附件，至多 maxBytes 字节。
	DownloadAttachment(ctx context.Context, rawURL string, maxBytes int64) ([]byte, error)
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
