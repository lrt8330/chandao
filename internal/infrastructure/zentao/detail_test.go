package zentao

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"chandao/zentaotray/internal/domain"
)

func TestParseItemDetailExtractsContentImagesHistoryAndAttachments(t *testing.T) {
	config := `{"objectID":7,"objectType":"task","actions":[{"content":"2026-11-29 10:00, 由 <strong>tester</strong> 更新","comment":"<p>补充说明</p>","files":[{"id":7,"title":"需求文档.txt","size":"12"}]}],"fileUrl":"/biz/index.php?m=file&f=download&fileID={id}&zentaosid=secret-session","fileActions":function(file){return getFileActions(file)}}`
	body := fmt.Sprintf(`<div id="mainContent">
<div class="detail-main">
  <div class="detail-sections"><div class="detail-section">
    <div class="detail-section-title">任务描述</div>
    <div class="article"><p>Hello <strong>world</strong></p><img src="/biz/data/upload/diagram.png" alt="架构图"></div>
    <a href="/biz/index.php?m=file&amp;f=download&amp;fileID=7&amp;zentaosid=secret-session">需求文档.txt</a>
  </div></div>
  <div zui-key="historyWrapper"><div zui-create-historyPanel="%s"></div></div>
</div>
<div class="detail-side"><table><tr><th>状态</th><td>doing</td></tr></table></div>
</div>`, html.EscapeString(config))
	detail, err := ParseItemDetail([]byte(body), "https://zentao.example/biz/index.php?m=task&f=view&taskID=7", domain.ItemTask, "7")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(detail.Main, "Hello world") || !strings.Contains(detail.Main, "任务描述") {
		t.Fatalf("main = %q", detail.Main)
	}
	if !strings.Contains(detail.Side, "状态") || !strings.Contains(detail.Side, "doing") {
		t.Fatalf("side = %q", detail.Side)
	}
	if len(detail.History) != 2 || !strings.Contains(strings.Join(detail.History, "\n"), "补充说明") {
		t.Fatalf("history = %#v", detail.History)
	}
	if len(detail.Images) != 1 || detail.Images[0] != "https://zentao.example/biz/data/upload/diagram.png" {
		t.Fatalf("images = %#v", detail.Images)
	}
	if len(detail.Attachments) != 1 || detail.Attachments[0].Name != "需求文档.txt" {
		t.Fatalf("attachments = %#v", detail.Attachments)
	}
	if strings.Contains(detail.Attachments[0].URL, "zentaosid") || !strings.Contains(detail.Attachments[0].URL, "fileID=7") {
		t.Fatalf("attachment URL leaked session or lost id: %q", detail.Attachments[0].URL)
	}
	if strings.Contains(detail.Main, "secret-session") {
		t.Fatalf("main content leaked session id: %q", detail.Main)
	}
}

func TestServiceFetchItemDetailUsesIndexRouteForStandardEdition(t *testing.T) {
	var path string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.RequestURI()
		fmt.Fprint(w, `<div id="mainContent"><div class="detail-main"><div class="article">普通版正文</div></div></div>`)
	}))
	defer server.Close()
	client, err := New(server.URL+"/biz/", "tester", "secret")
	if err != nil {
		t.Fatal(err)
	}
	client.Edition = EditionStandard
	detail, err := NewService(client).FetchItemDetail(context.Background(), domain.ItemStory, "8")
	if err != nil {
		t.Fatal(err)
	}
	if path != "/biz/index.php?m=story&f=view&storyID=8" || !strings.Contains(detail.Main, "普通版正文") {
		t.Fatalf("path = %q, detail = %#v", path, detail)
	}
}

func TestServiceFetchItemDetailUsesValidatedWebRoute(t *testing.T) {
	var path string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.RequestURI()
		fmt.Fprint(w, `<div id="mainContent"><div class="detail-main"><div class="article">完整正文</div></div><div class="detail-side">字段</div></div>`)
	}))
	defer server.Close()
	client, err := New(server.URL+"/biz/", "tester", "secret")
	if err != nil {
		t.Fatal(err)
	}
	detail, err := NewService(client).FetchItemDetail(context.Background(), domain.ItemBug, "312124")
	if err != nil {
		t.Fatal(err)
	}
	if path != "/biz/bug-view-312124.html" || !strings.Contains(detail.Main, "完整正文") {
		t.Fatalf("path = %q, detail = %#v", path, detail)
	}
	if _, err := NewService(client).FetchItemDetail(context.Background(), domain.ItemTask, "1 OR 1=1"); err == nil {
		t.Fatal("invalid item id was accepted")
	}
}

