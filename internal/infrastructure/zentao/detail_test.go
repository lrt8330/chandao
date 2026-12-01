package zentao

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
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
	detail, err := ParseItemDetail([]byte(body), "https://zentao.example/biz/index.php?m=task&f=view&taskID=7")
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
	detail, err := ParseItemDetail([]byte(body), "https://zentao.example/biz/story-view-2339.html")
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
