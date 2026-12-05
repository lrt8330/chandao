// Package zentao implements the authenticated Zentao gateway: assigned-item
// sync (read) and item lifecycle actions (write).
package zentao

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"chandao/zentaotray/internal/application"
	"chandao/zentaotray/internal/domain"
)

const (
	serviceRecPerPage = 100
	// minAdaptiveRecPerPage 是「按服务端实际页大小重翻」的下限：行数比它还少
	// 说明列表页本身就不正常，按 1 行一页翻只会烧掉请求预算。
	minAdaptiveRecPerPage = 10
	// maxServicePages / maxServiceItems 限制单次全量同步的内存与请求预算。
	maxServicePages = 200
	maxServiceItems = 20000
	// incrementalPageBudget 限制单次增量同步的页数：正常增量只有几页；
	// 超预算说明变化面过大，调用方应回退全量对账。
	incrementalPageBudget = 50
)

var (
	ErrConflictingDuplicate      = errors.New("conflicting duplicate zentao item")
	ErrPageLimitExceeded         = errors.New("zentao pagination exceeded page budget")
	ErrIncrementalBudgetExceeded = errors.New("incremental sync exceeded page budget")
	ErrSnapshotTooLarge          = errors.New("zentao snapshot exceeds item limit")
)

// Service aggregates all assigned task and bug pages into one snapshot.
type Service struct {
	client *Client
}

// NewService creates a Zentao gateway backed by client.
func NewService(client *Client) *Service {
	return &Service{client: client}
}

// FetchActionForm 读取操作页的字段清单（下拉选项、备注、工时等），供
// 界面渲染成原生表单。只读，不提交任何数据。pagePath 是详情页操作栏里
// 该操作的链接，为空时按「对象-方法-ID」规则拼。
func (s *Service) FetchActionForm(ctx context.Context, itemType domain.ItemType, id, action, pagePath string) (domain.ActionForm, error) {
	body, err := s.client.fetchActionPage(ctx, string(itemType), action, id, pagePath)
	if err != nil {
		return domain.ActionForm{}, serviceError(err)
	}
	fields, err := ParseActionFields(body, string(itemType))
	if err != nil {
		return domain.ActionForm{}, serviceError(err)
	}
	return domain.ActionForm{Action: action, Fields: fields}, nil
}

// RunItemAction 以当前会话执行一条事项操作（开始/完成/解决/关闭等）：
// 抓取操作页表单、回填隐藏字段与预填值后原样提交。
func (s *Service) RunItemAction(ctx context.Context, itemType domain.ItemType, id, action string) error {
	return s.runItemAction(ctx, itemType, id, action, nil, "")
}

// RunItemActionWithFields 在操作页预填值之上应用用户填写的字段再提交，
// 等价于在禅道弹窗里改完表单点确定。fields 里值为 nil 的键会从提交
// 内容里移除（取消勾选/清空多选）。pagePath 同 FetchActionForm；带链接
// 时即使没有字段也走网页表单，因为链接里的参数只有网页认识。
func (s *Service) RunItemActionWithFields(ctx context.Context, itemType domain.ItemType, id, action string, fields map[string][]string, pagePath string) error {
	return s.runItemAction(ctx, itemType, id, action, fields, pagePath)
}

func (s *Service) runItemAction(ctx context.Context, itemType domain.ItemType, id, action string, fields map[string][]string, pagePath string) error {
	form, err := s.client.fetchActionForm(ctx, string(itemType), action, id, pagePath)
	if err != nil {
		return serviceError(err)
	}
	overrides := url.Values{}
	for key, list := range fields {
		if list == nil {
			overrides[key] = nil
			continue
		}
		overrides[key] = append([]string(nil), list...)
	}
	if itemType == domain.ItemBug && action == "resolve" {
		// 页面预填为空时给一个能通过校验的默认值；用户明确选了别的值则尊重。
		if overrides.Get("resolution") == "" && form.Fields.Get("resolution") == "" {
			overrides.Set("resolution", "fixed")
		}
		if overrides.Get("resolvedBuild") == "" && form.Fields.Get("resolvedBuild") == "" {
			overrides.Set("resolvedBuild", "trunk")
		}
	}
	if _, err := s.client.SubmitAction(ctx, form, overrides); err != nil {
		return serviceError(err)
	}
	return nil
}

