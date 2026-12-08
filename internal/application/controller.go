package application

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"chandao/zentaotray/internal/domain"
)

var (
	ErrSessionExpired            = errors.New("session expired")
	ErrIncrementalBudgetExceeded = errors.New("incremental sync exceeded page budget")
	ErrSnapshotTooLarge          = errors.New("snapshot exceeds item limit")
	ErrStateLoad                 = errors.New("load application state")
	// ErrStateSave 标记本地状态写入失败，界面据此提示检查数据目录权限。
	// 用哨兵错误而不是比对错误文本：文案随时会改，判定不该跟着改。
	ErrStateSave       = errors.New("save application state")
	ErrInvalidSettings = errors.New("invalid settings")
	ErrItemChanged     = errors.New("item no longer exists or its status changed")
	ErrPageUnsupported = errors.New("gateway does not support on-demand pages")
	// ErrCommentFilesUnsupported 网关不支持给备注上传附件（附件非空时）。
	ErrCommentFilesUnsupported = errors.New("current zentao channel does not support comment attachments")
	// ErrActionFilesUnsupported 网关不支持给操作表单上传附件（附件非空时）。
	ErrActionFilesUnsupported = errors.New("current zentao channel does not support action attachments")
	// ErrCommentEditUnsupported 网关不支持修改备注。
	ErrCommentEditUnsupported = errors.New("current zentao channel does not support editing comments")
	// ErrCommentNotEditable 这条备注已经不能改：禅道只允许改事项最后一条操作
	// 记录上、当前账号写的备注，提交前重读详情核对时对不上。
	ErrCommentNotEditable = errors.New("comment is no longer editable")
	// ErrCreateUnsupported 网关不支持新建任务、需求、Bug。
	ErrCreateUnsupported = errors.New("current zentao channel does not support creating items")
	// ErrBatchUnsupported 网关不支持批量操作，或这种对象没有这个批量操作。
	ErrBatchUnsupported = errors.New("current zentao channel does not support this batch action")
	// ErrBatchEmpty 批量操作没有选中任何事项。
	ErrBatchEmpty = errors.New("no items selected for the batch action")
)

// RefreshResult is the snapshot and changes produced by a successful refresh.
type RefreshResult struct {
	Snapshot Snapshot
	Changes  []domain.Change
}

// reconcileEvery 每隔多少次成功刷新做一次全量对账，纠正增量可能错过
// 的删除与漂移。
const (
	// reconcileEvery 每隔多少次成功刷新做一次全量对账，纠正增量可能错
	// 过的删除与漂移。
	reconcileEvery = 20
	// largeAccountItems / largeAccountReconcileInterval 大账号（指派列表
	// 巨大，全量爬取对服务端压力显著）按时间节流对账频率。
	largeAccountItems             = 10000
	largeAccountReconcileInterval = time.Hour
	maxSnapshotItems              = 20000
	persistEveryIncremental       = 10
	errorRetryInterval            = time.Minute
	resourceRetryInterval         = 5 * time.Minute
	recentItemLimit               = 10
)

// syncSafetyMargin 覆盖禅道时间戳精度与时钟偏差。
const syncSafetyMargin = 2 * time.Minute

// Controller coordinates authenticated polling, local state, and notifications.
type Controller struct {
	refreshMu       sync.Mutex
	lifecycleMu     sync.Mutex
	gateway         ZentaoGateway
	store           SnapshotStore
	notifier        Notifier
	snapshot        Snapshot
	loggedIn        bool
	reconciles      int
	onSnapshot      func(Snapshot)
	onChanges       func(context.Context, []domain.Change)
	cancel          context.CancelFunc
	done            chan struct{}
	settingsChanged chan struct{}
	pageCache       map[string]ItemPage
	// reviewItems 是「待我评审」列表最近一次的结果，createdItems 是「我创建的
	// Bug」列表最近一次的结果，pinnedItems 是用户按编号打开的事项及其最近一次
	// 读到的状态，listItems 是「我的」页其余列表（我创建的任务、我指派的
	// Bug……）最近一次的结果，键是列表名。不在指派基线里的事项读详情、做操作前
	// 用这几张表复核状态；哪张表里都没有的一律拒绝。
	reviewItems  map[string]domain.Item
	createdItems map[string]domain.Item
	pinnedItems  map[string]domain.Item
	listItems    map[string]map[string]domain.Item
}

// NewController loads the persisted baseline before polling can begin.
func NewController(ctx context.Context, gateway ZentaoGateway, store SnapshotStore, notifier Notifier) (*Controller, error) {
	snapshot, err := store.Load(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrStateLoad, err)
	}
	if err := snapshot.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrStateLoad, err)
	}
	return &Controller{
		gateway:         gateway,
		store:           store,
		notifier:        notifier,
		snapshot:        snapshot,
		settingsChanged: make(chan struct{}, 1),
		pageCache:       make(map[string]ItemPage),
	}, nil
}

// UpdateSettings validates and persists polling and notification preferences.
func (c *Controller) UpdateSettings(ctx context.Context, pollSeconds int, notificationsEnabled bool, popupSeconds int) error {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()

	snapshot := c.snapshot
	snapshot.PollSeconds = pollSeconds
	snapshot.NotificationsEnabled = notificationsEnabled
	snapshot.PopupSeconds = popupSeconds
	if !notificationsEnabled {
		snapshot.PendingNotifications = nil
	}
	if err := snapshot.Validate(); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidSettings, err)
	}
	if err := c.store.Save(ctx, snapshot); err != nil {
		return fmt.Errorf("%w: save settings: %w", ErrStateSave, err)
	}
	c.snapshot = snapshot
	select {
	case c.settingsChanged <- struct{}{}:
	default:
	}
	return nil
}

// UpdateAgentSettings 校验并持久化「交给桌面智能体」的配置。
func (c *Controller) UpdateAgentSettings(ctx context.Context, agent AgentSettings) error {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()

	snapshot := c.snapshot
	snapshot.Agent = agent
	if err := snapshot.Validate(); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidSettings, err)
	}
	if err := c.store.Save(ctx, snapshot); err != nil {
		return fmt.Errorf("%w: save settings: %w", ErrStateSave, err)
	}
	c.snapshot = snapshot
	return nil
}

// UpdateCLISettings 保存「处理流程」的 CLI 配置；校验失败不落盘。
func (c *Controller) UpdateCLISettings(ctx context.Context, cli CLISettings) error {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()

	snapshot := c.snapshot
	snapshot.CLI = cli
	if err := snapshot.Validate(); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidSettings, err)
	}
	if err := c.store.Save(ctx, snapshot); err != nil {
		return fmt.Errorf("%w: save cli settings: %w", ErrStateSave, err)
	}
	c.snapshot = snapshot
	return nil
}

