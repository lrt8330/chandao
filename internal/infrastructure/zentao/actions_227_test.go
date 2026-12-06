package zentao

import (
	"errors"
	"net/url"
	"strings"
	"testing"

	"chandao/zentaotray/internal/domain"
	"golang.org/x/net/html"
)

// 2026-12-06 实机（本地普通版 22.7）：任务「完成」被拒绝时，禅道的 message 是
// 按字段分组的对象。按字符串读会失败，一次明确的拒绝就被归成「结果未知」，
// 界面会让用户去刷新核实。
func TestActionResultKeepsStructuredRejections(t *testing.T) {
	body := []byte(`{"result":"fail","message":{"currentConsumed":["总计消耗为0时不能完成任务，请填写本次消耗工时"]}}`)
	if got := actionResult(body); got != actionRejected {
		t.Fatalf("actionResult = %v, want actionRejected", got)
	}
	_, err := (&Client{}).submitted(nil, body, nil)
	if !errors.Is(err, ErrActionRejected) {
		t.Fatalf("submitted error = %v, want ErrActionRejected", err)
	}
	if errors.Is(err, ErrActionOutcomeUnknown) {
		t.Fatalf("a rejection must not be reported as an unknown outcome: %v", err)
	}
	if detail := ActionRejectDetail(err); detail != "总计消耗为0时不能完成任务，请填写本次消耗工时" {
		t.Fatalf("ActionRejectDetail = %q", detail)
	}
	if detail := ActionRejectDetail(ErrActionRejected); detail != "" {
		t.Fatalf("bare sentinel should carry no detail, got %q", detail)
	}
}

