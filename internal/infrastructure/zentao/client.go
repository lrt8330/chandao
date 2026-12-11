// Package zentao implements the authenticated, read-only Zentao HTTP client.
package zentao

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"chandao/zentaotray/internal/domain"
)

const (
	EditionAuto            = "auto"
	EditionStandard        = "standard"
	EditionEnterprise      = "enterprise"
	defaultReferer         = "/biz/"
	DefaultMaxResponseSize = 8 << 20
	defaultRecPerPage      = 100
	defaultRequestTimeout  = 30 * time.Second
)

var (
	ErrLoginFailed            = errors.New("zentao login failed")
	ErrInvalidLoginResponse   = errors.New("invalid zentao login response")
	ErrSessionExpired         = errors.New("zentao session expired or login page returned")
	ErrInvalidLoginChallenge  = errors.New("invalid zentao login challenge")
	ErrResponseTooLarge       = errors.New("zentao response exceeds size limit")
	ErrInvalidBaseURL         = errors.New("invalid zentao base URL")
	ErrMissingCredentials     = errors.New("zentao account and password are required")
	ErrInvalidPagination      = errors.New("zentao pageID and recPerPage must be positive")
	ErrInvalidEdition         = errors.New("invalid zentao edition")
	ErrEditionDetectionFailed = errors.New("zentao edition detection failed")
	// ErrParse 标记「页面结构与预期不符」这类解析失败，界面据此提示数据
	// 解析异常而不是网络异常。
	ErrParse = errors.New("zentao page parse failed")
	// ErrReadOnly 这个禅道在应用里被设成了只读：会改动数据的请求在发出前
	// 就被拦下，禅道那什么都没发生（与「结果未知」不同，可以放心重试）。
	ErrReadOnly = errors.New("zentao instance is read only")

	loginPathPattern = regexp.MustCompile(`(?i)user-login(?:-[a-z0-9+/]+={0,2})?\.html`)
	recTotalPattern  = regexp.MustCompile(`(?i)data-rec-total=['"](\d+)`)
)

// Client logs in and fetches raw assigned-item pages using a persistent cookie jar.
type Client struct {
	BaseURL          string
	Account          string
	Password         string
	HTTPClient       *http.Client
	Jar              http.CookieJar
	MaxResponseBytes int64
	RequestTimeout   time.Duration
	Edition          string

	// readOnly 是按实例打开的只读开关，见 SetReadOnly。
	readOnly atomic.Bool

	totalsMu sync.Mutex
	totals   map[domain.ItemType]int

	styleMu sync.Mutex
	styles  map[domain.ItemType]assignedPathStyle
	// myWorkBare 记住哪几类「我的」列表只认不带参数的首页：分页路径解析
	// 不出列表时退回首页，并记下来，之后的轮询不再多发请求。
	myWorkBare map[domain.ItemType]bool
	// createdBugsBare 同上，记的是「我创建的 Bug」列表：只有一类，用布尔值。
	createdBugsBare bool
}

// assignedPathStyle 是企业版指派列表页伪静态路径的一种写法。
//
// 禅道按「位置」读取伪静态路径里的参数，顺序与 my::{task|bug|story} 的形参表
// 一致，路径里不认 key=value。历史写法 my-bug-type=assignedTo-id_desc-… 会把
// 整个 "type=assignedTo" 当成 browseType：Bug/任务接口遇到无效的浏览类型直接
// 返回空列表，需求接口则不加指派人过滤（等于列出全部需求）。各版本形参表
// 略有出入（有的没有 $param），所以准备两种写法，运行时选用服务端认的那一种。
type assignedPathStyle int

const (
	// assignedPathWithParam 形如 my-bug-assignedTo-0-id_desc-0-100-1.html，
	// 对应 bug($browseType, $param, $orderBy, $recTotal, $recPerPage, $pageID)。
	assignedPathWithParam assignedPathStyle = iota
	// assignedPathWithoutParam 形如 my-bug-assignedTo-id_desc-0-100-1.html，
	// 对应没有 $param 形参的旧版签名。
	assignedPathWithoutParam
	assignedPathStyleCount
)

// assignedPathCandidate 是一条待尝试的列表页路径及其写法。
type assignedPathCandidate struct {
	path  string
	style assignedPathStyle
}

// New creates a Zentao client with an isolated cookie jar.
func New(baseURL, account, password string) (*Client, error) {
	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, ErrInvalidBaseURL
	}
	account = strings.TrimSpace(account)
	password = strings.TrimSpace(password)
	if account == "" || password == "" {
		return nil, ErrMissingCredentials
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, fmt.Errorf("create zentao cookie jar: %w", err)
	}
	return &Client{
		BaseURL:          strings.TrimRight(parsed.String(), "/") + "/",
		Account:          account,
		Password:         password,
		HTTPClient:       &http.Client{Jar: jar},
		Jar:              jar,
		MaxResponseBytes: DefaultMaxResponseSize,
		RequestTimeout:   defaultRequestTimeout,
		Edition:          EditionAuto,
		totals:           make(map[domain.ItemType]int),
		styles:           make(map[domain.ItemType]assignedPathStyle),
		myWorkBare:       make(map[domain.ItemType]bool),
	}, nil
}

func (c *Client) webRoot() string {
	parsed, err := url.Parse(c.BaseURL)
	if err != nil || strings.TrimSpace(parsed.Path) == "" || parsed.Path == "/" {
		return defaultReferer
	}
	path := "/" + strings.Trim(parsed.Path, "/") + "/"
	return path
}