// UpdateSidebarSettings 保存左侧导航栏的个性化设置（标识显示的项目）；保存
// 前去掉空白项与重复项，失败不落盘。
func (c *Controller) UpdateSidebarSettings(ctx context.Context, sidebar SidebarSettings) error {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()

	snapshot := c.snapshot
	snapshot.Sidebar = sidebar.Normalized()
	if err := snapshot.Validate(); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidSettings, err)
	}
	if err := c.store.Save(ctx, snapshot); err != nil {
		return fmt.Errorf("%w: save sidebar settings: %w", ErrStateSave, err)
	}
	c.snapshot = snapshot
	return nil
}

// Start begins an immediate refresh followed by polling until stopped.
func (c *Controller) Start(ctx context.Context, onResult func(RefreshResult), onError func(error)) {
	c.start(ctx, true, onResult, onError)
}

// StartPolling resumes periodic refreshes after an explicit Refresh has already
// populated the controller snapshot.
func (c *Controller) StartPolling(ctx context.Context, onResult func(RefreshResult), onError func(error)) {
	c.start(ctx, false, onResult, onError)
}

func (c *Controller) start(ctx context.Context, refreshImmediately bool, onResult func(RefreshResult), onError func(error)) {
	c.lifecycleMu.Lock()
	defer c.lifecycleMu.Unlock()
	if c.cancel != nil {
		return
	}

	pollCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	c.cancel = cancel
	c.done = done
	go c.run(pollCtx, done, refreshImmediately, onResult, onError)
}

// Stop cancels polling and waits for the controller goroutine to exit.
func (c *Controller) Stop() {
	c.lifecycleMu.Lock()
	defer c.lifecycleMu.Unlock()
	if c.cancel == nil {
		return
	}
	c.cancel()
	<-c.done
	c.cancel = nil
	c.done = nil
}

func (c *Controller) run(ctx context.Context, done chan struct{}, refreshImmediately bool, onResult func(RefreshResult), onError func(error)) {
	defer close(done)
	select {
	case <-ctx.Done():
		return
	default:
	}

	report := func() error {
		result, err := c.Refresh(ctx)
		if err != nil {
			if onError != nil {
				onError(err)
			}
			return err
		}
		if onResult != nil {
			onResult(result)
		}
		return nil
	}
	interval := c.pollInterval()
	if refreshImmediately {
		if err := report(); err != nil {
			interval = retryInterval(interval, err)
		}
	}

	timer := time.NewTimer(interval)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			err := report()
			interval = retryInterval(c.pollInterval(), err)
			timer.Reset(interval)
		case <-c.settingsChanged:
			interval = c.pollInterval()
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(interval)
		}
	}
}

func retryInterval(pollInterval time.Duration, err error) time.Duration {
	if errors.Is(err, ErrSnapshotTooLarge) {
		return max(pollInterval, resourceRetryInterval)
	}
	if err != nil {
		return max(pollInterval, errorRetryInterval)
	}
	return pollInterval
}

func (c *Controller) pollInterval() time.Duration {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	return time.Duration(c.snapshot.PollSeconds) * time.Second
}

// shouldReconcileNow 判断本次刷新是否回退全量对账：小账号按刷新次数
// 周期对账；大账号只按时间节流（每小时至多一次全量，避免频繁爬取压
// 垮服务端）。节流窗口随快照持久化，重启后依然有效。
func (c *Controller) shouldReconcileNow() bool {
	if len(c.snapshot.Items) > largeAccountItems {
		return c.snapshot.LastReconcile.IsZero() ||
			time.Since(c.snapshot.LastReconcile) >= largeAccountReconcileInterval
	}
	return c.reconciles >= reconcileEvery
}

// SetOnSnapshot 注册每次成功刷新后的快照回调（用于本地报表采集）。
// 回调在刷新锁之外执行，不得再调用会触发刷新的方法。
func (c *Controller) SetOnSnapshot(fn func(Snapshot)) {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	c.onSnapshot = fn
}

// AddComment 在事项详情页追加一条评论（备注）。评论不校验事项状态：
// 完结事项也可备注。会话过期自动重登录并重试一次。
func (c *Controller) AddComment(ctx context.Context, item domain.Item, comment string) error {
	return c.addComment(ctx, item, comment, nil)
}

// AddCommentWithFiles 追加一条可带附件的备注。没有附件时与 AddComment 相同；
// 带附件要求网关支持上传（CommentFilesGateway），否则返回
// ErrCommentFilesUnsupported。文字与附件都为空不算一条备注。
func (c *Controller) AddCommentWithFiles(ctx context.Context, item domain.Item, comment string, files []domain.UploadFile) error {
	return c.addComment(ctx, item, comment, files)
}

func (c *Controller) addComment(ctx context.Context, item domain.Item, comment string, files []domain.UploadFile) error {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(comment) == "" && len(files) == 0 {
		return fmt.Errorf("comment is empty")
	}
	// 不带附件的备注只要求网关能评论；带附件的另外要求它能上传。
	withFiles, supportsFiles := c.gateway.(CommentFilesGateway)
	if len(files) > 0 && !supportsFiles {
		return ErrCommentFilesUnsupported
	}
	if !c.loggedIn {
		if err := c.gateway.Login(ctx); err != nil {
			return fmt.Errorf("login: %w", err)
		}
		c.loggedIn = true
	}
	post := func() error {
		if len(files) == 0 {
			return c.gateway.AddComment(ctx, item.Type, item.ID, comment)
		}
		return withFiles.AddCommentWithFiles(ctx, item.Type, item.ID, comment, files)
	}
	err := post()
	if errors.Is(err, ErrSessionExpired) {
		c.loggedIn = false
		if err := c.gateway.Login(ctx); err != nil {
			return fmt.Errorf("re-login: %w", err)
		}
		c.loggedIn = true
		err = post()
		if errors.Is(err, ErrSessionExpired) {
			c.loggedIn = false
		}
	}
	if err != nil {
		return fmt.Errorf("add comment: %w", err)
	}
	return nil
}

