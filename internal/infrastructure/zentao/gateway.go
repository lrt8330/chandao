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
	g.mode = ModeAPI
	g.mu.Unlock()
	return nil
}

func (g *Gateway) ready() (map[domain.ItemType]apiEndpoint, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.endpoints, g.mode == ModeAPI && len(g.endpoints) == 3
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

// RunItemAction 优先 API；只有路由不存在时才对该动作改用网页表单。
func (g *Gateway) RunItemAction(ctx context.Context, itemType domain.ItemType, id, action string) error {
	g.mu.Lock()
	available := g.apiActions[apiActionKey(itemType, action)]
	mode := g.mode
	g.mu.Unlock()
	if mode != ModeAPI || !available {
		return g.web.RunItemAction(ctx, itemType, id, action)
	}
	err := g.api.runAction(ctx, itemType, id, action)
	if errors.Is(err, errAPIRouteMissing) {
		// 探测后端点被关闭：该动作退回网页表单，只回退一次且不重试。
		return g.web.RunItemAction(ctx, itemType, id, action)
	}
	return err
}

var _ application.ZentaoGateway = (*Gateway)(nil)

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
