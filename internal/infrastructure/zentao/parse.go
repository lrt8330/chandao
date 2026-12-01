package zentao

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"chandao/zentaotray/internal/domain"
	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
)

var (
	ErrUnexpectedStructure = errors.New("unexpected zentao assigned page structure")
	ErrInvalidDetailURL    = errors.New("invalid zentao detail URL")
	ErrDuplicateItemID     = errors.New("duplicate zentao item ID")
	ErrIncompletePage      = errors.New("incomplete zentao assigned page")
	ErrPaginationRequired  = errors.New("zentao assigned page requires pagination")

	dtableDataPattern = regexp.MustCompile(`"data"\s*:\s*\[`)
)

// IncompletePageError 说明服务端没有渲染出请求的整页行数。原因有两种，处理
// 方式相反，所以把行数带出来交给调用方判断：页面被截断要报错，而服务端按
// 自己的页大小渲染（禅道需求列表实测 recTotal≥100 时也只给 20 行）则应该
// 用实际行数当页大小重翻。
type IncompletePageError struct {
	Page     int
	Expected int
	Got      int
}

func (e *IncompletePageError) Error() string {
	return fmt.Sprintf("%s: page %d expected %d rows, got %d", ErrIncompletePage, e.Page, e.Expected, e.Got)
}

func (e *IncompletePageError) Unwrap() error { return ErrIncompletePage }

// ParseAssignedTasks extracts unfinished tasks from an assigned-to page.
func ParseAssignedTasks(body []byte, pageURL string) ([]domain.Item, error) {
	return parseAssigned(body, pageURL, assignedSpec{
		tableID:      "tasktable",
		objectType:   "task",
		itemType:     domain.ItemTask,
		titleClasses: []string{"c-name", "c-title"},
	})
}

// ParseAssignedBugs extracts active bugs from an assigned-to page.
func ParseAssignedBugs(body []byte, pageURL string) ([]domain.Item, error) {
	return parseAssigned(body, pageURL, assignedSpec{
		tableID:      "bugList",
		objectType:   "bug",
		itemType:     domain.ItemBug,
		titleClasses: []string{"c-title", "c-name"},
	})
}

// ParseAssignedTasksWithFinished extracts tasks of every status from an
// assigned-to page. Incremental sync needs finished rows so the caller can
// remove them from its local index.
func ParseAssignedTasksWithFinished(body []byte, pageURL string) ([]domain.Item, error) {
	return parseAssigned(body, pageURL, assignedSpec{
		tableID:         "tasktable",
		objectType:      "task",
		itemType:        domain.ItemTask,
		titleClasses:    []string{"c-name", "c-title"},
		includeFinished: true,
	})
}

// ParseAssignedBugsWithFinished extracts bugs of every status from an
// assigned-to page.
func ParseAssignedBugsWithFinished(body []byte, pageURL string) ([]domain.Item, error) {
	return parseAssigned(body, pageURL, assignedSpec{
		tableID:         "bugList",
		objectType:      "bug",
		itemType:        domain.ItemBug,
		titleClasses:    []string{"c-title", "c-name"},
		includeFinished: true,
	})
}

// ParseAssignedStories extracts assigned-to stories from a my-story page.
// 需求列表没有项目列，项目名退回计划或产品名。
func ParseAssignedStories(body []byte, pageURL string) ([]domain.Item, error) {
	return parseAssigned(body, pageURL, assignedSpec{
		tableID:             "storyList",
		objectType:          "story",
		itemType:            domain.ItemStory,
		titleClasses:        []string{"c-title", "c-name"},
		allowMissingUpdated: true,
	})
}

// ParseAssignedStoriesWithFinished extracts stories of every status from a
// my-story page. Incremental sync needs finished rows so the caller can
// remove them from its local index.
func ParseAssignedStoriesWithFinished(body []byte, pageURL string) ([]domain.Item, error) {
	return parseAssigned(body, pageURL, assignedSpec{
		tableID:             "storyList",
		objectType:          "story",
		itemType:            domain.ItemStory,
		titleClasses:        []string{"c-title", "c-name"},
		includeFinished:     true,
		allowMissingUpdated: true,
	})
}

// ParseMyWorkTasks parses the dashboard's /my-work-task list. That table does
// not show an updated timestamp, so the field is optional.
func ParseMyWorkTasks(body []byte, pageURL string) ([]domain.Item, error) {
	return parseAssigned(body, pageURL, assignedSpec{
		tableID:             "taskTable",
		objectType:          "task",
		itemType:            domain.ItemTask,
		titleClasses:        []string{"c-name", "c-title"},
		allowMissingUpdated: true,
	})
}

// ParseMyWorkBugs parses the dashboard's /my-work-bug list.
func ParseMyWorkBugs(body []byte, pageURL string) ([]domain.Item, error) {
	return parseAssigned(body, pageURL, assignedSpec{
		tableID:             "bugList",
		objectType:          "bug",
		itemType:            domain.ItemBug,
		titleClasses:        []string{"c-title", "c-name"},
		allowMissingUpdated: true,
	})
}

