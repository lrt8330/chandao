// 指派列表按类别和读取方式选择 API 或网页。
package zentao

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"chandao/zentaotray/internal/application"
	"chandao/zentaotray/internal/domain"
)

const (
	// ModeAPI 表示当前会话通过 REST API 同步。
	ModeAPI = "api"
	// ModeHybrid 表示部分读取使用 API，其余使用网页。
	ModeHybrid = "hybrid"
	// ModeWeb 表示当前会话回退到网页抓取。
	ModeWeb = "web"
	// probeTimeout 限制整轮探测；超时按不可用处理。
	probeTimeout = 10 * time.Second
)

// Gateway 组合 API 与网页两条通道，并保持 application.ZentaoGateway 语义。
type Gateway struct {
	web *Service
	api *APIClient

	mode string

	mu         sync.Mutex
	endpoints  map[domain.ItemType]apiEndpoint
	apiActions map[string]bool

	// onWebCheckFailure 收集「API 说首页为空、网页复核又失败」这类被降级
	// 吞掉的错误：不记下来，界面只会看到该类别一直是 0 条。
	onWebCheckFailure func(domain.ItemType, error)
}

// OpenGateway 构造通道。调用 Login 前尚未探测通道。
func OpenGateway(client *Client) *Gateway {
	return &Gateway{web: NewService(client), api: newAPIClient(client)}
}

// SetWebCheckFailureHandler 设置网页复核失败的记录回调（运行时接到应用日志），
// 须在 Login 之前调用。
func (g *Gateway) SetWebCheckFailureHandler(handler func(domain.ItemType, error)) {
	g.onWebCheckFailure = handler
}

// SetReadOnly 打开或关闭这个实例的只读模式（见 Client.SetReadOnly）：API 与
// 网页两条通道共用同一个开关，界面、CLI 自动处理这些入口不管走哪条路都
// 拦得住。
func (g *Gateway) SetReadOnly(readOnly bool) { g.web.client.SetReadOnly(readOnly) }

// ReadOnly 表示这个实例当前是否只读。
func (g *Gateway) ReadOnly() bool { return g.web.client.ReadOnly() }

// Mode 返回本次会话探测到的指派分页通道；探测完成前为空串。
func (g *Gateway) Mode() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.mode
}

