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

	totalsMu sync.Mutex
	totals   map[domain.ItemType]int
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
	}, nil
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
		"passwordStrength": {"0"},
		"referer":          {defaultReferer},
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
	for _, candidate := range []struct {
		edition string
		path    string
	}{
		{edition: EditionEnterprise, path: c.assignedPagePathForEdition(EditionEnterprise, "task", "id_desc", 1, defaultRecPerPage)},
		{edition: EditionStandard, path: c.assignedPagePathForEdition(EditionStandard, "task", "id_desc", 1, defaultRecPerPage)},
	} {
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
			c.Edition = candidate.edition
			return nil
		}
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

// FetchMyDashboard returns the authenticated /my dashboard page.
func (c *Client) FetchMyDashboard(ctx context.Context) ([]byte, error) {
	body, err := c.request(ctx, http.MethodGet, "my", nil, "")
	if err != nil {
		return nil, fmt.Errorf("fetch my dashboard: %w", err)
	}
	if isLoginPage(body) {
		return nil, ErrSessionExpired
	}
	return body, nil
}

// FetchMyWorkPage returns one of the /my-work-* list pages.
func (c *Client) FetchMyWorkPage(ctx context.Context, kind domain.ItemType) ([]byte, error) {
	switch kind {
	case domain.ItemTask, domain.ItemBug, domain.ItemStory:
	default:
		return nil, fmt.Errorf("invalid my-work item type %q", kind)
	}
	path := "my-work-" + string(kind) + ".html"
	body, err := c.request(ctx, http.MethodGet, path, nil, "")
	if err != nil {
		return nil, fmt.Errorf("fetch my-work %s: %w", kind, err)
	}
	if isLoginPage(body) {
		return nil, ErrSessionExpired
	}
	return body, nil
}

// Download 校验 rawURL 仍是当前实例同源 /biz 路径后，带会话 Cookie 下载
// 内容（附件）。超过 maxBytes 视为过大直接报错。
func (c *Client) Download(ctx context.Context, rawURL string, maxBytes int64) ([]byte, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Path == "" {
		return nil, fmt.Errorf("invalid attachment url")
	}
	if !sameOrigin(parsed, mustURL(c.BaseURL)) || !hasBizPrefix(parsed.Path) {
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
	return c.assignedPagePathForEdition(c.Edition, objectType, orderBy, pageID, recPerPage)
}

func (c *Client) assignedPagePath(objectType string, pageID, recPerPage int) string {
	return c.assignedPagePathOrdered(objectType, "id_desc", pageID, recPerPage)
}

func (c *Client) assignedPagePathForEdition(edition, objectType, orderBy string, pageID, recPerPage int) string {
	if edition == EditionEnterprise {
		// 企业版必须走伪静态路径。换成 query 形态
		// （my-task-type=assignedTo.html?orderBy=…&recPerPage=100）时，服务端会
		// 丢掉 recPerPage 退回自己的 20 行/页（实测：需求列表 2273 条、
		// recPerPage=100 只渲染 20 行、页面 metadata 写的是 20），解析层再按
		// 100 判定整页就会报「expected 100 rows, got 20」。伪静态路径里的
		// recTotal 用缓存值即可，未知时填 0 与填真实总数返回的行完全一致。
		return fmt.Sprintf("my-%s-type=assignedTo-%s-%d-%d-%d.html", objectType, orderBy, c.cachedRecTotal(objectType), recPerPage, pageID)
	}
	return fmt.Sprintf("index.php?m=my&f=%s&browseType=assignedTo&param=0&orderBy=%s&recTotal=0&recPerPage=%d&pageID=%d", objectType, url.QueryEscape(orderBy), recPerPage, pageID)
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

func (c *Client) request(ctx context.Context, method, path string, form url.Values, contentType string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	timeout := c.RequestTimeout
	if timeout <= 0 {
		timeout = defaultRequestTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, body)
	if err != nil {
		return nil, fmt.Errorf("create zentao request: %w", err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if method == http.MethodPost {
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