// 详情正文里不要出现导航链接：「返回」指向的是带应用翻页参数的列表页，
// 本页锚点（#legendBasicInfo）也只是站内跳转，两者对读者都没有价值。
func TestParseItemDetailDropsNavigationLinks(t *testing.T) {
	body := `<div id="mainContent"><div class="detail-main">
<div class="detail-actions">
  <a href="/biz/my-story-type=assignedTo-id_desc-2273-10-1.html">返回</a>
</div>
<ul class="legend">
  <li><a href="/biz/story-view-2339.html#legendBasicInfo">基本信息</a></li>
  <li><a href="/biz/story-view-2339.html#legendLifeTime">需求的一生</a></li>
</ul>
<div class="article">
  <p>正文提到 <a href="/biz/story-view-2243.html">另一条需求</a>，也提到
  <a href="https://example.com/doc">外部文档</a>。</p>
</div>
</div></div>`
	detail, err := ParseItemDetail([]byte(body), "https://zentao.example/biz/story-view-2339.html", domain.ItemStory, "2339")
	if err != nil {
		t.Fatal(err)
	}
	main := detail.Main
	for _, unwanted := range []string{"返回", "my-story-type=assignedTo", "recPerPage", "基本信息", "需求的一生", "#legendBasicInfo", "#legendLifeTime"} {
		if strings.Contains(main, unwanted) {
			t.Fatalf("main should not contain %q:\n%s", unwanted, main)
		}
	}
	// 正文里真正指向别的事项/外部的链接必须保留，且带绝对地址。
	for _, want := range []string{"另一条需求 (https://zentao.example/biz/story-view-2243.html)", "外部文档 (https://example.com/doc)"} {
		if !strings.Contains(main, want) {
			t.Fatalf("main missing %q:/n%s", want, main)
		}
	}
}

