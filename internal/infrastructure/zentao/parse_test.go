package zentao

import (
	"bytes"
	"errors"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"chandao/zentaotray/internal/domain"
	"golang.org/x/text/encoding/simplifiedchinese"
)

const (
	assignedTasksPageURL   = "https://zentao.example.invalid/biz/my-task-type=assignedTo.html"
	assignedBugsPageURL    = "https://zentao.example.invalid/biz/my-bug-type=assignedTo.html"
	assignedStoriesPageURL = "https://zentao.example.invalid/biz/my-story-type=assignedTo.html"
)

// TestParseAssignedStoriesModern 需求夹具：项目名退回计划列，含全状态
// 解析与完结行过滤。
func TestParseAssignedStoriesModern(t *testing.T) {
	body := readAssignedFixture(t, "assigned_stories_modern.html")
	all, err := ParseAssignedStoriesWithFinished(body, assignedStoriesPageURL)
	if err != nil {
		t.Fatalf("ParseAssignedStoriesWithFinished: %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("items = %d rows, want 3", len(all))
	}
	if all[0].ID != "301" || all[0].Type != domain.ItemStory || all[0].Status != "active" {
		t.Fatalf("first row = %#v", all[0])
	}
	if all[0].Project != "2026 年二季度" {
		t.Fatalf("project fell back to plan = %q", all[0].Project)
	}
	if all[0].URL != "https://zentao.example.invalid/biz/story-view-301.html" {
		t.Fatalf("url = %q", all[0].URL)
	}
	if all[1].Status != "changed" || all[2].Status != "closed" {
		t.Fatalf("statuses = %q %q", all[1].Status, all[2].Status)
	}

	// 默认解析只保留未完结：closed 行被过滤。
	unfinished, err := ParseAssignedStories(body, assignedStoriesPageURL)
	if err != nil {
		t.Fatalf("ParseAssignedStories: %v", err)
	}
	if len(unfinished) != 2 {
		t.Fatalf("unfinished rows = %d, want 2", len(unfinished))
	}
}

func TestParseAssignedStoriesLegacyProductAndPlanFallback(t *testing.T) {
	const body = `<table id='storyList' class="table has-sort-head table-fixed">
<thead><tr>
<th class="c-id">ID</th><th class='c-pri'>P</th><th class='c-name'>名称</th>
<th class='c-product'>所属产品</th><th class='c-plan'>所属计划</th>
<th class='c-status'>状态</th>
</tr></thead><tbody>
<tr><td class="c-id">2341</td><td class='c-pri'>2</td>
<td class='c-name'><a href='/biz/story-view-2341.html'>示例需求一</a></td>
<td class='c-product'>示例产品</td><td class='c-plan'> </td>
<td class='c-status'><span class='status-story status-active'> 激活</span></td></tr>
<tr><td class="c-id">2342</td><td class='c-pri'>1</td>
<td class='c-name'><a href='/biz/story-view-2342.html'>示例需求二</a></td>
<td class='c-product'> </td><td class='c-plan'>2026 年二季度</td>
<td class='c-status'><span class='status-story status-active'> 激活</span></td></tr>
</tbody></table>`

	items, err := ParseAssignedStories([]byte(body), assignedStoriesPageURL)
	if err != nil {
		t.Fatalf("ParseAssignedStories: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2", len(items))
	}
	if items[0].Project != "示例产品" || items[0].UpdatedAt != "" {
		t.Fatalf("product fallback = %#v, want product and empty updated time", items[0])
	}
	if items[1].Project != "2026 年二季度" {
		t.Fatalf("plan fallback = %q, want plan", items[1].Project)
	}
	if items[0].Status != "active" || items[0].URL != "https://zentao.example.invalid/biz/story-view-2341.html" {
		t.Fatalf("story row = %#v", items[0])
	}
}

func TestParseAssignedTasksModern(t *testing.T) {
	body := readAssignedFixture(t, "assigned_tasks_modern.html")
	got, err := ParseAssignedTasks(body, assignedTasksPageURL)
	if err != nil {
		t.Fatalf("ParseAssignedTasks: %v", err)
	}
	want := []domain.Item{
		{
			ID:        "101",
			Type:      domain.ItemTask,
			Title:     "修复&验证 <登录流程>",
			Project:   "示例项目",
			Status:    "doing",
			UpdatedAt: "2026-11-27 10:30:00",
			URL:       "https://zentao.example.invalid/biz/task-view-101.html",
			Pri:       1,
		},
		{
			ID:        "102",
			Type:      domain.ItemTask,
			Title:     "整理测试记录",
			Project:   "另一个示例项目",
			Status:    "wait",
			UpdatedAt: "2026-11-26",
			URL:       "https://zentao.example.invalid/biz/task-view.html?taskID=102",
		},
		{
			ID:        "103",
			Type:      domain.ItemTask,
			Title:     "暂停中的任务",
			Project:   "示例项目",
			Status:    "pause",
			UpdatedAt: "2026-11-25",
			URL:       "https://zentao.example.invalid/biz/task-view-103.html",
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("items = %#v, want %#v", got, want)
	}
}

func TestParseAssignedBugsModern(t *testing.T) {
	body := readAssignedFixture(t, "assigned_bugs_modern.html")
	got, err := ParseAssignedBugs(body, assignedBugsPageURL)
	if err != nil {
		t.Fatalf("ParseAssignedBugs: %v", err)
	}
	want := []domain.Item{
		{
			ID:        "201",
			Type:      domain.ItemBug,
			Title:     "示例页面&提示重复",
			Project:   "示例项目",
			Status:    "active",
			UpdatedAt: "2026-11-27 11:20:00",
			URL:       "https://zentao.example.invalid/biz/bug-view-201.html",
		},
		{
			ID:        "203",
			Type:      domain.ItemBug,
			Title:     "待验证的边界问题",
			Project:   "示例项目",
			Status:    "active",
			UpdatedAt: "2026-11-25",
			URL:       "https://zentao.example.invalid/biz/bug-view-203.html",
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("items = %#v, want %#v", got, want)
	}
}

func TestParseAssignedTasksDtable(t *testing.T) {
	body := []byte(dtableAssignedPage(2, 100,
		`{"id":1,"name":"已完成任务","status":"已完成","rawStatus":"done","projectName":"示例项目","lastEditedDate":"2026-11-27 10:00:00"}`,
		`{"id":2,"name":"进行中的任务","status":"进行中","rawStatus":"doing","projectName":"另一个项目","lastEditedDate":"2026-11-27 11:00:00"}`,
	))
	got, err := ParseAssignedTasks(body, assignedTasksPageURL)
	if err != nil {
		t.Fatalf("ParseAssignedTasks: %v", err)
	}
	want := []domain.Item{{
		ID: "2", Type: domain.ItemTask, Title: "进行中的任务", Project: "另一个项目",
		Status: "doing", UpdatedAt: "2026-11-27 11:00:00",
		URL: "https://zentao.example.invalid/biz/task-view-2.html",
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("items = %#v, want %#v", got, want)
	}
}

func TestParseAssignedBugsDtableFallsBackToOpenedDate(t *testing.T) {
	body := []byte(dtableAssignedPage(2, 100,
		`{"id":3,"title":"活动缺陷","status":"active","productName":"示例产品","openedDate":"2026-11-26 09:00:00"}`,
		`{"id":4,"title":"已解决缺陷","status":"resolved","productName":"示例产品","lastEditedDate":"2026-11-27 12:00:00"}`,
	))
	got, err := ParseAssignedBugs(body, assignedBugsPageURL)
	if err != nil {
		t.Fatalf("ParseAssignedBugs: %v", err)
	}
	want := []domain.Item{{
		ID: "3", Type: domain.ItemBug, Title: "活动缺陷", Project: "示例产品",
		Status: "active", UpdatedAt: "2026-11-26 09:00:00",
		URL: "https://zentao.example.invalid/biz/bug-view-3.html",
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("items = %#v, want %#v", got, want)
	}
}

func TestParseAssignedStoriesDtablePersonalEdition(t *testing.T) {
	body := []byte(dtableAssignedPage(1, 100,
		`{"id":8,"title":"全链路自动调度测试需求","status":"active","product":4,"productTitle":"调度全链路测试","planTitle":" ","assignedTo":"productManager","lastEditedDate":"","openedDate":"2026-11-30 22:39:50"}`,
	))
	pageURL := "https://zentao.example.invalid/biz/index.php?m=my&f=story&browseType=assignedTo&param=0&orderBy=id_desc&recTotal=0&recPerPage=100&pageID=1"
	got, err := ParseAssignedStories(body, pageURL)
	if err != nil {
		t.Fatalf("ParseAssignedStories: %v", err)
	}
	want := []domain.Item{{
		ID: "8", Type: domain.ItemStory, Title: "全链路自动调度测试需求",
		Project: "调度全链路测试", Status: "active", UpdatedAt: "2026-11-30 22:39:50",
		URL: "https://zentao.example.invalid/biz/index.php?f=view&m=story&storyID=8",
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("items = %#v, want %#v", got, want)
	}
}

func TestParseAssignedTasksDtablePagination(t *testing.T) {
	body := []byte(dtableAssignedPage(3, 2,
		`{"id":1,"name":"第一页任务一","rawStatus":"wait","projectName":"示例项目","lastEditedDate":"2026-11-27"}`,
		`{"id":2,"name":"第一页任务二","rawStatus":"doing","projectName":"示例项目","lastEditedDate":"2026-11-27"}`,
	))
	items, err := ParseAssignedTasks(body, assignedTasksPageURL+"?pageID=1&recPerPage=2")
	if !errors.Is(err, ErrPaginationRequired) {
		t.Fatalf("items = %#v, error = %v, want ErrPaginationRequired", items, err)
	}
	if len(items) != 2 {
		t.Fatalf("items = %#v, want both rows parsed before pagination", items)
	}
}

func dtableAssignedPage(total, perPage int, records ...string) string {
	config := fmt.Sprintf(`{"data":[%s],"recTotal":%d,"recPerPage":%d,"onRenderCell":window.renderCell}`, strings.Join(records, ","), total, perPage)
	return `<div zui-create-dtable="` + html.EscapeString(config) + `"></div>`
}

func TestAssignedPageTotalReadsInputAndDtableMetadata(t *testing.T) {
	for _, body := range []string{
		`<input id="recTotal" value="16"><input id="recPerPage" value="1"><table id="tasktable"></table>`,
		dtableAssignedPage(16, 1),
	} {
		total, err := AssignedPageTotal([]byte(body))
		if err != nil || total != 16 {
			t.Fatalf("AssignedPageTotal() = %d, %v, want 16", total, err)
		}
	}
}

func TestParseAssignedEnterpriseEmptyStates(t *testing.T) {
	tests := []struct {
		name     string
		fixture  string
		pageURL  string
		parse    assignedPageParser
		parseAll assignedPageParser
	}{
		{name: "tasks", fixture: "assigned_tasks_empty_enterprise.html", pageURL: assignedTasksPageURL, parse: ParseAssignedTasks, parseAll: ParseAssignedTasksWithFinished},
		{name: "bugs", fixture: "assigned_bugs_empty_enterprise.html", pageURL: assignedBugsPageURL, parse: ParseAssignedBugs, parseAll: ParseAssignedBugsWithFinished},
		{name: "stories", fixture: "", pageURL: assignedStoriesPageURL, parse: ParseAssignedStories, parseAll: ParseAssignedStoriesWithFinished},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := []byte(`<html><body><div class='table-empty-tip'>暂无需求。</div><script>stories = [];</script></body></html>`)
			if tt.fixture != "" {
				body = readAssignedFixture(t, tt.fixture)
			}
			for _, parse := range []assignedPageParser{tt.parse, tt.parseAll} {
				items, err := parse(body, tt.pageURL)
				if err != nil {
					t.Fatalf("parse empty page: %v", err)
				}
				if items == nil || len(items) != 0 {
					t.Fatalf("items = %#v, want a non-nil empty slice", items)
				}
			}
			total, err := AssignedPageTotal(body)
			if err != nil || total != 0 {
				t.Fatalf("AssignedPageTotal = %d, %v, want 0", total, err)
			}
		})
	}
}

func TestAssignedEmptyStateRequiresMatchingTipAndObject(t *testing.T) {
	bugPage := readAssignedFixture(t, "assigned_bugs_empty_enterprise.html")
	tests := []struct {
		name string
		body []byte
	}{
		{name: "different object type", body: bugPage},
		{name: "missing empty marker", body: []byte(`<div class="table-empty-tip">任务列表</div>`)},
		{name: "missing tip class", body: []byte(`<div class="notice">暂时没有任务。</div>`)},
		{name: "empty script alone", body: []byte(`<script>tasks = [];</script>`)},
		{name: "homepage shell", body: []byte(enterpriseHomepageShell)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			items, err := ParseAssignedTasks(tt.body, assignedTasksPageURL)
			if !errors.Is(err, ErrUnexpectedStructure) || items != nil {
				t.Fatalf("items = %#v, error = %v, want nil and ErrUnexpectedStructure", items, err)
			}
			if tt.name != "different object type" {
				if total, err := AssignedPageTotal(tt.body); !errors.Is(err, ErrUnexpectedStructure) || total != 0 {
					t.Fatalf("AssignedPageTotal = %d, %v, want 0 and ErrUnexpectedStructure", total, err)
				}
			}
		})
	}
}

func TestParseAssignedTasksLegacy(t *testing.T) {
	body := readAssignedFixture(t, "assigned_tasks_legacy.html")
	got, err := ParseAssignedTasks(body, assignedTasksPageURL)
	if err != nil {
		t.Fatalf("ParseAssignedTasks: %v", err)
	}
	want := []domain.Item{{
		ID:        "301",
		Type:      domain.ItemTask,
		Title:     "核对旧版列表",
		Project:   "示例项目",
		Status:    "wait",
		UpdatedAt: "2026-11-27 09:00:00",
		URL:       "https://zentao.example.invalid/biz/task-view-301.html",
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("items = %#v, want %#v", got, want)
	}
}

func TestParseAssignedBugsLegacy(t *testing.T) {
	body := readAssignedFixture(t, "assigned_bugs_legacy.html")
	got, err := ParseAssignedBugs(body, assignedBugsPageURL)
	if err != nil {
		t.Fatalf("ParseAssignedBugs: %v", err)
	}
	want := []domain.Item{{
		ID:        "401",
		Type:      domain.ItemBug,
		Title:     "旧版列表中的示例缺陷",
		Project:   "示例项目",
		Status:    "active",
		UpdatedAt: "2026-11-27 08:45:00",
		URL:       "https://zentao.example.invalid/biz/bug-view-401.html",
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("items = %#v, want %#v", got, want)
	}
}

func TestParseAssignedTasksIgnoresNonDetailActionLinks(t *testing.T) {
	body := []byte(`<table id="tasktable"><tbody><tr data-id="1601">
<td class="c-actions"><a href="/biz/task-view-1601-edit.html">编辑</a></td>
<td class="c-name"><a href="/biz/task-view-1601.html">真正的任务标题</a></td>
<td class="c-status">wait</td><td class="c-project">示例项目</td>
<td class="c-lastEditedDate">2026-11-27</td></tr></tbody></table>`)
	items, err := ParseAssignedTasks(body, assignedTasksPageURL)
	if err != nil {
		t.Fatalf("ParseAssignedTasks: %v", err)
	}
	if len(items) != 1 || items[0].Title != "真正的任务标题" {
		t.Fatalf("items = %#v, want the real detail link", items)
	}
}

func TestParseAssignedTasksRejectsIDContainerWithoutTable(t *testing.T) {
	body := []byte(`<div id="tasktable"><p>unknown structure</p></div>`)
	items, err := ParseAssignedTasks(body, assignedTasksPageURL)
	if !errors.Is(err, ErrUnexpectedStructure) {
		t.Fatalf("items = %#v, error = %v, want ErrUnexpectedStructure", items, err)
	}
}

func TestParseAssignedTasksModernTableInsideIDContainer(t *testing.T) {
	body := []byte(`<div id="tasktable"><table><tbody><tr data-id="1501">
<td class="c-name"><a href="/biz/task-view-1501.html">容器内任务</a></td>
<td class="c-status">wait</td><td class="c-project">示例项目</td>
<td class="c-lastEditedDate">2026-11-27</td></tr></tbody></table></div>`)
	items, err := ParseAssignedTasks(body, assignedTasksPageURL)
	if err != nil {
		t.Fatalf("ParseAssignedTasks: %v", err)
	}
	if len(items) != 1 || items[0].ID != "1501" {
		t.Fatalf("items = %#v, want row scoped under the ID container", items)
	}
}

func TestParseAssignedTasksDoesNotUseUnscopedLegacyTableWhenModernTableExists(t *testing.T) {
	body := []byte(`<table id="tasktable"></table>
<table><thead><tr><th>ID</th><th>Name</th><th>Status</th><th>Project</th><th>Last Edited</th></tr></thead>
<tbody><tr><td>1401</td><td><a href="/biz/task-view-1401.html">不应解析的任务</a></td><td>wait</td><td>示例项目</td><td>2026-11-27</td></tr></tbody></table>`)
	items, err := ParseAssignedTasks(body, assignedTasksPageURL)
	if err != nil {
		t.Fatalf("ParseAssignedTasks: %v", err)
	}
	if items == nil || len(items) != 0 {
		t.Fatalf("items = %#v, want the recognized modern table to remain empty", items)
	}
}

func TestParseAssignedTasksLegacyHeaderInTbody(t *testing.T) {
	body := []byte(`<table><tbody>
<tr><th>状态</th><th>ID</th><th>任务名称</th><th>项目</th><th>最后编辑</th></tr>
<tr><td><span class="status-doing">doing</span></td><td>1402</td><td><a href="/biz/task-view-1402.html">表体表头任务</a></td><td>示例项目</td><td>2026-11-27</td></tr>
</tbody></table>`)
	items, err := ParseAssignedTasks(body, assignedTasksPageURL)
	if err != nil {
		t.Fatalf("ParseAssignedTasks: %v", err)
	}
	if len(items) != 1 || items[0].ID != "1402" || items[0].Status != "doing" {
		t.Fatalf("items = %#v, want legacy tbody header mapping", items)
	}
}

func TestParseAssignedTasksAllowsDefaultPortEquivalentOrigin(t *testing.T) {
	body := []byte(`<table id="tasktable"><tbody><tr data-id="1301">
<td class="c-name"><a href="https://zentao.example.invalid/biz/task-view-1301.html">默认端口任务</a></td>
<td class="c-status">wait</td><td class="c-project">示例项目</td>
<td class="c-lastEditedDate">2026-11-27</td></tr></tbody></table>`)
	items, err := ParseAssignedTasks(body, "https://zentao.example.invalid:443/biz/my-task-type=assignedTo.html")
	if err != nil {
		t.Fatalf("ParseAssignedTasks: %v", err)
	}
	if len(items) != 1 || items[0].URL != "https://zentao.example.invalid/biz/task-view-1301.html" {
		t.Fatalf("items = %#v, want same-origin default-port URL", items)
	}
}

func TestParseAssignedTasksValidatesPageURLForEmptyTable(t *testing.T) {
	tests := []struct {
		name    string
		pageURL string
	}{
		{name: "relative", pageURL: "/biz/my-task-type=assignedTo.html"},
		{name: "outside biz", pageURL: "https://zentao.example.invalid/my-task-type=assignedTo.html"},
		{name: "unsupported scheme", pageURL: "ftp://zentao.example.invalid/biz/my-task-type=assignedTo.html"},
		{name: "credentials", pageURL: "https://user:secret@zentao.example.invalid/biz/my-task-type=assignedTo.html"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			items, err := ParseAssignedTasks([]byte(`<table id="tasktable"></table>`), tt.pageURL)
			if !errors.Is(err, ErrInvalidDetailURL) {
				t.Fatalf("items = %#v, error = %v, want ErrInvalidDetailURL", items, err)
			}
		})
	}
}

func TestParseAssignedTasksStatusIgnoresActionsAndTranslations(t *testing.T) {
	tests := []struct {
		name       string
		rowStatus  string
		statusCell string
		action     string
		wantStatus string
		wantErr    bool
	}{
		{name: "translated label", statusCell: `<td class="c-status">已完成</td>`, wantErr: true},
		{name: "action button only", statusCell: `<td class="c-status"></td>`, action: `<a class="btn" href="/biz/task-view-1201-edit.html">完成</a>`, wantErr: true},
		{name: "unknown raw code", statusCell: `<td class="c-status">mystery</td>`, wantErr: true},
		{name: "data status wins", rowStatus: ` data-status="wait"`, statusCell: `<td class="c-status"></td>`, action: `<a class="btn" href="/biz/task-view-1201-edit.html">完成</a>`, wantStatus: "wait"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := []byte(`<table id="tasktable"><tbody><tr data-id="1201"` + tt.rowStatus + `>` +
				`<td class="c-name"><a href="/biz/task-view-1201.html">状态来源测试</a></td>` +
				tt.statusCell + `<td class="c-project">示例项目</td>` +
				`<td class="c-lastEditedDate">2026-11-27</td><td class="c-actions">` + tt.action + `</td>` +
				`</tr></tbody></table>`)
			items, err := ParseAssignedTasks(body, assignedTasksPageURL)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("items = %#v, want an error rather than a guessed status", items)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseAssignedTasks: %v", err)
			}
			if len(items) != 1 || items[0].Status != tt.wantStatus {
				t.Fatalf("items = %#v, want status %q", items, tt.wantStatus)
			}
		})
	}
}

func TestParseAssignedTasksUsesRowStatusData(t *testing.T) {
	body := []byte(`<table id="tasktable"><tbody><tr data-id="1102" data-status="pause">
<td class="c-name"><a href="/biz/task-view-1102.html">行级状态任务</a></td>
<td class="c-project">示例项目</td><td class="c-lastEditedDate">2026-11-27</td>
</tr></tbody></table>`)
	items, err := ParseAssignedTasks(body, assignedTasksPageURL)
	if err != nil {
		t.Fatalf("ParseAssignedTasks: %v", err)
	}
	if len(items) != 1 || items[0].Status != "pause" {
		t.Fatalf("items = %#v, want raw row status", items)
	}
}

func TestParseAssignedTasksFallsBackToTitleCell(t *testing.T) {
	body := []byte(`<table id="tasktable"><tbody><tr data-id="1101">
<td class="c-name"><a href="/biz/task-view-1101.html"></a></td>
<td class="c-title">  备用&amp;标题  </td>
<td class="c-status">wait</td><td class="c-project">示例项目</td>
<td class="c-lastEditedDate">2026-11-27</td></tr></tbody></table>`)
	items, err := ParseAssignedTasks(body, assignedTasksPageURL)
	if err != nil {
		t.Fatalf("ParseAssignedTasks: %v", err)
	}
	if len(items) != 1 || items[0].Title != "备用&标题" {
		t.Fatalf("items = %#v, want title-cell fallback", items)
	}
}

func TestParseAssignedTasksRequiresPaginationUnlessAllRowsArePresent(t *testing.T) {
	const firstRow = `<tr data-id="1001"><td class="c-name"><a href="/biz/task-view-1001.html">第一页任务</a></td><td class="c-status">wait</td><td class="c-project">示例项目</td><td class="c-lastEditedDate">2026-11-27</td></tr>`
	const secondRow = `<tr data-id="1002"><td class="c-name"><a href="/biz/task-view-1002.html">第二页任务</a></td><td class="c-status">doing</td><td class="c-project">示例项目</td><td class="c-lastEditedDate">2026-11-27</td></tr>`
	t.Run("missing rows", func(t *testing.T) {
		body := []byte(`<input id="recTotal" value="2"><input id="recPerPage" value="1"><table id="tasktable"><tbody>` + firstRow + `</tbody></table>`)
		items, err := ParseAssignedTasks(body, assignedTasksPageURL)
		if !errors.Is(err, ErrPaginationRequired) {
			t.Fatalf("items = %#v, error = %v, want ErrPaginationRequired", items, err)
		}
		if len(items) != 1 || items[0].ID != "1001" {
			t.Fatalf("items = %#v, want the row parsed before pagination was required", items)
		}
	})
	t.Run("bugs missing rows retain parsed active items", func(t *testing.T) {
		body := []byte(`<input id="recTotal" value="3"><input id="recPerPage" value="1"><table id="bugList"><tbody>
		<tr data-id="2001"><td class="c-title"><a href="/biz/bug-view-2001.html">第一页缺陷</a></td><td class="c-status">active</td><td class="c-project">示例项目</td><td class="c-lastEditedDate">2026-11-27</td></tr>
		<tr data-id="2002"><td class="c-title"><a href="/biz/bug-view-2002.html">已解决缺陷</a></td><td class="c-status">resolved</td><td class="c-project">示例项目</td><td class="c-lastEditedDate">2026-11-27</td></tr>
		</tbody></table>`)
		items, err := ParseAssignedBugs(body, assignedBugsPageURL)
		if !errors.Is(err, ErrPaginationRequired) {
			t.Fatalf("items = %#v, error = %v, want ErrPaginationRequired", items, err)
		}
		if len(items) != 1 || items[0].ID != "2001" {
			t.Fatalf("items = %#v, want only the parsed active bug", items)
		}
	})
	t.Run("all rows present", func(t *testing.T) {
		body := []byte(`<input id="recTotal" value="2"><input id="recPerPage" value="1"><table id="tasktable"><tbody>` + firstRow + secondRow + `</tbody></table>`)
		items, err := ParseAssignedTasks(body, assignedTasksPageURL)
		if err != nil {
			t.Fatalf("ParseAssignedTasks: %v", err)
		}
		if len(items) != 2 {
			t.Fatalf("items = %#v, want both rows", items)
		}
	})
}

func TestParseAssignedTasksPaginationUsesPageContext(t *testing.T) {
	const firstRow = `<tr data-id="1001"><td class="c-name"><a href="/biz/task-view-1001.html">第一页任务</a></td><td class="c-status">wait</td><td class="c-project">示例项目</td><td class="c-lastEditedDate">2026-11-27</td></tr>`
	const secondRow = `<tr data-id="1002"><td class="c-name"><a href="/biz/task-view-1002.html">第二页任务</a></td><td class="c-status">doing</td><td class="c-project">示例项目</td><td class="c-lastEditedDate">2026-11-27</td></tr>`
	tests := []struct {
		name           string
		total          int
		metadataSize   int
		query          string
		rows           string
		wantIDs        []string
		wantErr        error
		wantErrText    string
		wantNilOnError bool
	}{
		{
			name:         "full first page requires another page",
			total:        3,
			metadataSize: 2,
			query:        "pageID=1&recPerPage=2",
			rows:         firstRow + secondRow,
			wantIDs:      []string{"1001", "1002"},
			wantErr:      ErrPaginationRequired,
		},
		{
			name:         "partial final page completes collection",
			total:        3,
			metadataSize: 2,
			query:        "pageID=2&recPerPage=2",
			rows:         secondRow,
			wantIDs:      []string{"1002"},
		},
		{
			name:         "constant total completes on short final page",
			total:        2,
			metadataSize: 100,
			query:        "pageID=2&recPerPage=100",
			rows:         secondRow,
			wantIDs:      []string{"1002"},
		},
		{
			name:         "page beyond total is cleanly complete",
			total:        2,
			metadataSize: 2,
			query:        "pageID=3&recPerPage=2",
			wantIDs:      []string{},
		},
		{
			name:           "incomplete middle page is an error",
			total:          5,
			metadataSize:   2,
			query:          "pageID=2&recPerPage=2",
			rows:           secondRow,
			wantErr:        ErrIncompletePage,
			wantErrText:    "page 2 expected 2 rows, got 1",
			wantNilOnError: true,
			wantIDs:        []string{},
		},
		{
			name:           "one row cannot fill an oversized first page",
			total:          2,
			metadataSize:   100,
			query:          "pageID=1&recPerPage=100",
			rows:           firstRow,
			wantErr:        ErrIncompletePage,
			wantErrText:    "page 1 expected 2 rows, got 1",
			wantNilOnError: true,
			wantIDs:        []string{},
		},
		{
			name:           "query page size drives expected rows",
			total:          5,
			metadataSize:   100,
			query:          "pageID=2&recPerPage=2",
			rows:           secondRow,
			wantErr:        ErrIncompletePage,
			wantErrText:    "page 2 expected 2 rows, got 1",
			wantNilOnError: true,
			wantIDs:        []string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := []byte(fmt.Sprintf(`<input id="recTotal" value="%d"><input id="recPerPage" value="%d"><table id="tasktable"><tbody>%s</tbody></table>`, tt.total, tt.metadataSize, tt.rows))
			items, err := ParseAssignedTasks(body, assignedTasksPageURL+"?"+tt.query)
			if tt.wantErr != nil && !errors.Is(err, tt.wantErr) {
				t.Fatalf("items = %#v, error = %v, want %v", items, err, tt.wantErr)
			}
			if tt.wantErr == nil && err != nil {
				t.Fatalf("ParseAssignedTasks: %v", err)
			}
			if tt.wantErrText != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErrText)) {
				t.Fatalf("error = %v, want text %q", err, tt.wantErrText)
			}
			if errors.Is(err, ErrIncompletePage) && errors.Is(err, ErrPaginationRequired) {
				t.Fatalf("error = %v, incomplete pages must not request another page", err)
			}
			if tt.wantNilOnError && items != nil {
				t.Fatalf("items = %#v, want nil for an incomplete page", items)
			}
			if tt.wantErr == nil && items == nil {
				t.Fatal("items = nil, want a non-nil slice on success")
			}
			gotIDs := make([]string, 0, len(items))
			for _, item := range items {
				gotIDs = append(gotIDs, item.ID)
			}
			if !reflect.DeepEqual(gotIDs, tt.wantIDs) {
				t.Fatalf("item IDs = %v, want %v", gotIDs, tt.wantIDs)
			}
		})
	}
}