// ParseMyWorkStories parses the dashboard's /my-work-story list.
func ParseMyWorkStories(body []byte, pageURL string) ([]domain.Item, error) {
	return parseAssigned(body, pageURL, assignedSpec{
		tableID:             "storyList",
		objectType:          "story",
		itemType:            domain.ItemStory,
		titleClasses:        []string{"c-title", "c-name"},
		allowMissingUpdated: true,
	})
}

type assignedSpec struct {
	tableID             string
	objectType          string
	itemType            domain.ItemType
	titleClasses        []string
	includeFinished     bool
	allowMissingUpdated bool
}

// AssignedPageTotal returns the server-reported number of assigned records.
func AssignedPageTotal(body []byte) (int, error) {
	decoded, err := decodeAssignedHTML(body)
	if err != nil {
		return 0, fmt.Errorf("%w: %v", ErrUnexpectedStructure, err)
	}
	doc, err := html.Parse(bytes.NewReader(decoded))
	if err != nil {
		return 0, fmt.Errorf("%w: parse HTML: %w", ErrUnexpectedStructure, err)
	}
	if hasAssignedEmptyState(doc, "") {
		return 0, nil
	}
	metadata, err := readPaginationMetadata(doc)
	if err != nil {
		return 0, fmt.Errorf("%w: pagination metadata: %v", ErrUnexpectedStructure, err)
	}
	if !metadata.hasTotal {
		return 0, fmt.Errorf("%w: recTotal missing", ErrUnexpectedStructure)
	}
	return metadata.total, nil
}

// HasMorePages reports whether recTotal exceeds recPerPage. It does not fetch
// additional pages; callers must handle ErrPaginationRequired from the parsers.
func HasMorePages(body []byte) (bool, error) {
	decoded, err := decodeAssignedHTML(body)
	if err != nil {
		return false, fmt.Errorf("%w: %v", ErrUnexpectedStructure, err)
	}
	doc, err := html.Parse(bytes.NewReader(decoded))
	if err != nil {
		return false, fmt.Errorf("%w: parse HTML: %v", ErrUnexpectedStructure, err)
	}
	metadata, err := readPaginationMetadata(doc)
	if err != nil {
		return false, fmt.Errorf("%w: pagination metadata: %v", ErrUnexpectedStructure, err)
	}
	return metadata.total > metadata.perPage, nil
}

type paginationMetadata struct {
	total      int
	perPage    int
	page       int
	hasTotal   bool
	hasPerPage bool
	hasPage    bool
}

func readPaginationMetadata(doc *html.Node) (paginationMetadata, error) {
	values := make(map[string]string)
	record := func(marker, value string) {
		value = strings.TrimSpace(value)
		if previous, exists := values[marker]; exists && previous != value {
			values[marker] = previous + "\x00" + value
			return
		}
		values[marker] = value
	}
	walkElements(doc, func(node *html.Node) {
		for _, attribute := range node.Attr {
			key := strings.ToLower(strings.ReplaceAll(attribute.Key, "_", "-"))
			switch key {
			case "data-rec-total":
				record("total", attribute.Val)
			case "data-rec-per-page":
				record("perPage", attribute.Val)
			case "data-page":
				record("page", attribute.Val)
			case "zui-create-dtable":
				recordDtablePagination(attribute.Val, record)
			case "id", "name", "class":
				for _, token := range strings.Fields(strings.ToLower(attribute.Val)) {
					marker := ""
					switch token {
					case "rectotal", "rec-total":
						marker = "total"
					case "recperpage", "rec-per-page":
						marker = "perPage"
					}
					if marker == "" {
						continue
					}
					value := strings.TrimSpace(attr(node, "value"))
					if value == "" {
						value = normalizedText(node)
					}
					record(marker, value)
				}
			}
		}
	})

	metadata := paginationMetadata{}
	for marker, raw := range values {
		if strings.ContainsRune(raw, 0) {
			return metadata, fmt.Errorf("conflicting %s values", marker)
		}
		value, err := strconv.Atoi(strings.ReplaceAll(raw, ",", ""))
		if err != nil || value < 0 {
			return metadata, fmt.Errorf("%s must be a non-negative integer", marker)
		}
		switch marker {
		case "total", "data-rec-total":
			metadata.total = value
			metadata.hasTotal = true
		case "perPage", "data-rec-per-page":
			metadata.perPage = value
			metadata.hasPerPage = true
		case "page":
			metadata.page = value
			metadata.hasPage = true
		}
	}
	if metadata.hasTotal != metadata.hasPerPage {
		return metadata, errors.New("recTotal and recPerPage must both be present")
	}
	if metadata.hasTotal && metadata.total > 0 && metadata.perPage == 0 {
		return metadata, errors.New("recPerPage must be positive when recTotal is positive")
	}
	return metadata, nil
}

