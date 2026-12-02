package zentao

import (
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
}
