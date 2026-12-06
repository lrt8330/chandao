package zentao

import (
	"reflect"
	"testing"

	"chandao/zentaotray/internal/domain"
)

// 操作页字段按浏览器语义解析：下拉、ZUI picker、文本域、工时都保留默认值，
// 隐藏域与提交按钮不进表单。
func TestParseActionFieldsResolveForm(t *testing.T) {
	page := `<!doctype html><html><body>
<form method="post" action="index.php?m=bug&f=resolve&bugID=312130">
  <div class="form-group">
    <label class="control-label">解决方案</label>
    <div class="control"><select name="resolution" required>
      <option value="fixed" selected>已解决</option>
      <option value="wontfix">不予解决</option>
    </select></div>
  </div>
  <div class="form-group">
    <label>解决版本</label>
    <div zui-create-picker='{"name":"resolvedBuild","defaultValue":"trunk","items":[{"value":"trunk","text":"主干"},{"value":"v1.2","text":"1.2"}]}'></div>
  </div>
  <div class="form-group">
    <label>备注</label>
    <textarea name="comment">已修复并自测</textarea>
  </div>
  <div class="form-group">
    <label>本次工时</label>
    <input type="number" name="workHours" value="2">
  </div>
  <input type="hidden" name="uid" value="token-abc">
  <input type="submit" value="保存">
</form>
</body></html>`
	fields, err := ParseActionFields([]byte(page), "bug")
	if err != nil {
		t.Fatalf("ParseActionFields: %v", err)
	}
	if len(fields) != 4 {
		t.Fatalf("fields = %d, want 4: %#v", len(fields), fields)
	}
	resolution := fields[0]
	if resolution.Name != "resolution" || resolution.Label != "解决方案" || resolution.Kind != domain.ActionFieldSelect {
		t.Fatalf("resolution = %#v", resolution)
	}
	if resolution.Value != "fixed" || !resolution.Required {
		t.Fatalf("resolution value/required = %q/%v", resolution.Value, resolution.Required)
	}
	if len(resolution.Options) != 2 || resolution.Options[1].Label != "不予解决" {
		t.Fatalf("resolution options = %#v", resolution.Options)
	}
	build := fields[1]
	if build.Name != "resolvedBuild" || build.Label != "解决版本" || build.Value != "trunk" {
		t.Fatalf("resolvedBuild = %#v", build)
	}
	if len(build.Options) != 2 || build.Options[1].Value != "v1.2" {
		t.Fatalf("resolvedBuild options = %#v", build.Options)
	}
	comment := fields[2]
	if comment.Kind != domain.ActionFieldTextarea || comment.Value != "已修复并自测" {
		t.Fatalf("comment = %#v", comment)
	}
	hours := fields[3]
	if hours.Kind != domain.ActionFieldNumber || hours.Value != "2" || hours.Label != "本次工时" {
		t.Fatalf("workHours = %#v", hours)
	}
}

// 未知字段用页面上的 label；单选/复选按同名合并成一组选项。
func TestParseActionFieldsGroupsAndFallbackLabel(t *testing.T) {
	page := `<html><body>
<form action="index.php?m=bug&f=close&bugID=1">
  <div class="form-group">
    <label>关闭原因</label>
    <select name="closedReason">
      <option value="done">已完成</option>
      <option value="duplicate">重复</option>
    </select>
  </div>
  <div class="form-group">
    <label>自定义字段</label>
    <input type="text" name="customField" value="x">
  </div>
  <div class="form-group">
    <label>抄送给</label>
    <label class="checkbox"><input type="checkbox" name="mailto" value="a" checked> 张三</label>
    <label class="checkbox"><input type="checkbox" name="mailto" value="b"> 李四</label>
  </div>
</form></body></html>`
	fields, err := ParseActionFields([]byte(page), "bug")
	if err != nil {
		t.Fatalf("ParseActionFields: %v", err)
	}
	if len(fields) != 3 {
		t.Fatalf("fields = %d, want 3: %#v", len(fields), fields)
	}
	if fields[0].Value != "done" {
		t.Fatalf("closedReason default = %q, want first option done", fields[0].Value)
	}
	if fields[1].Label != "自定义字段" {
		t.Fatalf("custom label = %q", fields[1].Label)
	}
	mailto := fields[2]
	if mailto.Kind != domain.ActionFieldCheckbox || len(mailto.Options) != 2 {
		t.Fatalf("mailto = %#v", mailto)
	}
	if len(mailto.Values) != 1 || mailto.Values[0] != "a" {
		t.Fatalf("mailto values = %#v", mailto.Values)
	}
	if mailto.Options[0].Label != "张三" {
		t.Fatalf("mailto option label = %q", mailto.Options[0].Label)
	}
}

