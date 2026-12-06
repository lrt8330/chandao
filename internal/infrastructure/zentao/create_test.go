package zentao

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"chandao/zentaotray/internal/application"
	"chandao/zentaotray/internal/domain"
)

// 下面三张是 22.7 新建页的骨架（取自实机，只留要紧的控件）：表单目标按范围
// 定（任务带执行编号，需求与 Bug 带产品编号）；隐藏域 uid；下拉是 ZUI picker；
// 富文本是 zen-editor；需求页多两个带状态的提交按钮。只管页面怎么显示、
// 怎么跳的勾选框（isShowAllModule、after、allBuilds、allUsers）也在。
const taskCreatePage22 = `<!DOCTYPE html><html><body><div id="mainContent">
<form class="form form-ajax" id="form-task-create" action="/biz/index.php?m=task&amp;f=create&amp;executionID=3" method="post" zui-create zui-create-ajaxForm>
<input type="hidden" name="uid" value="6b145e559b763" />
<div zui-create zui-create-picker="{&quot;name&quot;:&quot;execution&quot;,&quot;required&quot;:true,&quot;defaultValue&quot;:3,&quot;items&quot;:[{&quot;text&quot;:&quot;企业管理系统/企业网站第一期&quot;,&quot;value&quot;:3},{&quot;text&quot;:&quot;企业管理系统/企业网站第二期&quot;,&quot;value&quot;:4}]}"></div>
<select name="type"><option value="design">设计</option><option value="devel" selected>开发</option></select>
<div zui-create zui-create-priPicker="{&quot;name&quot;:&quot;pri&quot;,&quot;required&quot;:true,&quot;defaultValue&quot;:3,&quot;items&quot;:{&quot;1&quot;:&quot;1&quot;,&quot;2&quot;:&quot;2&quot;,&quot;3&quot;:&quot;3&quot;,&quot;4&quot;:&quot;4&quot;}}"></div>
<div class="form-group"><label class="form-label required" for="name"><span class="text">任务名称</span></label><input class="form-control" type="text" name="name" value="" required /></div>
<div zui-create zui-create-datePicker="{&quot;multiple&quot;:false,&quot;name&quot;:&quot;estStarted&quot;,&quot;placeholder&quot;:&quot;预计开始&quot;}"></div>
<div zui-create zui-create-datePicker="{&quot;multiple&quot;:false,&quot;name&quot;:&quot;deadline&quot;,&quot;placeholder&quot;:&quot;截止日期&quot;}"></div>
<zen-editor name="desc" placeholder="可以在编辑器直接贴图。"></zen-editor><textarea class="form-control" rows="1"></textarea>
<div class="checkbox-primary"><input type="checkbox" name="isShowAllModule" /><label>所有模块</label></div>
<div zui-create zui-create-picker="{&quot;name&quot;:&quot;module&quot;,&quot;required&quot;:true,&quot;defaultValue&quot;:0,&quot;items&quot;:[{&quot;text&quot;:&quot;/&quot;,&quot;value&quot;:0}]}"></div>
<div class="radio-primary"><input type="radio" name="after" value="toTaskList" checked /><label>返回任务列表</label><input type="radio" name="after" value="continueAdding" /></div>
<div zui-create zui-create-fileSelector="{&quot;name&quot;:&quot;files[]&quot;,&quot;multiple&quot;:true}"></div>
</form></div></body></html>`

const storyCreatePage22 = `<!DOCTYPE html><html><body><div id="mainContent">
<form class="form form-ajax" id="form-story-create" action="/biz/index.php?m=story&amp;f=create&amp;productID=4" method="post" zui-create zui-create-ajaxForm="{&quot;beforeSubmit&quot;:clickSubmit}">
<input type="hidden" name="uid" value="6b145e5cdbf86" />
<input type="hidden" name="status" value="active" />
<input type="hidden" name="needNotReview" value="0" />
<div zui-create zui-create-picker="{&quot;name&quot;:&quot;product&quot;,&quot;required&quot;:true,&quot;defaultValue&quot;:4,&quot;items&quot;:[{&quot;text&quot;:&quot;调度全链路测试&quot;,&quot;value&quot;:4},{&quot;text&quot;:&quot;CLI修复测试&quot;,&quot;value&quot;:5}]}"></div>
<div zui-create zui-create-picker="{&quot;name&quot;:&quot;reviewer&quot;,&quot;multiple&quot;:true,&quot;required&quot;:true,&quot;items&quot;:[{&quot;text&quot;:&quot;产品经理&quot;,&quot;value&quot;:&quot;productManager&quot;}]}"></div>
<div class="form-group required"><label class="form-label required" for="title"><span class="text">标题</span></label><input class="form-control" type="text" autocomplete="off" name="title" value /></div>
<zen-editor name="spec" placeholder="建议参考的模板"></zen-editor><textarea class="form-control" rows="1"></textarea>
<zen-editor name="verify" placeholder="可以在编辑器直接贴图。"></zen-editor><textarea class="form-control" rows="1"></textarea>
<div class="form-actions"><button class="btn primary" type="submit" data-status="active">保存</button><button class="btn ghost" type="submit" data-status="draft">存为草稿</button></div>
</form></div></body></html>`