// EditComment 修改一条自己写的备注。actionID 取自详情页的 EditableComment。
// 提交前重读一次详情核对这条备注还能改：禅道只允许改事项最后一条操作记录
// 上、当前账号写的备注，界面上那份详情可能是别人操作之前读的。会话过期自动
// 重登录并重试一次。
func (c *Controller) EditComment(ctx context.Context, item domain.Item, actionID, comment string) error {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(comment) == "" {
		return errors.New("comment is empty")
	}
	editor, canEdit := c.gateway.(CommentEditorGateway)
	details, hasDetails := c.gateway.(DetailGateway)
	if !canEdit || !hasDetails {
		return ErrCommentEditUnsupported
	}
	if !c.loggedIn {
		if err := c.gateway.Login(ctx); err != nil {
			return fmt.Errorf("login: %w", err)
		}
		c.loggedIn = true
	}
	post := func() error {
		detail, err := details.FetchItemDetail(ctx, item.Type, item.ID)
		if err != nil {
			return err
		}
		if detail.EditableComment == nil || detail.EditableComment.ActionID != actionID {
			return ErrCommentNotEditable
		}
		return editor.EditComment(ctx, item.Type, actionID, comment)
	}
	err := post()
	if errors.Is(err, ErrSessionExpired) {
		c.loggedIn = false
		if err := c.gateway.Login(ctx); err != nil {
			return fmt.Errorf("re-login: %w", err)
		}
		c.loggedIn = true
		err = post()
		if errors.Is(err, ErrSessionExpired) {
			c.loggedIn = false
		}
	}
	if err != nil {
		return fmt.Errorf("edit comment: %w", err)
	}
	c.clearPageCacheLocked()
	return nil
}

// SetOnChanges registers a callback for nonempty change batches after a successful
// save, independently of popup preferences. Pass nil to unregister it.
func (c *Controller) SetOnChanges(fn func(context.Context, []domain.Change)) {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	c.onChanges = fn
}

// PendingNotifications returns not-yet-acknowledged changes no older than
// maxAge, oldest first, so a relaunched window can restore their popups.
func (c *Controller) PendingNotifications(maxAge time.Duration) []domain.Change {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	cutoff := time.Now().Add(-maxAge)
	changes := make([]domain.Change, 0, len(c.snapshot.PendingNotifications))
	for _, pending := range c.snapshot.PendingNotifications {
		if pending.At.After(cutoff) {
			changes = append(changes, pending.Change)
		}
	}
	return changes
}

// AcknowledgeNotifications removes the given notification IDs (see
// domain.Change.NotificationID) from the pending list, remembers them so no
// channel announces the same change again, and persists the result; a failed
// save keeps them for the next launch.
func (c *Controller) AcknowledgeNotifications(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	acknowledged := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		acknowledged[id] = struct{}{}
	}
	remaining := make([]PendingNotification, 0, len(c.snapshot.PendingNotifications))
	for _, pending := range c.snapshot.PendingNotifications {
		if _, done := acknowledged[pending.Change.NotificationID()]; !done {
			remaining = append(remaining, pending)
		}
	}
	now := time.Now()
	ledger, added := acknowledgeLedger(c.snapshot.AcknowledgedNotifications, acknowledged, now)
	if !added && len(remaining) == len(c.snapshot.PendingNotifications) {
		return nil
	}
	next := c.snapshot
	next.PendingNotifications = remaining
	next.AcknowledgedNotifications = ledger
	if err := next.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidSettings, err)
	}
	if err := c.store.Save(ctx, next); err != nil {
		return fmt.Errorf("%w: save acknowledged notifications: %w", ErrStateSave, err)
	}
	c.snapshot = next
	return nil
}

// acknowledgeLedger 把这次确认写进「已确认」记录，顺带清掉过期的。返回新表
// 以及是否真有新增：只有新增才值得再存一次盘。
func acknowledgeLedger(existing map[string]time.Time, ids map[string]struct{}, now time.Time) (map[string]time.Time, bool) {
	cutoff := now.Add(-AcknowledgedNotificationRetention)
	ledger := make(map[string]time.Time, len(existing)+len(ids))
	for id, at := range existing {
		if at.After(cutoff) {
			ledger[id] = at
		}
	}
	added := false
	for id := range ids {
		if id == "" {
			continue
		}
		ledger[id] = now
		added = true
	}
	if len(ledger) > maxAcknowledgedNotifications {
		// 超出上限时丢最旧的：新的确认更要紧，旧的自然也快过期了。
		oldest := make([]string, 0, len(ledger))
		for id := range ledger {
			oldest = append(oldest, id)
		}
		slices.SortFunc(oldest, func(a, b string) int { return ledger[a].Compare(ledger[b]) })
		for _, id := range oldest[:len(ledger)-maxAcknowledgedNotifications] {
			delete(ledger, id)
		}
	}
	return ledger, added
}

// dropAcknowledgedLocked 去掉用户已经关掉（或点开）的变化：同一个「新增」或
// 同一次状态变化只提醒一次，之后哪个通道再检出都不再弹。这是「明明点过关闭
// 又弹出来」的最终防线——它按变化本身记账，不依赖任何一条通道的上一轮快照。
// 调用方必须已持有 refreshMu。
func (c *Controller) dropAcknowledgedLocked(changes []domain.Change) []domain.Change {
	if len(changes) == 0 || len(c.snapshot.AcknowledgedNotifications) == 0 {
		return changes
	}
	cutoff := time.Now().Add(-AcknowledgedNotificationRetention)
	kept := make([]domain.Change, 0, len(changes))
	for _, change := range changes {
		if at, done := c.snapshot.AcknowledgedNotifications[change.NotificationID()]; done && at.After(cutoff) {
			continue
		}
		kept = append(kept, change)
	}
	return kept
}

// QueueNotifications records changes outside the refresh loop (the /my-work
// watcher) so their popups can be restored after a restart.
func (c *Controller) QueueNotifications(ctx context.Context, changes []domain.Change) error {
	if len(changes) == 0 {
		return nil
	}
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	if !c.snapshot.NotificationsEnabled {
		return nil
	}
	changes = c.dropAcknowledgedLocked(changes)
	if len(changes) == 0 {
		return nil
	}
	next := c.snapshot
	next.PendingNotifications = queuePendingNotifications(next.PendingNotifications, changes, time.Now())
	if err := next.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidSettings, err)
	}
	if err := c.store.Save(ctx, next); err != nil {
		return fmt.Errorf("%w: save pending notifications: %w", ErrStateSave, err)
	}
	c.snapshot = next
	return nil
}

// queuePendingNotifications dedupes by item key, refreshes repeated keys with
// the newest change, drops entries older than PendingNotificationMaxAge, and
// keeps only the newest maxPendingNotifications.
func queuePendingNotifications(existing []PendingNotification, changes []domain.Change, now time.Time) []PendingNotification {
	cutoff := now.Add(-PendingNotificationMaxAge)
	positions := make(map[string]int, len(existing))
	queued := make([]PendingNotification, 0, len(existing)+len(changes))
	for _, pending := range existing {
		if pending.At.Before(cutoff) {
			continue
		}
		key := pending.Change.Item.Key()
		if _, duplicate := positions[key]; duplicate {
			continue
		}
		positions[key] = len(queued)
		queued = append(queued, pending)
	}
	for _, change := range changes {
		key := change.Item.Key()
		if key == "" {
			continue
		}
		if index, exists := positions[key]; exists {
			queued[index] = PendingNotification{Change: change, At: now}
			continue
		}
		positions[key] = len(queued)
		queued = append(queued, PendingNotification{Change: change, At: now})
	}
	if len(queued) > maxPendingNotifications {
		queued = queued[len(queued)-maxPendingNotifications:]
	}
	return queued
}

