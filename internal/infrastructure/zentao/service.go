// Package zentao implements the authenticated Zentao gateway: assigned-item
// sync (read) and item lifecycle actions (write).
package zentao

import (
	"context"
	"errors"
	"fmt"
	"net/http"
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

// myWorkRecPerPage 是「我的」列表每页请求的行数：服务端默认 20 行，按 100 行
// 一页请求通常一次就取完，总数更多的账号按页读到 recTotal 为止。
const myWorkRecPerPage = serviceRecPerPage

// FetchMyWorkItems 读取「我的」窗口某一类的完整列表，按页取到 recTotal 为止。
// 概览窗口的表格与「我的工作」轮询共用同一口径：只看首页时，第 21 条起既看
// 不到，新增一条还会把首页末尾那条挤到下一页，被轮询当成「已离开」。
func (s *Service) FetchMyWorkItems(ctx context.Context, kind domain.ItemType) ([]domain.Item, error) {
	switch kind {
	case domain.ItemTask, domain.ItemBug, domain.ItemStory:
	default:
		return nil, fmt.Errorf("invalid my-work item type %q", kind)
	}
	parse := func(body []byte, pageURL string) ([]domain.Item, error) {
		return parseMyWorkPage(body, pageURL, kind)
	}
	if s.client.myWorkBareOnly(kind) {
		return s.fetchMyWorkFirstPage(ctx, kind, parse)
	}
	source := func(ctx context.Context, pageID, perPage int) (assignedPageResult, error) {
		return s.fetchPageCandidates(ctx, myWorkStyleKey(kind), pageID, "my-work "+string(kind),
			fmt.Sprintf("my-work-%s-p%d", kind, pageID), s.client.myWorkPageCandidates(kind, pageID, perPage), parse)
	}
	items, err := s.collectPages(ctx, source, "my-work "+string(kind), myWorkRecPerPage, true)
	if err == nil || !pageShapeFailure(err) {
		return items, err
	}
	// 带分页参数的路径在这个服务端上换不来列表：退回不带参数的首页（服务端
	// 默认的 20 行），并记下来，之后的轮询直接走首页。
	first, firstErr := s.fetchMyWorkFirstPage(ctx, kind, parse)
	if firstErr != nil {
		return nil, err
	}
	s.client.preferMyWorkBarePage(kind)
	return first, nil
}

// FetchReviewItems 读取「待我评审」的需求：my::story 的 reviewBy 浏览方式
// （我是评审人、还没评审的需求），按页取到 recTotal 为止。
func (s *Service) FetchReviewItems(ctx context.Context) ([]domain.Item, error) {
	parse := func(body []byte, pageURL string) ([]domain.Item, error) {
		return parseMyWorkPage(body, pageURL, domain.ItemStory)
	}
	return s.collectPages(ctx, func(ctx context.Context, pageID, perPage int) (assignedPageResult, error) {
		return s.fetchPageCandidates(ctx, reviewStyleKey, pageID, "review story",
			fmt.Sprintf("review-story-p%d", pageID), s.client.reviewPageCandidates(pageID, perPage), parse)
	}, "review story", myWorkRecPerPage, true)
}

// FetchCreatedBugs 读取「我创建的 Bug」：禅道地盘「贡献 → Bug」那份列表
// （my::contribute 的 Bug 模式，browseType=openedBy），含已解决、已关闭的，
// 按页取到 recTotal 为止。这份列表不在指派基线里，调用方要拿它的结果另记
// 一份基线，详情里的操作才复核得了状态。
func (s *Service) FetchCreatedBugs(ctx context.Context) ([]domain.Item, error) {
	parse := func(body []byte, pageURL string) ([]domain.Item, error) {
		return ParseMyWorkBugs(body, pageURL)
	}
	if s.client.createdBugsBareOnly() {
		return s.fetchCreatedBugFirstPage(ctx, parse)
	}
	items, err := s.collectPages(ctx, func(ctx context.Context, pageID, perPage int) (assignedPageResult, error) {
		return s.fetchPageCandidates(ctx, createdBugStyleKey, pageID, createdBugLabel,
			fmt.Sprintf("created-bug-p%d", pageID), s.client.createdBugPageCandidates(pageID, perPage), parse)
	}, createdBugLabel, myWorkRecPerPage, true)
	if err == nil || !pageShapeFailure(err) {
		return items, err
	}
	// 与「我的」列表一样：带分页参数的路径换不来列表时退回不带参数的首页，
	// 并记下来，之后直接走首页。
	first, firstErr := s.fetchCreatedBugFirstPage(ctx, parse)
	if firstErr != nil {
		return nil, err
	}
	s.client.preferCreatedBugBarePage()
	return first, nil
}

func (s *Service) fetchCreatedBugFirstPage(ctx context.Context, parse assignedPageParser) ([]domain.Item, error) {
	body, err := s.client.FetchCreatedBugPage(ctx)
	if err != nil {
		return nil, serviceError(err)
	}
	return parseFirstPage(body, s.client.BaseURL+"my-contribute-bug.html", createdBugLabel, "created-bug", parse)
}

// parseMyWorkPage 按类别解析「我的」列表页。
func parseMyWorkPage(body []byte, pageURL string, kind domain.ItemType) ([]domain.Item, error) {
	switch kind {
	case domain.ItemTask:
		return ParseMyWorkTasks(body, pageURL)
	case domain.ItemBug:
		return ParseMyWorkBugs(body, pageURL)
	case domain.ItemStory:
		return ParseMyWorkStories(body, pageURL)
	}
	return nil, fmt.Errorf("invalid my-work item type %q", kind)
}

// fetchMyWorkFirstPage 读取不带参数的首页：记录多到要翻页不是失败，已解析
// 出的首页条目照常返回。
func (s *Service) fetchMyWorkFirstPage(ctx context.Context, kind domain.ItemType, parse assignedPageParser) ([]domain.Item, error) {
	body, err := s.client.FetchMyWorkPage(ctx, kind)
	if err != nil {
		return nil, serviceError(err)
	}
	return parseFirstPage(body, s.client.BaseURL+"my-work-"+string(kind)+".html", "my-work "+string(kind), "my-work-"+string(kind), parse)
}

// parseFirstPage 解析不带参数的首页：记录多到要翻页不是失败，已解析出的
// 首页条目照常返回。label 进错误信息，dumpName 是落盘的页面名。
func parseFirstPage(body []byte, pageURL, label, dumpName string, parse assignedPageParser) ([]domain.Item, error) {
	items, err := parse(body, pageURL)
	if err != nil {
		if errors.Is(err, ErrPaginationRequired) {
			return items, nil
		}
		// 与指派列表一致地带上 ErrParse：界面据此提示「解析失败」，而不是把
		// 页面结构问题兜底成「网络连接异常」。
		return nil, noteDumpedPage(parseContext(serviceError(err), "parse %s", label), dumpName, body)
	}
	return items, nil
}

// pageShapeFailure 判断列表页失败是不是「这条路径换不来一张列表」。只有这类
// 失败换写法或退回首页才有意义；会话失效、取消、超限换路径也救不回来。
func pageShapeFailure(err error) bool {
	switch {
	case errors.Is(err, application.ErrSessionExpired), errors.Is(err, ErrSessionExpired),
		errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded),
		errors.Is(err, ErrResponseTooLarge), errors.Is(err, application.ErrSnapshotTooLarge),
		errors.Is(err, ErrSnapshotTooLarge), errors.Is(err, ErrPageLimitExceeded),
		errors.Is(err, ErrIncrementalBudgetExceeded), errors.Is(err, application.ErrIncrementalBudgetExceeded):
		return false
	}
	return true
}