func recordDtablePagination(config string, record func(string, string)) {
	for _, field := range []struct {
		marker string
		key    string
	}{
		{marker: "total", key: "recTotal"},
		{marker: "perPage", key: "recPerPage"},
	} {
		pattern := regexp.MustCompile(`"` + field.key + `"\s*:\s*([0-9]+)`)
		if match := pattern.FindStringSubmatch(config); len(match) == 2 {
			record(field.marker, match[1])
		}
	}
}

func decodeAssignedHTML(body []byte) ([]byte, error) {
	if len(body) == 0 {
		return body, nil
	}
	if utf8.Valid(body) {
		return bytes.TrimPrefix(body, []byte{0xef, 0xbb, 0xbf}), nil
	}
	_, name, _ := charset.DetermineEncoding(body, "text/html")
	name = strings.ToLower(strings.TrimSpace(name))
	if name != "gb18030" && name != "gbk" {
		return nil, errors.New("unsupported or undeclared non-UTF-8 encoding")
	}
	reader, err := charset.NewReaderLabel(name, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("decode %s: %w", name, err)
	}
	decoded, err := io.ReadAll(reader)
	if err != nil {
		return nil, fmt.Errorf("decode %s: %w", name, err)
	}
	if !utf8.Valid(decoded) || bytes.ContainsRune(decoded, utf8.RuneError) || bytes.IndexByte(decoded, 0) >= 0 {
		return nil, fmt.Errorf("invalid %s byte sequence", name)
	}
	return decoded, nil
}

func parseAssigned(body []byte, pageURL string, spec assignedSpec) ([]domain.Item, error) {
	base, err := parsePageURL(pageURL)
	if err != nil {
		return nil, err
	}
	decoded, err := decodeAssignedHTML(body)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnexpectedStructure, err)
	}
	if isLoginPage(decoded) {
		return nil, ErrSessionExpired
	}
	doc, err := html.Parse(bytes.NewReader(decoded))
	if err != nil {
		return nil, fmt.Errorf("%w: parse HTML: %v", ErrUnexpectedStructure, err)
	}
	if hasAssignedEmptyState(doc, spec.objectType) {
		return make([]domain.Item, 0), nil
	}
	pagination, err := readPaginationMetadata(doc)
	if err != nil {
		return nil, fmt.Errorf("%w: pagination metadata: %v", ErrUnexpectedStructure, err)
	}
	if config, found := findDtableConfig(doc); found {
		return parseDtableAssigned(base, config, pagination, spec)
	}
	table := findByID(doc, spec.tableID)
	if table != nil && table.Data != "table" {
		table = firstElement(table, "table")
		if table == nil {
			return nil, fmt.Errorf("%w: %s table not found", ErrUnexpectedStructure, spec.objectType)
		}
	}
	rows := modernRows(table)
	var columns *legacyColumns
	if table == nil || len(rows) == 0 {
		legacyRoot := doc
		if table != nil {
			legacyRoot = table
		}
		legacyTable, mapped, found := findLegacyTable(legacyRoot)
		if found {
			table = legacyTable
			columns = &mapped
			rows = legacyRows(table)
			if len(rows) == 0 && columns.status < 0 {
				return nil, fmt.Errorf("legacy %s table has no status column", spec.objectType)
			}
		} else if table != nil && len(allRows(table)) == 0 {
			rows = nil
		} else {
			return nil, fmt.Errorf("%w: %s table not found or not recognized", ErrUnexpectedStructure, spec.objectType)
		}
	}
	pageID, perPage, err := readPagePagination(base, pagination)
	if err != nil {
		return nil, err
	}
	items := make([]domain.Item, 0, len(rows))
	seen := make(map[string]struct{}, len(rows))
	for index, row := range rows {
		var item domain.Item
		var err error
		if columns != nil {
			item, err = parseLegacyItem(row, pageURL, spec, *columns)
		} else {
			item, err = parseModernItem(row, pageURL, spec)
		}
		if err != nil {
			return nil, fmt.Errorf("%s row %d: %w", spec.objectType, index+1, err)
		}
		if _, exists := seen[item.ID]; exists {
			return nil, fmt.Errorf("%s row %d: %w: %s", spec.objectType, index+1, ErrDuplicateItemID, item.ID)
		}
		seen[item.ID] = struct{}{}
		if !spec.includeFinished {
			unfinished, err := spec.unfinished(item.Status)
			if err != nil {
				return nil, fmt.Errorf("%s row %d: %w", spec.objectType, index+1, err)
			}
			if !unfinished {
				continue
			}
		}
		items = append(items, item)
	}
	if pagination.hasTotal {
		pageOffset := pageID - 1
		expected := 0
		complete := false
		if pageOffset > pagination.total/perPage {
			complete = true
		} else {
			remaining := pagination.total - pageOffset*perPage
			expected = perPage
			if remaining < expected {
				expected = remaining
			}
			complete = len(rows) >= remaining
		}
		if len(rows) < expected {
			return nil, &IncompletePageError{Page: pageID, Expected: expected, Got: len(rows)}
		}
		if !complete {
			collected := pageOffset*perPage + len(rows)
			return items, fmt.Errorf("%w: page %d collected %d of %d rows", ErrPaginationRequired, pageID, collected, pagination.total)
		}
	}
	return items, nil
}