// CurrentSnapshot returns a copy of the current snapshot so the interface
// can render persisted items before the first refresh completes.
func (c *Controller) CurrentSnapshot() Snapshot {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	snapshot := c.snapshot
	snapshot.Items = make(map[string]domain.Item, len(c.snapshot.Items))
	for key, item := range c.snapshot.Items {
		snapshot.Items[key] = item
	}
	snapshot.Totals = make(map[domain.ItemType]int, len(c.snapshot.Totals))
	for kind, total := range c.snapshot.Totals {
		snapshot.Totals[kind] = total
	}
	return snapshot
}

func (c *Controller) clearPageCacheLocked() {
	c.pageCache = make(map[string]ItemPage)
}

func pageCacheKey(kind domain.ItemType, page, pageSize int) string {
	return fmt.Sprintf("%s:%d:%d", kind, page, pageSize)
}

// Refresh fetches assigned items and persists a new baseline before reporting
// changes. 已建立基线后默认走增量同步（只抓变动条目，秒级完成）；每
// reconcileEvery 轮或增量超预算时回退全量对账。
func (c *Controller) Refresh(ctx context.Context) (RefreshResult, error) {
	c.refreshMu.Lock()
	if err := ctx.Err(); err != nil {
		c.refreshMu.Unlock()
		return RefreshResult{}, err
	}

	if !c.loggedIn {
		if err := c.gateway.Login(ctx); err != nil {
			c.refreshMu.Unlock()
			return RefreshResult{}, fmt.Errorf("login: %w", err)
		}
		c.loggedIn = true
	}

	if recent, ok := c.gateway.(RecentGateway); ok {
		return c.refreshRecentLocked(ctx, recent)
	}

	useIncremental := c.snapshot.Initialized && !c.shouldReconcileNow()
	var items []domain.Item
	if useIncremental {
		fetched, err := c.gateway.FetchAssignedItemsUpdatedSince(ctx, c.snapshot.LastSuccess.Add(-syncSafetyMargin))
		if errors.Is(err, ErrSessionExpired) {
			c.loggedIn = false
			if err := c.gateway.Login(ctx); err != nil {
				c.refreshMu.Unlock()
				return RefreshResult{}, fmt.Errorf("re-login: %w", err)
			}
			c.loggedIn = true
			fetched, err = c.gateway.FetchAssignedItemsUpdatedSince(ctx, c.snapshot.LastSuccess.Add(-syncSafetyMargin))
			if errors.Is(err, ErrSessionExpired) {
				c.loggedIn = false
			}
		}
		if errors.Is(err, ErrIncrementalBudgetExceeded) {
			useIncremental = false
		} else if err != nil {
			c.refreshMu.Unlock()
			return RefreshResult{}, fmt.Errorf("fetch updated items: %w", err)
		} else {
			items = fetched
		}
	}
	if !useIncremental {
		var err error
		items, err = c.fetchAllAssigned(ctx)
		if err != nil {
			c.refreshMu.Unlock()
			return RefreshResult{}, err
		}
	}

	current := make(map[string]domain.Item, len(items))
	for _, item := range items {
		current[item.Key()] = item
	}
	if len(current) > maxSnapshotItems {
		c.refreshMu.Unlock()
		return RefreshResult{}, ErrSnapshotTooLarge
	}

	var changes []domain.Change
	snapshot := c.snapshot
	if useIncremental {
		// 增量合并走 copy-on-write：共享的 Items map 不能原地改，
		// 否则 Save 失败时内存基线也会被污染。
		merged := make(map[string]domain.Item, len(snapshot.Items)+len(current))
		for key, item := range snapshot.Items {
			merged[key] = item
		}
		// 未完成条目 upsert 并按 DetectChanges 报告新增/状态变化；终结
		// 条目报告状态变化后从索引移除（索引只保留未完成，与全量语义
		// 一致）；首次出现的终结条目既不入索引也不通知。
		previousSub := make(map[string]domain.Item, len(current))
		currentSub := make(map[string]domain.Item, len(current))
		for key, item := range current {
			_, tracked := merged[key]
			if domain.Finished(item.Status) && !tracked {
				continue
			}
			if tracked {
				previousSub[key] = merged[key]
			}
			currentSub[key] = item
			if domain.Finished(item.Status) {
				delete(merged, key)
				continue
			}
			merged[key] = item
		}
		if len(merged) > maxSnapshotItems {
			c.refreshMu.Unlock()
			return RefreshResult{}, ErrSnapshotTooLarge
		}
		changes = domain.DetectChanges(previousSub, currentSub, false)
		snapshot.Items = merged
		c.reconciles++
	} else {
		changes = domain.DetectChanges(snapshot.Items, current, !snapshot.Initialized)
		snapshot.Items = current
		snapshot.LastReconcile = time.Now()
		c.reconciles = 0
	}
	snapshot.LastSuccess = time.Now()
	snapshot.Initialized = true
	// announce 是还要提醒用户的那部分：changes 本身照旧交给界面更新列表，
	// 但用户已经关掉过的变化不再弹、不再进待确认，也不写通知历史。
	announce := c.dropAcknowledgedLocked(changes)
	if len(announce) > 0 && snapshot.NotificationsEnabled {
		snapshot.PendingNotifications = queuePendingNotifications(snapshot.PendingNotifications, announce, time.Now())
	}
	if err := snapshot.Validate(); err != nil {
		c.refreshMu.Unlock()
		return RefreshResult{}, err
	}
	shouldPersist := !useIncremental || len(changes) > 0 || c.reconciles%persistEveryIncremental == 0
	if shouldPersist {
		if err := c.store.Save(ctx, snapshot); err != nil {
			c.refreshMu.Unlock()
			return RefreshResult{}, fmt.Errorf("%w: save snapshot: %w", ErrStateSave, err)
		}
	}
	c.snapshot = snapshot
	onSnapshot, onChanges := c.onSnapshot, c.onChanges
	c.refreshMu.Unlock()
	if onSnapshot != nil {
		onSnapshot(snapshot)
	}
	if len(announce) > 0 {
		if onChanges != nil {
			onChanges(ctx, announce)
		}
		if snapshot.NotificationsEnabled && c.notifier != nil {
			c.notifier.Notify(ctx, announce)
		}
	}
	return RefreshResult{Snapshot: snapshot, Changes: changes}, nil
}