// FetchMyDashboard loads the dashboard. 旧版把欢迎总览与项目列表直接写在
// 地盘页里；22 起页面只带一份区块配置，这两块要按配置里的地址各取一次。
func (s *Service) FetchMyDashboard(ctx context.Context) (domain.MyDashboard, error) {
	body, err := s.client.FetchMyDashboard(ctx)
	if err != nil {
		return domain.MyDashboard{}, serviceError(err)
	}
	dashboard, inlineErr := ParseMyDashboard(body)
	if inlineErr == nil {
		return dashboard, nil
	}
	if errors.Is(inlineErr, ErrSessionExpired) {
		return domain.MyDashboard{}, serviceError(inlineErr)
	}
	blocks, ok := parseDashboardBlocks(body)
	if !ok {
		// 不是区块式地盘页：保留「结构不符」的结论，界面提示解析失败。
		return domain.MyDashboard{}, serviceError(inlineErr)
	}
	dashboard, err = s.fetchDashboardBlocks(ctx, blocks)
	if err != nil {
		return domain.MyDashboard{}, serviceError(err)
	}
	return s.countMyWork(ctx, dashboard)
}

// fetchDashboardBlocks 按区块配置取欢迎总览与项目列表。其余区块（使用帮助、
// 统计图表、动态……）这里用不上，不请求；区块在禅道里被隐藏或删掉时对应的
// 内容为空，不算错误，但区块在却解析不了要照常报错。
func (s *Service) fetchDashboardBlocks(ctx context.Context, blocks []dashboardBlock) (domain.MyDashboard, error) {
	var dashboard domain.MyDashboard
	for _, block := range blocks {
		isWelcome, isProjectList := block.Code == "welcome", block.Module == "project" && block.Code == "project"
		if block.Hidden != 0 || !isWelcome && !isProjectList {
			continue
		}
		path, ok := s.client.dashboardBlockPath(block.Fetch)
		if !ok {
			continue
		}
		part, err := s.client.request(ctx, http.MethodGet, path, nil, "")
		if err != nil {
			return domain.MyDashboard{}, fmt.Errorf("fetch dashboard block %s: %w", block.Code, err)
		}
		if isLoginPage(part) {
			return domain.MyDashboard{}, ErrSessionExpired
		}
		if isWelcome {
			summary, err := parseWelcomeBlock(part)
			if err != nil {
				return domain.MyDashboard{}, err
			}
			dashboard.Greeting, dashboard.Date = summary.Greeting, summary.Date
			dashboard.TaskCount, dashboard.BugCount, dashboard.StoryCount = summary.TaskCount, summary.BugCount, summary.StoryCount
			continue
		}
		projects, err := parseProjectListBlock(part)
		if err != nil {
			return domain.MyDashboard{}, err
		}
		dashboard.Projects = projects
	}
	return dashboard, nil
}