// Login obtains a fresh challenge and submits Zentao's login form. Newer
// versions return JSON from user-login.html; older versions require the legacy
// AJAX endpoint, which is tried only when the primary response is not JSON.
func (c *Client) Login(ctx context.Context) error {
	if err := validateEdition(c.Edition); err != nil {
		return err
	}
	challenge, err := c.randomChallenge(ctx)
	if err != nil {
		return err
	}
	form := url.Values{
		"account":          {c.Account},
		"password":         {passwordHash(c.Password, challenge)},
		"passwordStrength": {strconv.Itoa(passwordStrength(c.Password))},
		"referer":          {c.webRoot()},
		"verifyRand":       {challenge},
		"keepLogin":        {"0"},
		"captcha":          {""},
	}
	body, err := c.request(ctx, http.MethodPost, "user-login.html", form, "application/x-www-form-urlencoded")
	if err != nil {
		return fmt.Errorf("submit zentao login: %w", err)
	}
	result, err := decodeLoginResponse(body)
	if err != nil {
		body, err = c.request(ctx, http.MethodPost, "index.php?m=user&f=login", form, "application/x-www-form-urlencoded")
		if err != nil {
			return fmt.Errorf("submit legacy zentao login: %w", err)
		}
		result, err = decodeLoginResponse(body)
		if err != nil {
			return ErrInvalidLoginResponse
		}
	}
	if result.Result != "success" {
		return ErrLoginFailed
	}
	// The session cookie is already persisted. Zentao's locate target is only a
	// browser navigation hint, so no additional request is needed here.
	return nil
}

// DetectEdition identifies the assigned-task protocol. Enterprise is probed
// first because its legacy my-task route can return a homepage shell. A valid
// first page may still require pagination; that does not make the route invalid.
func (c *Client) DetectEdition(ctx context.Context) error {
	if err := validateEdition(c.Edition); err != nil {
		return err
	}
	if c.Edition != EditionAuto {
		return nil
	}
	// 企业版两种写法都试：参数错位的路径会让服务端拿 "0" 当排序字段而出错，
	// 页面残缺或为空，解析不过；能解析出任务列表的那种写法即被记住。
	var candidates []assignedPathCandidate
	for style := assignedPathStyle(0); style < assignedPathStyleCount; style++ {
		candidates = append(candidates, assignedPathCandidate{
			path:  c.assignedPagePathStyled(style, "task", "id_desc", 1, defaultRecPerPage),
			style: style,
		})
	}
	if c.usesPrettyStandardRoutes() {
		candidates = append(candidates, assignedPathCandidate{path: "my-task-assignedTo.html", style: -1})
	}
	candidates = append(candidates, assignedPathCandidate{path: c.assignedPagePathForEdition(EditionStandard, "task", "id_desc", 1, defaultRecPerPage), style: -1})
	var dumped []string
	for index, candidate := range candidates {
		body, err := c.request(ctx, http.MethodGet, candidate.path, nil, "")
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			continue
		}
		if isLoginPage(body) {
			continue
		}
		_, err = ParseAssignedTasks(body, c.BaseURL+candidate.path)
		if err == nil || errors.Is(err, ErrPaginationRequired) {
			if candidate.style >= 0 {
				c.Edition = EditionEnterprise
				c.preferAssignedPathStyle("task", candidate.style)
			} else {
				c.Edition = EditionStandard
			}
			return nil
		}
		if path := dumpUnparsedPage(fmt.Sprintf("edition-task-candidate%d-%s", index+1, candidate.path), body); path != "" {
			dumped = append(dumped, path)
		}
	}
	if len(dumped) > 0 {
		return fmt.Errorf("%w（各种写法拿到的任务页已转存：%s）", ErrEditionDetectionFailed, strings.Join(dumped, "，"))
	}
	return ErrEditionDetectionFailed
}

func validateEdition(edition string) error {
	switch edition {
	case EditionAuto, EditionStandard, EditionEnterprise:
		return nil
	default:
		return ErrInvalidEdition
	}
}

type loginResponse struct {
	Result  string `json:"result"`
	Locate  string `json:"locate"`
	Message string `json:"message"`
}

func decodeLoginResponse(body []byte) (loginResponse, error) {
	var result loginResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return loginResponse{}, err
	}
	return result, nil
}

// dashboardPaths 是「我的地盘」页的候选地址（相对 BaseURL），按尝试顺序。
// 企业版走伪静态；普通版/开源版没有 my.html 这条路由，裸写 my 会落到站点
// 首页，要用 index.php?m=my&f=index。版本尚未识别时与「我的」列表一样先
// 走查询串。
func (c *Client) dashboardPaths() []string {
	if c.Edition == EditionEnterprise {
		return []string{"my", "my.html", "index.php?m=my&f=index"}
	}
	return []string{"index.php?m=my&f=index", "my.html", "my"}
}

// FetchMyDashboard returns the authenticated /my dashboard page.
func (c *Client) FetchMyDashboard(ctx context.Context) ([]byte, error) {
	var lastBody []byte
	var lastErr error
	for _, path := range c.dashboardPaths() {
		body, err := c.request(ctx, http.MethodGet, path, nil, "")
		if err != nil {
			lastErr = err
			continue
		}
		if isLoginPage(body) {
			return nil, ErrSessionExpired
		}
		if looksLikeMyDashboard(body) {
			return body, nil
		}
		lastBody = body
	}
	if lastBody != nil {
		return lastBody, nil
	}
	return nil, fmt.Errorf("fetch my dashboard: %w", lastErr)
}

// looksLikeMyDashboard 判断页面是不是「我的地盘」。旧版把欢迎总览直接写在
// 页面里；22 起页面只带一份区块配置（zui-create-dashboard），内容由浏览器
// 按区块再请求。路由不存在时服务端返回的是站点首页，不能当成地盘页。
func looksLikeMyDashboard(body []byte) bool {
	text := string(body)
	return strings.Contains(text, "block-welcome") || strings.Contains(text, "zui-create-dashboard")
}