func (c *Controller) refreshRecentLocked(ctx context.Context, gateway RecentGateway) (RefreshResult, error) {
	result, err := gateway.FetchRecentItems(ctx, recentItemLimit)
	if errors.Is(err, ErrSessionExpired) {
		c.loggedIn = false
		if err := c.gateway.Login(ctx); err != nil {
			c.refreshMu.Unlock()
			return RefreshResult{}, fmt.Errorf("re-login: %w", err)
		}
		c.loggedIn = true
		result, err = gateway.FetchRecentItems(ctx, recentItemLimit)
		if errors.Is(err, ErrSessionExpired) {
			c.loggedIn = false
		}
	}
	if err != nil {
		c.refreshMu.Unlock()
		return RefreshResult{}, fmt.Errorf("fetch recent items: %w", err)
	}

	current := make(map[string]domain.Item, len(result.Items))
	for _, item := range result.Items {
		current[item.Key()] = item
	}
	changes := domain.DetectChanges(c.snapshot.Items, current, !c.snapshot.Initialized)
	merged := make(map[string]domain.Item, len(c.snapshot.Items)+len(current))
	for key, item := range c.snapshot.Items {
		merged[key] = item
	}
	for key, item := range current {
		merged[key] = item
	}
	if len(merged) > maxSnapshotItems {
		c.refreshMu.Unlock()
		return RefreshResult{}, ErrSnapshotTooLarge
	}

	totals := make(map[domain.ItemType]int, len(result.Totals))
	for kind, total := range result.Totals {
		totals[kind] = total
	}
	totalsChanged := len(totals) != len(c.snapshot.Totals)
	if !totalsChanged {
		for kind, total := range totals {
			if c.snapshot.Totals[kind] != total {
				totalsChanged = true
				break
			}
		}
	}
	if len(changes) > 0 || totalsChanged {
		c.clearPageCacheLocked()
	}
	snapshot := c.snapshot
	snapshot.Items = merged
	snapshot.Totals = totals
	snapshot.LastSuccess = time.Now()
	snapshot.Initialized = true
	announce := c.dropAcknowledgedLocked(changes)
	if len(announce) > 0 && snapshot.NotificationsEnabled {
		snapshot.PendingNotifications = queuePendingNotifications(snapshot.PendingNotifications, announce, time.Now())
	}
	c.reconciles++
	if err := snapshot.Validate(); err != nil {
		c.refreshMu.Unlock()
		return RefreshResult{}, err
	}
	if len(changes) > 0 || totalsChanged || c.reconciles%persistEveryIncremental == 0 {
		if err := c.store.Save(ctx, snapshot); err != nil {
			c.refreshMu.Unlock()
			return RefreshResult{}, fmt.Errorf("%w: save snapshot: %w", ErrStateSave, err)
		}
	}
	c.snapshot = snapshot
	onSnapshot, onChanges := c.onSnapshot, c.onChanges
	c.refreshMu.Unlock()
	if onSnapshot != nil {
		onSnapshot(snapshot)
	}
	if len(announce) > 0 {
		if onChanges != nil {
			onChanges(ctx, announce)
		}
		if snapshot.NotificationsEnabled && c.notifier != nil {
			c.notifier.Notify(ctx, announce)
		}
	}
	return RefreshResult{Snapshot: snapshot, Changes: changes}, nil
}

// FetchAssignedPage loads one page on demand and adds it to the local cache so
// detail views and write-action freshness checks keep working.
func (c *Controller) FetchAssignedPage(ctx context.Context, kind domain.ItemType, page, pageSize int) (ItemPage, error) {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	if err := ctx.Err(); err != nil {
		return ItemPage{}, err
	}
	if page <= 0 || pageSize <= 0 || pageSize > 100 {
		return ItemPage{}, fmt.Errorf("invalid page request: page=%d size=%d", page, pageSize)
	}
	gateway, ok := c.gateway.(PageGateway)
	if !ok {
		return ItemPage{}, ErrPageUnsupported
	}
	if !c.loggedIn {
		if err := c.gateway.Login(ctx); err != nil {
			return ItemPage{}, fmt.Errorf("login: %w", err)
		}
		c.loggedIn = true
	}
	key := pageCacheKey(kind, page, pageSize)
	if cached, ok := c.pageCache[key]; ok {
		cached.Items = append([]domain.Item(nil), cached.Items...)
		return cached, nil
	}
	result, err := gateway.FetchAssignedPage(ctx, kind, page, pageSize)
	if errors.Is(err, ErrSessionExpired) {
		c.loggedIn = false
		if err := c.gateway.Login(ctx); err != nil {
			return ItemPage{}, fmt.Errorf("re-login: %w", err)
		}
		c.loggedIn = true
		result, err = gateway.FetchAssignedPage(ctx, kind, page, pageSize)
		if errors.Is(err, ErrSessionExpired) {
			c.loggedIn = false
		}
	}
	if err != nil {
		return ItemPage{}, err
	}
	merged := make(map[string]domain.Item, len(c.snapshot.Items)+len(result.Items))
	for key, item := range c.snapshot.Items {
		merged[key] = item
	}
	for _, item := range result.Items {
		merged[item.Key()] = item
	}
	if len(merged) > maxSnapshotItems {
		return ItemPage{}, ErrSnapshotTooLarge
	}
	snapshot := c.snapshot
	snapshot.Items = merged
	if kind != "" {
		totals := make(map[domain.ItemType]int, len(snapshot.Totals)+1)
		for itemType, total := range snapshot.Totals {
			totals[itemType] = total
		}
		totals[kind] = result.Total
		snapshot.Totals = totals
	}
	c.snapshot = snapshot
	result.Items = append([]domain.Item(nil), result.Items...)
	c.pageCache[key] = result
	cached := result
	cached.Items = append([]domain.Item(nil), result.Items...)
	return cached, nil
}

// FetchAllAssigned 拉取全部未完成指派事项，供按页模式下的项目/搜索跨页
// 筛选使用。结果同时并入本地快照，详情与写操作的状态校验才能命中这些
// 只在筛选里出现过的事项。
func (c *Controller) FetchAllAssigned(ctx context.Context) ([]domain.Item, error) {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !c.loggedIn {
		if err := c.gateway.Login(ctx); err != nil {
			return nil, fmt.Errorf("login: %w", err)
		}
		c.loggedIn = true
	}
	items, err := c.fetchAllAssigned(ctx)
	if err != nil {
		return nil, err
	}
	merged := make(map[string]domain.Item, len(c.snapshot.Items)+len(items))
	for key, item := range c.snapshot.Items {
		merged[key] = item
	}
	for _, item := range items {
		merged[item.Key()] = item
	}
	if len(merged) > maxSnapshotItems {
		return nil, ErrSnapshotTooLarge
	}
	snapshot := c.snapshot
	snapshot.Items = merged
	c.snapshot = snapshot
	// 全量结果比按页缓存新：清掉旧的页缓存，避免翻页又拿到过期数据。
	c.clearPageCacheLocked()
	return append([]domain.Item(nil), items...), nil
}

