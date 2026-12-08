package zentao

import (
	"html"
	"strings"
	"testing"

	"chandao/zentaotray/internal/domain"
)

// bizBugDetail 是企业版（biz 主题）Bug 详情页的精简夹具：正文、历史记录
// （含「添加备注」写的说明）、侧栏页签，结构与 192.168.2.225 上的真实页面一致。
const bizBugDetail = `<html><body>
<div id="mainContent" class="main-row">
  <div class="main-col col-8">
    <div class="cell">
      <div class="detail">
        <div class="detail-title">重现步骤</div>
        <div class="detail-content article-content">
          <p class="stepTitle">[步骤]</p>
          <img src="/biz/file-read-127391.png" alt="" />
          <p class="stepTitle">[结果]</p>
          <p class="stepTitle">[期望]</p>
        </div>
      </div>
    </div>
    <div class="cell"><div class="detail histories" id="actionbox">
      <div class="detail-title">历史记录</div>
      <div class="detail-content">
        <ol class="histories-list">
          <li value="1">2026-12-07 09:35:21, 由 <strong>刘梦迪</strong> 创建。</li>
          <li value="2">2026-12-08 10:41:40, 由 <strong>刘梦迪</strong> 激活。
            <button type="button" class="btn btn-expand">切换显示</button>
            <div class="history-changes" id="changeBox4">
              修改了 <strong><i>Bug状态</i></strong>，旧值为 "resolved"，新值为 "active"。<br />
              修改了 <strong><i>解决方案</i></strong>，区别为：
              <blockquote class="textdiff">001- <del>fixed</del><br />001+ <ins></ins></blockquote>
              <blockquote class="original">001- <del>fixed</del><br />001+ <ins></ins></blockquote>
            </div>
            <div class="article-content comment">
              <div class="comment-content"><p>新包上，从我的—发票记录进去，点击开票记录查看，还是一样的</p>
              <p><img src="/biz/file-read-127470.png" alt="" /></p></div>
            </div>
          </li>
        </ol>
      </div>
    </div></div>
    <div class="main-actions"><a href="/biz/my-bug-assignedTo-0-16-10-1.html" class="btn">返回</a>
      <a href="/biz/bug-resolve-74131.html" class="btn">解决</a></div>
  </div>
  <div class="side-col col-4">
    <div class="cell"><div class="tabs">
      <ul class="nav nav-tabs"><li class="active"><a href="#legendBasic" data-toggle="tab">基本信息</a></li></ul>
      <div class="tab-content">
        <div class="tab-pane active" id="legendBasic">
          <table class="table table-data"><tbody>
            <tr><th>所属产品</th><td>智慧停车云平台</td></tr>
            <tr><th>Bug状态</th><td><span class="status-bug status-active">激活</span></td></tr>
            <tr><th>优先级</th><td>3</td></tr>
          </tbody></table>
        </div>
      </div>
    </div></div>
  </div>
</div>
</body></html>`

func TestParseBizDetailSplitsBodyHistoryAndSide(t *testing.T) {
	detail, err := ParseItemDetail([]byte(bizBugDetail), "http://zentao.example/biz/bug-view-74131.html", domain.ItemBug, "74131")
	if err != nil {
		t.Fatal(err)
	}
	// 正文只有描述，不能把历史记录、侧栏字段和操作栏一起塞进来。
	if !strings.Contains(detail.Main, "[步骤]") {
		t.Fatalf("main = %q", detail.Main)
	}
	for _, unwanted := range []string{"历史记录", "修改了", "新包上", "返回", "Bug状态"} {
		if strings.Contains(detail.Main, unwanted) {
			t.Fatalf("main leaked %q: %q", unwanted, detail.Main)
		}
	}
	// 「添加备注」写的内容必须进 History，测试正是靠它说明重新激活的原因。
	joined := strings.Join(detail.History, "\n")
	if !strings.Contains(joined, "新包上，从我的—发票记录进去") {
		t.Fatalf("history missing comment: %#v", detail.History)
	}
	if !strings.Contains(joined, "由 刘梦迪 激活") || !strings.Contains(joined, "新值为 \"active\"") {
		t.Fatalf("history missing action or changes: %#v", detail.History)
	}
	// 字段变化的「文本格式 / 原始格式」只留一份。
	if count := strings.Count(joined, "001- fixed"); count != 1 {
		t.Fatalf("history changes duplicated %d times: %#v", count, detail.History)
	}
	if detail.Status != "active" {
		t.Fatalf("status = %q", detail.Status)
	}
	if len(detail.Sections) == 0 || detail.Sections[0].Title != "基本信息" {
		t.Fatalf("sections = %#v", detail.Sections)
	}
	if detail.Sections[0].Fields[0].Label != "所属产品" || detail.Sections[0].Fields[0].Value != "智慧停车云平台" {
		t.Fatalf("fields = %#v", detail.Sections[0].Fields)
	}
	// 备注里的截图也要收集，写报告时要用。
	found := false
	for _, image := range detail.Images {
		if strings.HasSuffix(image, "file-read-127470.png") {
			found = true
		}
	}
	if !found {
		t.Fatalf("images = %#v", detail.Images)
	}
}

// zin 布局（22.7 开源/普通版）不能因为企业版分支受影响：没有 main-col 时
// 仍走 detail-main + zui-create-historyPanel。
func TestParseZinDetailStillUsesHistoryPanel(t *testing.T) {
	config := `{"objectID":7,"objectType":"task","actions":[{"content":"2026-11-29 10:00, 由 <strong>tester</strong> 更新","comment":"<p>补充说明</p>"}]}`
	body := `<div id="mainContent"><div class="detail-main"><p>正文</p>
<div zui-key="historyWrapper"><div zui-create-historyPanel="` + html.EscapeString(config) + `"></div></div></div>
<div class="detail-side"><table><tr><th>状态</th><td>doing</td></tr></table></div></div>`
	detail, err := ParseItemDetail([]byte(body), "http://zentao.example/biz/task-view-7.html", domain.ItemTask, "7")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(detail.Main, "正文") || strings.Contains(detail.Main, "历史") {
		t.Fatalf("main = %q", detail.Main)
	}
	if !strings.Contains(strings.Join(detail.History, "\n"), "补充说明") {
		t.Fatalf("history = %#v", detail.History)
	}
}
