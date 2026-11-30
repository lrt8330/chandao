// 禅道 REST API v1 适配：用账号密码换 token 后读取指派列表并执行事项
// 动作。所有端点都经过登录时的能力探测；探测不过就整体回退网页抓取。
package zentao

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"chandao/zentaotray/internal/domain"
)

const (
	apiTokenPath     = "api.php/v1/tokens"
	apiPageLimit     = 100
	apiMaxPages      = 2000
	apiOrderKey      = "orderBy"
	apiOrderValue    = "lastEditedDate_desc"
	apiProbePageSize = 1
	maxAPIScanItems  = 20000
)

var (
	// errAPIRouteMissing 表示该动作没有对应的 API 路由，可安全改用网页表单。
	errAPIRouteMissing = errors.New("zentao api route missing")
	// errAPIUnauthorized token 刷新后仍被拒绝。
	errAPIUnauthorized = errors.New("zentao api unauthorized")
)

// apiEndpoint 是探测后确认可用的列表端点。
type apiEndpoint struct {
	path       string // 相对 BaseURL，如 api.php/v1/tasks
	order      string // 排序参数名；空串表示服务端不接受排序参数
	search     bool   // 禅道 22.7 任务搜索模式
	byProduct  bool   // 禅道 22.7 Bug/需求按产品查询
	productIDs []string
}

// APIClient 持有内存中的 token，负责列表与动作请求。
type APIClient struct {
	client     *Client
	httpClient *http.Client

	mu           sync.Mutex
	token        string
	productNames map[string]string
	projectNames map[string]string
}

func newAPIClient(client *Client) *APIClient {
	httpClient := *client.HTTPClient
	httpClient.Jar = nil
	return &APIClient{client: client, httpClient: &httpClient, productNames: make(map[string]string), projectNames: make(map[string]string)}
}

// exchangeToken 用账号密码换取 token（API 使用明文密码，不同于网页登录的哈希）。
func (a *APIClient) exchangeToken(ctx context.Context) error {
	payload, err := json.Marshal(map[string]string{"account": a.client.Account, "password": a.client.Password})
	if err != nil {
		return err
	}
	body, status, err := a.raw(ctx, http.MethodPost, apiTokenPath, nil, payload, false)
	if err != nil {
		return err
	}
	if status != http.StatusOK && status != http.StatusCreated {
		return fmt.Errorf("zentao api token status %d", status)
	}
	token := tokenFromResponse(body)
	if token == "" {
		return errors.New("zentao api token missing")
	}
	a.mu.Lock()
	a.token = token
	a.mu.Unlock()
	return nil
}

func tokenFromResponse(body []byte) string {
	var result map[string]any
	if json.Unmarshal(body, &result) != nil {
		return ""
	}
	for _, key := range []string{"token", "accessToken"} {
		if value, ok := result[key].(string); ok && value != "" {
			return value
		}
	}
	if data, ok := result["data"].(map[string]any); ok {
		for _, key := range []string{"token", "accessToken"} {
			if value, ok := data[key].(string); ok && value != "" {
				return value
			}
		}
	}
	return ""
}

// raw 发出一次 API 请求：可选携带 token，返回响应体与状态码。
func (a *APIClient) raw(ctx context.Context, method, path string, query url.Values, body []byte, withToken bool) ([]byte, int, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	target := a.client.BaseURL + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	timeout := a.client.RequestTimeout
	if timeout <= 0 {
		timeout = defaultRequestTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var reader io.Reader
	if body != nil {
		reader = strings.NewReader(string(body))
	}
	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return nil, 0, errors.New("create zentao api request")
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if withToken {
		a.mu.Lock()
		token := a.token
		a.mu.Unlock()
		req.Header.Set("Token", token)
	}
	resp, err := a.httpClient.Do(req)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, 0, ctxErr
		}
		return nil, 0, errors.New("zentao api request failed")
	}
	defer resp.Body.Close()
	limit := a.client.MaxResponseBytes
	if limit <= 0 {
		limit = DefaultMaxResponseSize
	}
	response, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("read zentao api response: %w", err)
	}
	if int64(len(response)) > limit {
		return nil, resp.StatusCode, ErrResponseTooLarge
	}
	return response, resp.StatusCode, nil
}