func hasAssignedEmptyState(doc *html.Node, objectType string) bool {
	found := false
	walkElements(doc, func(node *html.Node) {
		if found || !hasClass(node, "table-empty-tip") {
			return
		}
		text := normalizedText(node)
		if !strings.Contains(text, "暂时没有") && !strings.Contains(text, "暂无") {
			return
		}
		if objectType == "" {
			found = emptyStateMatchesType(text, "task") || emptyStateMatchesType(text, "bug") || emptyStateMatchesType(text, "story")
			return
		}
		found = emptyStateMatchesType(text, objectType)
	})
	return found
}

func emptyStateMatchesType(text, objectType string) bool {
	switch objectType {
	case "task":
		return strings.Contains(text, "任务")
	case "bug":
		return strings.Contains(strings.ToLower(text), "bug") || strings.Contains(text, "缺陷")
	case "story":
		return strings.Contains(text, "需求")
	default:
		return false
	}
}

func findDtableConfig(doc *html.Node) (string, bool) {
	var config string
	found := false
	walkElements(doc, func(node *html.Node) {
		if found {
			return
		}
		if value := attr(node, "zui-create-dtable"); value != "" {
			config = value
			found = true
		}
	})
	return config, found
}

type dtableRecord struct {
	ID             json.Number `json:"id"`
	Name           string      `json:"name"`
	Title          string      `json:"title"`
	Status         string      `json:"status"`
	RawStatus      string      `json:"rawStatus"`
	ProjectName    string      `json:"projectName"`
	ExecutionName  string      `json:"executionName"`
	ProductName    string      `json:"productName"`
	ProductTitle   string      `json:"productTitle"`
	PlanTitle      string      `json:"planTitle"`
	OpenedDate     string      `json:"openedDate"`
	ResolvedDate   string      `json:"resolvedDate"`
	ClosedDate     string      `json:"closedDate"`
	LastEditedDate string      `json:"lastEditedDate"`
}

func (r dtableRecord) firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

// title 兼容企业版（name）与个人版（title）两种行结构。
func (r dtableRecord) title() string {
	return r.firstNonEmpty(r.Title, r.Name)
}

// project 按事项类型选择展示用项目名：需求页没有项目列，退回产品/计划。
func (r dtableRecord) project(itemType domain.ItemType) string {
	switch itemType {
	case domain.ItemBug:
		return r.firstNonEmpty(r.ProductName, r.ProductTitle, r.ProjectName, r.ExecutionName)
	case domain.ItemTask:
		return r.firstNonEmpty(r.ProjectName, r.ExecutionName, r.ProductName, r.ProductTitle)
	default:
		return r.firstNonEmpty(r.ProjectName, r.ExecutionName, r.ProductTitle, r.ProductName, r.PlanTitle)
	}
}

func parseDtableAssigned(base *url.URL, config string, pagination paginationMetadata, spec assignedSpec) ([]domain.Item, error) {
	location := dtableDataPattern.FindStringIndex(config)
	if location == nil {
		return nil, fmt.Errorf("%w: %s dtable data not found", ErrUnexpectedStructure, spec.objectType)
	}
	decoder := json.NewDecoder(strings.NewReader(config[location[1]-1:]))
	decoder.UseNumber()
	var records []dtableRecord
	if err := decoder.Decode(&records); err != nil {
		return nil, fmt.Errorf("%w: decode %s dtable data: %v", ErrUnexpectedStructure, spec.objectType, err)
	}
	pageID, perPage, err := readPagePagination(base, pagination)
	if err != nil {
		return nil, err
	}

	items := make([]domain.Item, 0, len(records))
	seen := make(map[string]struct{}, len(records))
	for index, record := range records {
		id := record.ID.String()
		if id == "" || id == "0" {
			return nil, fmt.Errorf("%s row %d: object ID must be a positive integer", spec.objectType, index+1)
		}
		title := record.title()
		project := record.project(spec.itemType)
		status := record.Status
		if spec.itemType != domain.ItemBug && record.RawStatus != "" {
			status = record.RawStatus
		}
		detailURL := dtableDetailURL(base, spec.objectType, id)
		item := domain.Item{
			ID:        id,
			Type:      spec.itemType,
			Title:     title,
			Project:   project,
			Status:    status,
			UpdatedAt: record.updatedAt(),
			URL:       detailURL,
		}
		if err := validateItem(item, spec.allowMissingUpdated); err != nil {
			return nil, fmt.Errorf("%s row %d: %w", spec.objectType, index+1, err)
		}
		if _, exists := seen[item.ID]; exists {
			return nil, fmt.Errorf("%s row %d: %w: %s", spec.objectType, index+1, ErrDuplicateItemID, item.ID)
		}
		seen[item.ID] = struct{}{}
		if !spec.includeFinished {
			unfinished, err := spec.unfinished(item.Status)
			if err != nil {
				return nil, fmt.Errorf("%s row %d: %w", spec.objectType, index+1, err)
			}
			if !unfinished {
				continue
			}
		}
		items = append(items, item)
	}

	if pagination.hasTotal {
		pageOffset := pageID - 1
		expected := 0
		complete := false
		if pageOffset > pagination.total/perPage {
			complete = true
		} else {
			remaining := pagination.total - pageOffset*perPage
			expected = perPage
			if remaining < expected {
				expected = remaining
			}
			complete = len(records) >= remaining
		}
		if len(records) < expected {
			return nil, &IncompletePageError{Page: pageID, Expected: expected, Got: len(records)}
		}
		if !complete {
			collected := pageOffset*perPage + len(records)
			return items, fmt.Errorf("%w: page %d collected %d of %d rows", ErrPaginationRequired, pageID, collected, pagination.total)
		}
	}
	return items, nil
}