func TestParseAssignedTasksRejectsInvalidPaginationQuery(t *testing.T) {
	body := []byte(`<input id="recTotal" value="2"><input id="recPerPage" value="100"><table id="tasktable"><tbody><tr data-id="1001"><td class="c-name"><a href="/biz/task-view-1001.html">分页查询测试</a></td><td class="c-status">wait</td><td class="c-project">示例项目</td><td class="c-lastEditedDate">2026-11-27</td></tr></tbody></table>`)
	tests := []struct {
		name  string
		query string
	}{
		{name: "zero page ID", query: "pageID=0&recPerPage=100"},
		{name: "negative page ID", query: "pageID=-1&recPerPage=100"},
		{name: "nonnumeric page ID", query: "pageID=abc&recPerPage=100"},
		{name: "empty page ID", query: "pageID=&recPerPage=100"},
		{name: "repeated page ID", query: "pageID=1&pageID=2&recPerPage=100"},
		{name: "overflowing page ID", query: "pageID=9223372036854775808&recPerPage=100"},
		{name: "zero page size", query: "pageID=1&recPerPage=0"},
		{name: "negative page size", query: "pageID=1&recPerPage=-1"},
		{name: "nonnumeric page size", query: "pageID=1&recPerPage=abc"},
		{name: "empty page size", query: "pageID=1&recPerPage="},
		{name: "repeated page size", query: "pageID=1&recPerPage=100&recPerPage=100"},
		{name: "overflowing page size", query: "pageID=1&recPerPage=9223372036854775808"},
		{name: "malformed query escape", query: "pageID=%zz&recPerPage=100"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			items, err := ParseAssignedTasks(body, assignedTasksPageURL+"?"+tt.query)
			if !errors.Is(err, ErrInvalidPagination) {
				t.Fatalf("items = %#v, error = %v, want ErrInvalidPagination", items, err)
			}
			if items != nil {
				t.Fatalf("items = %#v, want nil for invalid pagination", items)
			}
		})
	}
}