// request 带一次自动续 token 的请求：401/403 时重新换取并重放。
func (a *APIClient) request(ctx context.Context, method, path string, query url.Values, body []byte) ([]byte, int, error) {
	a.mu.Lock()
	hasToken := a.token != ""
	a.mu.Unlock()
	if !hasToken {
		if err := a.exchangeToken(ctx); err != nil {
			return nil, 0, err
		}
	}
	response, status, err := a.raw(ctx, method, path, query, body, true)
	if err != nil {
		return nil, status, err
	}
	if status != http.StatusUnauthorized && status != http.StatusForbidden {
		return response, status, nil
	}
	if err := a.exchangeToken(ctx); err != nil {
		return nil, status, err
	}
	response, status, err = a.raw(ctx, method, path, query, body, true)
	if err != nil {
		return nil, status, err
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return nil, status, errAPIUnauthorized
	}
	return response, status, nil
}

// probeEndpoints 依次尝试候选列表端点，返回每类可用端点与增量能力。
// 只有全部三类都通过才认为 API 可用。
func (a *APIClient) probeEndpoints(ctx context.Context) (map[domain.ItemType]apiEndpoint, bool) {
	if endpoints, ok := a.probeGenericEndpoints(ctx); ok {
		return endpoints, true
	}
	return a.probeAssignedEndpoints(ctx)
}

func (a *APIClient) probeGenericEndpoints(ctx context.Context) (map[domain.ItemType]apiEndpoint, bool) {
	found := make(map[domain.ItemType]apiEndpoint, 3)
	for _, kind := range []domain.ItemType{domain.ItemTask, domain.ItemBug, domain.ItemStory} {
		var chosen apiEndpoint
		for _, path := range apiCandidatePaths(kind) {
			for _, orderKey := range []string{apiOrderKey, "order"} {
				query := url.Values{
					"page": {"1"}, "limit": {fmt.Sprint(apiProbePageSize)},
					orderKey: {apiOrderValue},
				}
				query.Set("assignedTo", a.client.Account)
				body, status, err := a.request(ctx, http.MethodGet, path, query, nil)
				if err != nil || status != http.StatusOK {
					continue
				}
				list, ok := decodeAPIItems(body, kind)
				if !ok || !validAPIAssignment(list, a.client.Account, path) || !sortedByLastEdited(list) {
					continue
				}
				chosen = apiEndpoint{path: path, order: orderKey}
				break
			}
			if chosen.path != "" {
				break
			}
		}
		if chosen.path == "" {
			return nil, false
		}
		found[kind] = chosen
	}
	return found, true
}

func (a *APIClient) probeAssignedEndpoints(ctx context.Context) (map[domain.ItemType]apiEndpoint, bool) {
	tasks, ok := a.probeTaskSearch(ctx)
	if !ok {
		return nil, false
	}
	products, ok := a.fetchProductIDs(ctx)
	if !ok {
		return nil, false
	}
	a.fetchProjectNames(ctx)
	bugs := apiEndpoint{path: "api.php/v1/bugs", order: "order", byProduct: true, productIDs: products}
	stories := apiEndpoint{path: "api.php/v1/stories", order: "order", byProduct: true, productIDs: products}
	if len(products) > 0 {
		if !a.probeProductList(ctx, bugs, domain.ItemBug) || !a.probeProductList(ctx, stories, domain.ItemStory) {
			return nil, false
		}
	}
	return map[domain.ItemType]apiEndpoint{
		domain.ItemTask:  tasks,
		domain.ItemBug:   bugs,
		domain.ItemStory: stories,
	}, true
}

func (a *APIClient) probeTaskSearch(ctx context.Context) (apiEndpoint, bool) {
	endpoint := apiEndpoint{path: "api.php/v1/tasks", order: "order", search: true}
	body, status, err := a.request(ctx, http.MethodGet, endpoint.path, a.listQuery(endpoint, 1), nil)
	if err != nil || status != http.StatusOK {
		return apiEndpoint{}, false
	}
	items, ok := decodeAPIItems(body, domain.ItemTask)
	if !ok || !validAPIAssignment(items, a.client.Account, endpoint.path) || !sortedByLastEdited(items) {
		return apiEndpoint{}, false
	}
	return endpoint, true
}