const bugCreatePage22 = `<!DOCTYPE html><html><body><div id="mainContent">
<form class="form form-ajax" id="form-bug-create" action="/biz/index.php?m=bug&amp;f=create&amp;productID=4" method="post" zui-create zui-create-ajaxForm>
<input type="hidden" name="uid" value="6b145e5b79094" />
<div zui-create zui-create-picker="{&quot;name&quot;:&quot;product&quot;,&quot;required&quot;:true,&quot;defaultValue&quot;:4,&quot;items&quot;:[{&quot;text&quot;:&quot;调度全链路测试&quot;,&quot;value&quot;:4},{&quot;text&quot;:&quot;CLI修复测试&quot;,&quot;value&quot;:5}]}"></div>
<div class="form-group required"><label class="form-label required" for="openedBuild"><span class="text">影响版本</span>
<div class="checkbox-primary"><input type="checkbox" id="allBuilds" name="allBuilds" /><label for="allBuilds">所有</label></div></label>
<div zui-create zui-create-picker="{&quot;multiple&quot;:true,&quot;name&quot;:&quot;openedBuild[]&quot;,&quot;required&quot;:true,&quot;defaultValue&quot;:[&quot;trunk&quot;],&quot;items&quot;:[{&quot;value&quot;:&quot;trunk&quot;,&quot;text&quot;:&quot;主干&quot;}]}"></div></div>
<div class="checkbox-primary"><input type="checkbox" name="allUsers" /><label>加载所有</label></div>
<div zui-create zui-create-picker="{&quot;name&quot;:&quot;assignedTo&quot;,&quot;items&quot;:[{&quot;text&quot;:&quot;P:产品经理&quot;,&quot;value&quot;:&quot;productManager&quot;}]}"></div>
<div class="form-group required"><label class="form-label required" for="title"><span class="text">标题</span></label><input class="form-control" type="text" name="title" value /></div>
<div zui-create zui-create-picker="{&quot;name&quot;:&quot;severity&quot;,&quot;required&quot;:true,&quot;defaultValue&quot;:3,&quot;items&quot;:{&quot;1&quot;:&quot;1&quot;,&quot;2&quot;:&quot;2&quot;,&quot;3&quot;:&quot;3&quot;,&quot;4&quot;:&quot;4&quot;}}"></div>
<zen-editor name="steps" placeholder="可以在编辑器直接贴图。" initial-content="&lt;p&gt;[步骤]&lt;/p&gt;&lt;p&gt;&lt;/p&gt;&lt;p&gt;[结果]&lt;/p&gt;&lt;p&gt;&lt;/p&gt;&lt;p&gt;[期望]&lt;/p&gt;&lt;p&gt;&lt;/p&gt;"></zen-editor>
</form></div></body></html>`

// editPageWithEditors 是 22.7 编辑页的骨架：任务描述与备注都是 zen-editor，
// 描述带着原有内容的 HTML。
const editPageWithEditors = `<!DOCTYPE html><html><body><div id="mainContent">
<form class="form form-ajax" id="form-task-edit" action="/biz/index.php?m=task&amp;f=edit&amp;taskID=28" method="post" zui-create zui-create-ajaxForm>
<input type="hidden" name="uid" value="6b145e559b763" />
<input type="hidden" name="lastEditedDate" value="2026-12-06 02:49:51" />
<zen-editor name="desc" initial-content="&lt;p&gt;禅道助手实机回归自动创建，可忽略。&lt;/p&gt;"></zen-editor><textarea class="form-control" rows="1"></textarea>
<zen-editor name="comment" placeholder="可以在编辑器直接贴图。"></zen-editor><textarea class="form-control" rows="1"></textarea>
<input type="text" name="estimate" value="1" />
</form></div></body></html>`