// dashboardBlockPath 把区块配置里的取数地址换算成相对 BaseURL 的路径。地址
// 是站点绝对路径（/biz/index.php?m=block&f=printBlock&id=…）；只有落在
// BaseURL 目录下的才请求，会话不能跟着发到别处。
func (c *Client) dashboardBlockPath(fetch string) (string, bool) {
	fetch = strings.TrimSpace(fetch)
	if fetch == "" {
		return "", false
	}
	base, err := url.Parse(c.BaseURL)
	if err != nil {
		return "", false
	}
	prefix := strings.TrimSuffix(base.Path, "/") + "/"
	if strings.HasPrefix(fetch, prefix) {
		return strings.TrimPrefix(fetch, prefix), true
	}
	if strings.HasPrefix(fetch, "/") || strings.Contains(fetch, "://") {
		return "", false
	}
	return fetch, true
}

// AssignedPageCandidates 按尝试顺序返回列表页路径（相对 BaseURL），供实机校验
// 工具逐个抓取；应用内取数走 Service 的自动选择，不直接用它。
func (c *Client) AssignedPageCandidates(objectType, orderBy string, pageID, recPerPage int) []string {
	candidates := c.assignedPageCandidates(objectType, orderBy, pageID, recPerPage)
	paths := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		paths = append(paths, candidate.path)
	}
	return paths
}

// FetchAssignedPagePath 抓取一条指定的列表页路径（不带写法选择）。
func (c *Client) FetchAssignedPagePath(ctx context.Context, path string) ([]byte, error) {
	return c.fetchAssignedPage(ctx, path)
}

// FetchMyWorkPage returns one of the /my-work-* list pages.
func (c *Client) FetchMyWorkPage(ctx context.Context, kind domain.ItemType) ([]byte, error) {
	switch kind {
	case domain.ItemTask, domain.ItemBug, domain.ItemStory:
	default:
		return nil, fmt.Errorf("invalid my-work item type %q", kind)
	}
	pretty := "my-work-" + string(kind) + ".html"
	paths := []string{pretty}
	if c.Edition != EditionEnterprise {
		// 普通版/开源版没有 my-work-<type>.html 伪静态路由，会落到首页；
		// 我的任务/Bug/需求分别是 my&f=work&mode=<type>。仍保留伪静态作为
		// 回退，兼容个别普通版实例开启了 URL 重写的情况。版本尚未识别时
		// 与指派列表一样先走查询串。
		paths = []string{fmt.Sprintf("index.php?m=my&f=work&mode=%s", kind), pretty}
	}
	return c.fetchListPage(ctx, "my-work "+string(kind), paths)
}

// fetchListPage 不带分页参数读取一张列表页：依次请求候选路径，返回第一张
// 真的带列表的页面；都不像时返回最后抓到的那张，交给解析器报结构错误。
// label 进错误信息。
func (c *Client) fetchListPage(ctx context.Context, label string, paths []string) ([]byte, error) {
	var lastBody []byte
	var lastErr error
	for _, path := range paths {
		body, err := c.request(ctx, http.MethodGet, path, nil, "")
		if err != nil {
			lastErr = err
			continue
		}
		if isLoginPage(body) {
			return nil, ErrSessionExpired
		}
		if looksLikeMyWorkPage(body) {
			return body, nil
		}
		lastBody = body
	}
	if lastBody != nil {
		return lastBody, nil
	}
	return nil, fmt.Errorf("fetch %s: %w", label, lastErr)
}

// looksLikeMyWorkPage 判断页面是否真的包含列表（ZUI dtable 或旧表格），
// 避免把「路由不存在时返回的首页」当成列表页。
func looksLikeMyWorkPage(body []byte) bool {
	text := string(body)
	return strings.Contains(text, "zui-create-dtable") || strings.Contains(text, "<table")
}

// FetchCreatedBugPage 不带分页参数读取「我创建的 Bug」的首页：禅道地盘
// 「贡献 → Bug」（my::contribute 的 Bug 模式，browseType 默认就是 openedBy）。
func (c *Client) FetchCreatedBugPage(ctx context.Context) ([]byte, error) {
	pretty := "my-contribute-bug.html"
	paths := []string{pretty}
	if c.Edition != EditionEnterprise {
		// 与「我的」列表同理：普通版/开源版按名字传参，伪静态留作回退。
		paths = []string{"index.php?m=my&f=contribute&mode=bug", pretty}
	}
	return c.fetchListPage(ctx, createdBugLabel, paths)
}

// createdBugLabel 是「我创建的 Bug」列表在错误信息与日志里的名字。
const createdBugLabel = "created bug"

// createdBugStyleKey 是「我创建的 Bug」列表记住伪静态写法与总数用的键。与
// 指派列表、我的 Bug（my::bug / my::work 的 assignedTo）都分开记。
const createdBugStyleKey = "contribute:bug"