// Login 先建立网页会话（回退与网页动作都需要），再尽力探测 API。
func (g *Gateway) Login(ctx context.Context) error {
	if err := g.web.Login(ctx); err != nil {
		return err
	}
	probeCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	var endpoints map[domain.ItemType]apiEndpoint
	var actions map[string]bool
	if err := g.api.exchangeToken(probeCtx); err == nil {
		endpoints = g.api.probeEndpoints(probeCtx)
		actions = g.api.probeActions(probeCtx, endpoints)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	mode := ModeWeb
	if len(endpoints) > 0 {
		mode = ModeHybrid
		paged := 0
		for _, endpoint := range endpoints {
			if endpoint.paged {
				paged++
			}
		}
		if paged == len(assignedKinds) {
			mode = ModeAPI
		}
	}
	g.mu.Lock()
	g.endpoints, g.apiActions, g.mode = endpoints, actions, mode
	g.mu.Unlock()
	return nil
}

func (g *Gateway) endpoint(kind domain.ItemType) apiEndpoint {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.endpoints[kind]
}

func (g *Gateway) FetchAssignedItems(ctx context.Context) ([]domain.Item, error) {
	items, err := collectAssigned(ctx, nil, g.fetchAssignedKind)
	if err != nil {
		return nil, serviceError(err)
	}
	g.resolvePlaceholderProjects(ctx, items)
	return items, nil
}

func (g *Gateway) FetchAssignedItemsUpdatedSince(ctx context.Context, since time.Time) ([]domain.Item, error) {
	items, err := collectAssigned(ctx, &since, g.fetchAssignedKind)
	if err != nil {
		return nil, serviceError(err)
	}
	g.resolvePlaceholderProjects(ctx, items)
	return items, nil
}

func (g *Gateway) fetchAssignedKind(ctx context.Context, kind domain.ItemType, since *time.Time) ([]domain.Item, error) {
	if endpoint := g.endpoint(kind); endpoint.path != "" {
		budget := apiMaxPages
		if since != nil {
			budget = incrementalPageBudget
		}
		rows, err := g.api.fetchPages(ctx, kind, endpoint, since, budget)
		if err == nil {
			if since == nil {
				rows = slices.DeleteFunc(rows, func(item domain.Item) bool { return domain.Finished(item.Status) })
				// 全量结果为空时用网页复核一次：按产品扫描的接口可能一条都匹配
				// 不上当前账号，而网页列表里是有的——不复核就会出现「按类型筛选
				// 看得见、全部列表和搜索里没有」。
				if len(rows) == 0 && g.webHasAssigned(ctx, kind) {
					return g.web.fetchAssignedKind(ctx, kind, nil)
				}
			}
			return rows, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, ErrSnapshotTooLarge) {
			return nil, err
		}
		if since != nil && errors.Is(err, ErrPageLimitExceeded) {
			return nil, application.ErrIncrementalBudgetExceeded
		}
	}
	return g.web.fetchAssignedKind(ctx, kind, since)
}

// webHasAssigned 用网页指派列表的第一页判断当前账号在该类别下是否有记录。
// 复核失败不影响调用方已有的结论，但原因要留痕。
func (g *Gateway) webHasAssigned(ctx context.Context, kind domain.ItemType) bool {
	_, total, err := g.web.fetchAssignedPage(ctx, kind, 1, 1, "id_desc")
	if err != nil {
		if g.onWebCheckFailure != nil && !errors.Is(err, ErrSessionExpired) {
			g.onWebCheckFailure(kind, err)
		}
		return false
	}
	return total > 0
}

// FetchRecentItems keeps polling bounded to the newest records per type.
func (g *Gateway) FetchRecentItems(ctx context.Context, limit int) (application.RecentItems, error) {
	result := application.RecentItems{Totals: make(map[domain.ItemType]int)}
	for _, kind := range assignedKinds {
		page, err := g.readPage(ctx, kind, 1, limit, apiOrderValue)
		if err != nil {
			return application.RecentItems{}, fmt.Errorf("fetch recent %s: %w", kind, serviceError(err))
		}
		result.Items = append(result.Items, page.Items...)
		result.Totals[kind] = page.Total
	}
	g.resolvePlaceholderProjects(ctx, result.Items)
	return result, nil
}

// FetchAssignedPage loads only the requested page. An empty kind merges the
// three type ranges in stable key order: bug, story, task.
func (g *Gateway) FetchAssignedPage(ctx context.Context, kind domain.ItemType, page, pageSize int) (application.ItemPage, error) {
	if page <= 0 || pageSize <= 0 || pageSize > 100 {
		return application.ItemPage{}, fmt.Errorf("invalid page request: page=%d size=%d", page, pageSize)
	}
	result, err := g.fetchAssignedPage(ctx, kind, page, pageSize)
	if err == nil {
		g.resolvePlaceholderProjects(ctx, result.Items)
	}
	return result, err
}

func (g *Gateway) fetchAssignedPage(ctx context.Context, kind domain.ItemType, page, pageSize int) (application.ItemPage, error) {
	if kind != "" {
		return g.readPage(ctx, kind, page, pageSize, "id_desc")
	}
	totals, err := g.fetchTotals(ctx)
	if err != nil {
		return application.ItemPage{}, err
	}
	return pageAcrossTypes(totals, page, pageSize, func(kind domain.ItemType, localPage, size int) (application.ItemPage, error) {
		return g.readPage(ctx, kind, localPage, size, "id_desc")
	})
}

func pageAcrossTypes(totals map[domain.ItemType]int, page, pageSize int, fetch func(domain.ItemType, int, int) (application.ItemPage, error)) (application.ItemPage, error) {
	total := totals[domain.ItemBug] + totals[domain.ItemStory] + totals[domain.ItemTask]
	start := (page - 1) * pageSize
	if start >= total {
		return application.ItemPage{Page: page, PageSize: pageSize, Total: total}, nil
	}
	end := min(start+pageSize, total)
	var items []domain.Item
	offset := 0
	for _, itemType := range []domain.ItemType{domain.ItemBug, domain.ItemStory, domain.ItemTask} {
		count := totals[itemType]
		typeEnd := offset + count
		if count > 0 && start < typeEnd && end > offset {
			localStart := max(start, offset) - offset
			localEnd := min(end, typeEnd) - offset
			firstPage := localStart/pageSize + 1
			lastPage := (localEnd-1)/pageSize + 1
			for localPage := firstPage; localPage <= lastPage; localPage++ {
				fetched, err := fetch(itemType, localPage, pageSize)
				if err != nil {
					return application.ItemPage{}, err
				}
				pageStart := (localPage - 1) * pageSize
				from := max(localStart-pageStart, 0)
				to := min(localEnd-pageStart, len(fetched.Items))
				if from >= to {
					return application.ItemPage{}, fmt.Errorf("%w: %s page %d returned %d items", ErrIncompletePage, itemType, localPage, len(fetched.Items))
				}
				items = append(items, fetched.Items[from:to]...)
			}
		}
		offset = typeEnd
	}
	return application.ItemPage{Items: items, Total: total, Page: page, PageSize: pageSize}, nil
}

func (g *Gateway) readPage(ctx context.Context, kind domain.ItemType, page, pageSize int, order string) (application.ItemPage, error) {
	// 按产品扫描的端点只认单个产品：单页读取会把 total 和条目都限死在第一个
	// 产品上（需求会出现「总数 1 条」）。这种端点只用于全量扫描，单页改走网页
	// 的指派列表，语义和总数才对得上。
	if endpoint := g.endpoint(kind); endpoint.paged && !endpoint.byProduct {
		items, total, err := g.api.fetchPage(ctx, kind, endpoint, page, pageSize, order)
		if err == nil {
			if total > 0 || page > 1 {
				return application.ItemPage{Items: items, Total: total, Page: page, PageSize: pageSize}, nil
			}
			// API 说首页为空时用网页复核一次：22.7 的任务接口在按更新时间
			// 排序时会漏掉指派记录，直接采信会让任务从列表里消失。
			webItems, webTotal, webErr := g.web.fetchAssignedPage(ctx, kind, page, pageSize, order)
			if webErr == nil && webTotal > 0 {
				return application.ItemPage{Items: webItems, Total: webTotal, Page: page, PageSize: pageSize}, nil
			}
			// 复核失败时仍以 API 为准（否则网页的结构问题会拖垮整轮轮询），
			// 但必须留痕：这里一吞，界面上就只剩「该类别 0 条」。
			if webErr != nil && g.onWebCheckFailure != nil {
				g.onWebCheckFailure(kind, webErr)
			}
			return application.ItemPage{Items: items, Total: total, Page: page, PageSize: pageSize}, nil
		}
		if ctx.Err() != nil {
			return application.ItemPage{}, ctx.Err()
		}
	}
	items, total, err := g.web.fetchAssignedPage(ctx, kind, page, pageSize, order)
	if err != nil {
		return application.ItemPage{}, err
	}
	return application.ItemPage{Items: items, Total: total, Page: page, PageSize: pageSize}, nil
}

func (g *Gateway) fetchTotals(ctx context.Context) (map[domain.ItemType]int, error) {
	totals := make(map[domain.ItemType]int)
	for _, kind := range []domain.ItemType{domain.ItemBug, domain.ItemStory, domain.ItemTask} {
		page, err := g.readPage(ctx, kind, 1, 1, "id_desc")
		if err != nil {
			return nil, err
		}
		totals[kind] = page.Total
	}
	return totals, nil
}

// FetchMyDashboard reads the authenticated /my summary on demand.
func (g *Gateway) FetchMyDashboard(ctx context.Context) (domain.MyDashboard, error) {
	return g.web.FetchMyDashboard(ctx)
}

// FetchMyWorkItems reads one clickable /my-work list.
func (g *Gateway) FetchMyWorkItems(ctx context.Context, kind domain.ItemType) ([]domain.Item, error) {
	items, err := g.web.FetchMyWorkItems(ctx, kind)
	if err != nil {
		return nil, err
	}
	g.resolvePlaceholderProjects(ctx, items)
	return items, nil
}

// FetchReviewItems reads the stories that wait for the current account's review.
func (g *Gateway) FetchReviewItems(ctx context.Context) ([]domain.Item, error) {
	items, err := g.web.FetchReviewItems(ctx)
	if err != nil {
		return nil, err
	}
	g.resolvePlaceholderProjects(ctx, items)
	return items, nil
}

// FetchCreatedBugs reads the bugs opened by the current account.
func (g *Gateway) FetchCreatedBugs(ctx context.Context) ([]domain.Item, error) {
	items, err := g.web.FetchCreatedBugs(ctx)
	if err != nil {
		return nil, err
	}
	g.resolvePlaceholderProjects(ctx, items)
	return items, nil
}

// FetchMyListView reads one of the 地盘 lists by view: created tasks, resolved
// bugs, bugs I assigned, bugs waiting for my confirmation and so on.
func (g *Gateway) FetchMyListView(ctx context.Context, view domain.MyListView) ([]domain.Item, error) {
	items, err := g.web.FetchMyListView(ctx, view)
	if err != nil {
		return nil, err
	}
	g.resolvePlaceholderProjects(ctx, items)
	return items, nil
}

// resolvePlaceholderProjects 把网页列表解析器留下的「产品 #12」这类占位换成
// 目录里的真实名称。目录拿不到就保留占位，事项照常展示，不影响本轮结果。
func (g *Gateway) resolvePlaceholderProjects(ctx context.Context, items []domain.Item) {
	need := make(map[string]bool)
	for _, item := range items {
		if label, _, ok := parseProjectPlaceholder(item.Project); ok {
			need[label] = true
		}
	}
	if len(need) == 0 {
		return
	}
	names, err := g.api.directoryNames(ctx, need["产品"], need["项目"])
	if err != nil {
		return
	}
	for index := range items {
		label, id, ok := parseProjectPlaceholder(items[index].Project)
		if !ok {
			continue
		}
		if name := names[label][id]; name != "" {
			items[index].Project = name
		}
	}
}

// FetchItemDetail always uses the authenticated web detail page.
func (g *Gateway) FetchItemDetail(ctx context.Context, kind domain.ItemType, id string) (domain.ItemDetail, error) {
	return g.web.FetchItemDetail(ctx, kind, id)
}

// DownloadAttachment 带会话下载同源附件（详情页导出链接）。
func (g *Gateway) DownloadAttachment(ctx context.Context, rawURL string, maxBytes int64) ([]byte, error) {
	return g.web.DownloadAttachment(ctx, rawURL, maxBytes)
}

// AddComment 评论走网页表单（API 评论端点未验证），两路会话在 Login 都已建立。
func (g *Gateway) AddComment(ctx context.Context, itemType domain.ItemType, id, comment string) error {
	return g.web.AddComment(ctx, itemType, id, comment)
}

// AddCommentWithFiles 带附件的备注：与文字在同一个网页表单里提交（files[]）。
func (g *Gateway) AddCommentWithFiles(ctx context.Context, itemType domain.ItemType, id, comment string, files []domain.UploadFile) error {
	return g.web.AddCommentWithFiles(ctx, itemType, id, comment, files)
}

// EditComment 修改一条自己写的备注，走网页表单。
func (g *Gateway) EditComment(ctx context.Context, itemType domain.ItemType, actionID, comment string) error {
	return g.web.EditComment(ctx, itemType, actionID, comment)
}

// RunItemAction 优先 API；只有路由不存在时才对该动作改用网页表单。
func (g *Gateway) RunItemAction(ctx context.Context, itemType domain.ItemType, id, action string) error {
	g.mu.Lock()
	available := g.apiActions[apiActionKey(itemType, action)]
	mode := g.mode
	g.mu.Unlock()
	if (mode != ModeAPI && mode != ModeHybrid) || !available {
		return g.web.RunItemAction(ctx, itemType, id, action)
	}
	err := g.api.runAction(ctx, itemType, id, action)
	if errors.Is(err, errAPIRouteMissing) {
		// 探测后端点被关闭：该动作退回网页表单，只回退一次且不重试。
		return g.web.RunItemAction(ctx, itemType, id, action)
	}
	return err
}

// FetchActionForm 读取操作页字段。REST API 没有等价的表单描述，始终走
// 网页；读取失败不影响后续按页面默认值执行。pagePath 是详情页操作栏里
// 该操作的链接，为空时按「对象-方法-ID」规则拼。
func (g *Gateway) FetchActionForm(ctx context.Context, itemType domain.ItemType, id, action, pagePath string) (domain.ActionForm, error) {
	return g.web.FetchActionForm(ctx, itemType, id, action, pagePath)
}

// RunItemActionWithFields 带用户填写的字段执行操作。API 动作接口只接受
// 最小请求体，无法表达解决方案/备注等字段，因此有字段时改走网页表单；
// 带详情页链接或点中的提交按钮时同样走网页，链接里的执行、需求类型等
// 参数和按钮的状态只有网页认识。submit 空表示主按钮。
func (g *Gateway) RunItemActionWithFields(ctx context.Context, itemType domain.ItemType, id, action string, fields map[string][]string, pagePath, submit string) error {
	if len(fields) > 0 || pagePath != "" || submit != "" {
		return g.web.RunItemActionWithFields(ctx, itemType, id, action, fields, pagePath, submit)
	}
	return g.RunItemAction(ctx, itemType, id, action)
}

// RunItemActionWithFiles 带附件的操作：附件只能走网页表单（操作页附件栏的
// files[]），与字段在同一个 multipart 表单里提交。没有附件时与
// RunItemActionWithFields 相同。
func (g *Gateway) RunItemActionWithFiles(ctx context.Context, itemType domain.ItemType, id, action string, fields map[string][]string, files []domain.UploadFile, pagePath, submit string) error {
	if len(files) == 0 {
		return g.RunItemActionWithFields(ctx, itemType, id, action, fields, pagePath, submit)
	}
	return g.web.RunItemActionWithFiles(ctx, itemType, id, action, fields, files, pagePath, submit)
}

// FetchCreateScopes 读取新建的范围清单（任务的执行、需求与 Bug 的产品）。REST
// API 没有对应的描述，新建一律走网页。
func (g *Gateway) FetchCreateScopes(ctx context.Context, itemType domain.ItemType) ([]domain.CreateScope, error) {
	return g.web.FetchCreateScopes(ctx, itemType)
}

// FetchCreateForm 读取新建页表单。createCtx 是新建的来路（从 Bug、需求来，
// 或复制）。
func (g *Gateway) FetchCreateForm(ctx context.Context, itemType domain.ItemType, scopeID string, createCtx domain.CreateContext) (domain.ActionForm, error) {
	return g.web.FetchCreateForm(ctx, itemType, scopeID, createCtx)
}

// CreateItem 提交新建表单，返回新事项的编号。
func (g *Gateway) CreateItem(ctx context.Context, itemType domain.ItemType, scopeID string, createCtx domain.CreateContext, fields map[string][]string, files []domain.UploadFile, submit string) (string, error) {
	return g.web.CreateItem(ctx, itemType, scopeID, createCtx, fields, files, submit)
}

// RunBatchAction 多选后一次提交批量操作。REST API 没有对应的接口，批量一律
// 走网页。
func (g *Gateway) RunBatchAction(ctx context.Context, itemType domain.ItemType, action string, ids []string, params map[string]string) error {
	return g.web.RunBatchAction(ctx, itemType, action, ids, params)
}

var (
	_ application.ZentaoGateway        = (*Gateway)(nil)
	_ application.ActionFormGateway    = (*Gateway)(nil)
	_ application.ActionFilesGateway   = (*Gateway)(nil)
	_ application.CommentFilesGateway  = (*Gateway)(nil)
	_ application.CommentEditorGateway = (*Gateway)(nil)
	_ application.CreateGateway        = (*Gateway)(nil)
	_ application.BatchGateway         = (*Gateway)(nil)
	_ application.RecentGateway        = (*Gateway)(nil)
	_ application.PageGateway          = (*Gateway)(nil)
	_ application.DetailGateway        = (*Gateway)(nil)
	_ application.DashboardGateway     = (*Gateway)(nil)
	_ application.MyWorkGateway        = (*Gateway)(nil)
	_ application.ReviewGateway        = (*Gateway)(nil)
	_ application.CreatedBugsGateway   = (*Gateway)(nil)
	_ application.MyListViewGateway    = (*Gateway)(nil)
	_ application.ReadOnlyGateway      = (*Gateway)(nil)
)

// APIReport 是只读探测结果，供实机校验工具输出。
type APIReport struct {
	TokenOK     bool
	Err         string
	Lists       map[domain.ItemType]string
	Incremental bool
	Actions     map[string]bool
}

// ProbeAPI 探测实例的 REST API 能力：换 token、三类列表端点、动作路由。
// 只发 GET/POST token 请求，不写任何事项。
func ProbeAPI(ctx context.Context, client *Client) APIReport {
	report := APIReport{Lists: map[domain.ItemType]string{}, Actions: map[string]bool{}}
	api := newAPIClient(client)
	if err := api.exchangeToken(ctx); err != nil {
		report.Err = err.Error()
		return report
	}
	report.TokenOK = true
	endpoints := api.probeEndpoints(ctx)
	if len(endpoints) == 0 {
		report.Err = "指派列表端点校验未通过（字段、指派过滤或排序不符合增量要求）"
		return report
	}
	for kind, endpoint := range endpoints {
		report.Lists[kind] = endpoint.path
	}
	report.Incremental = true
	for key, available := range api.probeActions(ctx, endpoints) {
		report.Actions[key] = available
	}
	return report
}