func (a *APIClient) probeProductList(ctx context.Context, endpoint apiEndpoint, kind domain.ItemType) bool {
	body, status, err := a.request(ctx, http.MethodGet, a.endpointPath(endpoint), a.listQuery(endpoint, 1), nil)
	if err != nil || status != http.StatusOK && status != http.StatusCreated {
		return false
	}
	items, ok := decodeAPIItems(body, kind)
	return ok && sortedByLastEdited(items)
}

func (a *APIClient) fetchProductIDs(ctx context.Context) ([]string, bool) {
	var ids []string
	names := make(map[string]string)
	totalItems := 0
	for page := 1; page <= apiMaxPages; page++ {
		query := url.Values{"page": {fmt.Sprint(page)}, "limit": {fmt.Sprint(apiPageLimit)}, "order": {"id_desc"}, "total": {"0"}}
		body, status, err := a.request(ctx, http.MethodGet, "api.php/v1/products", query, nil)
		if err != nil || status != http.StatusOK {
			return nil, false
		}
		var document struct {
			Products []map[string]any `json:"products"`
		}
		if json.Unmarshal(body, &document) != nil {
			return nil, false
		}
		for _, product := range document.Products {
			if id := scalarString(product, "id"); id != "" {
				ids = append(ids, id)
				names[id] = scalarString(product, "name")
			}
			totalItems += apiItemCount(scalarString(product, "totalBugs"))
			totalItems += apiItemCount(scalarString(product, "totalStories"))
			if totalItems > maxAPIScanItems {
				return nil, false
			}
		}
		if len(document.Products) < apiPageLimit {
			a.mu.Lock()
			a.productNames = names
			a.mu.Unlock()
			return ids, true
		}
	}
	return nil, false
}

func (a *APIClient) fetchProjectNames(ctx context.Context) {
	names := make(map[string]string)
	for page := 1; page <= apiMaxPages; page++ {
		query := url.Values{"page": {fmt.Sprint(page)}, "limit": {fmt.Sprint(apiPageLimit)}, "order": {"id_desc"}, "total": {"0"}}
		body, status, err := a.request(ctx, http.MethodGet, "api.php/v1/projects", query, nil)
		if err != nil || status != http.StatusOK {
			return
		}
		var document struct {
			Projects []map[string]any `json:"projects"`
		}
		if json.Unmarshal(body, &document) != nil {
			return
		}
		for _, project := range document.Projects {
			if id := scalarString(project, "id"); id != "" {
				names[id] = scalarString(project, "name")
			}
		}
		if len(document.Projects) < apiPageLimit {
			a.mu.Lock()
			a.projectNames = names
			a.mu.Unlock()
			return
		}
	}
}

func apiItemCount(value string) int {
	count, _ := strconv.Atoi(value)
	return count
}