// countMyWork 用三类「我的」列表的实际条数覆盖概览里的数量。22 的欢迎总览
// 里数字取自度量库，实例没跑定时任务时全是 0，和列表对不上。列表读不到时
// 保留区块里的数字，列表页签自己会再报错；只有会话失效要照常报出来。
func (s *Service) countMyWork(ctx context.Context, dashboard domain.MyDashboard) (domain.MyDashboard, error) {
	counts := []struct {
		kind  domain.ItemType
		count *int
	}{
		{domain.ItemTask, &dashboard.TaskCount},
		{domain.ItemBug, &dashboard.BugCount},
		{domain.ItemStory, &dashboard.StoryCount},
	}
	for _, entry := range counts {
		items, err := s.FetchMyWorkItems(ctx, entry.kind)
		if err != nil {
			if errors.Is(err, ErrSessionExpired) || errors.Is(err, application.ErrSessionExpired) {
				return domain.MyDashboard{}, err
			}
			continue
		}
		*entry.count = len(items)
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

// fetchAssignedCandidates 依次请求指派列表页的候选路径，返回第一张结构正确的
// 页面及解析结论。
//
// 企业版的两种伪静态写法只有一种与服务端的形参表对得上。对不上的那种会把
// "0" 送进排序字段，服务端出错后输出残缺页甚至空页，解析报的是结构错误，
// 于是换下一种；所以这里绝不能把「解析失败」当成「该类没有事项」。行数不足、
// 分页未完是正常页面的信号，不触发换写法。某种写法一旦成功就记住，之后该
// 类别直接用它，不再多发请求。
func (s *Service) fetchAssignedCandidates(ctx context.Context, kind domain.ItemType, page, pageSize int, orderBy string, parse assignedPageParser) (assignedPageResult, error) {
	return s.fetchPageCandidates(ctx, string(kind), page, "assigned "+string(kind),
		fmt.Sprintf("assigned-%s-p%d-%s", kind, page, orderBy),
		s.client.assignedPageCandidates(string(kind), orderBy, page, pageSize), parse)
}

// fetchPageCandidates 依次请求列表页的候选路径，返回第一张结构正确的页面及
// 解析结论。key 是记住写法与总数用的键，label 进错误信息，dumpName 是解析
// 失败时落盘的页面名。换写法的规则见 fetchAssignedCandidates。
func (s *Service) fetchPageCandidates(ctx context.Context, key string, page int, label, dumpName string, candidates []assignedPathCandidate, parse assignedPageParser) (assignedPageResult, error) {
	var firstErr error
	for _, candidate := range candidates {
		body, err := s.client.fetchAssignedPage(ctx, candidate.path)
		if err != nil {
			if ctx.Err() != nil {
				return assignedPageResult{}, ctx.Err()
			}
			failure := fmt.Errorf("fetch %s page %d: %w", label, page, serviceError(err))
			// 会话失效与响应超限和路径写法无关，换一种也救不回来。
			if errors.Is(err, ErrSessionExpired) || errors.Is(err, ErrResponseTooLarge) {
				return assignedPageResult{}, failure
			}
			if firstErr == nil {
				firstErr = failure
			}
			continue
		}
		s.client.cacheRecTotal(key, body)
		pageURL := s.client.BaseURL + candidate.path
		items, parseErr := parse(body, pageURL)
		if parseErr != nil && errors.Is(parseErr, ErrUnexpectedStructure) {
			failure := parseContext(serviceError(parseErr), "parse %s page %d", label, page)
			if firstErr == nil {
				firstErr = noteDumpedPage(failure, dumpName, body)
			}
			continue
		}
		s.client.preferAssignedPathStyle(key, candidate.style)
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

// pageSource 按页大小请求一张列表页，给出页面与解析结论。
type pageSource func(ctx context.Context, pageID, perPage int) (assignedPageResult, error)

func (s *Service) fetchPages(ctx context.Context, kind domain.ItemType, parse assignedPageParser) ([]domain.Item, error) {
	return s.fetchPagesSized(ctx, kind, parse, serviceRecPerPage, true)
}

// fetchPagesSized 按 perPage 翻页读取某一类的指派列表。
func (s *Service) fetchPagesSized(
	ctx context.Context,
	kind domain.ItemType,
	parse assignedPageParser,
	perPage int,
	allowAdapt bool,
) ([]domain.Item, error) {
	return s.collectPages(ctx, func(ctx context.Context, pageID, size int) (assignedPageResult, error) {
		return s.fetchAssignedCandidates(ctx, kind, pageID, size, "id_desc", parse)
	}, fmt.Sprintf("assigned %s", kind), perPage, allowAdapt)
}

// collectPages 按页收集列表直到 recTotal 取完。服务端不一定按请求的 recPerPage
// 渲染整页：禅道需求列表在 recTotal≥100 时也只渲染 20 行（任务、Bug 正常给
// 100）。这时沿用请求的 100 当步长会按 100 行一格翻页，把第 21-100 行整段
// 跳过；改成用实测行数当页大小从头重翻，步长才和服务端的实际分页一致。
// sourceName 进错误信息。
//
// allowAdapt 只允许换一次页大小：换过之后仍然短页，说明是真的截断，照常报错，
// 避免 100→20→15→12 这样一路试探。
func (s *Service) collectPages(ctx context.Context, source pageSource, sourceName string, perPage int, allowAdapt bool) ([]domain.Item, error) {
	var all []domain.Item
	for pageID := 1; pageID <= maxServicePages; pageID++ {
		result, err := source(ctx, pageID, perPage)
		if err != nil {
			return nil, err
		}
		items, err := result.items, result.parseErr
		if retry, ok := adaptivePageSize(err, perPage, allowAdapt); ok {
			return s.collectPages(ctx, source, sourceName, retry, false)
		}
		if err != nil && !errors.Is(err, ErrPaginationRequired) {
			return nil, parseContext(serviceError(err), "parse %s page %d", sourceName, pageID)
		}
		all = append(all, items...)
		if len(all) > maxServiceItems {
			return nil, ErrSnapshotTooLarge
		}
		if err == nil {
			return all, nil
		}
		if pageID == maxServicePages {
			return nil, fmt.Errorf("%w: %s", ErrPageLimitExceeded, sourceName)
		}
	}
	return nil, fmt.Errorf("%w: %s", ErrPageLimitExceeded, sourceName)
}

// adaptivePageSize 判断「整页没渲染满」是不是服务端换了页大小：只有请求的
// 就是整页（Expected == perPage）且实际行数够多时，才认为这是服务端自己的
// 页大小，值得按它重翻；被截断的残页（行数太少或本来就该短）继续报错。
//
// 另一种明确的情况是页面自己写的每页行数比请求的小，而实际行数正好等于它：
// 服务端按自己的页大小渲染了一整页。「我的」列表默认 20 行，总数在 21–99
// 之间时请求 100 行就属于这种，这时 Expected 是剩余行数而不是请求的页大小。
func adaptivePageSize(err error, perPage int, allow bool) (int, bool) {
	if !allow {
		return 0, false
	}
	var incomplete *IncompletePageError
	if !errors.As(err, &incomplete) {
		return 0, false
	}
	if server := incomplete.ServerPerPage; server >= minAdaptiveRecPerPage && server < perPage && incomplete.Got == server {
		return server, true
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
	_ application.ZentaoGateway      = (*Service)(nil)
	_ application.DetailGateway      = (*Service)(nil)
	_ application.CreatedBugsGateway = (*Service)(nil)
)