func (r dtableRecord) updatedAt() string {
	for _, value := range []string{r.LastEditedDate, r.ResolvedDate, r.ClosedDate, r.OpenedDate} {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func dtableDetailURL(base *url.URL, objectType, id string) string {
	// 普通版/开源版的列表页走 index.php，伪静态详情链接会落到首页；
	// 企业版列表页是伪静态，沿用 <type>-view-<id>.html。
	if strings.Contains(base.Path, "index.php") {
		resolved := *base
		resolved.RawQuery = url.Values{
			"m":               {objectType},
			"f":               {"view"},
			objectType + "ID": {id},
		}.Encode()
		resolved.Fragment = ""
		return resolved.String()
	}
	resolved := base.ResolveReference(&url.URL{Path: objectType + "-view-" + id + ".html"})
	resolved.Fragment = ""
	return resolved.String()
}

func readPagePagination(pageURL *url.URL, metadata paginationMetadata) (int, int, error) {
	query, err := url.ParseQuery(pageURL.RawQuery)
	if err != nil {
		return 0, 0, fmt.Errorf("%w: malformed pagination query: %v", ErrInvalidPagination, err)
	}
	pageID := 1
	if metadata.hasPage && metadata.page > 0 {
		// 页面自己记的页码优先：伪静态列表页的 pageID 不在 query 里，
		// 而且请求越界时服务端会把页码夹到最后一页，只有页面上的
		// data-page 才能反映「这一页实际是第几页」，否则永远判定不出抓完。
		pageID = metadata.page
	} else if values, exists := query["pageID"]; exists {
		pageID, err = positivePaginationValue("pageID", values)
		if err != nil {
			return 0, 0, err
		}
	}
	perPage := metadata.perPage
	if values, exists := query["recPerPage"]; exists {
		perPage, err = positivePaginationValue("recPerPage", values)
		if err != nil {
			return 0, 0, err
		}
	}
	if (metadata.hasPerPage || query.Has("recPerPage")) && perPage <= 0 {
		return 0, 0, fmt.Errorf("%w: recPerPage must be positive", ErrInvalidPagination)
	}
	return pageID, perPage, nil
}

func positivePaginationValue(name string, values []string) (int, error) {
	if len(values) != 1 {
		return 0, fmt.Errorf("%w: %s must appear exactly once", ErrInvalidPagination, name)
	}
	value, err := strconv.Atoi(values[0])
	if err != nil || value <= 0 {
		return 0, fmt.Errorf("%w: %s must be a positive integer", ErrInvalidPagination, name)
	}
	return value, nil
}

func parseModernItem(row *html.Node, pageURL string, spec assignedSpec) (domain.Item, error) {
	link, id, detailURL, err := detailLink(row, spec.objectType, pageURL)
	if err != nil {
		return domain.Item{}, err
	}
	title := normalizedText(link)
	if title == "" {
		title = normalizedCellText(row, spec.titleClasses...)
	}
	statusCell := cellByClass(row, "c-status")
	status := statusValue(row, statusCell)
	if status == "" {
		return domain.Item{}, errors.New("status is missing or is not a raw status code")
	}
	item := domain.Item{
		ID:        id,
		Type:      spec.itemType,
		Title:     title,
		Project:   modernProject(row),
		Status:    status,
		UpdatedAt: normalizedCellText(row, "c-lastEditedDate"),
		URL:       detailURL,
	}
	if err := validateItem(item, spec.allowMissingUpdated); err != nil {
		return domain.Item{}, err
	}
	return item, nil
}

// modernProject 取行里的项目名：任务和 Bug 用 c-project，需求列表没有
// 项目列，退回计划（c-plan）再退产品（c-product）。
func modernProject(row *html.Node) string {
	if project := normalizedCellText(row, "c-project"); project != "" {
		return project
	}
	if plan := normalizedCellText(row, "c-plan"); plan != "" {
		return plan
	}
	return normalizedCellText(row, "c-product")
}

func validateItem(item domain.Item, allowMissingUpdated bool) error {
	switch {
	case item.Title == "":
		return errors.New("title is missing")
	case item.Project == "":
		return errors.New("project is missing")
	case item.Status == "":
		return errors.New("status is missing")
	case item.UpdatedAt == "" && !allowMissingUpdated:
		return errors.New("updated date is missing")
	case item.URL == "":
		return errors.New("detail URL is missing")
	default:
		return nil
	}
}

func (spec assignedSpec) unfinished(status string) (bool, error) {
	switch strings.ToLower(status) {
	case "wait", "doing", "pause":
		return spec.itemType == domain.ItemTask, nil
	case "active":
		// Bug 的活跃态；需求的激活态同为未完结。
		return spec.itemType == domain.ItemBug || spec.itemType == domain.ItemStory, nil
	case "changed", "draft":
		// 需求的已变更/草稿态：指派给人时仍未完结。
		return spec.itemType == domain.ItemStory, nil
	case "done", "cancel", "canceled", "cancelled", "closed", "resolved":
		return false, nil
	default:
		return false, fmt.Errorf("%w: unknown raw status code %q", ErrParse, status)
	}
}

func findByID(root *html.Node, id string) *html.Node {
	if root.Type == html.ElementNode && attr(root, "id") == id {
		return root
	}
	for child := root.FirstChild; child != nil; child = child.NextSibling {
		if found := findByID(child, id); found != nil {
			return found
		}
	}
	return nil
}

func firstElement(root *html.Node, tag string) *html.Node {
	var found *html.Node
	walkElements(root, func(node *html.Node) {
		if found == nil && node.Data == tag {
			found = node
		}
	})
	return found
}

func modernRows(table *html.Node) []*html.Node {
	return collectRows(table, true)
}

func allRows(table *html.Node) []*html.Node {
	return collectRows(table, false)
}

func collectRows(root *html.Node, dataIDOnly bool) []*html.Node {
	if root == nil {
		return nil
	}
	var rows []*html.Node
	var walk func(*html.Node, bool)
	walk = func(node *html.Node, insideTable bool) {
		if node.Type == html.ElementNode && node.Data == "table" {
			if node != root && insideTable {
				return
			}
			insideTable = true
		}
		if node.Type == html.ElementNode && node.Data == "tr" {
			_, hasDataID := getAttr(node, "data-id")
			if !dataIDOnly || hasDataID {
				rows = append(rows, node)
			}
			return
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			walk(child, insideTable)
		}
	}
	walk(root, root.Type == html.ElementNode && root.Data == "table")
	return rows
}

type legacyColumns struct {
	id      int
	title   int
	status  int
	project int
	product int
	plan    int
	updated int
}

func findLegacyTable(doc *html.Node) (*html.Node, legacyColumns, bool) {
	var foundTable *html.Node
	var foundColumns legacyColumns
	walkElements(doc, func(node *html.Node) {
		if foundTable != nil || node.Data != "table" {
			return
		}
		columns, recognized := mapLegacyColumns(node)
		if recognized {
			foundTable = node
			foundColumns = columns
		}
	})
	return foundTable, foundColumns, foundTable != nil
}

func mapLegacyColumns(table *html.Node) (legacyColumns, bool) {
	columns := legacyColumns{id: -1, title: -1, status: -1, project: -1, product: -1, plan: -1, updated: -1}
	headerRows := legacyHeaderRows(table)
	for _, row := range headerRows {
		index := 0
		for cell := directChild(row, "th"); cell != nil; cell = nextSiblingElement(cell, "th") {
			label := strings.ToLower(strings.TrimSpace(normalizedText(cell) + " " + attr(cell, "class")))
			switch {
			case hasClass(cell, "c-id") || label == "id" || strings.Contains(label, "task id") || strings.Contains(label, "bug id") || strings.Contains(label, "任务id") || strings.Contains(label, "bugid") || strings.Contains(label, "编号"):
				columns.id = index
			case hasClass(cell, "c-name") || hasClass(cell, "c-title") || strings.Contains(label, "name") || strings.Contains(label, "title") || strings.Contains(label, "名称") || strings.Contains(label, "标题"):
				columns.title = index
			case hasClass(cell, "c-status") || strings.Contains(label, "status") || strings.Contains(label, "状态"):
				columns.status = index
			case hasClass(cell, "c-project") || strings.Contains(label, "project") || strings.Contains(label, "项目"):
				columns.project = index
			case hasClass(cell, "c-product") || strings.Contains(label, "product") || strings.Contains(label, "产品"):
				columns.product = index
			case hasClass(cell, "c-plan") || strings.Contains(label, "plan") || strings.Contains(label, "计划"):
				columns.plan = index
			case hasClass(cell, "c-lastEditedDate") || strings.Contains(label, "lastediteddate") || strings.Contains(label, "last edited") || strings.Contains(label, "最后编辑") || strings.Contains(label, "最后修改") || strings.Contains(label, "更新时间"):
				columns.updated = index
			}
			index++
		}
	}
	return columns, columns.id >= 0 && columns.title >= 0
}

func legacyHeaderRows(table *html.Node) []*html.Node {
	var thead *html.Node
	walkElements(table, func(node *html.Node) {
		if thead == nil && node.Data == "thead" {
			thead = node
		}
	})
	if thead != nil {
		var rows []*html.Node
		for row := directChild(thead, "tr"); row != nil; row = nextSiblingElement(row, "tr") {
			rows = append(rows, row)
		}
		return rows
	}
	for _, row := range allRows(table) {
		if directChild(row, "th") != nil {
			return []*html.Node{row}
		}
	}
	return nil
}

func legacyRows(table *html.Node) []*html.Node {
	var rows []*html.Node
	for _, row := range allRows(table) {
		if row.Parent == nil || row.Parent.Data != "tbody" || directChild(row, "th") != nil {
			continue
		}
		rows = append(rows, row)
	}
	return rows
}

func parseLegacyItem(row *html.Node, pageURL string, spec assignedSpec, columns legacyColumns) (domain.Item, error) {
	if columns.status < 0 {
		return domain.Item{}, fmt.Errorf("legacy %s table has no status column", spec.objectType)
	}
	link, id, detailURL, err := detailLink(row, spec.objectType, pageURL)
	if err != nil {
		return domain.Item{}, err
	}
	titleCell := cellAt(row, columns.title)
	title := normalizedText(link)
	if title == "" && titleCell != nil {
		title = normalizedText(titleCell)
	}
	statusCell := cellAt(row, columns.status)
	if statusCell == nil {
		return domain.Item{}, errors.New("status cell is missing")
	}
	status := statusValue(row, statusCell)
	if status == "" {
		return domain.Item{}, errors.New("status is missing or is not a raw status code")
	}
	project := normalizedText(cellAt(row, columns.project))
	if project == "" {
		project = normalizedText(cellAt(row, columns.product))
	}
	if project == "" {
		project = normalizedText(cellAt(row, columns.plan))
	}
	item := domain.Item{
		ID:        id,
		Type:      spec.itemType,
		Title:     title,
		Project:   project,
		Status:    status,
		UpdatedAt: normalizedText(cellAt(row, columns.updated)),
		URL:       detailURL,
	}
	if err := validateItem(item, spec.allowMissingUpdated); err != nil {
		return domain.Item{}, err
	}
	return item, nil
}

func cellAt(row *html.Node, index int) *html.Node {
	if index < 0 {
		return nil
	}
	cell := directChild(row, "td")
	for current := 0; cell != nil && current < index; current++ {
		cell = nextSiblingElement(cell, "td")
	}
	return cell
}

func cellByClass(row *html.Node, classes ...string) *html.Node {
	for cell := directChild(row, "td"); cell != nil; cell = nextSiblingElement(cell, "td") {
		for _, class := range classes {
			if hasClass(cell, class) {
				return cell
			}
		}
	}
	return nil
}

func normalizedCellText(row *html.Node, classes ...string) string {
	for cell := directChild(row, "td"); cell != nil; cell = nextSiblingElement(cell, "td") {
		for _, class := range classes {
			if hasClass(cell, class) {
				if text := normalizedText(cell); text != "" {
					return text
				}
			}
		}
	}
	return ""
}

func normalizedText(node *html.Node) string {
	if node == nil {
		return ""
	}
	var text strings.Builder
	var walk func(*html.Node)
	walk = func(current *html.Node) {
		if current.Type == html.TextNode {
			text.WriteString(current.Data)
			return
		}
		if current.Type == html.ElementNode && (current.Data == "br" || current.Data == "p" || current.Data == "div") {
			text.WriteByte(' ')
		}
		for child := current.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(node)
	return strings.Join(strings.Fields(text.String()), " ")
}

func statusValue(row, cell *html.Node) string {
	if row == nil {
		return ""
	}
	if value := strings.TrimSpace(attr(row, "data-status")); value != "" {
		return value
	}
	if status := statusClass(row); status != "" {
		return status
	}
	if cell == nil {
		return ""
	}
	var status string
	walkElements(cell, func(node *html.Node) {
		if status != "" {
			return
		}
		if value := strings.TrimSpace(attr(node, "data-status")); value != "" {
			status = value
			return
		}
		status = statusClass(node)
	})
	if status != "" {
		return status
	}
	return normalizedText(cell)
}

func statusClass(node *html.Node) string {
	for _, class := range strings.Fields(attr(node, "class")) {
		lower := strings.ToLower(class)
		if !strings.HasPrefix(lower, "status-") || len(class) <= len("status-") {
			continue
		}
		value := class[len("status-"):]
		if strings.EqualFold(value, "story") {
			continue
		}
		return value
	}
	return ""
}

func detailLink(row *html.Node, objectType, pageURL string) (*html.Node, string, string, error) {
	var link *html.Node
	var fallback *html.Node
	var fallbackErr error
	var id, resolved string
	walkElements(row, func(node *html.Node) {
		if link != nil || node.Data != "a" {
			return
		}
		href := attr(node, "href")
		if !strings.Contains(strings.ToLower(href), objectType+"-view") {
			return
		}
		candidateID, candidateURL, err := validateDetailURL(href, objectType, pageURL)
		if err != nil {
			if fallback == nil {
				fallback = node
				fallbackErr = err
			}
			return
		}
		link = node
		id = candidateID
		resolved = candidateURL
	})
	if link != nil {
		return link, id, resolved, nil
	}
	if fallback != nil {
		return nil, "", "", fallbackErr
	}
	return nil, "", "", fmt.Errorf("%w: %s detail link not found", ErrInvalidDetailURL, objectType)
}

func parsePageURL(pageURL string) (*url.URL, error) {
	base, err := url.Parse(strings.TrimSpace(pageURL))
	if err != nil || base.Scheme == "" || base.Host == "" || base.User != nil ||
		(base.Scheme != "http" && base.Scheme != "https") || !hasBizPrefix(base.Path) {
		return nil, fmt.Errorf("%w: invalid page URL", ErrInvalidDetailURL)
	}
	return base, nil
}

func validateDetailURL(href, objectType, pageURL string) (string, string, error) {
	base, err := parsePageURL(pageURL)
	if err != nil {
		return "", "", err
	}
	reference, err := url.Parse(strings.TrimSpace(href))
	if err != nil || reference.IsAbs() && reference.Scheme == "" {
		return "", "", fmt.Errorf("%w: malformed link", ErrInvalidDetailURL)
	}
	resolved := base.ResolveReference(reference)
	if resolved.User != nil || (resolved.Scheme != "http" && resolved.Scheme != "https") ||
		!sameOrigin(resolved, base) || !hasBizPrefix(resolved.Path) || resolved.Fragment != "" {
		return "", "", fmt.Errorf("%w: link is not a same-origin %s URL under /biz", ErrInvalidDetailURL, objectType)
	}

	filename := path.Base(resolved.Path)
	prefix := objectType + "-view-"
	var rawID string
	switch {
	case strings.HasPrefix(filename, prefix) && strings.HasSuffix(filename, ".html"):
		rawID = strings.TrimSuffix(strings.TrimPrefix(filename, prefix), ".html")
	case filename == objectType+"-view.html":
		query, parseErr := url.ParseQuery(resolved.RawQuery)
		if parseErr != nil {
			return "", "", fmt.Errorf("%w: malformed query", ErrInvalidDetailURL)
		}
		values := query[objectType+"ID"]
		if len(values) != 1 {
			return "", "", fmt.Errorf("%w: missing or repeated %sID", ErrInvalidDetailURL, objectType)
		}
		rawID = values[0]
	default:
		return "", "", fmt.Errorf("%w: wrong object type or detail path", ErrInvalidDetailURL)
	}
	id, err := strconv.ParseUint(rawID, 10, 64)
	if err != nil || id == 0 {
		return "", "", fmt.Errorf("%w: object ID must be a positive integer", ErrInvalidDetailURL)
	}
	resolved.Fragment = ""
	resolved.RawFragment = ""
	return strconv.FormatUint(id, 10), resolved.String(), nil
}

func sameOrigin(left, right *url.URL) bool {
	return strings.EqualFold(left.Scheme, right.Scheme) &&
		strings.EqualFold(left.Hostname(), right.Hostname()) &&
		effectivePort(left) == effectivePort(right)
}

func effectivePort(parsed *url.URL) string {
	if port := parsed.Port(); port != "" {
		return port
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http":
		return "80"
	case "https":
		return "443"
	default:
		return ""
	}
}

func hasBizPrefix(urlPath string) bool {
	return urlPath == "/biz" || strings.HasPrefix(urlPath, "/biz/")
}

func attr(node *html.Node, name string) string {
	value, _ := getAttr(node, name)
	return value
}

func getAttr(node *html.Node, name string) (string, bool) {
	for _, attribute := range node.Attr {
		if attribute.Key == name {
			return attribute.Val, true
		}
	}
	return "", false
}

func hasClass(node *html.Node, class string) bool {
	for _, candidate := range strings.Fields(attr(node, "class")) {
		if candidate == class {
			return true
		}
	}
	return false
}

func walkElements(root *html.Node, visit func(*html.Node)) {
	if root.Type == html.ElementNode {
		visit(root)
	}
	for child := root.FirstChild; child != nil; child = child.NextSibling {
		walkElements(child, visit)
	}
}

func directChild(root *html.Node, tag string) *html.Node {
	for child := root.FirstChild; child != nil; child = child.NextSibling {
		if child.Type == html.ElementNode && child.Data == tag {
			return child
		}
	}
	return nil
}

func nextSiblingElement(node *html.Node, tag string) *html.Node {
	for sibling := node.NextSibling; sibling != nil; sibling = sibling.NextSibling {
		if sibling.Type == html.ElementNode && sibling.Data == tag {
			return sibling
		}
	}
	return nil
}