// 页面没给候选时，解决方案仍有常见选项，避免空下拉。
func TestParseActionFieldsFallbackResolutionOptions(t *testing.T) {
	page := `<html><body>
<form action="index.php?m=bug&f=resolve&bugID=1">
  <div zui-create-picker='{"name":"resolution","defaultValue":""}'></div>
</form></body></html>`
	fields, err := ParseActionFields([]byte(page), "bug")
	if err != nil {
		t.Fatalf("ParseActionFields: %v", err)
	}
	if len(fields) != 1 || len(fields[0].Options) < 3 {
		t.Fatalf("fields = %#v", fields)
	}
	if fields[0].Kind != domain.ActionFieldSelect || fields[0].Options[0].Value != "fixed" {
		t.Fatalf("resolution = %#v", fields[0])
	}
	if !hasActionOption(fields[0].Options, "willnotfix") {
		t.Fatalf("resolution options missing willnotfix: %#v", fields[0].Options)
	}
}

// 22.7 的记录工时是批量表单：字段名带 []、日期是 datePicker、工作内容是文本
// 域；提交评审的评审人是多选 picker。标签按去掉 [] 的字段名给，页面上同名
// 的多行只留第一行，提交的就是一行工时。
func TestParseActionFieldsZentao227BatchAndReviewFields(t *testing.T) {
	page := `<html><body>
<form action="/biz/index.php?m=task&amp;f=recordWorkhour&amp;taskID=108">
  <input type="hidden" name="id[]" value="">
  <div zui-create-datePicker='{"name":"date[]","defaultValue":"2026-12-05","required":true}'></div>
  <textarea name="work[]"></textarea>
  <input type="text" name="consumed[]" value="">
  <input type="text" name="left[]" value="">
  <input type="hidden" name="id[]" value="">
  <textarea name="work[]">第二行</textarea>
</form>
<form action="/biz/index.php?m=story&amp;f=submitReview&amp;storyID=2340">
  <div zui-create-picker='{"name":"reviewer[]","multiple":true,"required":true,"defaultValue":["dev"],"items":[{"value":"dev","text":"开发"},{"value":"tester","text":"测试"}]}'></div>
  <label class="checkbox"><input type="checkbox" name="needNotReview" value="1"> 无需评审</label>
</form></body></html>`
	fields, err := ParseActionFields([]byte(page), "task")
	if err != nil {
		t.Fatalf("ParseActionFields: %v", err)
	}
	type fieldView struct{ name, label, kind, value string }
	var got []fieldView
	for _, field := range fields {
		got = append(got, fieldView{field.Name, field.Label, field.Kind, field.Value})
	}
	want := []fieldView{
		{"date[]", "日期", domain.ActionFieldDate, "2026-12-05"},
		{"work[]", "工作内容", domain.ActionFieldTextarea, ""},
		{"consumed[]", "已消耗", domain.ActionFieldText, ""},
		{"left[]", "剩余工时", domain.ActionFieldText, ""},
	}
	if !reflect.DeepEqual(got, want) || !fields[0].Required {
		t.Fatalf("task fields = %#v, want %#v", got, want)
	}

	fields, err = ParseActionFields([]byte(page), "story")
	if err != nil {
		t.Fatalf("ParseActionFields: %v", err)
	}
	if len(fields) != 2 {
		t.Fatalf("story fields = %#v", fields)
	}
	reviewer, needNotReview := fields[0], fields[1]
	if reviewer.Name != "reviewer[]" || reviewer.Label != "评审人" || reviewer.Kind != domain.ActionFieldMultiSelect || !reviewer.Required {
		t.Fatalf("reviewer = %#v", reviewer)
	}
	if len(reviewer.Values) != 1 || reviewer.Values[0] != "dev" || len(reviewer.Options) != 2 || reviewer.Options[1].Label != "测试" {
		t.Fatalf("reviewer values/options = %#v", reviewer)
	}
	if needNotReview.Label != "无需评审" || needNotReview.Kind != domain.ActionFieldCheckbox || len(needNotReview.Values) != 0 {
		t.Fatalf("needNotReview = %#v", needNotReview)
	}
}