// executionListPage22 / productListPage22 是「所有执行」与产品列表页的骨架：
// 行在 dtable 配置的 data 里。执行的行号带项目前缀（pid3），自己的编号在
// rawID；行上还带着当前账号能做的操作。
const executionListPage22 = `<html><body><div zui-create zui-create-dtable="{&quot;id&quot;:&quot;executions&quot;,&quot;data&quot;:[
{&quot;id&quot;:&quot;pid3&quot;,&quot;rawID&quot;:3,&quot;name&quot;:&quot;企业网站第一期&quot;,&quot;projectName&quot;:&quot;企业管理系统&quot;,&quot;status&quot;:&quot;doing&quot;,&quot;deleted&quot;:0,&quot;actions&quot;:[{&quot;name&quot;:&quot;start&quot;,&quot;disabled&quot;:true},{&quot;name&quot;:&quot;createTask&quot;,&quot;disabled&quot;:false}]},
{&quot;id&quot;:&quot;pid4&quot;,&quot;rawID&quot;:4,&quot;name&quot;:&quot;企业网站第一期&quot;,&quot;projectName&quot;:&quot;另一套系统&quot;,&quot;status&quot;:&quot;wait&quot;,&quot;deleted&quot;:0,&quot;actions&quot;:[{&quot;name&quot;:&quot;createTask&quot;,&quot;disabled&quot;:false}]},
{&quot;id&quot;:&quot;pid9&quot;,&quot;rawID&quot;:9,&quot;name&quot;:&quot;已关闭的迭代&quot;,&quot;status&quot;:&quot;closed&quot;},
{&quot;id&quot;:&quot;pid12&quot;,&quot;rawID&quot;:12,&quot;name&quot;:&quot;禁了建任务的迭代&quot;,&quot;status&quot;:&quot;doing&quot;,&quot;actions&quot;:[{&quot;name&quot;:&quot;createTask&quot;,&quot;disabled&quot;:true}]},
{&quot;id&quot;:&quot;pid15&quot;,&quot;rawID&quot;:15,&quot;name&quot;:&quot;删掉的迭代&quot;,&quot;deleted&quot;:1}],
&quot;footPager&quot;:{&quot;page&quot;:1,&quot;recTotal&quot;:5,&quot;recPerPage&quot;:100}}"></div></body></html>`

const productListPage22 = `<html><body><div zui-create zui-create-dtable="{&quot;id&quot;:&quot;products&quot;,&quot;data&quot;:[
{&quot;id&quot;:3,&quot;name&quot;:&quot;并发压测产品&quot;,&quot;status&quot;:&quot;normal&quot;,&quot;deleted&quot;:0},
{&quot;id&quot;:1,&quot;name&quot;:&quot;公司企业网站建设&quot;,&quot;status&quot;:&quot;normal&quot;,&quot;programName&quot;:&quot;企业管理&quot;,&quot;deleted&quot;:0},
{&quot;id&quot;:8,&quot;name&quot;:&quot;已关闭的产品&quot;,&quot;status&quot;:&quot;closed&quot;,&quot;deleted&quot;:0}],
&quot;footPager&quot;:{&quot;page&quot;:1,&quot;recTotal&quot;:3,&quot;recPerPage&quot;:100}}"></div></body></html>`

// bugBrowsePage 是 Bug 列表页的骨架（按编号倒序），给读不到编号时的兜底用。
const bugBrowsePage = `<html><body><div zui-create zui-create-dtable="{&quot;data&quot;:[
{&quot;id&quot;:312136,&quot;title&quot;:&quot;别的 Bug&quot;,&quot;status&quot;:&quot;active&quot;},
{&quot;id&quot;:312135,&quot;title&quot;:&quot;实机回归·新建Bug&quot;,&quot;status&quot;:&quot;active&quot;},
{&quot;id&quot;:312100,&quot;title&quot;:&quot;实机回归·新建Bug&quot;,&quot;status&quot;:&quot;closed&quot;}]}"></div></body></html>`