func TestHasMorePagesReadsPaginationMetadata(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		want    bool
		wantErr bool
	}{
		{name: "no metadata", body: `<table id="tasktable"></table>`, want: false},
		{name: "single page", body: `<input id="recTotal" value="1"><input id="recPerPage" value="20">`, want: false},
		{name: "more pages", body: `<input id="recTotal" value="21"><input id="recPerPage" value="20">`, want: true},
		{name: "class markers", body: `<span class="recTotal">41</span><span class="recPerPage">20</span>`, want: true},
		{name: "data attributes", body: `<table data-rec-total="2" data-rec-per-page="1"></table>`, want: true},
		{name: "dtable config", body: dtableAssignedPage(21, 20), want: true},
		{name: "partial metadata", body: `<input id="recTotal" value="2">`, wantErr: true},
		{name: "malformed metadata", body: `<input id="recTotal" value="many"><input id="recPerPage" value="20">`, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := HasMorePages([]byte(tt.body))
			if tt.wantErr {
				if !errors.Is(err, ErrUnexpectedStructure) {
					t.Fatalf("HasMorePages error = %v, want ErrUnexpectedStructure", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("HasMorePages: %v", err)
			}
			if got != tt.want {
				t.Fatalf("HasMorePages = %t, want %t", got, tt.want)
			}
		})
	}
}