// FetchMyWorkItems loads the dashboard's clickable task/story/bug list.
func (s *Service) FetchMyWorkItems(ctx context.Context, kind domain.ItemType) ([]domain.Item, error) {
	body, err := s.client.FetchMyWorkPage(ctx, kind)
	if err != nil {
		return nil, serviceError(err)
	}
	var items []domain.Item
	switch kind {
	case domain.ItemTask:
		items, err = ParseMyWorkTasks(body, s.client.BaseURL+"my-work-task.html")
	case domain.ItemBug:
		items, err = ParseMyWorkBugs(body, s.client.BaseURL+"my-work-bug.html")
	case domain.ItemStory:
		items, err = ParseMyWorkStories(body, s.client.BaseURL+"my-work-story.html")
	default:
		return nil, fmt.Errorf("invalid my-work item type %q", kind)
	}
	if err != nil {
		// 「我的」窗口只展示首页（服务端默认 20 行）：记录多到要翻页不是失败，
		// 已解析出的首页条目照常返回。
		if errors.Is(err, ErrPaginationRequired) {
			return items, nil
		}
		// 与指派列表一致地带上 ErrParse：界面据此提示「解析失败」，而不是把
		// 页面结构问题兜底成「网络连接异常」。
		return nil, noteDumpedPage(parseContext(serviceError(err), "parse my-work %s", kind), "my-work-"+string(kind), body)
	}
	return items, nil
}

// FetchMyDashboard loads the native summary blocks from /my.
func (s *Service) FetchMyDashboard(ctx context.Context) (domain.MyDashboard, error) {
	body, err := s.client.FetchMyDashboard(ctx)
	if err != nil {
		return domain.MyDashboard{}, serviceError(err)
	}
	dashboard, err := ParseMyDashboard(body)
	if err != nil {
		return domain.MyDashboard{}, serviceError(err)
	}
	return dashboard, nil
}

// Login establishes the web session and detects its edition before API probing.
func (s *Service) Login(ctx context.Context) error {
	if err := s.client.Login(ctx); err != nil {
		return err
	}
	return s.client.DetectEdition(ctx)
}

func (s *Service) fetchAssignedPage(ctx context.Context, kind domain.ItemType, page, pageSize int, orderBy string) ([]domain.Item, int, error) {
	parse := func(body []byte, pageURL string) ([]domain.Item, error) {
		return parseUpdatedPage(body, pageURL, string(kind))
	}
	result, err := s.fetchAssignedCandidates(ctx, kind, page, pageSize, orderBy, parse)
	if err != nil {
		return nil, 0, err
	}
	if result.parseErr != nil && !errors.Is(result.parseErr, ErrPaginationRequired) {
		return nil, 0, parseContext(serviceError(result.parseErr), "parse assigned %s page %d", kind, page)
	}
	total, err := AssignedPageTotal(result.body)
	if err != nil {
		return nil, 0, parseContext(serviceError(err), "parse assigned %s total", kind)
	}
	return result.items, total, nil
}

// assignedPageResult 是一张已选定的列表页及其解析结论。
type assignedPageResult struct {
	body    []byte
	pageURL string
	items   []domain.Item
	// parseErr 是解析器对这张页面的结论：nil、ErrPaginationRequired 或「行数
	// 不足」等正常页面才会给出的信号，由调用方按各自规则处理。
	parseErr error
}

// fetchAssignedCandidates 依次请求列表页的候选路径，返回第一张结构正确的
// 页面及解析结论。
//
// 企业版的两种伪静态写法只有一种与服务端的形参表对得上。对不上的那种会把
// "0" 送进排序字段，服务端出错后输出残缺页甚至空页，解析报的是结构错误，
// 于是换下一种；所以这里绝不能把「解析失败」当成「该类没有事项」。行数不足、
// 分页未完是正常页面的信号，不触发换写法。某种写法一旦成功就记住，之后该
// 类别直接用它，不再多发请求。
func (s *Service) fetchAssignedCandidates(ctx context.Context, kind domain.ItemType, page, pageSize int, orderBy string, parse assignedPageParser) (assignedPageResult, error) {
	var firstErr error
	for _, candidate := range s.client.assignedPageCandidates(string(kind), orderBy, page, pageSize) {
		body, err := s.client.fetchAssignedPage(ctx, candidate.path)
		if err != nil {
			if ctx.Err() != nil {
				return assignedPageResult{}, ctx.Err()
			}
			failure := fmt.Errorf("fetch assigned %s page %d: %w", kind, page, serviceError(err))
			// 会话失效与响应超限和路径写法无关，换一种也救不回来。
			if errors.Is(err, ErrSessionExpired) || errors.Is(err, ErrResponseTooLarge) {
				return assignedPageResult{}, failure
			}
			if firstErr == nil {
				firstErr = failure
			}
			continue
		}
		s.client.cacheRecTotal(string(kind), body)
		pageURL := s.client.BaseURL + candidate.path
		items, parseErr := parse(body, pageURL)
		if parseErr != nil && errors.Is(parseErr, ErrUnexpectedStructure) {
			failure := parseContext(serviceError(parseErr), "parse assigned %s page %d", kind, page)
			if firstErr == nil {
				firstErr = noteDumpedPage(failure, fmt.Sprintf("assigned-%s-p%d-%s", kind, page, orderBy), body)
			}
			continue
		}
		s.client.preferAssignedPathStyle(string(kind), candidate.style)
		return assignedPageResult{body: body, pageURL: pageURL, items: items, parseErr: parseErr}, nil
	}
	return assignedPageResult{}, firstErr
}