// newCreateServer 起一个假禅道：两张范围清单、三张新建页按地址给；POST 由
// 测试自己回应。
func newCreateServer(t *testing.T, respondPOST func(w http.ResponseWriter, r *http.Request)) (*httptest.Server, *Service, *[]string) {
	t.Helper()
	var requests []string
	mux := http.NewServeMux()
	mux.HandleFunc("/biz/index.php", func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.RequestURI())
		query := r.URL.Query()
		if r.Method == http.MethodPost {
			if respondPOST == nil {
				t.Errorf("unexpected POST %s", r.URL.RequestURI())
				http.NotFound(w, r)
				return
			}
			respondPOST(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch query.Get("m") + "." + query.Get("f") {
		case "execution.all":
			io.WriteString(w, executionListPage22)
		case "product.all":
			io.WriteString(w, productListPage22)
		case "task.create":
			io.WriteString(w, taskCreatePage22)
		case "story.create":
			io.WriteString(w, storyCreatePage22)
		case "bug.create":
			io.WriteString(w, bugCreatePage22)
		case "todo.create":
			io.WriteString(w, todoCreatePage22)
		case "testcase.create":
			io.WriteString(w, testcaseCreatePage22)
		case "bug.browse":
			io.WriteString(w, bugBrowsePage)
		case "task.edit":
			io.WriteString(w, editPageWithEditors)
		default:
			t.Errorf("unexpected GET %s", r.URL.RequestURI())
			http.NotFound(w, r)
		}
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	client.Edition = EditionStandard
	return server, NewService(client), &requests
}

func jsonResponse(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, body)
}

// 范围清单：任务读「所有执行」（带上所属项目，已关闭、已删除、禁了建任务的
// 不算），需求与 Bug 读产品列表（已关闭的不算）。
func TestFetchCreateScopes(t *testing.T) {
	_, service, requests := newCreateServer(t, nil)
	ctx := context.Background()
	scopes, err := service.FetchCreateScopes(ctx, domain.ItemTask)
	if err != nil {
		t.Fatalf("task scopes: %v", err)
	}
	want := []domain.CreateScope{
		{ID: "3", Label: "企业管理系统/企业网站第一期"},
		{ID: "4", Label: "另一套系统/企业网站第一期"},
	}
	if len(scopes) != len(want) {
		t.Fatalf("task scopes = %#v, want %#v", scopes, want)
	}
	for index := range want {
		if scopes[index] != want[index] {
			t.Fatalf("task scope %d = %#v, want %#v", index, scopes[index], want[index])
		}
	}
	for _, kind := range []domain.ItemType{domain.ItemBug, domain.ItemStory} {
		scopes, err = service.FetchCreateScopes(ctx, kind)
		if err != nil {
			t.Fatalf("%s scopes: %v", kind, err)
		}
		if len(scopes) != 2 || scopes[0] != (domain.CreateScope{ID: "3", Label: "并发压测产品"}) ||
			scopes[1] != (domain.CreateScope{ID: "1", Label: "公司企业网站建设", Note: "企业管理"}) {
			t.Fatalf("%s scopes = %#v", kind, scopes)
		}
	}
	if *requests == nil {
		t.Fatal("no requests were made")
	}
	for _, request := range *requests {
		if !strings.HasPrefix(request, "GET /biz/index.php?m=execution&f=all&browseType=undone&") &&
			!strings.HasPrefix(request, "GET /biz/index.php?m=product&f=all&browseType=noclosed&") ||
			!strings.Contains(request, "recPerPage=100") {
			t.Fatalf("unexpected catalog request %q in %v", request, *requests)
		}
	}
	if _, err := service.FetchCreateScopes(ctx, "case"); err == nil || !errors.Is(err, ErrCreateScope) {
		t.Fatalf("scopes of an unsupported type: %v", err)
	}
}

// 新建页表单：字段按操作页的规矩解析；只管页面显示的勾选框不摆成可填项；范围
// 字段只读（换范围要走另一张新建页）；富文本字段标出来，预填的模板按文字给。
func TestFetchCreateForm(t *testing.T) {
	_, service, _ := newCreateServer(t, nil)
	ctx := context.Background()
	form, err := service.FetchCreateForm(ctx, domain.ItemTask, "3", domain.CreateContext{})
	if err != nil {
		t.Fatalf("task form: %v", err)
	}
	names := make([]string, 0, len(form.Fields))
	for _, field := range form.Fields {
		names = append(names, field.Name)
		if field.Name == "execution" && (!field.ReadOnly || field.Value != "3") {
			t.Fatalf("execution = %#v, want read-only with the page's value", field)
		}
		if field.Name == "desc" && (!field.HTML || field.Label != "任务描述") {
			t.Fatalf("desc = %#v, want an HTML editor", field)
		}
		if field.Name == "estStarted" && field.Label != "预计开始" {
			t.Fatalf("estStarted label = %q", field.Label)
		}
	}
	// after、isShowAllModule 是页面的跳转与显示开关，不是任务的数据。
	if got := strings.Join(names, " "); got != "execution type pri name estStarted deadline desc module" {
		t.Fatalf("task fields = %q", got)
	}
	if form.Action != domain.ActionCreate || len(form.Submits) != 0 || !form.Attachments {
		t.Fatalf("task form = action %q submits %+v attachments %v", form.Action, form.Submits, form.Attachments)
	}

	form, err = service.FetchCreateForm(ctx, domain.ItemStory, "4", domain.CreateContext{})
	if err != nil {
		t.Fatalf("story form: %v", err)
	}
	if len(form.Submits) != 2 || form.Submits[0] != (domain.ActionSubmit{Label: "保存", Status: "active"}) ||
		form.Submits[1] != (domain.ActionSubmit{Label: "存为草稿", Status: "draft"}) {
		t.Fatalf("story submits = %+v", form.Submits)
	}
	var reviewer *domain.ActionField
	for index := range form.Fields {
		if form.Fields[index].Name == "reviewer[]" {
			reviewer = &form.Fields[index]
		}
	}
	if reviewer == nil || reviewer.Kind != domain.ActionFieldMultiSelect || !reviewer.Required {
		t.Fatalf("reviewer = %#v", reviewer)
	}

	form, err = service.FetchCreateForm(ctx, domain.ItemBug, "4", domain.CreateContext{})
	if err != nil {
		t.Fatalf("bug form: %v", err)
	}
	names = names[:0]
	for _, field := range form.Fields {
		names = append(names, field.Name)
		if field.Name == "steps" {
			// 页面预填的重现步骤模板：按文字显示，提交时再转回 HTML。
			if !field.HTML || field.Value != "[步骤]\n\n[结果]\n\n[期望]" {
				t.Fatalf("steps = %#v", field)
			}
		}
	}
	if got := strings.Join(names, " "); got != "product openedBuild[] assignedTo title severity steps" {
		t.Fatalf("bug fields = %q", got)
	}
	if _, err := service.FetchCreateForm(ctx, domain.ItemTask, "x3", domain.CreateContext{}); err == nil || !errors.Is(err, ErrCreateScope) {
		t.Fatalf("form for a bad scope: %v", err)
	}
}

// 新建任务：读新建页、在预填值之上应用用户填的字段，提交到带 JSON 视图类型的
// 同一个地址；描述是纯文字时转成 HTML；页面预填的隐藏域与跳转选项照带；只管
// 显示的勾选框不提交。响应里的 id 就是新任务的编号。
func TestServiceCreateTask(t *testing.T) {
	_, service, requests := newCreateServer(t, func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("ParseForm: %v", err)
		}
		if r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
			t.Errorf("Content-Type = %q", r.Header.Get("Content-Type"))
		}
		want := map[string]string{
			"name": "实机回归·新建任务", "execution": "3", "type": "devel", "pri": "3", "module": "0",
			"deadline": "2026-12-09", "desc": "<p>第一行<br>第二行</p>", "uid": "6b145e559b763", "after": "toTaskList",
		}
		for key, value := range want {
			if got := r.PostFormValue(key); got != value {
				t.Errorf("%s = %q, want %q", key, got, value)
			}
		}
		// 没填的日期是空串；页面的显示开关不提交。
		if values, ok := r.PostForm["isShowAllModule"]; ok {
			t.Errorf("isShowAllModule submitted: %v", values)
		}
		if got := r.PostFormValue("estStarted"); got != "" {
			t.Errorf("estStarted = %q", got)
		}
		jsonResponse(w, `{"result":"success","message":"保存成功","id":33}`)
	})
	id, err := service.CreateItem(context.Background(), domain.ItemTask, "3", domain.CreateContext{}, map[string][]string{
		"name":     {"实机回归·新建任务"},
		"type":     {"devel"},
		"deadline": {"2026-12-09"},
		"desc":     {"第一行\n第二行"},
	}, nil, "")
	if err != nil {
		t.Fatalf("CreateItem: %v", err)
	}
	if id != "33" {
		t.Fatalf("id = %q", id)
	}
	want := []string{"GET /biz/index.php?m=task&f=create&executionID=3", "POST /biz/index.php?m=task&f=create&executionID=3&t=json"}
	if strings.Join(*requests, "|") != strings.Join(want, "|") {
		t.Fatalf("requests = %v, want %v", *requests, want)
	}
}