func TestParseAssignedTasksCharacterEncodings(t *testing.T) {
	const markup = `<html><head><meta http-equiv="Content-Type" content="text/html; charset=GB18030"></head><body>
<table id="tasktable"><tbody><tr data-id="901">
<td class="c-name"><a href="/biz/task-view-901.html">编码测试任务</a></td>
<td class="c-status">wait</td><td class="c-project">示例项目</td>
<td class="c-lastEditedDate">2026-11-27</td></tr></tbody></table></body></html>`
	gb18030, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte(markup))
	if err != nil {
		t.Fatalf("encode GB18030 fixture: %v", err)
	}
	if utf8.Valid(gb18030) {
		t.Fatal("GB18030 fixture unexpectedly contains valid UTF-8")
	}
	items, err := ParseAssignedTasks(gb18030, assignedTasksPageURL)
	if err != nil {
		t.Fatalf("ParseAssignedTasks GB18030: %v", err)
	}
	if len(items) != 1 || items[0].Title != "编码测试任务" || items[0].Project != "示例项目" {
		t.Fatalf("items = %#v, want decoded GB18030 title and project", items)
	}
}

func TestParseAssignedTasksEncodingDetectionIsConservative(t *testing.T) {
	const rowTemplate = `<table id="tasktable"><tbody><tr data-id="902"><td class="c-name"><a href="/biz/task-view-902.html">%s</a></td><td class="c-status">wait</td><td class="c-project">示例项目</td><td class="c-lastEditedDate">2026-11-27</td></tr></tbody></table>`
	t.Run("valid UTF-8 wins over a stale declaration", func(t *testing.T) {
		body := []byte(`<meta charset="GB18030">` + strings.Replace(rowTemplate, "%s", "中文任务", 1))
		items, err := ParseAssignedTasks(body, assignedTasksPageURL)
		if err != nil {
			t.Fatalf("ParseAssignedTasks: %v", err)
		}
		if len(items) != 1 || items[0].Title != "中文任务" {
			t.Fatalf("items = %#v, want valid UTF-8 title", items)
		}
	})
	t.Run("undeclared invalid UTF-8 is rejected", func(t *testing.T) {
		body := append([]byte(strings.Replace(rowTemplate, "%s", "任务", 1)), 0xff)
		items, err := ParseAssignedTasks(body, assignedTasksPageURL)
		if !errors.Is(err, ErrUnexpectedStructure) {
			t.Fatalf("items = %#v, error = %v, want ErrUnexpectedStructure", items, err)
		}
	})
	t.Run("invalid GB18030 sequence is rejected", func(t *testing.T) {
		body := []byte(`<meta charset="GB18030">` + strings.Replace(rowTemplate, "%s", "任务", 1))
		body = bytes.Replace(body, []byte("任务"), []byte{0x81, 0x30}, 1)
		items, err := ParseAssignedTasks(body, assignedTasksPageURL)
		if !errors.Is(err, ErrUnexpectedStructure) {
			t.Fatalf("items = %#v, error = %v, want ErrUnexpectedStructure", items, err)
		}
	})
}