// FetchAssignedItemsUpdatedSince 增量抓取 lastEditedDate 晚于 since 的指派
// 事项（含已完成状态，调用方据此从本地索引移除终结事项）。按
// lastEditedDate 倒序翻页，出现整页均不晚于 since、或不足一页、或超出
// 页预算时停止；超预算返回 ErrIncrementalBudgetExceeded。任一类别（含
// 需求）抓取失败都返回错误：调用方必须保留上一基线，不能把失败当成
// 「该类已没有事项」。
func (s *Service) FetchAssignedItemsUpdatedSince(ctx context.Context, since time.Time) ([]domain.Item, error) {
	return collectAssigned(ctx, &since, s.fetchAssignedKind)
}

func (s *Service) fetchPagesSince(ctx context.Context, kind domain.ItemType, since time.Time) ([]domain.Item, error) {
	parse := func(body []byte, pageURL string) ([]domain.Item, error) {
		return parseUpdatedPage(body, pageURL, string(kind))
	}
	var all []domain.Item
	for pageID := 1; pageID <= incrementalPageBudget; pageID++ {
		result, err := s.fetchAssignedCandidates(ctx, kind, pageID, serviceRecPerPage, "lastEditedDate_desc", parse)
		if err != nil {
			return nil, err
		}
		items, err := result.items, result.parseErr
		if err != nil && !errors.Is(err, ErrPaginationRequired) {
			return nil, parseContext(serviceError(err), "parse updated %s page %d", kind, pageID)
		}
		all = append(all, items...)
		if len(items) < serviceRecPerPage {
			return all, nil
		}
		if oldest := oldestLastEdited(items); !oldest.After(since) {
			return all, nil
		}
	}
	return nil, serviceError(ErrIncrementalBudgetExceeded)
}

// parseUpdatedPage 解析一页含全部状态的事项行。
func parseUpdatedPage(body []byte, pageURL string, objectType string) ([]domain.Item, error) {
	switch objectType {
	case "bug":
		return ParseAssignedBugsWithFinished(body, pageURL)
	case "story":
		return ParseAssignedStoriesWithFinished(body, pageURL)
	}
	return ParseAssignedTasksWithFinished(body, pageURL)
}

// oldestLastEdited 返回一页中最早的 lastEditedDate；无法解析的条目视为
// 仍然新鲜（保守地继续翻页）。
func oldestLastEdited(items []domain.Item) time.Time {
	oldest := time.Now().Add(time.Hour)
	found := false
	for _, item := range items {
		if parsed, ok := parseLastEdited(item.UpdatedAt); ok {
			if !found || parsed.Before(oldest) {
				oldest, found = parsed, true
			}
		}
	}
	if !found {
		return time.Now().Add(time.Hour)
	}
	return oldest
}

func parseLastEdited(value string) (time.Time, bool) {
	value = strings.TrimSpace(value)
	if parsed, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return parsed, true
	}
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02"} {
		if parsed, err := time.ParseInLocation(layout, value, time.Local); err == nil {
			return parsed, true
		}
	}
	return time.Time{}, false
}

// FetchAssignedItems returns a complete, deduplicated snapshot sorted by item key.
// Any failure discards all items accumulated during the refresh. 需求抓取失败
// 同样返回错误：调用方保留上一份完整快照，不把失败当成需求已清零。
func (s *Service) FetchAssignedItems(ctx context.Context) ([]domain.Item, error) {
	return collectAssigned(ctx, nil, s.fetchAssignedKind)
}

var assignedKinds = [...]domain.ItemType{domain.ItemTask, domain.ItemBug, domain.ItemStory}

func (s *Service) fetchAssignedKind(ctx context.Context, kind domain.ItemType, since *time.Time) ([]domain.Item, error) {
	if since != nil {
		return s.fetchPagesSince(ctx, kind, *since)
	}
	var parse assignedPageParser
	switch kind {
	case domain.ItemTask:
		parse = ParseAssignedTasks
	case domain.ItemBug:
		parse = ParseAssignedBugs
	case domain.ItemStory:
		parse = ParseAssignedStories
	default:
		return nil, fmt.Errorf("invalid item type %q", kind)
	}
	return s.fetchPages(ctx, kind, parse)
}