func (a *APIClient) productName(id string) string {
	if id == "" {
		return ""
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.productNames[id]
}

func (a *APIClient) projectName(id string) string {
	if id == "" {
		return ""
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.projectNames[id]
}

func (a *APIClient) fetchTaskPage(ctx context.Context, page, limit int, order string) ([]domain.Item, int, error) {
	if page <= 0 || limit <= 0 || limit > 100 {
		return nil, 0, fmt.Errorf("invalid task page request: page=%d limit=%d", page, limit)
	}
	query := url.Values{
		"search": {"1"}, "assignedTo": {a.client.Account}, "total": {"0"},
		"page": {fmt.Sprint(page)}, "limit": {fmt.Sprint(limit)}, "order": {order},
	}
	body, status, err := a.request(ctx, http.MethodGet, "api.php/v1/tasks", query, nil)
	if err != nil {
		return nil, 0, err
	}
	if status != http.StatusOK && status != http.StatusCreated {
		return nil, 0, fmt.Errorf("fetch zentao api tasks page %d: status %d", page, status)
	}
	decoded, ok := decodeAPIItems(body, domain.ItemTask)
	if !ok {
		return nil, 0, fmt.Errorf("%w: api tasks page %d", ErrUnexpectedStructure, page)
	}
	var document struct {
		Total int `json:"total"`
	}
	if err := json.Unmarshal(body, &document); err != nil {
		return nil, 0, fmt.Errorf("%w: api tasks total", ErrUnexpectedStructure)
	}
	items, err := convertAPIItems(decoded, domain.ItemTask, a.client.BaseURL)
	if err != nil {
		return nil, 0, err
	}
	filtered := items[:0]
	for index, item := range items {
		if !strings.EqualFold(decoded[index].Assigned, a.client.Account) {
			continue
		}
		if name := a.projectName(decoded[index].ProjectID); name != "" {
			item.Project = name
		}
		filtered = append(filtered, item)
	}
	return filtered, document.Total, nil
}

func (a *APIClient) listQuery(endpoint apiEndpoint, page int) url.Values {
	productID := ""
	if len(endpoint.productIDs) > 0 {
		productID = endpoint.productIDs[0]
	}
	return a.listQueryForProduct(endpoint, page, productID)
}

func (a *APIClient) listQueryForProduct(endpoint apiEndpoint, page int, productID string) url.Values {
	query := url.Values{"page": {fmt.Sprint(page)}, "limit": {fmt.Sprint(apiPageLimit)}}
	if endpoint.order != "" {
		query.Set(endpoint.order, apiOrderValue)
	}
	if endpoint.search {
		query.Set("search", "1")
		query.Set("assignedTo", a.client.Account)
		query.Set("total", "0")
	}
	if endpoint.byProduct && productID != "" {
		query.Set("product", productID)
	}
	return query
}

func (a *APIClient) endpointPath(endpoint apiEndpoint) string {
	return endpoint.path
}

func apiCandidatePaths(kind domain.ItemType) []string {
	switch kind {
	case domain.ItemBug:
		return []string{"api.php/v1/bugs", "api.php/v1/my/bugs"}
	case domain.ItemStory:
		return []string{"api.php/v1/stories", "api.php/v1/my/stories"}
	default:
		return []string{"api.php/v1/tasks", "api.php/v1/my/tasks"}
	}
}

// apiItem 是从 API JSON 里抽取的事项：字段名在不同版本有出入，按候选键读取。
type apiItem struct {
	ID          string
	Title       string
	Status      string
	Project     string
	ProjectID   string
	ProductID   string
	Updated     string
	Assigned    string
	RawLastEdit time.Time
}

func decodeAPIItems(body []byte, kind domain.ItemType) ([]apiItem, bool) {
	var document any
	if json.Unmarshal(body, &document) != nil {
		return nil, false
	}
	list := findAPIList(document, kind)
	if list == nil {
		return nil, false
	}
	items := make([]apiItem, 0, len(list))
	for _, entry := range list {
		object, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		item := apiItem{
			ID:        scalarString(object, "id"),
			Title:     scalarString(object, "title", "name"),
			Status:    statusString(object, "status"),
			Project:   scalarString(object, "projectName", "executionName", "productName", "project", "execution", "product"),
			ProjectID: scalarString(object, "project"),
			ProductID: scalarString(object, "product"),
			Updated:   scalarString(object, "lastEditedDate", "lastEdited", "updatedAt", "openedDate", "resolvedDate", "closedDate"),
			Assigned:  assignedString(object, "assignedTo"),
		}
		if item.ID == "" || item.Title == "" || item.Status == "" {
			return nil, false
		}
		item.RawLastEdit, _ = parseLastEdited(item.Updated)
		items = append(items, item)
	}
	return items, true
}

func findAPIList(document any, kind domain.ItemType) []any {
	plural := string(kind) + "s"
	if kind == domain.ItemStory {
		plural = "stories"
	}
	switch value := document.(type) {
	case []any:
		return value
	case map[string]any:
		for _, key := range []string{plural, "items", "data", "list"} {
			if list, ok := value[key].([]any); ok {
				return list
			}
		}
		if data, ok := value["data"].(map[string]any); ok {
			for _, key := range []string{"items", "list", plural} {
				if list, ok := data[key].([]any); ok {
					return list
				}
			}
		}
	}
	return nil
}

func scalarString(object map[string]any, keys ...string) string {
	for _, key := range keys {
		switch value := object[key].(type) {
		case string:
			if strings.TrimSpace(value) != "" {
				return strings.TrimSpace(value)
			}
		case float64:
			return fmt.Sprintf("%.0f", value)
		case json.Number:
			return value.String()
		case map[string]any:
			for _, inner := range []string{"name", "title", "code"} {
				if text, ok := value[inner].(string); ok && strings.TrimSpace(text) != "" {
					return strings.TrimSpace(text)
				}
			}
		}
	}
	return ""
}

func statusString(object map[string]any, key string) string {
	switch value := object[key].(type) {
	case string:
		return strings.TrimSpace(value)
	case map[string]any:
		for _, inner := range []string{"code", "name", "value"} {
			if text, ok := value[inner].(string); ok && strings.TrimSpace(text) != "" {
				return strings.TrimSpace(text)
			}
		}
	}
	return ""
}

func assignedString(object map[string]any, key string) string {
	switch value := object[key].(type) {
	case string:
		return strings.TrimSpace(value)
	case map[string]any:
		for _, inner := range []string{"account", "name"} {
			if text, ok := value[inner].(string); ok && strings.TrimSpace(text) != "" {
				return strings.TrimSpace(text)
			}
		}
	}
	return ""
}

// validAPIAssignment 确认列表确实是当前账号的指派（字段缺失时仅 /my/ 端点可信）。
func validAPIAssignment(items []apiItem, account, path string) bool {
	for _, item := range items {
		if item.Assigned == "" {
			if !strings.Contains(path, "/my/") {
				return false
			}
			continue
		}
		if !strings.EqualFold(item.Assigned, account) {
			return false
		}
	}
	return true
}

// sortedByLastEdited 校验分页结果按最后更新时间倒序，扫描到旧数据时才能停。
func sortedByLastEdited(items []apiItem) bool {
	var previous time.Time
	for _, item := range items {
		if item.RawLastEdit.IsZero() {
			return false
		}
		if !previous.IsZero() && item.RawLastEdit.After(previous) {
			return false
		}
		previous = item.RawLastEdit
	}
	return true
}

func (a *APIClient) fetchPages(ctx context.Context, kind domain.ItemType, endpoint apiEndpoint, since *time.Time, maxPages int) ([]domain.Item, error) {
	if endpoint.byProduct && len(endpoint.productIDs) == 0 {
		return nil, nil
	}
	productIDs := endpoint.productIDs
	if len(productIDs) == 0 {
		productIDs = []string{""}
	}
	var result []domain.Item
	seen := make(map[string]struct{})
	pagesFetched := 0
	for _, productID := range productIDs {
		path := endpoint.path
		for page := 1; page <= maxPages; page++ {
			pagesFetched++
			if pagesFetched > maxPages {
				return nil, fmt.Errorf("%w: api %s", ErrPageLimitExceeded, kind)
			}
			body, status, err := a.request(ctx, http.MethodGet, path, a.listQueryForProduct(endpoint, page, productID), nil)
			if err != nil {
				return nil, fmt.Errorf("fetch zentao api %s page %d: %w", kind, page, err)
			}
			if status != http.StatusOK && status != http.StatusCreated {
				return nil, fmt.Errorf("fetch zentao api %s page %d: status %d", kind, page, status)
			}
			items, ok := decodeAPIItems(body, kind)
			if !ok {
				return nil, fmt.Errorf("%w: api %s page %d", ErrUnexpectedStructure, kind, page)
			}
			oldest := oldestAPIEdit(items)
			for _, item := range items {
				if endpoint.byProduct || endpoint.search {
					if !strings.EqualFold(item.Assigned, a.client.Account) {
						continue
					}
				} else if item.Assigned != "" && !strings.EqualFold(item.Assigned, a.client.Account) {
					continue
				}
				converted, err := convertAPIItems([]apiItem{item}, kind, a.client.BaseURL)
				if err != nil {
					return nil, err
				}
				if name := a.productName(item.ProductID); name != "" {
					converted[0].Project = name
				}
				if name := a.projectName(item.ProjectID); name != "" {
					converted[0].Project = name
				}
				key := converted[0].Key()
				if _, exists := seen[key]; exists {
					continue
				}
				seen[key] = struct{}{}
				result = append(result, converted[0])
			}
			if len(items) < apiPageLimit {
				break
			}
			if since != nil && !oldest.IsZero() && !oldest.After(*since) {
				break
			}
		}
	}
	return result, nil
}

func oldestAPIEdit(items []apiItem) time.Time {
	var oldest time.Time
	for _, item := range items {
		if item.RawLastEdit.IsZero() {
			continue
		}
		if oldest.IsZero() || item.RawLastEdit.Before(oldest) {
			oldest = item.RawLastEdit
		}
	}
	return oldest
}

func convertAPIItems(items []apiItem, kind domain.ItemType, baseURL string) ([]domain.Item, error) {
	result := make([]domain.Item, 0, len(items))
	for _, item := range items {
		if item.ID == "" {
			return nil, fmt.Errorf("%w: api item without id", ErrUnexpectedStructure)
		}
		result = append(result, domain.Item{
			ID:        item.ID,
			Type:      kind,
			Title:     item.Title,
			Project:   item.Project,
			Status:    item.Status,
			UpdatedAt: item.Updated,
			URL:       apiItemURL(baseURL, kind, item.ID),
		})
	}
	return result, nil
}

func apiItemURL(baseURL string, kind domain.ItemType, id string) string {
	// Browser-facing links must use the direct view page. The index.php router
	// redirects to the SPA shell (index-index.html#app=...), which renders blank
	// for direct detail navigation.
	return strings.TrimRight(baseURL, "/") + "/" + string(kind) + "-view-" + url.PathEscape(id) + ".html"
}

// apiActionPath 按对象与动作拼出动作路由候选。
func apiActionPath(kind domain.ItemType, id, action string) string {
	plural := string(kind) + "s"
	return fmt.Sprintf("api.php/v1/%s/%s/%s", plural, url.PathEscape(id), action)
}

// probeActions 用 GET 探测动作路由是否存在（405 说明是 POST-only，也算存在）。
func (a *APIClient) probeActions(ctx context.Context, endpoints map[domain.ItemType]apiEndpoint) map[string]bool {
	available := make(map[string]bool, 8)
	firstID := make(map[domain.ItemType]string, 3)
	for kind, endpoint := range endpoints {
		path := a.endpointPath(endpoint)
		if path == "" {
			continue
		}
		query := a.listQuery(endpoint, 1)
		query.Set("limit", "1")
		body, status, err := a.request(ctx, http.MethodGet, path, query, nil)
		if err != nil || status != http.StatusOK && status != http.StatusCreated {
			continue
		}
		if items, ok := decodeAPIItems(body, kind); ok && len(items) > 0 {
			firstID[kind] = items[0].ID
		}
	}
	for _, kind := range []domain.ItemType{domain.ItemTask, domain.ItemBug} {
		id := firstID[kind]
		if id == "" {
			continue
		}
		for _, action := range apiActionNames(kind) {
			_, status, err := a.request(ctx, http.MethodGet, apiActionPath(kind, id, action), nil, nil)
			if err != nil {
				continue
			}
			if status != http.StatusMethodNotAllowed {
				continue
			}
			available[apiActionKey(kind, action)] = true
		}
	}
	return available
}

func apiActionNames(kind domain.ItemType) []string {
	if kind == domain.ItemBug {
		return []string{"resolve", "activate", "close", "confirm"}
	}
	return []string{"start", "finish", "pause", "cancel", "close"}
}

func apiActionKey(kind domain.ItemType, action string) string { return string(kind) + ":" + action }

// runAction 执行一条 API 动作。只有路由不存在才返回 errAPIRouteMissing。
func (a *APIClient) runAction(ctx context.Context, kind domain.ItemType, id, action string) error {
	body, status, err := a.request(ctx, http.MethodPost, apiActionPath(kind, id, action), nil, []byte("{}"))
	if err != nil {
		if errors.Is(err, errAPIUnauthorized) {
			return ErrSessionExpired
		}
		return fmt.Errorf("submit zentao api action: %w: %v", ErrActionOutcomeUnknown, err)
	}
	if status == http.StatusNotFound || status == http.StatusNotImplemented || status == http.StatusMethodNotAllowed {
		return errAPIRouteMissing
	}
	if status < 200 || status >= 300 {
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			return ErrSessionExpired
		}
		return ErrActionRejected
	}
	switch actionResult(body) {
	case actionSucceeded:
		return nil
	case actionRejected:
		return ErrActionRejected
	default:
		return ErrActionOutcomeUnknown
	}
}
