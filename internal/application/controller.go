package application

import (
	"context"
	"errors"
	"fmt"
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
	ErrCommentFilesUnsupported = errors.New("gateway does not support comment attachments")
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
	// 读到的状态。不在指派基线里的事项读详情、做操作前用这三张表复核状态；
	// 四张表里都没有的一律拒绝。
	reviewItems  map[string]domain.Item
	createdItems map[string]domain.Item
	pinnedItems  map[string]domain.Item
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

// UpdateCLISettings 保存「CLI 自动处理」配置；校验失败不落盘。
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

// AcknowledgeNotifications removes the given item keys from the pending list
// and persists the result; a failed save keeps them for the next launch.
func (c *Controller) AcknowledgeNotifications(ctx context.Context, keys []string) error {
	if len(keys) == 0 {
		return nil
	}
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	acknowledged := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		acknowledged[key] = struct{}{}
	}
	remaining := make([]PendingNotification, 0, len(c.snapshot.PendingNotifications))
	for _, pending := range c.snapshot.PendingNotifications {
		if _, done := acknowledged[pending.Change.Item.Key()]; !done {
			remaining = append(remaining, pending)
		}
	}
	if len(remaining) == len(c.snapshot.PendingNotifications) {
		return nil
	}
	next := c.snapshot
	next.PendingNotifications = remaining
	if err := next.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidSettings, err)
	}
	if err := c.store.Save(ctx, next); err != nil {
		return fmt.Errorf("%w: save acknowledged notifications: %w", ErrStateSave, err)
	}
	c.snapshot = next
	return nil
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
	if len(changes) > 0 && snapshot.NotificationsEnabled {
		snapshot.PendingNotifications = queuePendingNotifications(snapshot.PendingNotifications, changes, time.Now())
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
	if len(changes) > 0 {
		if onChanges != nil {
			onChanges(ctx, changes)
		}
		if snapshot.NotificationsEnabled && c.notifier != nil {
			c.notifier.Notify(ctx, changes)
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
	if len(changes) > 0 && snapshot.NotificationsEnabled {
		snapshot.PendingNotifications = queuePendingNotifications(snapshot.PendingNotifications, changes, time.Now())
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
	if len(changes) > 0 {
		if onChanges != nil {
			onChanges(ctx, changes)
		}
		if snapshot.NotificationsEnabled && c.notifier != nil {
			c.notifier.Notify(ctx, changes)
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
// 的事项，然后是「待我评审」，最后是「我创建的 Bug」。指派基线排在最前：
// 两边都有的事项以轮询刷新的那份为准。调用方必须已持有 refreshMu。
func (c *Controller) currentStatus(item domain.Item) (string, bool) {
	if current, ok := c.snapshot.Items[item.Key()]; ok {
		return current.Status, true
	}
	if current, ok := c.pinnedItems[item.Key()]; ok {
		return current.Status, true
	}
	if current, ok := c.reviewItems[item.Key()]; ok {
		return current.Status, true
	}
	current, ok := c.createdItems[item.Key()]
	return current.Status, ok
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
	return c.runItemAction(ctx, item, action, nil, "")
}

// RunItemActionWithFields 带用户填写的字段执行操作（解决方案、备注、工时
// 等），语义与 RunItemAction 相同，只是提交前覆盖页面预填值。pagePath 是
// 详情页操作栏里该操作的链接，带链接时始终走网页表单。
func (c *Controller) RunItemActionWithFields(ctx context.Context, item domain.Item, action string, fields map[string][]string, pagePath string) error {
	return c.runItemAction(ctx, item, action, fields, pagePath)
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

func (c *Controller) runItemAction(ctx context.Context, item domain.Item, action string, fields map[string][]string, pagePath string) error {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if status, ok := c.currentStatus(item); !ok || status != item.Status {
		return fmt.Errorf("%s: %w", item.Key(), ErrItemChanged)
	}
	if !c.loggedIn {
		if err := c.gateway.Login(ctx); err != nil {
			return fmt.Errorf("login: %w", err)
		}
		c.loggedIn = true
	}
	run := func() error {
		if len(fields) > 0 || pagePath != "" {
			if gateway, ok := c.gateway.(ActionFormGateway); ok {
				return gateway.RunItemActionWithFields(ctx, item.Type, item.ID, action, fields, pagePath)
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