func TestParseAssignedRejectsUnknownStructure(t *testing.T) {
	tests := []struct {
		name  string
		body  string
		parse func([]byte, string) ([]domain.Item, error)
		url   string
	}{
		{name: "empty task response", body: "", parse: ParseAssignedTasks, url: assignedTasksPageURL},
		{name: "dashboard task response", body: `<html><body><h1>我的工作台</h1></body></html>`, parse: ParseAssignedTasks, url: assignedTasksPageURL},
		{name: "unrelated bug table", body: `<table><tbody><tr><td>unrelated data</td></tr></tbody></table>`, parse: ParseAssignedBugs, url: assignedBugsPageURL},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			items, err := tt.parse([]byte(tt.body), tt.url)
			if !errors.Is(err, ErrUnexpectedStructure) {
				t.Fatalf("items = %#v, error = %v, want ErrUnexpectedStructure", items, err)
			}
			if items != nil {
				t.Fatalf("items = %#v, want nil", items)
			}
		})
	}
}

// 企业版「我的 Bug」列表不显示状态列：有行时按行内线索推断，空表就是空列表。
func TestParseAssignedBugsLegacyWithoutStatusInfersStatus(t *testing.T) {
	body := []byte(`<table><thead><tr><th>Bug ID</th><th>Bug 标题</th><th>项目</th></tr></thead>
<tbody><tr><td>801</td><td><a href="/biz/bug-view-801.html">缺少状态的示例 Bug</a></td><td>示例项目</td></tr></tbody></table>`)
	items, err := ParseAssignedBugs(body, assignedBugsPageURL)
	if err != nil {
		t.Fatalf("ParseAssignedBugs: %v", err)
	}
	if len(items) != 1 || items[0].Status != "active" {
		t.Fatalf("items = %#v, want one active bug", items)
	}
}