// createdBugPageCandidates 返回「我创建的 Bug」列表页带分页参数的候选路径。
// 它是 my::contribute 的 Bug 模式，形参表与 my::work 相同：mode、browseType、
// param、orderBy、recTotal、recPerPage、pageID；browseType=openedBy 即我创建
// 的 Bug。企业版按位置写成 my-contribute-bug-openedBy-0-id_desc-{recTotal}-
// {recPerPage}-{pageID}.html（另一种写法没有 $param 位），普通版按名字走查询
// 串。服务端默认每页 20 行，带上分页参数是为了按页读到 recTotal 为止。
func (c *Client) createdBugPageCandidates(pageID, recPerPage int) []assignedPathCandidate {
	if c.Edition != EditionEnterprise {
		query := fmt.Sprintf("index.php?m=my&f=contribute&mode=bug&browseType=openedBy&param=0&orderBy=id_desc&recTotal=0&recPerPage=%d&pageID=%d", recPerPage, pageID)
		return []assignedPathCandidate{{path: query}}
	}
	preferred := c.preferredPathStyle(createdBugStyleKey)
	candidates := make([]assignedPathCandidate, 0, int(assignedPathStyleCount))
	for offset := 0; offset < int(assignedPathStyleCount); offset++ {
		style := assignedPathStyle((int(preferred) + offset) % int(assignedPathStyleCount))
		candidates = append(candidates, assignedPathCandidate{
			path:  c.listPagePathStyled(style, createdBugStyleKey, "contribute-bug", "openedBy", "id_desc", pageID, recPerPage),
			style: style,
		})
	}
	return candidates
}

// createdBugsBareOnly 判断「我创建的 Bug」列表是否只认不带参数的首页。
func (c *Client) createdBugsBareOnly() bool {
	c.styleMu.Lock()
	defer c.styleMu.Unlock()
	return c.createdBugsBare
}

// preferCreatedBugBarePage 记住「我创建的 Bug」列表走不带参数的首页。
func (c *Client) preferCreatedBugBarePage() {
	c.styleMu.Lock()
	c.createdBugsBare = true
	c.styleMu.Unlock()
}

// myWorkStyleKey 是「我的」列表记住伪静态写法与总数用的键。它和指派列表
// （my-{type}-…）分开记：两个方法的形参表不一定同时有 $param。
func myWorkStyleKey(kind domain.ItemType) string {
	return "work:" + string(kind)
}

// myWorkPageCandidates 返回「我的」窗口某一类列表页带分页参数的候选路径。
// 路由是 my::work($mode, $browseType, $param, $orderBy, $recTotal, $recPerPage,
// $pageID)：企业版按位置写成 my-work-{mode}-assignedTo-0-id_desc-{recTotal}-
// {recPerPage}-{pageID}.html（另一种写法没有 $param 位），普通版按名字走查询
// 串。服务端默认每页 20 行，带上分页参数是为了按页读到 recTotal 为止。
func (c *Client) myWorkPageCandidates(kind domain.ItemType, pageID, recPerPage int) []assignedPathCandidate {
	if c.Edition != EditionEnterprise {
		query := fmt.Sprintf("index.php?m=my&f=work&mode=%s&browseType=assignedTo&param=0&orderBy=id_desc&recTotal=0&recPerPage=%d&pageID=%d", kind, recPerPage, pageID)
		return []assignedPathCandidate{{path: query}}
	}
	key := myWorkStyleKey(kind)
	preferred := c.preferredPathStyle(key)
	candidates := make([]assignedPathCandidate, 0, int(assignedPathStyleCount))
	for offset := 0; offset < int(assignedPathStyleCount); offset++ {
		style := assignedPathStyle((int(preferred) + offset) % int(assignedPathStyleCount))
		candidates = append(candidates, assignedPathCandidate{path: c.myWorkPagePathStyled(style, kind, pageID, recPerPage), style: style})
	}
	return candidates
}

// myWorkPagePathStyled 按指定写法生成企业版「我的」列表的伪静态路径。recTotal
// 用缓存值即可，与指派列表同理。
func (c *Client) myWorkPagePathStyled(style assignedPathStyle, kind domain.ItemType, pageID, recPerPage int) string {
	recTotal := c.cachedRecTotal(myWorkStyleKey(kind))
	if style == assignedPathWithoutParam {
		return fmt.Sprintf("my-work-%s-assignedTo-id_desc-%d-%d-%d.html", kind, recTotal, recPerPage, pageID)
	}
	return fmt.Sprintf("my-work-%s-assignedTo-0-id_desc-%d-%d-%d.html", kind, recTotal, recPerPage, pageID)
}

// FetchMyWorkPagePath 抓取一条指定的「我的」列表页路径。
func (c *Client) FetchMyWorkPagePath(ctx context.Context, path string) ([]byte, error) {
	body, err := c.fetchAssignedPage(ctx, path)
	if err != nil {
		return nil, err
	}
	return body, nil
}

// myWorkBareOnly 判断某类「我的」列表是否只认不带参数的首页。
func (c *Client) myWorkBareOnly(kind domain.ItemType) bool {
	c.styleMu.Lock()
	defer c.styleMu.Unlock()
	return c.myWorkBare[kind]
}

// preferMyWorkBarePage 记住某类「我的」列表走不带参数的首页。
func (c *Client) preferMyWorkBarePage(kind domain.ItemType) {
	c.styleMu.Lock()
	if c.myWorkBare == nil {
		c.myWorkBare = make(map[domain.ItemType]bool)
	}
	c.myWorkBare[kind] = true
	c.styleMu.Unlock()
}

// Download 校验 rawURL 仍是当前实例同源禅道路径后，带会话 Cookie 下载
// 内容（附件）。超过 maxBytes 视为过大直接报错。
func (c *Client) Download(ctx context.Context, rawURL string, maxBytes int64) ([]byte, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Path == "" {
		return nil, fmt.Errorf("invalid attachment url")
	}
	if !sameOrigin(parsed, mustURL(c.BaseURL)) || !hasZenTaoPrefix(parsed.Path) {
		return nil, fmt.Errorf("attachment url is not same-origin: %s", sanitizedURL(rawURL))
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxResponseSize
	}
	timeout := c.RequestTimeout
	if timeout <= 0 {
		timeout = defaultRequestTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("create attachment request: %w", err)
	}
	req.Header.Set("Accept", "*/*")
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download attachment: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("download attachment: HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read attachment: %w", err)
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("attachment exceeds %d bytes", maxBytes)
	}
	return data, nil
}