func collectAssigned(ctx context.Context, since *time.Time, fetch func(context.Context, domain.ItemType, *time.Time) ([]domain.Item, error)) ([]domain.Item, error) {
	itemsByKey := make(map[string]domain.Item)
	total := 0
	for _, kind := range assignedKinds {
		rows, err := fetch(ctx, kind, since)
		if err != nil {
			return nil, err
		}
		total += len(rows)
		if total > maxServiceItems {
			return nil, ErrSnapshotTooLarge
		}
		for _, item := range rows {
			key := item.Key()
			if previous, exists := itemsByKey[key]; since == nil && exists && previous != item {
				return nil, fmt.Errorf("%w: %s", ErrConflictingDuplicate, key)
			}
			itemsByKey[key] = item
		}
	}
	items := make([]domain.Item, 0, len(itemsByKey))
	for _, item := range itemsByKey {
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Key() < items[j].Key() })
	return items, nil
}

type assignedPageParser func([]byte, string) ([]domain.Item, error)

func (s *Service) fetchPages(ctx context.Context, kind domain.ItemType, parse assignedPageParser) ([]domain.Item, error) {
	return s.fetchPagesSized(ctx, kind, parse, serviceRecPerPage, true)
}

// fetchPagesSized 按 perPage 翻页。服务端不一定按请求的 recPerPage 渲染整页：
// 禅道需求列表在 recTotal≥100 时也只渲染 20 行（任务、Bug 正常给 100）。这时
// 沿用请求的 100 当步长会按 100 行一格翻页，把第 21-100 行整段跳过；改成用
// 实测行数当页大小从头重翻，步长才和服务端的实际分页一致。
//
// allowAdapt 只允许换一次页大小：换过之后仍然短页，说明是真的截断，照常报错，
// 避免 100→20→15→12 这样一路试探。
func (s *Service) fetchPagesSized(
	ctx context.Context,
	kind domain.ItemType,
	parse assignedPageParser,
	perPage int,
	allowAdapt bool,
) ([]domain.Item, error) {
	var all []domain.Item
	for pageID := 1; pageID <= maxServicePages; pageID++ {
		result, err := s.fetchAssignedCandidates(ctx, kind, pageID, perPage, "id_desc", parse)
		if err != nil {
			return nil, err
		}
		items, err := result.items, result.parseErr
		if retry, ok := adaptivePageSize(err, perPage, allowAdapt); ok {
			return s.fetchPagesSized(ctx, kind, parse, retry, false)
		}
		if err != nil && !errors.Is(err, ErrPaginationRequired) {
			return nil, parseContext(serviceError(err), "parse assigned %s page %d", kind, pageID)
		}
		all = append(all, items...)
		if len(all) > maxServiceItems {
			return nil, ErrSnapshotTooLarge
		}
		if err == nil {
			return all, nil
		}
		if pageID == maxServicePages {
			return nil, fmt.Errorf("%w: assigned %s", ErrPageLimitExceeded, kind)
		}
	}
	return nil, fmt.Errorf("%w: assigned %s", ErrPageLimitExceeded, kind)
}

// adaptivePageSize 判断「整页没渲染满」是不是服务端换了页大小：只有请求的
// 就是整页（Expected == perPage）且实际行数够多时，才认为这是服务端自己的
// 页大小，值得按它重翻；被截断的残页（行数太少或本来就该短）继续报错。
func adaptivePageSize(err error, perPage int, allow bool) (int, bool) {
	if !allow {
		return 0, false
	}
	var incomplete *IncompletePageError
	if !errors.As(err, &incomplete) {
		return 0, false
	}
	if incomplete.Expected != perPage || incomplete.Got < minAdaptiveRecPerPage || incomplete.Got >= perPage {
		return 0, false
	}
	return incomplete.Got, true
}

func serviceError(err error) error {
	if errors.Is(err, ErrSessionExpired) {
		return application.ErrSessionExpired
	}
	if errors.Is(err, ErrIncrementalBudgetExceeded) {
		return application.ErrIncrementalBudgetExceeded
	}
	if errors.Is(err, ErrSnapshotTooLarge) {
		return application.ErrSnapshotTooLarge
	}
	return err
}

var (
	_ application.ZentaoGateway = (*Service)(nil)
	_ application.DetailGateway = (*Service)(nil)
)