func TestParseAssignedBugsEmptyLegacyTableWithoutStatusIsEmpty(t *testing.T) {
	body := []byte(`<table><thead><tr><th>Bug ID</th><th>Bug 标题</th><th>项目</th></tr></thead><tbody></tbody></table>`)
	items, err := ParseAssignedBugs(body, assignedBugsPageURL)
	if err != nil {
		t.Fatalf("ParseAssignedBugs: %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("items = %#v, want empty", items)
	}
}

func TestParseAssignedTasksRejectsInvalidDetailURLs(t *testing.T) {
	tests := []struct {
		name string
		href string
	}{
		{name: "malformed escape", href: `/biz/task-view-%zz.html`},
		{name: "external origin", href: `https://external.example.invalid/biz/task-view-701.html`},
		{name: "different port", href: `https://zentao.example.invalid:444/biz/task-view-701.html`},
		{name: "protocol relative external", href: `//external.example.invalid/biz/task-view-701.html`},
		{name: "wrong object type", href: `/biz/bug-view-701.html`},
		{name: "outside biz prefix", href: `/task-view-701.html`},
		{name: "javascript scheme", href: `javascript:/biz/task-view-701.html`},
		{name: "file scheme", href: `file:///biz/task-view-701.html`},
		{name: "zero ID", href: `/biz/task-view-0.html`},
		{name: "negative ID", href: `/biz/task-view--1.html`},
		{name: "nonnumeric ID", href: `/biz/task-view-abc.html`},
		{name: "signed ID", href: `/biz/task-view-+1.html`},
		{name: "overflowing ID", href: `/biz/task-view-18446744073709551616.html`},
		{name: "missing query ID", href: `/biz/task-view.html`},
		{name: "wrong query key", href: `/biz/task-view.html?bugID=701`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := []byte(`<table id="tasktable"><tbody><tr data-id="701">` +
				`<td class="c-name"><a href="` + tt.href + `">示例任务</a></td>` +
				`<td class="c-status">wait</td><td class="c-project">示例项目</td>` +
				`<td class="c-lastEditedDate">2026-11-27</td></tr></tbody></table>`)
			items, err := ParseAssignedTasks(body, assignedTasksPageURL)
			if !errors.Is(err, ErrInvalidDetailURL) {
				t.Fatalf("items = %#v, error = %v, want ErrInvalidDetailURL", items, err)
			}
			if items != nil {
				t.Fatalf("items = %#v, want nil", items)
			}
		})
	}
}

func TestParseAssignedTasksRejectsMissingFields(t *testing.T) {
	const row = `<tr data-id="601">
<td class="c-name"><a href="/biz/task-view-601.html">示例任务</a></td>
<td class="c-status">wait</td>
<td class="c-project">示例项目</td>
<td class="c-lastEditedDate">2026-11-27</td>
</tr>`
	tests := []struct {
		name   string
		remove string
	}{
		{name: "title", remove: `<td class="c-name"><a href="/biz/task-view-601.html">示例任务</a></td>`},
		{name: "project", remove: `<td class="c-project">示例项目</td>`},
		{name: "status", remove: `<td class="c-status">wait</td>`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := []byte(`<table id="tasktable"><tbody>` + strings.Replace(row, tt.remove, "", 1) + `</tbody></table>`)
			items, err := ParseAssignedTasks(body, assignedTasksPageURL)
			if err == nil {
				t.Fatalf("items = %#v, want an error for missing %s", items, tt.name)
			}
			if items != nil {
				t.Fatalf("items = %#v, want nil for missing %s", items, tt.name)
			}
		})
	}
}