func mustURL(raw string) *url.URL {
	parsed, _ := url.Parse(raw)
	return parsed
}

// sanitizedURL 去掉查询串（可能带附件会话参数）供错误信息使用。
func sanitizedURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		return "(unparsable)"
	}
	parsed.RawQuery = ""
	return parsed.String()
}

// FetchAssignedTasks returns the raw first page of the current user's assigned tasks.
func (c *Client) FetchAssignedTasks(ctx context.Context) ([]byte, error) {
	return c.FetchAssignedTasksPage(ctx, 1, defaultRecPerPage)
}

// FetchAssignedTasksPage returns one raw page of the current user's assigned tasks.
func (c *Client) FetchAssignedTasksPage(ctx context.Context, pageID, recPerPage int) ([]byte, error) {
	if pageID <= 0 || recPerPage <= 0 {
		return nil, ErrInvalidPagination
	}
	return c.fetchAssignedKindPage(ctx, "task", "id_desc", pageID, recPerPage)
}

// FetchAssignedBugs returns the raw first page of the current user's assigned bugs.
func (c *Client) FetchAssignedBugs(ctx context.Context) ([]byte, error) {
	return c.FetchAssignedBugsPage(ctx, 1, defaultRecPerPage)
}

// FetchAssignedBugsPage returns one raw page of the current user's assigned bugs.
func (c *Client) FetchAssignedBugsPage(ctx context.Context, pageID, recPerPage int) ([]byte, error) {
	if pageID <= 0 || recPerPage <= 0 {
		return nil, ErrInvalidPagination
	}
	return c.fetchAssignedKindPage(ctx, "bug", "id_desc", pageID, recPerPage)
}

// FetchAssignedStories returns the raw first page of the current user's assigned stories.
func (c *Client) FetchAssignedStories(ctx context.Context) ([]byte, error) {
	return c.FetchAssignedStoriesPage(ctx, 1, defaultRecPerPage)
}

// FetchAssignedStoriesPage returns one raw page of the current user's assigned stories.
func (c *Client) FetchAssignedStoriesPage(ctx context.Context, pageID, recPerPage int) ([]byte, error) {
	if pageID <= 0 || recPerPage <= 0 {
		return nil, ErrInvalidPagination
	}
	return c.fetchAssignedKindPage(ctx, "story", "id_desc", pageID, recPerPage)
}

// FetchAssignedPage 返回一页按指定排序的当前用户指派事项原始数据。
// objectType 仅允许任务/Bug/需求，orderBy 仅允许禅道支持的排序关键字，
// 避免拼接进查询串。
func (c *Client) FetchAssignedPage(ctx context.Context, objectType string, pageID, recPerPage int, orderBy string) ([]byte, error) {
	if pageID <= 0 || recPerPage <= 0 {
		return nil, ErrInvalidPagination
	}
	switch objectType {
	case "task", "bug", "story":
	default:
		return nil, ErrInvalidPagination
	}
	switch orderBy {
	case "id_desc", "lastEditedDate_desc", "openedDate_desc":
	default:
		return nil, ErrInvalidPagination
	}
	return c.fetchAssignedKindPage(ctx, objectType, orderBy, pageID, recPerPage)
}

func (c *Client) fetchAssignedKindPage(ctx context.Context, objectType, orderBy string, pageID, recPerPage int) ([]byte, error) {
	body, err := c.fetchAssignedPage(ctx, c.assignedPagePathOrdered(objectType, orderBy, pageID, recPerPage))
	if err == nil {
		c.cacheRecTotal(objectType, body)
	}
	return body, err
}

func (c *Client) cacheRecTotal(objectType string, body []byte) {
	match := recTotalPattern.FindSubmatch(body)
	if len(match) != 2 {
		return
	}
	total, err := strconv.Atoi(string(match[1]))
	if err != nil || total < 0 {
		return
	}
	kind := domain.ItemType(objectType)
	c.totalsMu.Lock()
	c.totals[kind] = total
	c.totalsMu.Unlock()
}

func (c *Client) cachedRecTotal(objectType string) int {
	c.totalsMu.Lock()
	defer c.totalsMu.Unlock()
	return c.totals[domain.ItemType(objectType)]
}

func (c *Client) assignedPagePathOrdered(objectType, orderBy string, pageID, recPerPage int) string {
	if c.Edition != EditionEnterprise {
		if c.usesPrettyStandardRoutes() {
			return c.standardAssignedPagePath(objectType, orderBy, pageID, recPerPage)
		}
		return c.assignedPagePathForEdition(c.Edition, objectType, orderBy, pageID, recPerPage)
	}
	return c.assignedPagePathStyled(c.preferredPathStyle(objectType), objectType, orderBy, pageID, recPerPage)
}

func (c *Client) usesPrettyStandardRoutes() bool {
	parsed, err := url.Parse(c.BaseURL)
	if err != nil {
		return false
	}
	return strings.EqualFold(strings.Trim(parsed.Path, "/"), "zentao")
}

func (c *Client) standardAssignedPagePath(objectType, orderBy string, pageID, recPerPage int) string {
	if pageID == 1 && orderBy == "id_desc" {
		return fmt.Sprintf("my-%s-assignedTo.html", objectType)
	}
	return fmt.Sprintf("my-%s-assignedTo-%s-0-%d-%d.html", objectType, orderBy, recPerPage, pageID)
}

func (c *Client) assignedPagePath(objectType string, pageID, recPerPage int) string {
	return c.assignedPagePathOrdered(objectType, "id_desc", pageID, recPerPage)
}