// fetchAllAssigned 处理登录、会话过期重试与全量抓取。
func (c *Controller) fetchAllAssigned(ctx context.Context) ([]domain.Item, error) {
	items, err := c.gateway.FetchAssignedItems(ctx)
	if errors.Is(err, ErrSessionExpired) {
		c.loggedIn = false
		if err := c.gateway.Login(ctx); err != nil {
			return nil, fmt.Errorf("re-login: %w", err)
		}
		c.loggedIn = true
		items, err = c.gateway.FetchAssignedItems(ctx)
		if errors.Is(err, ErrSessionExpired) {
			c.loggedIn = false
		}
	}
	if err != nil {
		return nil, fmt.Errorf("fetch assigned items: %w", err)
	}
	return items, nil
}

// FetchItemDetail loads the full detail document for export.
func (c *Controller) FetchItemDetail(ctx context.Context, item domain.Item) (domain.ItemDetail, error) {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	if err := ctx.Err(); err != nil {
		return domain.ItemDetail{}, err
	}
	if status, ok := c.currentStatus(item); !ok || status != item.Status {
		return domain.ItemDetail{}, fmt.Errorf("%s: %w", item.Key(), ErrItemChanged)
	}
	return c.fetchItemDetailLocked(ctx, item.Type, item.ID)
}

// SetReviewBaseline 记下「待我评审」列表的最新结果，供读详情与做操作前复核
// 状态。传空表表示当前没有等我评审的需求。
func (c *Controller) SetReviewBaseline(items []domain.Item) {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	c.reviewItems = make(map[string]domain.Item, len(items))
	for _, item := range items {
		c.reviewItems[item.Key()] = item
	}
}

// SetCreatedBaseline 记下「我创建的 Bug」列表的最新结果，供读详情与做操作前
// 复核状态。传空表表示当前没有我创建的 Bug。
func (c *Controller) SetCreatedBaseline(items []domain.Item) {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	c.createdItems = make(map[string]domain.Item, len(items))
	for _, item := range items {
		c.createdItems[item.Key()] = item
	}
}

// SetListBaseline 记下「我的」页某张列表（我创建的任务、我指派的 Bug……）的
// 最新结果，供读详情与做操作前复核状态。list 是列表名（domain.MyListView 的
// Key）。传空表表示这张列表里现在没有事项。
func (c *Controller) SetListBaseline(list string, items []domain.Item) {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	if c.listItems == nil {
		c.listItems = map[string]map[string]domain.Item{}
	}
	table := make(map[string]domain.Item, len(items))
	for _, item := range items {
		table[item.Key()] = item
	}
	c.listItems[list] = table
}

// sideBaselines 返回指派基线之外的那几份基线，按固定的先后：按编号打开的、待我
// 评审的、我创建的 Bug，然后是「我的」页的其余列表（按列表名排序）。调用方
// 必须已持有 refreshMu。
func (c *Controller) sideBaselines() []map[string]domain.Item {
	tables := []map[string]domain.Item{c.pinnedItems, c.reviewItems, c.createdItems}
	names := make([]string, 0, len(c.listItems))
	for name := range c.listItems {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		tables = append(tables, c.listItems[name])
	}
	return tables
}

// ObserveItem 用刚从详情页读到的事项（状态、标题）更新本地记录。轮询只看
// 每类最近更新的几条：事项被关闭后不再指派给我，就从指派列表里消失，本地
// 那份的状态会一直停在关闭之前。详情页是最新的事实，读到后回写，列表里的
// 状态与操作按钮才跟得上。哪张表里都没有的事项不做处理；状态没变也不
// 触发任何通知。
func (c *Controller) ObserveItem(ctx context.Context, item domain.Item) error {
	if item.Key() == "" || item.Status == "" {
		return nil
	}
	c.refreshMu.Lock()
	snapshot := c.snapshot
	changed := false
	if current, ok := snapshot.Items[item.Key()]; ok && (current.Status != item.Status || current.Title != item.Title) {
		// 共享的 Items map 不能原地改：复制后再写，与增量合并的约定一致。
		items := make(map[string]domain.Item, len(snapshot.Items)+1)
		for key, value := range snapshot.Items {
			items[key] = value
		}
		updated := current
		updated.Status, updated.Title = item.Status, item.Title
		items[item.Key()] = updated
		snapshot.Items = items
		changed = true
	}
	for _, table := range c.sideBaselines() {
		if current, ok := table[item.Key()]; ok && (current.Status != item.Status || current.Title != item.Title) {
			updated := current
			updated.Status, updated.Title = item.Status, item.Title
			table[item.Key()] = updated
			changed = true
		}
	}
	if !changed {
		c.refreshMu.Unlock()
		return nil
	}
	if err := snapshot.Validate(); err != nil {
		c.refreshMu.Unlock()
		return err
	}
	if err := c.store.Save(ctx, snapshot); err != nil {
		c.refreshMu.Unlock()
		return fmt.Errorf("%w: save snapshot: %w", ErrStateSave, err)
	}
	c.snapshot = snapshot
	c.clearPageCacheLocked()
	onSnapshot := c.onSnapshot
	c.refreshMu.Unlock()
	if onSnapshot != nil {
		onSnapshot(snapshot)
	}
	return nil
}

// PinItem 记下按编号打开的事项及其最新状态，供读详情与做操作前复核状态。
// 同一事项再次登记时覆盖旧状态：操作之后重读详情，以页面上的为准。
func (c *Controller) PinItem(item domain.Item) {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	if c.pinnedItems == nil {
		c.pinnedItems = map[string]domain.Item{}
	}
	c.pinnedItems[item.Key()] = item
}

// currentStatus 返回事项在最新基线里的状态：先看指派基线，再看按编号打开
// 的事项，然后是「待我评审」、「我创建的 Bug」和「我的」页的其余列表。指派
// 基线排在最前：两边都有的事项以轮询刷新的那份为准。调用方必须已持有
// refreshMu。
func (c *Controller) currentStatus(item domain.Item) (string, bool) {
	if current, ok := c.snapshot.Items[item.Key()]; ok {
		return current.Status, true
	}
	for _, table := range c.sideBaselines() {
		if current, ok := table[item.Key()]; ok {
			return current.Status, true
		}
	}
	return "", false
}

// KnownStatuses 返回各份基线里已有的事项及其状态：指派基线加上按编号打开的、
// 待我评审、「我创建的 Bug」和「我的」页的其余列表。四份表里都没有的事项才算
// 应用没见过。「我的工作」轮询靠它避让主轮询——同一个事项两边都看得到，只该
// 由主轮询报一次，否则用户刚关掉的提醒会被另一条通道重新弹出来。
func (c *Controller) KnownStatuses() map[string]string {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	known := make(map[string]string, len(c.snapshot.Items))
	for key, item := range c.snapshot.Items {
		known[key] = item.Status
	}
	for _, table := range c.sideBaselines() {
		for key, item := range table {
			if _, ok := known[key]; !ok {
				known[key] = item.Status
			}
		}
	}
	return known
}