// 详情页操作栏的地址是禅道按权限与状态生成的：任务指派带执行编号、需求的
// 评审带来源与需求类型。只认该事项自己的支持操作；查看、删除、别的编号、
// 别的对象与别的模块路径都不收。
func TestParseItemDetailCollectsActionLinks(t *testing.T) {
	for _, tc := range []struct {
		name, body, pageURL string
		itemType            domain.ItemType
		id                  string
		want                map[string]string
	}{
		{
			name:     "企业版伪静态，链接写在 href、data-url 与页面脚本里",
			itemType: domain.ItemTask,
			id:       "108",
			body: `<div id="mainContent"><div class="detail-main"><div class="article">正文</div></div>
			<div class="detail-actions">
			  <a class="btn" href="/biz/task-assignTo-57-108.html">指派</a>
			  <a class="btn" href="/biz/task-start-108.html" data-toggle="modal">开始</a>
			  <a class="btn" data-url="&quot;/biz/task-recordWorkhour-108.html&quot;">记录工时</a>
			  <a class="btn" href="/biz/task-view-108.html">查看</a>
			  <a class="btn" href="/biz/task-delete-108.html">删除</a>
			  <a class="btn" href="/biz/task-assignTo-57-109.html">别的任务</a>
			  <a class="btn" href="/biz/story-edit-108.html">别的对象</a>
			</div>
			<a href="/biz/my-task-type=assignedTo-0-id_desc-2273-10-1.html">返回</a>
			<script>var pageConfig = {"actions":[{"url":"\/biz\/task-finish-108.html?onlybody=yes"}]};</script>
			</div>`,
			pageURL: "https://zentao.example/biz/task-view-108.html",
			want: map[string]string{
				"assignTo":       "task-assignTo-57-108.html",
				"start":          "task-start-108.html",
				"recordWorkhour": "task-recordWorkhour-108.html",
				"finish":         "task-finish-108.html",
			},
		},
		{
			// 普通版按位置绑定参数，查询串保持页面里原来的顺序（禅道自己把编号放在
			// m、f 之后）。
			name:     "普通版查询串，保持原来的顺序",
			itemType: domain.ItemTask,
			id:       "108",
			body: `<div id="mainContent"><div class="detail-main"><div class="article">正文</div>
			<a href="/biz/index.php?m=task&amp;f=assignTo&amp;execution=57&amp;taskID=108">指派</a>
			<a href="/biz/index.php?m=task&amp;f=start&amp;taskID=108">开始</a>
			<a href="/biz/index.php?m=file&amp;f=download&amp;fileID=108">附件</a>
			</div></div>`,
			pageURL: "https://zentao.example/biz/index.php?m=task&f=view&taskID=108",
			want: map[string]string{
				"assignTo": "index.php?m=task&f=assignTo&execution=57&taskID=108",
				"start":    "index.php?m=task&f=start&taskID=108",
			},
		},
		{
			// 22.7 普通版详情页里需求的操作链接：需求编号之后是来源、看板分组、
			// 需求类型。实机核对过，顺序打乱后评审页报「暂时没有研发需求」。
			name:     "普通版需求的操作链接，编号后面跟着来源与需求类型",
			itemType: domain.ItemStory,
			id:       "2340",
			body: `<div id="mainContent"><div class="detail-main"><div class="article">正文</div>
			<a href="/biz/index.php?m=story&amp;f=review&amp;storyID=2340&amp;from=my&amp;storyType=story">评审</a>
			<a href="/biz/index.php?m=story&amp;f=assignTo&amp;storyID=2340&amp;kanbanGroup=default&amp;from=&amp;storyType=story">指派</a>
			<a href="/biz/index.php?m=story&amp;f=close&amp;storyID=2340&amp;from=&amp;storyType=story">关闭</a>
			<a href="/biz/index.php?m=story&amp;f=recall&amp;storyID=2340&amp;from=view&amp;confirm=no&amp;storyType=story">撤回</a>
			</div></div>`,
			pageURL: "https://zentao.example/biz/index.php?m=story&f=view&storyID=2340&storyType=story",
			want: map[string]string{
				"review":   "index.php?m=story&f=review&storyID=2340&from=my&storyType=story",
				"assignTo": "index.php?m=story&f=assignTo&storyID=2340&kanbanGroup=default&from=&storyType=story",
				"close":    "index.php?m=story&f=close&storyID=2340&from=&storyType=story",
				// 撤销评审是请求即执行的链接：原样收下，执行时再把 confirm 换成 yes。
				"recall": "index.php?m=story&f=recall&storyID=2340&from=view&confirm=no&storyType=story",
			},
		},
		{
			name:     "需求的评审带来源与需求类型，撤销评审也收",
			itemType: domain.ItemStory,
			id:       "2340",
			body: `<div id="mainContent"><div class="detail-main"><div class="article">正文</div>
			<a class="btn" href="/biz/story-review-2340-product-requirement.html">评审</a>
			<a class="btn" href="/biz/story-assignTo-2340-default--requirement.html">指派</a>
			<a class="btn" href="/biz/story-close-2340--requirement.html">关闭</a>
			<a class="btn" href="/biz/story-recall-2340-view-no-requirement.html">撤回</a>
			</div></div>`,
			pageURL: "https://zentao.example/biz/story-view-2340-requirement.html",
			want: map[string]string{
				"review":   "story-review-2340-product-requirement.html",
				"assignTo": "story-assignTo-2340-default--requirement.html",
				"close":    "story-close-2340--requirement.html",
				"recall":   "story-recall-2340-view-no-requirement.html",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			detail, err := ParseItemDetail([]byte(tc.body), tc.pageURL, tc.itemType, tc.id)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(detail.ActionLinks, tc.want) {
				t.Fatalf("action links = %#v, want %#v", detail.ActionLinks, tc.want)
			}
		})
	}
}

// 页面里没有操作栏（读不到或结构变了）时不报错，详情照常解析，操作链接为空。
func TestParseItemDetailWithoutActionLinks(t *testing.T) {
	body := `<div id="mainContent"><div class="detail-main"><div class="article">正文</div></div></div>`
	detail, err := ParseItemDetail([]byte(body), "https://zentao.example/biz/bug-view-312130.html", domain.ItemBug, "312130")
	if err != nil {
		t.Fatal(err)
	}
	if detail.ActionLinks != nil || !strings.Contains(detail.Main, "正文") {
		t.Fatalf("detail = %#v", detail)
	}
}

