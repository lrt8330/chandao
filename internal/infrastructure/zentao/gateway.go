// 数据通道选择：登录时探测 REST API（换 token、读一页列表、探动作路由），
// 通过则本次会话读写都走 API；任一项不通过就整体回退网页抓取。探测只做
// 只读请求，失败不阻断登录。
package zentao

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"chandao/zentaotray/internal/application"
	"chandao/zentaotray/internal/domain"
)

const (
	// ModeAPI 表示当前会话通过 REST API 同步。
	ModeAPI = "api"
	// ModeHybrid 表示任务走 API，Bug/需求按指派网页分页读取。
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
}

// OpenGateway 构造通道。调用 Login 之前 Mode 为 ModeWeb（尚未探测）。
func OpenGateway(client *Client) *Gateway {
	return &Gateway{web: NewService(client), api: newAPIClient(client)}
}

// Mode 返回本次会话固定的数据通道；探测完成前为空串。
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
	endpoints, ok := g.api.probeEndpoints(probeCtx)
	if !ok {
		g.mu.Lock()
		g.mode = ModeWeb
		g.mu.Unlock()
		return nil
	}
	actions := g.api.probeActions(probeCtx, endpoints)
	g.mu.Lock()
	g.endpoints = endpoints
	g.apiActions = actions
	g.mode = ModeHybrid
	g.mu.Unlock()
	return nil
}

func (g *Gateway) ready() (map[domain.ItemType]apiEndpoint, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.endpoints, (g.mode == ModeAPI || g.mode == ModeHybrid) && len(g.endpoints) == 3
}

// FetchAssignedItems 优先 API 全量；API 未就绪时用网页。
func (g *Gateway) FetchAssignedItems(ctx context.Context) ([]domain.Item, error) {
	endpoints, ok := g.ready()
	if !ok {
		return g.web.FetchAssignedItems(ctx)
	}
	var items []domain.Item
	for _, kind := range []domain.ItemType{domain.ItemTask, domain.ItemBug, domain.ItemStory} {
		fetched, err := g.api.fetchPages(ctx, kind, endpoints[kind], nil, apiMaxPages)
		if err != nil {
			if errors.Is(err, ErrSnapshotTooLarge) {
				return nil, application.ErrSnapshotTooLarge
			}
			return nil, fmt.Errorf("fetch assigned items: %w", err)
		}
		for _, item := range fetched {
			if domain.Finished(item.Status) {
				continue
			}
			items = append(items, item)
		}
	}
	return items, nil
}

// FetchAssignedItemsUpdatedSince 优先 API 增量（含已完结项，供控制器移除索引）。
func (g *Gateway) FetchAssignedItemsUpdatedSince(ctx context.Context, since time.Time) ([]domain.Item, error) {
	endpoints, ok := g.ready()
	if !ok {
		return g.web.FetchAssignedItemsUpdatedSince(ctx, since)
	}
	var items []domain.Item
	for _, kind := range []domain.ItemType{domain.ItemTask, domain.ItemBug, domain.ItemStory} {
		fetched, err := g.api.fetchPages(ctx, kind, endpoints[kind], &since, incrementalPageBudget)
		if err != nil {
			if errors.Is(err, ErrSnapshotTooLarge) {
				return nil, application.ErrSnapshotTooLarge
			}
			if errors.Is(err, ErrPageLimitExceeded) {
				return nil, application.ErrIncrementalBudgetExceeded
			}
			return nil, fmt.Errorf("fetch updated items: %w", err)
		}
		items = append(items, fetched...)
	}
	return items, nil
}

// FetchRecentItems keeps polling bounded to the newest records per type.
func (g *Gateway) FetchRecentItems(ctx context.Context, limit int) (application.RecentItems, error) {
	result := application.RecentItems{Totals: make(map[domain.ItemType]int)}
	endpoints, apiReady := g.ready()
	for _, kind := range []domain.ItemType{domain.ItemTask, domain.ItemBug, domain.ItemStory} {
		var items []domain.Item
		var total int
		var err error
		if kind == domain.ItemTask && apiReady {
			items, total, err = g.api.fetchTaskPage(ctx, 1, limit, apiOrderValue)
		} else {
			items, total, err = g.web.fetchAssignedPage(ctx, kind, 1, limit, apiOrderValue)
		}
		if err != nil {
			if kind == domain.ItemTask && apiReady && endpoints[kind].search {
				items, total, err = g.web.fetchAssignedPage(ctx, kind, 1, limit, apiOrderValue)
			}
		}
		if err != nil {
			return application.RecentItems{}, fmt.Errorf("fetch recent %s: %w", kind, serviceError(err))
		}
		result.Items = append(result.Items, items...)
		result.Totals[kind] = total
	}
	return result, nil
}

// FetchAssignedPage loads only the requested page. An empty kind merges the
// three type ranges in stable key order: bug, story, task.
func (g *Gateway) FetchAssignedPage(ctx context.Context, kind domain.ItemType, page, pageSize int) (application.ItemPage, error) {
	if page <= 0 || pageSize <= 0 || pageSize > 100 {
		return application.ItemPage{}, fmt.Errorf("invalid page request: page=%d size=%d", page, pageSize)
	}
	if kind != "" {
		return g.fetchTypePage(ctx, kind, page, pageSize)
	}
	totals, err := g.fetchTotals(ctx)
	if err != nil {
		return application.ItemPage{}, err
	}
	return pageAcrossTypes(totals, page, pageSize, func(kind domain.ItemType, localPage, size int) (application.ItemPage, error) {
		return g.fetchTypePage(ctx, kind, localPage, size)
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

func (g *Gateway) fetchTypePage(ctx context.Context, kind domain.ItemType, page, pageSize int) (application.ItemPage, error) {
	_, apiReady := g.ready()
	if kind == domain.ItemTask && apiReady {
		items, total, err := g.api.fetchTaskPage(ctx, page, pageSize, "id_desc")
		if err == nil {
			return application.ItemPage{Items: items, Total: total, Page: page, PageSize: pageSize}, nil
		}
	}
	items, total, err := g.web.fetchAssignedPage(ctx, kind, page, pageSize, "id_desc")
	if err != nil {
		return application.ItemPage{}, err
	}
	return application.ItemPage{Items: items, Total: total, Page: page, PageSize: pageSize}, nil
}

func (g *Gateway) fetchTotals(ctx context.Context) (map[domain.ItemType]int, error) {
	totals := make(map[domain.ItemType]int)
	for _, kind := range []domain.ItemType{domain.ItemBug, domain.ItemStory, domain.ItemTask} {
		page, err := g.fetchTypePage(ctx, kind, 1, 1)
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
	return g.web.FetchMyWorkItems(ctx, kind)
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

var (
	_ application.ZentaoGateway    = (*Gateway)(nil)
	_ application.RecentGateway    = (*Gateway)(nil)
	_ application.PageGateway      = (*Gateway)(nil)
	_ application.DetailGateway    = (*Gateway)(nil)
	_ application.DashboardGateway = (*Gateway)(nil)
	_ application.MyWorkGateway    = (*Gateway)(nil)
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
	endpoints, ok := api.probeEndpoints(ctx)
	if !ok {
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