func (c *Client) assignedPagePathForEdition(edition, objectType, orderBy string, pageID, recPerPage int) string {
	if edition == EditionEnterprise {
		return c.assignedPagePathStyled(assignedPathWithParam, objectType, orderBy, pageID, recPerPage)
	}
	return fmt.Sprintf("index.php?m=my&f=%s&browseType=assignedTo&param=0&orderBy=%s&recTotal=0&recPerPage=%d&pageID=%d", objectType, url.QueryEscape(orderBy), recPerPage, pageID)
}

// assignedPagePathStyled 按指定写法生成企业版伪静态路径。企业版必须走伪静态
// 路径：换成 query 形态时服务端会丢掉 recPerPage、退回自己的 20 行/页。
// recTotal 用缓存值即可：未知时填 0 与填真实总数返回的行完全一致（服务端
// 总会重新计数）。
func (c *Client) assignedPagePathStyled(style assignedPathStyle, objectType, orderBy string, pageID, recPerPage int) string {
	return c.listPagePathStyled(style, objectType, objectType, "assignedTo", orderBy, pageID, recPerPage)
}

// listPagePathStyled 按指定写法生成 my::{objectType} 列表的伪静态路径，浏览
// 方式（browseType）由调用方给。key 是记总数用的键。
func (c *Client) listPagePathStyled(style assignedPathStyle, key, objectType, browseType, orderBy string, pageID, recPerPage int) string {
	recTotal := c.cachedRecTotal(key)
	if style == assignedPathWithoutParam {
		return fmt.Sprintf("my-%s-%s-%s-%d-%d-%d.html", objectType, browseType, orderBy, recTotal, recPerPage, pageID)
	}
	return fmt.Sprintf("my-%s-%s-0-%s-%d-%d-%d.html", objectType, browseType, orderBy, recTotal, recPerPage, pageID)
}

// reviewStyleKey 是「待我评审」列表记住伪静态写法与总数用的键。
const reviewStyleKey = "review:story"

// reviewPageCandidates 返回「待我评审」需求列表页带分页参数的候选路径。
// 它是 my::story 的 reviewBy 浏览方式（我是评审人、还没评审的需求），形参表
// 与指派列表相同：my-story-reviewBy-0-id_desc-{recTotal}-{recPerPage}-{pageID}.html。
func (c *Client) reviewPageCandidates(pageID, recPerPage int) []assignedPathCandidate {
	if c.Edition != EditionEnterprise {
		query := fmt.Sprintf("index.php?m=my&f=story&browseType=reviewBy&param=0&orderBy=id_desc&recTotal=0&recPerPage=%d&pageID=%d", recPerPage, pageID)
		return []assignedPathCandidate{{path: query}}
	}
	preferred := c.preferredPathStyle(reviewStyleKey)
	candidates := make([]assignedPathCandidate, 0, int(assignedPathStyleCount))
	for offset := 0; offset < int(assignedPathStyleCount); offset++ {
		style := assignedPathStyle((int(preferred) + offset) % int(assignedPathStyleCount))
		candidates = append(candidates, assignedPathCandidate{
			path:  c.listPagePathStyled(style, reviewStyleKey, "story", "reviewBy", "id_desc", pageID, recPerPage),
			style: style,
		})
	}
	return candidates
}

// myListStyleKey 是地盘某张列表（见 domain.MyListView）记住伪静态写法与总数用的键。
func myListStyleKey(view domain.MyListView) string {
	return "list:" + view.Key()
}

// myListViewCandidates 返回地盘某张列表带分页参数的候选路径。路由是
// my::work / my::contribute（形参 mode、browseType、param、orderBy、recTotal、
// recPerPage、pageID）：普通版按名字走查询串；企业版按位置写成
// my-{栏目}-{类型}-{浏览方式}-0-id_desc-{recTotal}-{recPerPage}-{pageID}.html
// （另一种写法没有 $param 位）。
func (c *Client) myListViewCandidates(view domain.MyListView, pageID, recPerPage int) []assignedPathCandidate {
	if view.Source == domain.MyListTodo {
		// 待办是 my::todo(browseType, userID, status, orderBy, recTotal, recPerPage,
		// pageID)：userID 给 0 表示当前账号。status 照地盘页签自己的链接给：未完成
		// 是 undone，其余是 all（「指派给我」那页签禅道在服务端按未关闭筛）。
		status := "all"
		if view.BrowseType == "undone" {
			status = "undone"
		}
		query := fmt.Sprintf("index.php?m=my&f=todo&browseType=%s&userID=0&status=%s&orderBy=id_desc&recTotal=0&recPerPage=%d&pageID=%d",
			view.BrowseType, status, recPerPage, pageID)
		if c.Edition != EditionEnterprise {
			return []assignedPathCandidate{{path: query}}
		}
		// 企业版的伪静态路由按位置写（照 createLink 的规则，未在企业版实例上实测）。
		pretty := fmt.Sprintf("my-todo-%s-0-%s-id_desc-0-%d-%d.html", view.BrowseType, status, recPerPage, pageID)
		return []assignedPathCandidate{{path: pretty}, {path: query}}
	}
	if c.Edition != EditionEnterprise {
		query := fmt.Sprintf("index.php?m=my&f=%s&mode=%s&browseType=%s&param=0&orderBy=id_desc&recTotal=0&recPerPage=%d&pageID=%d",
			view.Source, view.Kind, view.BrowseType, recPerPage, pageID)
		return []assignedPathCandidate{{path: query}}
	}
	key := myListStyleKey(view)
	preferred := c.preferredPathStyle(key)
	candidates := make([]assignedPathCandidate, 0, int(assignedPathStyleCount))
	for offset := 0; offset < int(assignedPathStyleCount); offset++ {
		style := assignedPathStyle((int(preferred) + offset) % int(assignedPathStyleCount))
		candidates = append(candidates, assignedPathCandidate{
			path:  c.listPagePathStyled(style, key, view.Source+"-"+string(view.Kind), view.BrowseType, "id_desc", pageID, recPerPage),
			style: style,
		})
	}
	return candidates
}