// 新建需求：两个提交按钮提交后的状态不同。「保存」选了评审人进「评审中」——页面
// 带着隐藏的 needNotReview=0，那是「没勾不需要评审」，不能当成勾了；「存为草稿」
// 停在草稿；勾了「不需要评审」再保存是「激活」。
func TestServiceCreateStoryStatus(t *testing.T) {
	for _, tc := range []struct {
		name, submit, wantStatus string
		fields                   map[string][]string
	}{
		{"保存并送审", "", "reviewing", map[string][]string{"title": {"新需求"}, "spec": {"<p>描述</p>"}, "reviewer[]": {"productManager"}}},
		{"存为草稿", "draft", "draft", map[string][]string{"title": {"新需求"}, "reviewer[]": {"productManager"}}},
		{"勾了不需要评审", "", "active", map[string][]string{"title": {"新需求"}, "needNotReview": {"1"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, service, _ := newCreateServer(t, func(w http.ResponseWriter, r *http.Request) {
				if err := r.ParseForm(); err != nil {
					t.Errorf("ParseForm: %v", err)
				}
				if got := r.PostFormValue("status"); got != tc.wantStatus {
					t.Errorf("status = %q, want %q", got, tc.wantStatus)
				}
				if got := r.PostFormValue("spec"); got != "<p>描述</p>" && tc.fields["spec"] != nil {
					t.Errorf("spec = %q, HTML must be submitted as it is", got)
				}
				jsonResponse(w, `{"result":"success","message":"保存成功","id":10,"changes":{"type":"add","objectType":"story","objectList":[10]}}`)
			})
			id, err := service.CreateItem(context.Background(), domain.ItemStory, "4", domain.CreateContext{}, tc.fields, nil, tc.submit)
			if err != nil {
				t.Fatalf("CreateItem: %v", err)
			}
			if id != "10" {
				t.Fatalf("id = %q", id)
			}
		})
	}
}

// 有的实例不认视图类型，Bug 的响应只有跳转地址：到跳转的列表里按标题找编号
// 最大的一条。跳转地址越出当前实例时不去取。
func TestServiceCreateBugWithoutIDInResponse(t *testing.T) {
	load := `/biz/index.php?m=bug&f=browse&productID=4&branch=0&browseType=byModule&param=0&orderBy=id_desc`
	for _, tc := range []struct {
		name, response, wantID, wantErr string
	}{
		{"按标题找回", `{"result":"success","message":"保存成功","load":"` + load + `"}`, "312135", ""},
		{"普通视图的任务响应带编号清单", `{"result":"success","changes":{"objectList":[31]},"load":"` + load + `"}`, "31", ""},
		{"跳转地址直指新事项", `{"result":"success","locate":"\/biz\/index.php?m=bug&amp;f=view&amp;bugID=312137"}`, "312137", ""},
		{"跳到实例外，不去取", `{"result":"success","load":"https://evil.example/biz/index.php?m=bug&f=browse&productID=4"}`, "", "id is unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, service, requests := newCreateServer(t, func(w http.ResponseWriter, r *http.Request) {
				jsonResponse(w, tc.response)
			})
			id, err := service.CreateItem(context.Background(), domain.ItemBug, "4", domain.CreateContext{}, map[string][]string{
				"title": {"实机回归·新建Bug"}, "steps": {"[步骤] 打开表单"},
			}, nil, "")
			if tc.wantErr != "" {
				if err == nil || !errors.Is(err, ErrCreatedIDUnknown) {
					t.Fatalf("err = %v, want %s", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("CreateItem: %v", err)
			}
			if id != tc.wantID {
				t.Fatalf("id = %q, want %q", id, tc.wantID)
			}
			fetched := strings.Contains(strings.Join(*requests, "|"), "GET "+load)
			if fetched != (tc.wantID == "312135") {
				t.Fatalf("requests = %v, list fetched = %v", *requests, fetched)
			}
		})
	}
}