// 22.x 的真实控件：severityPicker 的候选是字符串数组、priPicker 是映射，
// zen-editor 的内容在 initial-content，远端候选与隐藏字段不生成表单。
func TestParseActionFieldsZentaoWidgets(t *testing.T) {
	page := `<html><body>
<form action="/biz/index.php?m=bug&amp;f=edit&amp;bugID=1">
  <div class="form-group required" data-name="severity">
    <label class="form-label" for="severity"><span class="text">严重程度</span></label>
    <div id zui-create zui-create-severityPicker='{"name":"severity","required":true,"items":["","1","2","3"],"defaultValue":3}'></div>
  </div>
  <div class="form-group" data-name="pri">
    <label class="form-label" for="pri"><span class="text">优先级</span></label>
    <div id zui-create zui-create-priPicker='{"name":"pri","items":{"1":"1","2":"2"},"defaultValue":2}'></div>
  </div>
  <div class="form-group" data-name="status">
    <label class="form-label" for="status"><span class="text">状态</span></label>
    <div id zui-create zui-create-picker='{"name":"status","disabled":true,"items":[{"text":"激活","value":"active"}]}'></div>
  </div>
  <div class="form-group" data-name="steps">
    <label class="form-label" for="steps"><span class="text">重现步骤</span></label>
    <zen-editor name="steps" initial-content="打开页面就白屏"></zen-editor>
  </div>
  <div class="form-group" data-name="duplicateBug">
    <label class="form-label" for="duplicateBug"><span class="text">重复Bug</span></label>
    <div id zui-create zui-create-picker='{"name":"duplicateBug","items":"/biz/index.php?m=bug&amp;f=ajaxGetProductBugs"}'></div>
  </div>
  <input class="form-control hidden" type="text" name="uid" value="token">
</form></body></html>`
	fields, err := ParseActionFields([]byte(page), "bug")
	if err != nil {
		t.Fatalf("ParseActionFields: %v", err)
	}
	if len(fields) != 3 {
		t.Fatalf("fields = %d, want 3: %#v", len(fields), fields)
	}
	severity := fields[0]
	if severity.Kind != domain.ActionFieldSelect || !severity.Required || severity.Value != "3" || len(severity.Options) != 3 {
		t.Fatalf("severity = %#v", severity)
	}
	pri := fields[1]
	if pri.Value != "2" || len(pri.Options) != 2 || pri.Options[1].Label != "2" {
		t.Fatalf("pri = %#v", pri)
	}
	if fields[2].Kind != domain.ActionFieldTextarea || fields[2].Value != "打开页面就白屏" || fields[2].Label != "重现步骤" {
		t.Fatalf("steps = %#v", fields[2])
	}
}

// 22.7 实机页面（2026-12-06，普通版）的结构：字段分组标在 form-group 的 group
// 属性上，「Bug的一生」只作展示；状态由生命周期操作决定；需求候选的 text 是
// {html: …} 对象；所属执行的候选由脚本异步加载。2026-12-06 抓的真实页面
// 见 docs/zentao-integration.md。
func TestParseActionFieldsReal225Layout(t *testing.T) {
	page := `<html><body>
<form action="/biz/index.php?m=bug&amp;f=edit&amp;bugID=1">
  <div class="form-row" data-name="title"><div class="form-group required" data-name="title" position="basic" group="基本信息">
    <label class="form-label" title="Bug标题" for="title"><span class="text">Bug标题</span></label>
    <input class="form-control" type="text" name="title" value="登录失败">
  </div></div>
  <div class="form-row" data-name="status"><div class="form-group" data-name="status" position="basic" group="基本信息">
    <div zui-create zui-create-picker='{"name":"status","items":[{"text":"激活","value":"active"}],"defaultValue":"active"}'></div>
  </div></div>
  <div class="form-row" data-name="story"><div class="form-group" id="storyBox" data-name="story" position="basic" group="项目/研发需求/任务">
    <label class="form-label" title="相关需求" for="story"><span class="text">相关需求</span></label>
    <div zui-create zui-create-picker='{"multiple":false,"name":"story","items":[{"text":{"html":"<span class=&#39;label&#39;>SR</span> 8:全链路自动调度测试需求 "},"hint":"8:全链路自动调度测试需求 ","value":"8","keys":"8:全链路自动调度测试需求 "}],"defaultValue":0}'></div>
  </div></div>
  <div class="form-row" data-name="execution"><div class="form-group required" id="executionBox" data-name="execution" position="basic" group="项目/研发需求/任务">
    <label class="form-label" title="所属执行" for="execution"><span class="text">所属执行</span></label>
    <div zui-create zui-create-picker='{"multiple":false,"name":"execution","items":[],"emptyValue":"0,","defaultValue":""}'></div>
  </div></div>
  <div class="form-row" data-name="openedBy"><div class="form-group" data-name="openedBy" position="basic" group="Bug的一生">
    <div zui-create zui-create-picker='{"name":"openedBy","disabled":true,"items":[{"text":"产品经理","value":"productManager"}],"defaultValue":"productManager"}'></div>
  </div></div>
</form></body></html>`
	fields, err := ParseActionFields([]byte(page), "bug")
	if err != nil {
		t.Fatalf("ParseActionFields: %v", err)
	}
	type fieldView struct{ name, label, group string }
	got := make([]fieldView, 0, len(fields))
	for _, field := range fields {
		got = append(got, fieldView{field.Name, field.Label, field.Group})
	}
	want := []fieldView{
		{"title", "标题", "基本信息"},
		{"story", "相关需求", "项目/研发需求/任务"},
		// 必填、预填为空、候选由脚本加载：留一行只读说明，不摆成手填框。
		{"execution", "执行", "项目/研发需求/任务"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("fields = %#v, want %#v", got, want)
	}
	story := fields[1]
	// 候选项的 html 里带着需求类型标签（SR），去掉标记后连同标题一起显示。
	if story.Kind != domain.ActionFieldSelect || story.Value != "0" || len(story.Options) != 1 || story.Options[0].Label != "SR 8:全链路自动调度测试需求" {
		t.Fatalf("story option label should be plain text: %#v", story)
	}
	if !fields[2].ReadOnly || fields[2].Kind != domain.ActionFieldText {
		t.Fatalf("execution should be a read-only notice: %#v", fields[2])
	}
}