// assignedPageCandidates 按尝试顺序返回列表页路径：普通版优先使用禅道 22.7
// 实际可用的简洁伪静态首页，再回退 query 形态；企业版先试上次成功的写法。
func (c *Client) assignedPageCandidates(objectType, orderBy string, pageID, recPerPage int) []assignedPathCandidate {
	if c.Edition != EditionEnterprise {
		if c.usesPrettyStandardRoutes() {
			return []assignedPathCandidate{{path: c.standardAssignedPagePath(objectType, orderBy, pageID, recPerPage)}, {path: c.assignedPagePathForEdition(c.Edition, objectType, orderBy, pageID, recPerPage)}}
		}
		return []assignedPathCandidate{{path: c.assignedPagePathForEdition(c.Edition, objectType, orderBy, pageID, recPerPage)}}
	}
	preferred := c.preferredPathStyle(objectType)
	candidates := make([]assignedPathCandidate, 0, int(assignedPathStyleCount))
	for offset := 0; offset < int(assignedPathStyleCount); offset++ {
		style := assignedPathStyle((int(preferred) + offset) % int(assignedPathStyleCount))
		candidates = append(candidates, assignedPathCandidate{
			path:  c.assignedPagePathStyled(style, objectType, orderBy, pageID, recPerPage),
			style: style,
		})
	}
	return candidates
}

func (c *Client) preferredPathStyle(objectType string) assignedPathStyle {
	c.styleMu.Lock()
	defer c.styleMu.Unlock()
	return c.styles[domain.ItemType(objectType)]
}

// preferAssignedPathStyle 记住某类别的列表页该用哪种写法。
func (c *Client) preferAssignedPathStyle(objectType string, style assignedPathStyle) {
	c.styleMu.Lock()
	if c.styles == nil {
		c.styles = make(map[domain.ItemType]assignedPathStyle)
	}
	c.styles[domain.ItemType(objectType)] = style
	c.styleMu.Unlock()
}

func (c *Client) fetchAssignedPage(ctx context.Context, path string) ([]byte, error) {
	if err := validateEdition(c.Edition); err != nil {
		return nil, err
	}
	body, err := c.request(ctx, http.MethodGet, path, nil, "")
	if err != nil {
		return nil, fmt.Errorf("fetch zentao assigned page: %w", err)
	}
	if isLoginPage(body) {
		return nil, ErrSessionExpired
	}
	return body, nil
}

func isLoginPage(body []byte) bool {
	content := strings.ToLower(string(body))
	const loginPath = "user-login.html"
	hasAccountField := strings.Contains(content, `name="account"`) ||
		strings.Contains(content, `name='account'`) || strings.Contains(content, `name=account`)
	hasPasswordField := strings.Contains(content, `name="password"`) ||
		strings.Contains(content, `name='password'`) || strings.Contains(content, `name=password`)
	hasLoginFormID := strings.Contains(content, `id="loginform"`) ||
		strings.Contains(content, `id='loginform'`) || strings.Contains(content, `id=loginform`)
	if hasLoginFormID || (strings.Contains(content, "<form") && hasAccountField && hasPasswordField) ||
		(strings.Contains(content, "<form") && hasPasswordField && strings.Contains(content, loginPath)) {
		return true
	}

	redirectMarkers := []string{
		"self.location", "location.href", "location.replace", "location.assign", "window.location",
		"location=", "http-equiv=\"refresh\"", "http-equiv='refresh'",
	}
	for _, match := range loginPathPattern.FindAllStringIndex(content, -1) {
		start := match[0] - 160
		if start < 0 {
			start = 0
		}
		end := match[1] + 80
		if end > len(content) {
			end = len(content)
		}
		nearby := content[start:end]
		for _, marker := range redirectMarkers {
			if strings.Contains(nearby, marker) {
				return true
			}
		}
	}
	return false
}

// challengePaths 是挑战值端点：企业版走 user-refreshRandom.html，个人版/
// 开源版只认 index.php?m=user&f=refreshRandom（实测 22.7 个人版 404）。
var challengePaths = []string{
	"user-refreshRandom.html",
	"index.php?m=user&f=refreshRandom",
}

func (c *Client) randomChallenge(ctx context.Context) (string, error) {
	var lastErr error
	for _, path := range challengePaths {
		body, err := c.request(ctx, http.MethodGet, path, nil, "")
		if err != nil {
			lastErr = fmt.Errorf("get zentao login challenge: %w", err)
			continue
		}
		challenge := strings.TrimSpace(string(body))
		if isNumeric(challenge) {
			return challenge, nil
		}
		lastErr = ErrInvalidLoginChallenge
	}
	if lastErr == nil {
		lastErr = ErrInvalidLoginChallenge
	}
	return "", lastErr
}

func isNumeric(value string) bool {
	if value == "" {
		return false
	}
	for _, char := range value {
		if char < '0' || char > '9' {
			return false
		}
	}
	return true
}

func passwordHash(password, challenge string) string {
	inner := md5.Sum([]byte(password))
	outer := md5.Sum([]byte(hex.EncodeToString(inner[:]) + challenge))
	return hex.EncodeToString(outer[:])
}