// FetchItemDetailByID 读取任意事项的完整详情，不要求它仍在当前基线里
// （已完成事项也要能查看；MCP 等只读调用使用）。
func (c *Controller) FetchItemDetailByID(ctx context.Context, itemType domain.ItemType, id string) (domain.ItemDetail, error) {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	if err := ctx.Err(); err != nil {
		return domain.ItemDetail{}, err
	}
	return c.fetchItemDetailLocked(ctx, itemType, id)
}

// fetchItemDetailLocked 调用方必须已持有 refreshMu。
func (c *Controller) fetchItemDetailLocked(ctx context.Context, itemType domain.ItemType, id string) (domain.ItemDetail, error) {
	gateway, ok := c.gateway.(DetailGateway)
	if !ok {
		return domain.ItemDetail{}, ErrPageUnsupported
	}
	if !c.loggedIn {
		if err := c.gateway.Login(ctx); err != nil {
			return domain.ItemDetail{}, fmt.Errorf("login: %w", err)
		}
		c.loggedIn = true
	}
	detail, err := gateway.FetchItemDetail(ctx, itemType, id)
	if errors.Is(err, ErrSessionExpired) {
		c.loggedIn = false
		if err := c.gateway.Login(ctx); err != nil {
			return domain.ItemDetail{}, fmt.Errorf("re-login: %w", err)
		}
		c.loggedIn = true
		detail, err = gateway.FetchItemDetail(ctx, itemType, id)
		if errors.Is(err, ErrSessionExpired) {
			c.loggedIn = false
		}
	}
	if err != nil {
		return domain.ItemDetail{}, fmt.Errorf("fetch item detail: %w", err)
	}
	return detail, nil
}

// RunItemAction 对一条事项执行生命周期操作（开始/完成/解决/关闭等）。
//
// 只有 ErrSessionExpired 会重登录并重试一次：禅道在会话失效时返回登录页
// 且不会执行操作，因此这次重试不会造成重复提交。其余错误——尤其是
// ErrActionOutcomeUnknown（请求已发出但结果无法判定）——一律直接返回，
// 由界面提示用户刷新核实，绝不自动重试。
// 成功后由调用方触发刷新以反映最新状态。
func (c *Controller) RunItemAction(ctx context.Context, item domain.Item, action string) error {
	return c.runItemAction(ctx, item, action, nil, nil, "", "")
}

// RunItemActionWithFields 带用户填写的字段执行操作（解决方案、备注、工时
// 等），语义与 RunItemAction 相同，只是提交前覆盖页面预填值。pagePath 是
// 详情页操作栏里该操作的链接，带链接时始终走网页表单。submit 是点中的
// 提交按钮（操作表单 Submits 项的 Status），空表示主按钮。
func (c *Controller) RunItemActionWithFields(ctx context.Context, item domain.Item, action string, fields map[string][]string, pagePath, submit string) error {
	return c.runItemAction(ctx, item, action, fields, nil, pagePath, submit)
}

// RunItemActionWithFiles 带附件执行操作（操作表单的附件栏 files[]），其余与
// RunItemActionWithFields 相同。带附件要求网关支持上传（ActionFilesGateway），
// 否则返回 ErrActionFilesUnsupported。
func (c *Controller) RunItemActionWithFiles(ctx context.Context, item domain.Item, action string, fields map[string][]string, files []domain.UploadFile, pagePath, submit string) error {
	return c.runItemAction(ctx, item, action, fields, files, pagePath, submit)
}

// FetchItemActionForm 读取操作页字段；只读，不校验事项是否已变化。pagePath
// 是详情页操作栏里该操作的链接，为空时按「对象-方法-ID」规则拼。
func (c *Controller) FetchItemActionForm(ctx context.Context, item domain.Item, action, pagePath string) (domain.ActionForm, error) {
	gateway, ok := c.gateway.(ActionFormGateway)
	if !ok {
		return domain.ActionForm{}, fmt.Errorf("current zentao channel does not support action forms")
	}
	if err := ctx.Err(); err != nil {
		return domain.ActionForm{}, err
	}
	if !c.loggedIn {
		if err := c.gateway.Login(ctx); err != nil {
			return domain.ActionForm{}, fmt.Errorf("login: %w", err)
		}
		c.loggedIn = true
	}
	form, err := gateway.FetchActionForm(ctx, item.Type, item.ID, action, pagePath)
	if errors.Is(err, ErrSessionExpired) {
		c.loggedIn = false
		if err := c.gateway.Login(ctx); err != nil {
			return domain.ActionForm{}, fmt.Errorf("re-login: %w", err)
		}
		c.loggedIn = true
		form, err = gateway.FetchActionForm(ctx, item.Type, item.ID, action, pagePath)
		if errors.Is(err, ErrSessionExpired) {
			c.loggedIn = false
		}
	}
	if err != nil {
		return domain.ActionForm{}, fmt.Errorf("fetch %s %s form: %w", item.Key(), action, err)
	}
	return form, nil
}

func (c *Controller) runItemAction(ctx context.Context, item domain.Item, action string, fields map[string][]string, files []domain.UploadFile, pagePath, submit string) error {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if status, ok := c.currentStatus(item); !ok || status != item.Status {
		return fmt.Errorf("%s: %w", item.Key(), ErrItemChanged)
	}
	// 带附件的操作只有支持上传的网关做得了。
	withFiles, supportsFiles := c.gateway.(ActionFilesGateway)
	if len(files) > 0 && !supportsFiles {
		return ErrActionFilesUnsupported
	}
	if !c.loggedIn {
		if err := c.gateway.Login(ctx); err != nil {
			return fmt.Errorf("login: %w", err)
		}
		c.loggedIn = true
	}
	run := func() error {
		if len(files) > 0 {
			return withFiles.RunItemActionWithFiles(ctx, item.Type, item.ID, action, fields, files, pagePath, submit)
		}
		if len(fields) > 0 || pagePath != "" || submit != "" {
			if gateway, ok := c.gateway.(ActionFormGateway); ok {
				return gateway.RunItemActionWithFields(ctx, item.Type, item.ID, action, fields, pagePath, submit)
			}
		}
		return c.gateway.RunItemAction(ctx, item.Type, item.ID, action)
	}
	err := run()
	if errors.Is(err, ErrSessionExpired) {
		c.loggedIn = false
		if err := c.gateway.Login(ctx); err != nil {
			return fmt.Errorf("re-login: %w", err)
		}
		c.loggedIn = true
		err = run()
		if errors.Is(err, ErrSessionExpired) {
			c.loggedIn = false
		}
	}
	if err != nil {
		return fmt.Errorf("run %s %s: %w", item.Key(), action, err)
	}
	c.clearPageCacheLocked()
	return nil
}