// 企业版「我的任务」列表没有「最后编辑」列：缺更新时间只留空，不能整页失败。
func TestParseAssignedTasksAllowsMissingUpdated(t *testing.T) {
	const body = `<table id="tasktable"><tbody>
<tr data-id="601"><td class="c-name"><a href="/biz/task-view-601.html">示例任务</a></td>
<td class="c-status">wait</td><td class="c-project">示例项目</td></tr>
</tbody></table>`
	items, err := ParseAssignedTasks([]byte(body), assignedTasksPageURL)
	if err != nil {
		t.Fatalf("ParseAssignedTasks: %v", err)
	}
	if len(items) != 1 || items[0].ID != "601" || items[0].UpdatedAt != "" {
		t.Fatalf("items = %#v, want one row with empty updated time", items)
	}
}

func TestParseAssignedTasksRejectsDuplicateIDs(t *testing.T) {
	body := []byte(`<table id="tasktable"><tbody>
<tr data-id="501"><td class="c-name"><a href="/biz/task-view-501.html">重复任务一</a></td><td class="c-status">wait</td><td class="c-project">示例项目</td><td class="c-lastEditedDate">2026-11-27</td></tr>
<tr data-id="501"><td class="c-name"><a href="/biz/task-view-501.html">重复任务二</a></td><td class="c-status">doing</td><td class="c-project">示例项目</td><td class="c-lastEditedDate">2026-11-27</td></tr>
</tbody></table>`)
	items, err := ParseAssignedTasks(body, assignedTasksPageURL)
	if err == nil {
		t.Fatalf("items = %#v, want an error for duplicate IDs", items)
	}
	if items != nil {
		t.Fatalf("items = %#v, want nil on duplicate IDs", items)
	}
	if !errors.Is(err, ErrDuplicateItemID) {
		t.Fatalf("error = %v, want ErrDuplicateItemID", err)
	}
}

func TestParseAssignedEmptyRecognizedTables(t *testing.T) {
	tests := []struct {
		name  string
		body  string
		url   string
		parse func([]byte, string) ([]domain.Item, error)
	}{
		{
			name:  "modern tasks",
			body:  `<table id="tasktable"><tbody></tbody></table>`,
			url:   assignedTasksPageURL,
			parse: ParseAssignedTasks,
		},
		{
			name:  "modern bugs",
			body:  `<table id="bugList"></table>`,
			url:   assignedBugsPageURL,
			parse: ParseAssignedBugs,
		},
		{
			name:  "legacy tasks",
			body:  `<table><thead><tr><th>ID</th><th>Name</th><th>Status</th></tr></thead><tbody></tbody></table>`,
			url:   assignedTasksPageURL,
			parse: ParseAssignedTasks,
		},
		{
			name:  "legacy bugs",
			body:  `<table><thead><tr><th>Bug ID</th><th>Title</th><th>Status</th></tr></thead><tbody></tbody></table>`,
			url:   assignedBugsPageURL,
			parse: ParseAssignedBugs,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			items, err := tt.parse([]byte(tt.body), tt.url)
			if err != nil {
				t.Fatalf("parse empty table: %v", err)
			}
			if items == nil || len(items) != 0 {
				t.Fatalf("items = %#v, want a non-nil empty slice", items)
			}
		})
	}
}

func TestParseAssignedTasksRejectsLoginPage(t *testing.T) {
	body := readAssignedFixture(t, "login.html")
	items, err := ParseAssignedTasks(body, assignedTasksPageURL)
	if items != nil {
		t.Fatalf("items = %#v, want nil for a login page", items)
	}
	if !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("error = %v, want ErrSessionExpired", err)
	}
}

func readAssignedFixture(t *testing.T, name string) []byte {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return body
}