// passwordStrength follows禅道 22.7 的登录页规则：包含数字、大小写字母且
// 长度至少 10 时返回 2；长度至少 6 且包含数字和大小写字母时返回 1。
func passwordStrength(password string) int {
	if len(password) == 0 {
		return 0
	}
	var complexity int
	for _, r := range password {
		switch {
		case r >= '0' && r <= '9':
			complexity |= 1
		case r >= 'A' && r <= 'Z':
			complexity |= 2
		case r >= 'a' && r <= 'z':
			complexity |= 4
		default:
			complexity |= 8
		}
	}
	if complexity == 7 || complexity == 15 {
		if len([]rune(password)) >= 10 {
			return 2
		}
		if len([]rune(password)) >= 6 {
			return 1
		}
	}
	return 0
}

func (c *Client) request(ctx context.Context, method, path string, form url.Values, contentType string) ([]byte, error) {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	return c.send(ctx, method, path, body, contentType)
}

// SetReadOnly 打开或关闭这个实例的只读模式。只读时除登录（换会话、换
// token）外，会改动禅道数据的请求一律在发出前拦下（ErrReadOnly）：提交操作
// 表单与备注这类 POST，以及禅道「confirm=yes」那种一点就执行的链接。读取
// 不受影响。
func (c *Client) SetReadOnly(readOnly bool) { c.readOnly.Store(readOnly) }

// ReadOnly 表示这个实例当前是否只读。
func (c *Client) ReadOnly() bool { return c.readOnly.Load() }

// legacyLoginPath 是旧版禅道的登录接口（与 user-login.html 并列的另一个
// 登录地址）。
const legacyLoginPath = "index.php?m=user&f=login"

// readAllowed 判断只读模式下这个请求还能不能发：登录可以，读取可以；其余
// 的 POST 都是写。GET 里禅道「确认后执行」的链接（confirm=yes）也是写，还有
// 请求即执行的那几个（task / bug 的 confirmStoryChange 不带 confirm 参数；
// 禅道待办的开始 / 完成 / 激活 / 关闭）——只认得出查询串里的写法与伪静态
// 地址里的方法名。
func (c *Client) readAllowed(method, path string) bool {
	if loginPathPattern.MatchString(path) || path == legacyLoginPath {
		return true
	}
	if method != http.MethodGet && method != http.MethodHead {
		return false
	}
	file, query, _ := strings.Cut(path, "?")
	values, err := url.ParseQuery(query)
	if err == nil && (strings.EqualFold(values.Get("confirm"), "yes") || strings.EqualFold(values.Get("f"), "confirmStoryChange") ||
		todoExecutesOnOpenQuery(values)) {
		return false
	}
	return !strings.Contains(strings.ToLower(file), "-confirmstorychange-") && !todoExecutesOnOpenPath(file)
}

// todoExecutesOnOpenQuery 判断查询串写法的地址是不是禅道待办那几个请求即执行
// 的操作（m=todo&f=start|finish|activate|close）。任务、需求的同名方法是表单
// 页，打开不写。
func todoExecutesOnOpenQuery(values url.Values) bool {
	return strings.EqualFold(values.Get("m"), "todo") && isDirectAction("todo", values.Get("f"))
}

// todoExecutesOnOpenPath 判断伪静态写法的地址（todo-finish-9.html）同理。
func todoExecutesOnOpenPath(file string) bool {
	file = strings.ToLower(file)
	index := strings.LastIndex(file, "todo-")
	if index < 0 || index > 0 && file[index-1] != '/' {
		return false
	}
	name, _, _ := strings.Cut(file[index+len("todo-"):], "-")
	return isDirectAction("todo", name)
}

// send 发出带请求体的请求并读回响应；request 是表单编码的常用形式，带附件
// 的 multipart 请求直接调用这里。
func (c *Client) send(ctx context.Context, method, path string, body io.Reader, contentType string) ([]byte, error) {
	return c.sendRequest(ctx, method, path, body, contentType, method == http.MethodPost)
}

// ajaxGet 请求一条「点了就执行」的链接，带上页面脚本发 AJAX 时的请求头
// （禅道页面上这类链接是 ajax-submit）。禅道只对 AJAX 请求回 JSON（result /
// message）；普通 GET 回一段跳转脚本，或者光秃秃一个 success（22.7 实机：撤销
// 评审），结果没法可靠判定。
func (c *Client) ajaxGet(ctx context.Context, path string) ([]byte, error) {
	return c.sendRequest(ctx, http.MethodGet, path, nil, "", true)
}

func (c *Client) sendRequest(ctx context.Context, method, path string, body io.Reader, contentType string, ajax bool) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c.readOnly.Load() && !c.readAllowed(method, path) {
		return nil, ErrReadOnly
	}
	timeout := c.RequestTimeout
	if timeout <= 0 {
		timeout = defaultRequestTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, body)
	if err != nil {
		return nil, fmt.Errorf("create zentao request: %w", err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if ajax {
		req.Header.Set("Accept", "application/json, text/html;q=0.9, */*;q=0.8")
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		req.Header.Set("Referer", c.BaseURL+"index.php?m=user&f=login")
	} else {
		req.Header.Set("Accept", "text/html,application/xhtml+xml,application/json;q=0.9,*/*;q=0.8")
	}
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		// Transport and redirect errors can embed request URLs. Keep them out of
		// surfaced errors because a URL may contain a session token.
		return nil, errors.New("zentao request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("zentao returned HTTP status %d", resp.StatusCode)
	}
	limit := c.MaxResponseBytes
	if limit <= 0 {
		limit = DefaultMaxResponseSize
	}
	response, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read zentao response: %w", err)
	}
	if int64(len(response)) > limit {
		return nil, ErrResponseTooLarge
	}
	return response, nil
}