// 按编号打开的事项没有列表行：标题、状态码和地址都从详情页读。22.7 把标题
// 渲染在 .entity-title-text 里，状态渲染成 status-<状态码> 的类名；正文里
// 关联记录（子任务表格）的状态排在前面，取的是侧栏「基本信息」里那个。
func TestParseItemDetailReadsTitleStatusAndURL(t *testing.T) {
	body := `<!DOCTYPE html><html><head><title>BUG #108 登录后白屏 - 示例产品 - 禅道</title></head><body><div id="mainContent">
<div class="detail-header row gap-2 items-center flex-none">
  <div class="entity-title min-w-0 row items-center gap-2">
    <span class="label label-id gray-300-outline size-sm rounded-full flex-none ml-1">108</span>
    <span class="entity-title-text text-lg font-bold" title="登录后白屏">登录后白屏</span>
  </div>
</div>
<div class="detail-main"><div class="detail-section"><table><tr><td><span class="status-doing">进行中</span></td></tr></table></div></div>
<div class="detail-side"><div class="side-col"><span class="bug-status status-resolved">已解决</span></div></div>
</div></body></html>`
	pageURL := "https://zentao.example/biz/bug-view-108.html"
	detail, err := ParseItemDetail([]byte(body), pageURL, domain.ItemBug, "108")
	if err != nil {
		t.Fatal(err)
	}
	if detail.Title != "登录后白屏" || detail.Status != "resolved" || detail.URL != pageURL {
		t.Fatalf("title = %q, status = %q, url = %q", detail.Title, detail.Status, detail.URL)
	}

	// 头部读不到时标题退回页面 <title>；页面上没有本类事项的状态类名时状态留空。
	bare := `<html><head><title>TASK#57 分页验证任务 / 示例执行</title></head><body><div id="mainContent">
<div class="detail-main"><span class="status-active">别的类型的状态</span></div></div></body></html>`
	detail, err = ParseItemDetail([]byte(bare), "https://zentao.example/biz/task-view-57.html", domain.ItemTask, "57")
	if err != nil {
		t.Fatal(err)
	}
	if detail.Title != "TASK#57 分页验证任务 / 示例执行" || detail.Status != "" {
		t.Fatalf("title = %q, status = %q", detail.Title, detail.Status)
	}

	// 侧栏里没有状态类名时才到正文里找。
	mainOnly := strings.Replace(strings.Replace(body, `class="bug-status status-resolved"`, `class="bug-status"`, 1), `status-resolved">已解决`, `">已解决`, 1)
	detail, err = ParseItemDetail([]byte(mainOnly), pageURL, domain.ItemBug, "108")
	if err != nil {
		t.Fatal(err)
	}
	if detail.Status != "" {
		t.Fatalf("status = %q, want none when only another type's status class is on the page", detail.Status)
	}
}

// 事项不存在或没有权限时，禅道 22.7 的 view() 不渲染页面：或回一段 JSON
// 提示，或只回一句 alert 脚本加跳转（开源版 22.7 实机）。按「找不到」报，
// 不能混进「页面结构变了」的解析失败。
func TestServiceFetchItemDetailReportsMissingItem(t *testing.T) {
	for _, reply := range []string{
		`{"result":"success","load":{"alert":"访问的对象不存在","locate":"\/qa\/index.html"}}`,
		`{"result":"fail","message":"你无权访问该执行","locate":"\/execution\/all.html"}`,
		"<html><meta charset='utf-8'/><style>body{background:white}</style><script>window.alert('抱歉，您访问的对象不存在！')\n</script>\n" +
			"<html><meta charset='utf-8'/><style>body{background:white}</style><script>self.location='/biz/index.php?m=execution&f=all';\n</script>\n",
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, reply)
		}))
		client, err := New(server.URL+"/biz/", "tester", "secret")
		if err != nil {
			t.Fatal(err)
		}
		_, err = NewService(client).FetchItemDetail(context.Background(), domain.ItemTask, "99999")
		server.Close()
		if !errors.Is(err, ErrItemNotFound) {
			t.Fatalf("FetchItemDetail() error = %v, want ErrItemNotFound", err)
		}
		if errors.Is(err, ErrParse) || errors.Is(err, ErrUnexpectedStructure) {
			t.Fatalf("missing item was reported as a parse failure: %v", err)
		}
	}
}