// 禅道拒绝新建：明确拒绝（校验错误、这个范围里不让建）时带回原因、不重试；
// 只读模式连新建页都不读。
func TestServiceCreateRefused(t *testing.T) {
	t.Run("校验错误", func(t *testing.T) {
		var posts atomic.Int32
		_, service, _ := newCreateServer(t, func(w http.ResponseWriter, r *http.Request) {
			posts.Add(1)
			jsonResponse(w, `{"result":"fail","message":{"name":["『任务名称』不能为空。"]}}`)
		})
		_, err := service.CreateItem(context.Background(), domain.ItemTask, "3", domain.CreateContext{}, map[string][]string{"name": {""}}, nil, "")
		if err == nil || !errors.Is(err, ErrActionRejected) || !strings.Contains(ActionRejectDetail(err), "任务名称") {
			t.Fatalf("err = %v", err)
		}
		if posts.Load() != 1 {
			t.Fatalf("posted %d times, a rejected create must not be retried", posts.Load())
		}
	})
	t.Run("执行里不让建任务", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			jsonResponse(w, `{"load":{"locate":"\/biz\/index.php?m=execution&f=task&executionID=3","alert":"该执行内不能创建任务"}}`)
		}))
		defer server.Close()
		client, err := New(server.URL+"/biz/", "test-user", "test-password")
		if err != nil {
			t.Fatal(err)
		}
		_, err = NewService(client).CreateItem(context.Background(), domain.ItemTask, "3", domain.CreateContext{}, nil, nil, "")
		if err == nil || !errors.Is(err, ErrActionRejected) || ActionRejectDetail(err) != "该执行内不能创建任务" {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("只读", func(t *testing.T) {
		var calls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
		}))
		defer server.Close()
		client, err := New(server.URL+"/biz/", "test-user", "test-password")
		if err != nil {
			t.Fatal(err)
		}
		client.SetReadOnly(true)
		_, err = NewService(client).CreateItem(context.Background(), domain.ItemTask, "3", domain.CreateContext{}, nil, nil, "")
		if err == nil || !errors.Is(err, ErrReadOnly) || calls.Load() != 0 {
			t.Fatalf("err = %v, requests = %d", err, calls.Load())
		}
	})
	t.Run("会话失效换成应用层的哨兵", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, `<html><body><form action="/biz/index.php?m=user&f=login" method="post"><input name="account"><input name="password" type="password"></form></body></html>`)
		}))
		defer server.Close()
		client, err := New(server.URL+"/biz/", "test-user", "test-password")
		if err != nil {
			t.Fatal(err)
		}
		service := NewService(client)
		if _, err := service.FetchCreateScopes(context.Background(), domain.ItemTask); !errors.Is(err, application.ErrSessionExpired) {
			t.Fatalf("scopes err = %v", err)
		}
		if _, err := service.FetchCreateForm(context.Background(), domain.ItemTask, "3", domain.CreateContext{}); !errors.Is(err, application.ErrSessionExpired) {
			t.Fatalf("form err = %v", err)
		}
		if _, err := service.CreateItem(context.Background(), domain.ItemTask, "3", domain.CreateContext{}, nil, nil, ""); !errors.Is(err, application.ErrSessionExpired) {
			t.Fatalf("create err = %v", err)
		}
	})
}