func TestParseMyWorkTasksWithoutUpdatedColumn(t *testing.T) {
	const body = `<table id='taskTable' class='table'>
<thead><tr><th class='c-id'>ID</th><th class='c-name'>任务名称</th><th class='c-project'>所属项目</th><th class='c-status'>状态</th></tr></thead>
<tbody id='myTaskList'><tr data-id='13236' data-status='wait'>
<td class='c-id'>13236</td>
<td class='c-name'><a href='/biz/task-view-13236.html'>示例待处理任务</a></td>
<td class='c-project'>示例项目</td><td class='c-project'>示例迭代</td>
<td class='c-status'><span class='status-task status-wait'>未开始</span></td>
</tr></tbody></table>`
	items, err := ParseMyWorkTasks([]byte(body), "http://zentao.example/biz/my-work-task.html")
	if err != nil {
		t.Fatalf("ParseMyWorkTasks: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("items = %d, want 1", len(items))
	}
	item := items[0]
	if item.ID != "13236" || item.Title != "示例待处理任务" || item.Project != "示例项目" || item.Status != "wait" || item.UpdatedAt != "" {
		t.Fatalf("item = %#v", item)
	}
}

// 22.7 的需求状态是 draft、reviewing、changing、active、closed：评审中、变更中
// 的需求在指派列表和「我的研发需求」里都算未完结，不能因为不认识状态码让
// 整页解析失败。
func TestParseStoriesKeepsReviewingAndChangingStatus(t *testing.T) {
	body := []byte(dtableAssignedPage(4, 4,
		`{"id":1,"title":"评审中的需求","status":"评审中","rawStatus":"reviewing","productName":"示例产品","product":9}`,
		`{"id":2,"title":"变更中的需求","status":"变更中","rawStatus":"changing","productName":"示例产品","product":9}`,
		`{"id":3,"title":"草稿","status":"草稿","rawStatus":"draft","productName":"示例产品","product":9}`,
		`{"id":4,"title":"已关闭","status":"已关闭","rawStatus":"closed","productName":"示例产品","product":9}`,
	))
	items, err := ParseAssignedStories(body, "https://zentao.example/biz/my-story-assignedTo-0-id_desc-4-100-1.html")
	if err != nil {
		t.Fatalf("ParseAssignedStories: %v", err)
	}
	want := []string{"reviewing", "changing", "draft"}
	if len(items) != len(want) {
		t.Fatalf("items = %#v, want the %d unfinished stories", items, len(want))
	}
	for index, status := range want {
		if items[index].Status != status {
			t.Fatalf("items[%d].Status = %q, want %q", index, items[index].Status, status)
		}
	}
}

// 企业版「我的 Bug」列表没有状态列：不能整页失败，已解决待验证的行靠
// 「关闭/激活」操作识别，其余按激活处理。
func TestParseMyWorkBugsWithoutStatusColumn(t *testing.T) {
	const body = `<table class="table has-sort-head table-fixed" id='bugList'>
<thead><tr>
<th class="c-id">ID</th><th class='c-severity'>级别</th><th class='c-pri'>P</th><th class='c-confirm'>确认</th>
<th>Bug标题</th><th class='c-product'>所属产品</th><th class='c-type'>类型</th>
<th class='c-user'>创建</th><th class='c-date text-center'>截止</th><th class='c-user'>解决</th>
<th class='c-resolution'>方案</th><th class='c-actions-5'>操作</th>
</tr></thead><tbody>
<tr>
<td class="c-id">74101</td><td><span class='label-severity' data-severity='3'></span></td>
<td><span class='label-pri label-pri-3'>3</span></td><td class="text-center"><span class='unconfirmed'>否</span></td>
<td class='text-left nobr'><a href='/biz/bug-view-74101.html'>待解决的 Bug</a></td>
<td class='text-left nobr'><a href='/biz/product-browse-35.html'>智慧停车云平台</a></td>
<td title="代码错误">代码错误</td><td>刘梦迪</td><td class="text-center"></td><td></td><td></td>
<td class='c-actions'><a href='/biz/bug-confirmBug-74101.html?onlybody=yes'>确认</a><a href='/biz/bug-resolve-74101.html?onlybody=yes'>解决</a></td>
</tr>
<tr>
<td class="c-id">74102</td><td><span class='label-severity' data-severity='3'></span></td>
<td><span class='label-pri label-pri-3'>3</span></td><td class="text-center"><span class='confirmed' title='是'>是</span></td>
<td class='text-left nobr'><a href='/biz/bug-view-74102.html'>待我验证的 Bug</a></td>
<td class='text-left nobr'><a href='/biz/product-browse-35.html'>智慧停车云平台</a></td>
<td title="代码错误">代码错误</td><td>刘梦迪</td><td class="text-center"></td><td>张三</td><td>已解决</td>
<td class='c-actions'><a href='/biz/bug-close-74102.html?onlybody=yes'>关闭</a><a href='/biz/bug-activate-74102.html?onlybody=yes'>激活</a></td>
</tr>
</tbody></table>`
	items, err := ParseMyWorkBugs([]byte(body), "http://zentao.example/biz/my-work-bug.html")
	if err != nil {
		t.Fatalf("ParseMyWorkBugs: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2", len(items))
	}
	if items[0].Status != "active" || items[0].Project != "智慧停车云平台" || items[0].UpdatedAt != "" {
		t.Fatalf("active row = %#v", items[0])
	}
	if items[1].Status != "resolved" {
		t.Fatalf("resolved row = %#v, want resolved status", items[1])
	}
}

// 部分版本的 Bug 列表行只带产品/项目编号、没有名称字段：不能因此丢行，
// 先用行里的名称，再用编号占位，最后记为未知项目。
func TestParseDtableFallsBackToProductAndProjectIDs(t *testing.T) {
	body := []byte(dtableAssignedPage(6, 20,
		`{"id":1,"title":"带名称","status":"active","productName":"示例产品","product":9}`,
		`{"id":2,"title":"只有产品编号","status":"active","product":12}`,
		`{"id":3,"title":"只有项目编号","status":"resolved","project":"7"}`,
		`{"id":4,"title":"什么都没有","status":"active","product":0}`,
		`{"id":5,"title":"字段本身就是名称","status":"active","product":"智慧停车"}`,
		`{"id":6,"title":"字段是带名称的对象","status":"active","execution":{"id":5,"name":"执行一"}}`,
	))
	got, err := ParseMyWorkBugs(body, "https://zentao.example.invalid/biz/my-work-bug.html")
	if err != nil {
		t.Fatalf("ParseMyWorkBugs: %v", err)
	}
	want := []string{"示例产品", "产品 #12", "项目 #7", "未知项目", "智慧停车", "执行一"}
	projects := make([]string, 0, len(got))
	for _, item := range got {
		projects = append(projects, item.Project)
	}
	if !reflect.DeepEqual(projects, want) {
		t.Fatalf("projects = %v, want %v", projects, want)
	}
}

// dtable 配置是 JS 对象字面量，列定义等处也可能出现 "data": [：第一个匹配
// 不一定是数据行，要找每行都带编号的那个数组。
func TestParseDtableSkipsDecoyDataArray(t *testing.T) {
	config := `{"cols":[{"name":"actions","data":[{"text":"编辑"}]},{"name":"id"}],` +
		`"data":[{"id":7,"title":"真正的行","status":"active","productName":"示例产品"}],` +
		`"recTotal":1,"recPerPage":20}`
	body := []byte(`<div zui-create-dtable="` + html.EscapeString(config) + `"></div>`)
	got, err := ParseMyWorkBugs(body, "https://zentao.example.invalid/biz/my-work-bug.html")
	if err != nil {
		t.Fatalf("ParseMyWorkBugs: %v", err)
	}
	if len(got) != 1 || got[0].ID != "7" {
		t.Fatalf("items = %#v, want only bug:7", got)
	}
}

// 行缺编号、缺标题、缺项目都是页面结构与预期不符：要带解析标记，界面才会
// 提示「解析失败」而不是「网络连接异常」。
func TestParseRowErrorsAreClassifiedAsParseFailures(t *testing.T) {
	pageURL := "https://zentao.example.invalid/biz/my-work-bug.html"
	tests := []struct {
		name string
		body string
	}{
		{name: "dtable row without id", body: dtableAssignedPage(1, 20, `{"title":"没有编号的行","status":"active"}`)},
		{name: "dtable row without title", body: dtableAssignedPage(1, 20, `{"id":5,"status":"active","productName":"示例产品"}`)},
		{
			name: "html row without project",
			body: `<input id="recTotal" value="1"><input id="recPerPage" value="20"><table id="bugList"><tbody>` +
				`<tr data-id="9"><td class="c-title"><a href="/biz/bug-view-9.html">缺少项目的 Bug</a></td><td class="c-status">active</td></tr>` +
				`</tbody></table>`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, parse := range []assignedPageParser{ParseAssignedBugs, ParseMyWorkBugs} {
				items, err := parse([]byte(tt.body), pageURL)
				if err == nil || !errors.Is(err, ErrUnexpectedStructure) {
					t.Fatalf("parse %s = %#v, %v, want a structure error", tt.name, items, err)
				}
			}
		})
	}
}

// 「我的 Bug」保留已解决的 Bug：它们被指回创建者验证，禅道把它们计入
// 「待处理」数量；指派列表仍只留未完结的。
func TestParseMyWorkBugsKeepsResolvedBugs(t *testing.T) {
	body := []byte(dtableAssignedPage(2, 20,
		`{"id":1,"title":"活跃 Bug","status":"active","productName":"示例产品","lastEditedDate":"2026-12-04 17:27:11"}`,
		`{"id":2,"title":"待我验证","status":"resolved","productName":"示例产品","lastEditedDate":"2026-12-04 18:00:00"}`,
	))
	pageURL := "https://zentao.example.invalid/biz/my-work-bug.html"
	got, err := ParseMyWorkBugs(body, pageURL)
	if err != nil {
		t.Fatalf("ParseMyWorkBugs: %v", err)
	}
	if len(got) != 2 || got[0].Status != "active" || got[1].Status != "resolved" {
		t.Fatalf("my-work bugs = %#v, want both statuses", got)
	}
	if assigned, err := ParseAssignedBugs(body, pageURL); err != nil || len(assigned) != 1 || assigned[0].ID != "1" {
		t.Fatalf("assigned bugs = %#v, %v, want only the active one", assigned, err)
	}
}
