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
	// submit 是点中的提交按钮（操作表单 Submits 项的 Status，如需求变更的
	// 「保存暂不提交」），空表示主按钮。
	RunItemActionWithFields(ctx context.Context, itemType domain.ItemType, id, action string, fields map[string][]string, pagePath, submit string) error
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

// MyListViewGateway loads one of the 地盘 lists by view: created tasks and
// stories, resolved bugs, bugs I assigned, bugs waiting for my confirmation.
type MyListViewGateway interface {
	FetchMyListView(ctx context.Context, view domain.MyListView) ([]domain.Item, error)
}

// CommentFilesGateway 支持随备注上传附件：禅道 22.7 的备注表单带 files[]，
// 文字与附件在同一个表单里提交。
type CommentFilesGateway interface {
	AddCommentWithFiles(ctx context.Context, itemType domain.ItemType, id, comment string, files []domain.UploadFile) error
}

// ActionFilesGateway 支持操作表单带附件：完成、解决、变更这类操作页带附件栏
// （files[]），附件与字段在同一个表单里提交。
type ActionFilesGateway interface {
	RunItemActionWithFiles(ctx context.Context, itemType domain.ItemType, id, action string, fields map[string][]string, files []domain.UploadFile, pagePath, submit string) error
}

// CommentEditorGateway 支持修改备注（禅道的「修改备注」）：只改得了事项最后
// 一条操作记录上、当前账号写的备注，actionID 是那条记录的编号。
type CommentEditorGateway interface {
	EditComment(ctx context.Context, itemType domain.ItemType, actionID, comment string) error
}

// CreateGateway 新建任务、需求、Bug。scopeID 是任务的执行编号、需求与 Bug 的
// 产品编号：先读范围清单（执行 / 产品），再读该范围下的新建页表单，最后提交。
// FetchCreateForm 只读；CreateItem 的 fields 约定同
// ActionFormGateway.RunItemActionWithFields，submit 同其 submit（需求「存为
// 草稿」是 draft，空表示主按钮），返回新事项的编号。createCtx 是新建的来路
// （从 Bug、需求来，或复制，见 domain.CreateContext），零值是普通新建。
type CreateGateway interface {
	FetchCreateScopes(ctx context.Context, itemType domain.ItemType) ([]domain.CreateScope, error)
	FetchCreateForm(ctx context.Context, itemType domain.ItemType, scopeID string, createCtx domain.CreateContext) (domain.ActionForm, error)
	CreateItem(ctx context.Context, itemType domain.ItemType, scopeID string, createCtx domain.CreateContext, fields map[string][]string, files []domain.UploadFile, submit string) (string, error)
}

// BatchGateway 多选后一次提交（禅道的批量接口）：一次只能是一种对象，action
// 是 domain.Batch* 之一，ids 是事项编号；params 是操作的参数（指派给、解决
// 方案与解决版本、评审结果与拒绝原因）。禅道的批量接口能做的先做、其余的
// 跳过：跳过了一部分时返回「跳过了一部分」类的错误并说明跳过了哪些——能
// 处理的已经处理了，调用方不论成败都该刷新列表。
type BatchGateway interface {
	RunBatchAction(ctx context.Context, itemType domain.ItemType, action string, ids []string, params map[string]string) error
}

// ReadOnlyGateway 是能按实例开关只读的网关。只读时除登录外的写请求在发出
// 前就被拒：界面上的操作与备注、CLI 自动处理的写回，不管从哪里进来都一样。
type ReadOnlyGateway interface {
	SetReadOnly(readOnly bool)
	ReadOnly() bool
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