// 新建表单带附件：字段与附件在同一个 multipart 表单里提交到带视图类型的地址。
func TestServiceCreateWithFiles(t *testing.T) {
	_, service, _ := newCreateServer(t, func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("ParseMultipartForm: %v", err)
		}
		if got := r.FormValue("name"); got != "带附件的任务" {
			t.Errorf("name = %q", got)
		}
		files := r.MultipartForm.File["files[]"]
		if len(files) != 1 || files[0].Filename != "截图.png" {
			t.Fatalf("files = %+v", files)
		}
		content, _ := files[0].Open()
		data, _ := io.ReadAll(content)
		if string(data) != "png-bytes" {
			t.Errorf("file content = %q", data)
		}
		jsonResponse(w, `{"result":"success","id":35}`)
	})
	id, err := service.CreateItem(context.Background(), domain.ItemTask, "3", domain.CreateContext{}, map[string][]string{"name": {"带附件的任务"}},
		[]domain.UploadFile{{Name: "截图.png", Content: []byte("png-bytes")}}, "")
	if err != nil {
		t.Fatalf("CreateItem: %v", err)
	}
	if id != "35" {
		t.Fatalf("id = %q", id)
	}
}

// 编辑页的富文本字段：填的是纯文字就转成 HTML；带着原有内容改的（已经是
// HTML）不动；备注照旧一律转。
func TestRunItemActionEncodesEditorFields(t *testing.T) {
	for _, tc := range []struct {
		name, desc, wantDesc, comment, wantComment string
	}{
		{"纯文字转成 HTML", "新的一行\n第二行", "<p>新的一行<br>第二行</p>", "顺手写的备注", "<p>顺手写的备注</p>"},
		{"原有内容不动", "<p>禅道助手实机回归自动创建，可忽略。</p>补一句", "<p>禅道助手实机回归自动创建，可忽略。</p>补一句", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, service, _ := newCreateServer(t, func(w http.ResponseWriter, r *http.Request) {
				if err := r.ParseForm(); err != nil {
					t.Errorf("ParseForm: %v", err)
				}
				if got := r.PostFormValue("desc"); got != tc.wantDesc {
					t.Errorf("desc = %q, want %q", got, tc.wantDesc)
				}
				if got := r.PostFormValue("comment"); got != tc.wantComment {
					t.Errorf("comment = %q, want %q", got, tc.wantComment)
				}
				if got := r.PostFormValue("estimate"); got != "1" {
					t.Errorf("estimate = %q, want the page's value", got)
				}
				jsonResponse(w, `{"result":"success"}`)
			})
			fields := map[string][]string{"desc": {tc.desc}}
			if tc.comment != "" {
				fields["comment"] = []string{tc.comment}
			}
			if err := service.RunItemActionWithFields(context.Background(), domain.ItemTask, "28", "edit", fields, "", ""); err != nil {
				t.Fatalf("RunItemActionWithFields: %v", err)
			}
		})
	}
}