func TestActionRejectDetail(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"plain message", `{"result":"fail","message":"任务状态已变化"}`, "任务状态已变化"},
		{"several lines", `{"result":"fail","message":["标题不能为空","预计工时不能为空"]}`, "标题不能为空；预计工时不能为空"},
		{"field groups are flattened in field order", `{"result":"fail","message":{"estimate":["预计工时不能为空"],"title":["标题不能为空"]}}`, "预计工时不能为空；标题不能为空"},
		{"duplicates collapse", `{"result":"fail","message":["重复","重复"]}`, "重复"},
		{"markup is stripped", `{"result":"fail","message":"<p>请填写<a href='#'>备注</a></p>"}`, "请填写备注"},
		{"html alert", `<html><body><div class="alert alert-danger">请填写预计工时</div></body></html>`, "请填写预计工时"},
		{"no message", `{"result":"fail"}`, ""},
		{"success carries no detail", `{"result":"success","message":"保存成功"}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := actionRejectDetail([]byte(tc.body)); got != tc.want {
				t.Fatalf("actionRejectDetail = %q, want %q", got, tc.want)
			}
		})
	}
	if got := actionRejectDetail([]byte(`{"result":"fail","message":"` + strings.Repeat("长", 260) + `"}`)); []rune(got)[len([]rune(got))-1] != '…' {
		t.Fatalf("long detail should be cut, got %d runes", len([]rune(got)))
	}
}

// 任务的「记录工时」是 ZUI 批量表单：静态页面里的字段名不带 []，浏览器提交
// 时由脚本加上，禅道按基准字段 date[] 的行数逐行读。照静态页面提交，禅道
// 一行都读不到，却返回「保存成功」。
func TestBatchFormFieldsArePostedAsArrays(t *testing.T) {
	page := `<html><body>
<form class="form load-indicator form-ajax no-morph form-batch" id="zin_task_recordworkhour_28_formBatch" action="/biz/index.php?m=task&amp;f=recordWorkhour&amp;taskID=28" method="post" zui-create zui-create-ajaxForm zui-create-batchForm="{&quot;maxRows&quot;:9999,&quot;mode&quot;:&quot;add&quot;,&quot;minRows&quot;:3}">
  <div class="form-group" data-name="date" position="basic" group="工时信息">
    <div zui-create zui-create-datepicker='{"name":"date","required":false,"defaultValue":"2026-12-06"}'></div>
  </div>
  <div class="form-group" data-name="work" position="basic" group="工时信息">
    <textarea class="form-control" rows="10" name="work" id="work"></textarea>
  </div>
  <div class="form-group" data-name="consumed" position="basic" group="工时信息">
    <input class="form-control is-required" type="inputControl" autocomplete="off" suffix="h" name="consumed" id="consumed" />
  </div>
  <div class="form-group" data-name="left" position="basic" group="工时信息">
    <input class="form-control is-required" type="inputControl" autocomplete="off" suffix="h" name="left" id="left" />
  </div>
</form></body></html>`

	form, err := ParseActionForm([]byte(page), "task", "https://zentao.example/biz/index.php?m=task&f=recordWorkhour&taskID=28", "https://zentao.example/biz/")
	if err != nil {
		t.Fatalf("ParseActionForm: %v", err)
	}
	want := url.Values{"date[]": {"2026-12-06"}, "work[]": {""}, "consumed[]": {""}, "left[]": {""}}
	if len(form.Fields) != len(want) {
		t.Fatalf("fields = %v, want %v", form.Fields, want)
	}
	for name, values := range want {
		if got := form.Fields[name]; len(got) != 1 || got[0] != values[0] {
			t.Fatalf("field %q = %v, want %v", name, got, values)
		}
	}

	fields, err := ParseActionFields([]byte(page), "task")
	if err != nil {
		t.Fatalf("ParseActionFields: %v", err)
	}
	var names []string
	for _, field := range fields {
		names = append(names, field.Name)
	}
	if strings.Join(names, ",") != "date[],work[],consumed[],left[]" {
		t.Fatalf("field names = %v", names)
	}
	// 用户改过的值按带 [] 的名字覆盖，页面预填值与覆盖值用同一套名字。
	values, err := actionFormValues(form, url.Values{"consumed[]": {"0.5"}, "left[]": {"0.5"}})
	if err != nil {
		t.Fatal(err)
	}
	if values.Get("consumed[]") != "0.5" || values.Get("left[]") != "0.5" || values.Get("date[]") != "2026-12-06" {
		t.Fatalf("merged values = %v", values)
	}
}

// 普通表单不受影响：名字保持原样，已经带 [] 的不重复加。
func TestBatchFieldName(t *testing.T) {
	doc, err := html.Parse(strings.NewReader(`<form class="form-ajax"><input name="title"></form><form class="form-batch"><input name="consumed"></form>`))
	if err != nil {
		t.Fatal(err)
	}
	forms := map[bool]bool{}
	walkHTMLElements(doc, func(node *html.Node) {
		if node.Data == "form" {
			forms[isBatchForm(node)] = true
		}
	})
	if len(forms) != 2 {
		t.Fatalf("isBatchForm should tell the two forms apart: %v", forms)
	}
	if batchFieldName("consumed", true) != "consumed[]" || batchFieldName("consumed[]", true) != "consumed[]" ||
		batchFieldName("consumed", false) != "consumed" || batchFieldName("", true) != "" {
		t.Fatalf("batchFieldName misbehaves")
	}
}

// 需求的变更、新建页有两个提交按钮，各带 data-status（22.7 实机）：
//
//	<button class="toolbar-item primary btn" data-status="active" type="submit"><span class="text">保存</span></button>
//	<button class="toolbar-item secondary btn" data-status="draft" type="submit"><span class="text">保存暂不提交</span></button>
//
// 页面脚本按点中的按钮改写隐藏的 status 再提交，所以要知道表单有哪些提交
// 按钮、点的是哪一个。普通提交按钮不改变提交内容，不收。
func TestParseActionFormCollectsStatusSubmits(t *testing.T) {
	page := `<html><body>
<form method="post" action="index.php?m=story&amp;f=change&amp;storyID=9">
  <input type="hidden" name="status" value="active">
  <button class="btn" type="submit">保存</button>
  <button class="primary btn" data-status=" active " type="submit"><span class="text"> 保存 </span></button>
  <button class="secondary btn" data-status="draft" type="button">不算</button>
  <button class="secondary btn" data-status="draft" type="submit"><span class="text">保存暂不提交</span></button>
  <input type="submit" data-status="later" value="存为草稿">
</form></body></html>`
	form, err := ParseActionForm([]byte(page), "story", "http://zentao.example/biz/index.php?m=story&f=change&storyID=9", "http://zentao.example/biz/")
	if err != nil {
		t.Fatalf("ParseActionForm: %v", err)
	}
	want := []domain.ActionSubmit{{Label: "保存", Status: "active"}, {Label: "保存暂不提交", Status: "draft"}, {Label: "存为草稿", Status: "later"}}
	if len(form.Submits) != len(want) {
		t.Fatalf("submits = %#v, want %#v", form.Submits, want)
	}
	for index := range want {
		if form.Submits[index] != want[index] {
			t.Fatalf("submits[%d] = %#v, want %#v", index, form.Submits[index], want[index])
		}
	}
	_, submits, err := parseActionFields([]byte(page), "story")
	if err != nil {
		t.Fatalf("parseActionFields: %v", err)
	}
	if len(submits) != len(want) {
		t.Fatalf("parseActionFields submits = %#v, want %#v", submits, want)
	}

	plain, err := ParseActionForm([]byte(resolveFormPage), "bug", "http://zentao.example/biz/index.php?m=bug&f=resolve&bugID=312124", "http://zentao.example/biz/")
	if err != nil {
		t.Fatalf("ParseActionForm(resolve): %v", err)
	}
	if len(plain.Submits) != 0 {
		t.Fatalf("a form without status buttons reports submits %#v", plain.Submits)
	}
}