// FetchCreateScopes 读取新建的范围清单（任务的执行、需求与 Bug 的产品），只读。
func (c *Controller) FetchCreateScopes(ctx context.Context, itemType domain.ItemType) ([]domain.CreateScope, error) {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	gateway, err := c.createGateway(ctx)
	if err != nil {
		return nil, err
	}
	return withSession(ctx, c, func() ([]domain.CreateScope, error) {
		scopes, err := gateway.FetchCreateScopes(ctx, itemType)
		if err != nil {
			return nil, fmt.Errorf("fetch %s create scopes: %w", itemType, err)
		}
		return scopes, nil
	})
}

// FetchCreateForm 读取 scopeID（任务的执行、需求与 Bug 的产品）下的新建页
// 表单，只读。createCtx 是新建的来路（见 domain.CreateContext）。
func (c *Controller) FetchCreateForm(ctx context.Context, itemType domain.ItemType, scopeID string, createCtx domain.CreateContext) (domain.ActionForm, error) {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	gateway, err := c.createGateway(ctx)
	if err != nil {
		return domain.ActionForm{}, err
	}
	return withSession(ctx, c, func() (domain.ActionForm, error) {
		form, err := gateway.FetchCreateForm(ctx, itemType, scopeID, createCtx)
		if err != nil {
			return domain.ActionForm{}, fmt.Errorf("fetch %s create form: %w", itemType, err)
		}
		return form, nil
	})
}

// CreateItem 新建一条事项，返回它的编号。没有基线要复核（事项还不存在），
// 通道只读时由网关拒绝。会话失效时重新登录再提交一次：禅道在会话失效时
// 返回登录页、什么都没建，重试不会建出两条。其余错误（尤其是结果未知、
// 建了但读不到编号）一律直接返回，由界面提示用户到禅道里确认。createCtx
// 是新建的来路（从 Bug、需求来，或复制）。
func (c *Controller) CreateItem(ctx context.Context, itemType domain.ItemType, scopeID string, createCtx domain.CreateContext, fields map[string][]string, files []domain.UploadFile, submit string) (string, error) {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	gateway, err := c.createGateway(ctx)
	if err != nil {
		return "", err
	}
	id, err := withSession(ctx, c, func() (string, error) {
		return gateway.CreateItem(ctx, itemType, scopeID, createCtx, fields, files, submit)
	})
	if err != nil {
		if errors.Is(err, ErrSessionExpired) {
			return "", err
		}
		return "", fmt.Errorf("create %s: %w", itemType, err)
	}
	// 新建不改指派基线，但按页缓存里可能马上要多出这一条：清掉。
	c.clearPageCacheLocked()
	return id, nil
}

// BatchStaleError 批量操作提交前复核状态时发现有事项与基线对不上：一条都没
// 提交。Keys 是对不上的事项（domain.Item.Key），Err 是 ErrItemChanged。
type BatchStaleError struct {
	Keys []string
	Err  error
}

func (e *BatchStaleError) Error() string { return strings.Join(e.Keys, ", ") + ": " + e.Err.Error() }
func (e *BatchStaleError) Unwrap() error { return e.Err }

// RunBatchAction 对一组同类事项一次提交批量操作（指派、关闭、取消、确认、
// 解决、评审）。提交前逐条复核状态：有任何一条与基线对不上就整批不提交——
// 禅道的批量接口能做的先做，提交了一半再发现某条过期就收不回了；对不上的
// 一次全报（BatchStaleError），省得改一条再撞一条。会话失效时重新登录再
// 提交一次（那时禅道什么都没做）；禅道说明跳过了一部分时原样返回（能处理
// 的已经处理了），调用方照常刷新列表。params 的约定见 BatchGateway。
func (c *Controller) RunBatchAction(ctx context.Context, items []domain.Item, action string, params map[string]string) error {
	if len(items) == 0 {
		return ErrBatchEmpty
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	gateway, ok := c.gateway.(BatchGateway)
	if !ok {
		return ErrBatchUnsupported
	}
	kind, ids, stale := items[0].Type, make([]string, 0, len(items)), []string(nil)
	for _, item := range items {
		// 一次批量只能是一种对象：禅道的批量接口是按对象分开的。
		if item.Type != kind {
			return fmt.Errorf("%s: batch actions take one kind of items, not %s and %s: %w", item.Key(), kind, item.Type, ErrBatchUnsupported)
		}
		if status, ok := c.currentStatus(item); !ok || status != item.Status {
			stale = append(stale, item.Key())
			continue
		}
		ids = append(ids, item.ID)
	}
	if len(stale) > 0 {
		return &BatchStaleError{Keys: stale, Err: ErrItemChanged}
	}
	if !c.loggedIn {
		if err := c.gateway.Login(ctx); err != nil {
			return fmt.Errorf("login: %w", err)
		}
		c.loggedIn = true
	}
	_, err := withSession(ctx, c, func() (struct{}, error) {
		return struct{}{}, gateway.RunBatchAction(ctx, kind, action, ids, params)
	})
	if err != nil {
		if errors.Is(err, ErrSessionExpired) {
			return err
		}
		return fmt.Errorf("batch %s %s: %w", action, kind, err)
	}
	// 批量改的是指派基线里的记录：清掉按页缓存，下一轮按最新数据读。
	c.clearPageCacheLocked()
	return nil
}

// createGateway 找出支持新建的网关并确认已登录。调用方必须已持有 refreshMu。
func (c *Controller) createGateway(ctx context.Context) (CreateGateway, error) {
	gateway, ok := c.gateway.(CreateGateway)
	if !ok {
		return nil, ErrCreateUnsupported
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !c.loggedIn {
		if err := c.gateway.Login(ctx); err != nil {
			return nil, fmt.Errorf("login: %w", err)
		}
		c.loggedIn = true
	}
	return gateway, nil
}

// withSession 执行一次需要会话的调用，会话失效时重新登录再试一次。只有
// ErrSessionExpired 会重试：禅道在会话失效时返回登录页，那次调用没有执行。
// 调用方必须已持有 refreshMu（loggedIn 归它管），并且已经登录过。
func withSession[T any](ctx context.Context, c *Controller, call func() (T, error)) (T, error) {
	result, err := call()
	if !errors.Is(err, ErrSessionExpired) {
		return result, err
	}
	c.loggedIn = false
	if loginErr := c.gateway.Login(ctx); loginErr != nil {
		return result, fmt.Errorf("re-login: %w", loginErr)
	}
	c.loggedIn = true
	result, err = call()
	if errors.Is(err, ErrSessionExpired) {
		c.loggedIn = false
	}
	return result, err
}