func TestCreatePaths(t *testing.T) {
	for _, tc := range []struct {
		edition string
		kind    domain.ItemType
		scope   string
		want    string
	}{
		{EditionStandard, domain.ItemTask, "3", "index.php?m=task&f=create&executionID=3"},
		{EditionStandard, domain.ItemBug, "4", "index.php?m=bug&f=create&productID=4"},
		{EditionStandard, domain.ItemStory, "12", "index.php?m=story&f=create&productID=12"},
		{EditionEnterprise, domain.ItemTask, "3", "task-create-3.html"},
		{EditionEnterprise, domain.ItemStory, "12", "story-create-12.html"},
	} {
		got, err := createPagePath(tc.edition, tc.kind, tc.scope, domain.CreateContext{})
		if err != nil || got != tc.want {
			t.Errorf("createPagePath(%s, %s, %s) = %q, %v; want %q", tc.edition, tc.kind, tc.scope, got, err, tc.want)
		}
	}
	for _, bad := range []struct {
		kind  domain.ItemType
		scope string
	}{{domain.ItemTask, "0"}, {domain.ItemTask, "3x"}, {domain.ItemTask, "-3"}, {domain.ItemTask, ""}, {"case", "3"}} {
		if _, err := createPagePath(EditionStandard, bad.kind, bad.scope, domain.CreateContext{}); err == nil {
			t.Errorf("createPagePath(%s, %q) accepted", bad.kind, bad.scope)
		}
	}
	// 提交地址带 JSON 视图类型：查询串写法加 t=json，伪静态写法换后缀。
	for _, tc := range []struct{ path, want string }{
		{"index.php?m=task&f=create&executionID=3", "index.php?m=task&f=create&executionID=3&t=json"},
		{"index.php?m=bug&f=create", "index.php?m=bug&f=create&t=json"},
		{"task-create-3.html", "task-create-3.json"},
		{"story-create-4.html?onlybody=yes", "story-create-4.json?onlybody=yes"},
	} {
		if got := createSubmitPath(tc.path); got != tc.want {
			t.Errorf("createSubmitPath(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
	// 只认这个对象自己的新建接口：别的对象的新建页、编辑页都不算。
	for _, tc := range []struct {
		path string
		kind domain.ItemType
		want bool
	}{
		{"index.php?m=task&f=create&executionID=3", domain.ItemTask, true},
		{"index.php?m=task&f=create", domain.ItemTask, true},
		{"index.php?m=product&f=create", domain.ItemTask, false},
		{"index.php?m=task&f=edit&taskID=3", domain.ItemTask, false},
		{"index.php?m=story&f=create&productID=4", domain.ItemBug, false},
		{"bug-create-4.html", domain.ItemBug, true},
		{"bug-edit-4.html", domain.ItemBug, false},
		{"product-create.html", domain.ItemStory, false},
	} {
		if got := isCreateTarget(tc.path, tc.kind); got != tc.want {
			t.Errorf("isCreateTarget(%q, %s) = %v", tc.path, tc.kind, got)
		}
	}
	// 企业版的范围清单走伪静态地址。
	client := &Client{Edition: EditionEnterprise}
	if got := client.catalogPath("product", 2); got != "product-all-noclosed-order_asc-0-0-100-2-0.html" {
		t.Errorf("enterprise product catalog = %q", got)
	}
	if got := client.catalogPath("execution", 1); got != "execution-all-undone-order_asc-0--0-100-1.html" {
		t.Errorf("enterprise execution catalog = %q", got)
	}
}

func TestEditorText(t *testing.T) {
	for _, tc := range []struct{ markup, want string }{
		{"", ""},
		{"已经是文字", "已经是文字"},
		{"<p>[步骤]</p><p></p><p>[结果]</p><p></p><p>[期望]</p>", "[步骤]\n\n[结果]\n\n[期望]"},
		{"<p>第一行<br />第二行</p>", "第一行\n第二行"},
		{"<p>a &lt; b &amp; c</p>", "a < b & c"},
		{"<ul><li>一</li><li>二</li></ul>", "一\n二"},
		{"<p>看<img src=\"/x.png\" alt=\"截图.png\">这里</p>", "看[截图.png]这里"},
	} {
		if got := editorText(tc.markup); got != tc.want {
			t.Errorf("editorText(%q) = %q, want %q", tc.markup, got, tc.want)
		}
	}
	for _, tc := range []struct {
		text string
		want bool
	}{
		{"<p>段落</p>", true}, {"<br/>换行", true}, {"</div>", true}, {"<div\n class=\"x\">", true},
		{"普通文字", false}, {"a < b 且 c > d", false}, {"<!-- 注释 -->", false}, {"", false},
	} {
		if got := looksLikeHTML(tc.text); got != tc.want {
			t.Errorf("looksLikeHTML(%q) = %v", tc.text, got)
		}
	}
	// 提交内容里的「不需要评审」：勾选框的 1 才算，隐藏域的 0 不算。
	if needNotReviewChecked(url.Values{"needNotReview": {"0"}}) || needNotReviewChecked(url.Values{}) {
		t.Error("needNotReview=0 counted as checked")
	}
	if !needNotReviewChecked(url.Values{"needNotReview": {"0", "1"}}) {
		t.Error("needNotReview=1 not counted as checked")
	}
}
