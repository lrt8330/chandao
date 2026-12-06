package zentao

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"chandao/zentaotray/internal/domain"
)

// 这一文件是禅道待办、用例、测试单（「其余对象」）在通道这一层的测试。夹具是照
// 22.7 普通版的实际页面手写的骨架（2026-12-06 在本机测试实例上核对过结构），
// 只留要紧的控件。

const objectBase = "http://zentao.example/biz/"

// todoViewPage22 是待办详情页的骨架：头部标题在 entity-title 上（没有
// entity-title-text）；正文在 section-list 里；底部一条悬浮工具条，操作按状态给
// （未开始：开始、编辑、删除、完成）；「转化」用的三个弹窗与下拉菜单是隐藏的；
// 侧栏「基本信息」是两列表格。没有 status- 类名。
const todoViewPage22 = `<!DOCTYPE html><html><body><div id="mainContent">
<div class="modal" id="productModal"><div class="modal-body"><form class="form form-ajax" action="/biz/index.php?m=story&amp;f=create&amp;productID=0" method="post"><div class="form-group"><label class="form-label">所属产品</label><input type="text" name="product" value="" /></div></form></div></div>
<div class="modal" id="executionModal"><form action="/biz/index.php?m=task&amp;f=create&amp;executionID=0" method="post"><label class="form-label">所属执行</label><input type="text" name="execution" value="" /></form></div>
<menu class="menu dropdown-menu" id="navActions"><li class="menu-item"><a id="toStoryLink" href="#productModal" data-toggle="modal">转研发需求</a></li><li class="menu-item"><a id="toTaskLink" href="#executionModal" data-toggle="modal">转任务</a></li></menu>
<div class="detail-header"><button class="btn primary-outline open-url" type="button"><span class="text">返回</span></button><div class="entity-label"><span class="label label-id">5</span> <span class="entity-title entity-title-1" title="整理周报">整理周报</span></div></div>
<div class="detail-body rounded flex gap-1"><div class="col gap-1 grow min-w-0"><div class="section-list canvas col gap-6"><div class="section"><div class="font-bold text-md mb-2 inline-flex">描述</div><div class="article"><p>周五下班前整理完</p></div></div></div>
<div class="center"><div class="toolbar bg-black float-toolbar rounded p-1.5"><a class="ghost btn btn-default" href="/biz/index.php?m=todo&amp;f=view&amp;todoID=5"><span class="text">返回</span></a><a class="ajax-submit ghost btn btn-default" href="/biz/index.php?m=todo&amp;f=start&amp;todoID=5"><span class="text">开始</span></a><a class="ghost btn btn-default" href="/biz/index.php?m=todo&amp;f=edit&amp;todoID=5"><span class="text">编辑</span></a><a class="ajax-submit ghost btn btn-default" data-confirm="您确定要删除这条待办吗？" href="/biz/index.php?m=todo&amp;f=delete&amp;todoID=5&amp;confirm=yes"><span class="text">删除</span></a><a class="ajax-submit ghost btn btn-default" href="/biz/index.php?m=todo&amp;f=finish&amp;todoID=5"><span class="text">完成</span></a></div></div></div>
<div class="detail-side canvas flex-none px-6"><div class="tabs"><div class="tabs-header"><ul class="tabs-nav nav nav-tabs"><li class="nav-item" data-key="legendBasic"><a class="font-bold" data-toggle="tab" href="#legendBasic"><span>基本信息</span></a></li></ul></div><div class="tab-content"><div class="tab-pane active" id="legendBasic"><table class="table-data"><tbody>
<tr><th class="nowrap text-right">优先级</th><td><span class="pri-3">3</span></td></tr>
<tr><th class="nowrap text-right">状态</th><td>未开始</td></tr>
<tr><th class="nowrap text-right">类型</th><td>自定义</td></tr>
<tr><th class="nowrap text-right">由谁创建</th><td>产品经理</td></tr>
<tr><th class="nowrap text-right">日期</th><td>2026-12-06</td></tr>
<tr><th class="nowrap text-right">起止时间</th><td>09:50 ~ 10:20</td></tr>
<tr><th class="nowrap text-right">指派给</th><td>产品经理</td></tr>
</tbody></table></div></div></div></div>
</div></div></body></html>`

// testtaskViewPage22 是测试单详情页的骨架：工具条里只有当前账号有权限的操作
// （这里是编辑），侧栏「基本信息」是两列表格，状态写成文字（当前状态）。
const testtaskViewPage22 = `<!DOCTYPE html><html><body><div id="mainContent">
<div class="detail-header"><div class="entity-label"><span class="label label-id">2</span> <span class="entity-title entity-title-1" title="实机回归·测试单">实机回归·测试单</span></div></div>
<div class="detail-body rounded flex gap-1"><div class="col gap-1 grow min-w-0"><div class="section-list canvas"><div class="section" id="descBox"><div class="font-bold text-md">描述</div><div class="article"><p>测一遍登录</p></div></div></div>
<div class="center"><div class="toolbar float-toolbar"><a class="ghost btn" href="/biz/index.php?m=testtask&amp;f=cases&amp;taskID=2">用例</a><a class="ghost btn square" href="/biz/index.php?m=testtask&amp;f=edit&amp;taskID=2"><i class="icon icon-edit"></i></a></div></div></div>
<div class="detail-side canvas flex-none px-6"><div class="tabs"><ul class="tabs-nav"><li class="nav-item"><a data-toggle="tab" href="#basicInfo"><span>基本信息</span></a></li></ul><div class="tab-content"><div class="tab-pane active" id="basicInfo"><table class="table-data"><tbody>
<tr><th class="text-right">所属执行</th><td><a href="/biz/index.php?executionID=3&amp;f=story&amp;m=execution">企业网站第一期</a></td></tr>
<tr><th class="text-right">提测构建</th><td><a href="/biz/index.php?m=build&amp;f=view&amp;buildID=1">第一期构建</a></td></tr>
<tr><th class="text-right">测试类型</th><td>feature</td></tr>
<tr><th class="text-right">负责人</th><td>产品经理</td></tr>
<tr><th class="text-right">优先级</th><td><span class="pri-3">3</span></td></tr>
<tr><th class="text-right">计划开始</th><td>2026-12-06</td></tr>
<tr><th class="text-right">计划完成</th><td>2026-12-07</td></tr>
<tr><th class="text-right">当前状态</th><td>未开始</td></tr>
</tbody></table></div></div></div></div>
</div></div></body></html>`

// testcaseViewPage22 是用例详情页的骨架：标题在 entity-title-text 上，侧栏是
// datalist，状态写成文字（用例状态），所属产品是链接。
const testcaseViewPage22 = `<!DOCTYPE html><html><body><div id="mainContent">
<div class="detail-view col"><div class="detail-header row"><div class="entity-title row" zui-key="title"><span class="label label-id">5</span><span class="entity-title-text" title="实机回归·用例">实机回归·用例</span></div></div>
<div class="detail-body row"><div class="detail-main flex-auto col"><div class="detail-sections canvas" zui-key="main"><div class="detail-section" zui-key="前置条件"><div class="detail-section-title row"><span class="font-bold">前置条件</span></div><div class="detail-section-content"><div class="article"></div></div></div><div class="detail-section" zui-key="用例步骤"><div class="detail-section-title row"><span class="font-bold">用例步骤</span></div><div class="detail-section-content"><div class="canvas text-center">暂无</div></div></div></div></div>
<div class="detail-side flex-none" zui-key="side"><div class="tabs canvas" zui-key="basic"><ul class="tabs-nav"><li class="nav-item"><a data-toggle="tab" href="#zin_testcase_view_5_tabPane"><span>基本信息</span></a></li></ul><div class="tab-content"><div class="tab-pane active" id="zin_testcase_view_5_tabPane"><div class="datalist case-basec-info">
<div class="datalist-item"><div class="datalist-item-label" title="所属产品"><span class="text">所属产品</span></div><div class="datalist-item-content"><a href="/biz/index.php?m=product&amp;f=view&amp;productID=4">调度全链路测试</a></div></div>
<div class="datalist-item"><div class="datalist-item-label" title="所属模块"><span class="text">所属模块</span></div><div class="datalist-item-content">/</div></div>
<div class="datalist-item"><div class="datalist-item-label" title="用例类型"><span class="text">用例类型</span></div><div class="datalist-item-content">功能测试</div></div>
<div class="datalist-item"><div class="datalist-item-label" title="优先级"><span class="text">优先级</span></div><div class="datalist-item-content"><span class="pri-3">3</span></div></div>
<div class="datalist-item"><div class="datalist-item-label" title="用例状态"><span class="text">用例状态</span></div><div class="datalist-item-content"><span class="text">正常</span></div></div>
</div></div></div></div></div></div></div>
</div></body></html>`

// todoCreatePage22 是待办新建页的骨架：地址带 date=today、from=todo；日期控件的
// 值是 today；类型下拉没有默认值；「待定」「周期」「私人事务」是勾选框；周期的
// 配置是空白的隐藏域。
const todoCreatePage22 = `<!DOCTYPE html><html><body><div id="mainContent">
<form class="form form-ajax" id="form-todo-create" action="/biz/index.php?m=todo&amp;f=create&amp;date=today&amp;from=todo" method="post" zui-create zui-create-ajaxForm>
<input type="hidden" name="uid" value="6b14bf8d49b1c" />
<div class="form-row"><div zui-create zui-create-datePicker="{&quot;multiple&quot;:false,&quot;name&quot;:&quot;date&quot;,&quot;defaultValue&quot;:&quot;today&quot;}"></div>
<div class="checkbox-primary"><input type="checkbox" id="switchDate" name="switchDate" value="on" /><label for="switchDate">待定</label></div></div>
<input type="hidden" name="config[type]" value="day" /><input type="hidden" name="config[beforeDays]" value="" /><input type="hidden" name="config[specify][day]" value="1" />
<div class="checkbox-primary"><input type="checkbox" id="cycle" name="cycle" value="1" /><label for="cycle">周期</label></div>
<div class="form-group required"><label class="form-label required">类型</label><div zui-create zui-create-picker="{&quot;name&quot;:&quot;type&quot;,&quot;required&quot;:true,&quot;items&quot;:[{&quot;text&quot;:&quot;自定义&quot;,&quot;value&quot;:&quot;custom&quot;},{&quot;text&quot;:&quot;Bug&quot;,&quot;value&quot;:&quot;bug&quot;}]}"></div></div>
<div class="form-group required"><label class="form-label required">指派给</label><div zui-create zui-create-picker="{&quot;name&quot;:&quot;assignedTo&quot;,&quot;required&quot;:true,&quot;defaultValue&quot;:&quot;productManager&quot;,&quot;items&quot;:[{&quot;text&quot;:&quot;P:产品经理&quot;,&quot;value&quot;:&quot;productManager&quot;}]}"></div></div>
<div class="checkbox-primary"><input type="checkbox" id="private" name="private" value="on" /><label for="private">私人事务</label></div>
<div class="form-group required"><label class="form-label required" for="name"><span class="text">待办名称</span></label><input class="form-control" type="text" name="name" value="" required /></div>
<div zui-create zui-create-pripicker="{&quot;name&quot;:&quot;pri&quot;,&quot;required&quot;:true,&quot;defaultValue&quot;:3,&quot;items&quot;:{&quot;1&quot;:&quot;1&quot;,&quot;3&quot;:&quot;3&quot;}}"></div>
<zen-editor name="desc" placeholder="可以在编辑器直接贴图。"></zen-editor><textarea class="form-control" rows="1"></textarea>
<div class="form-group required"><label class="form-label required">起止时间</label><select name="begin"><option value="0900">09:00</option><option value="1000" selected>10:00</option></select><select name="end"><option value="1030" selected>10:30</option><option value="1100">11:00</option></select></div>
<div class="checkbox-primary"><input type="checkbox" id="switchTime" name="switchTime" value="on" /><label for="switchTime">待定</label></div>
</form></div></body></html>`

// todoEditPage22 是待办编辑页的骨架：「私人事务」勾选框没写 value，时间那项
// 「待定」叫 dateSwitcher。
const todoEditPage22 = `<!DOCTYPE html><html><body><div id="mainContent">
<form class="form form-ajax" action="/biz/index.php?m=todo&amp;f=edit&amp;todoID=5" method="post">
<input type="hidden" name="uid" value="6b14bf8dad0f7" />
<input type="hidden" name="lastEditedDate" value="2026-12-06 09:50:09" />
<div zui-create zui-create-datePicker="{&quot;multiple&quot;:false,&quot;name&quot;:&quot;date&quot;,&quot;defaultValue&quot;:&quot;2026-12-06&quot;}"></div>
<div class="checkbox-primary"><input type="checkbox" id="switchDate" name="switchDate" /><label for="switchDate">待定</label></div>
<select name="type"><option value="custom" selected>自定义</option><option value="bug">Bug</option></select>
<div class="checkbox-primary"><input type="checkbox" id="private" name="private" /><label for="private">私人事务</label></div>
<div class="form-group required"><label class="form-label required" for="name">待办名称</label><input type="text" name="name" value="整理周报" required /></div>
<select name="begin"><option value="0950" selected>09:50</option></select><select name="end"><option value="1020" selected>10:20</option></select>
<div class="checkbox-primary"><input type="checkbox" id="dateSwitcher" name="dateSwitcher" value="on" /><label for="dateSwitcher">待定</label></div>
</form></div></body></html>`

// testcaseCreatePage22 是 Bug 转用例的新建页骨架：地址带 from=bug 与 Bug 编号，
// 标题从 Bug 带过来；「自动化」是默认不勾的勾选框，却在一行必填的分组里。
const testcaseCreatePage22 = `<!DOCTYPE html><html><body><div id="mainContent">
<form class="form form-ajax" action="/biz/index.php?m=testcase&amp;f=create&amp;productID=4&amp;branch=0&amp;moduleID=0&amp;from=bug&amp;bugID=312132" method="post" zui-create zui-create-ajaxForm>
<input type="hidden" name="uid" value="6b145e5ca1c22" />
<input type="hidden" name="story" value="9" />
<div zui-create zui-create-picker="{&quot;name&quot;:&quot;product&quot;,&quot;required&quot;:true,&quot;defaultValue&quot;:4,&quot;items&quot;:[{&quot;text&quot;:&quot;调度全链路测试&quot;,&quot;value&quot;:4}]}"></div>
<div zui-create zui-create-picker="{&quot;name&quot;:&quot;module&quot;,&quot;required&quot;:true,&quot;defaultValue&quot;:0,&quot;items&quot;:[{&quot;text&quot;:&quot;/&quot;,&quot;value&quot;:0}]}"></div>
<div class="form-group required"><label class="form-label required">自动化</label><div class="checkbox-primary"><input type="checkbox" name="auto" value="on" /><label>用例类型自动化</label></div></div>
<select name="type"><option value="interface">接口测试</option><option value="feature" selected>功能测试</option></select>
<div zui-create zui-create-picker="{&quot;multiple&quot;:true,&quot;name&quot;:&quot;stage&quot;,&quot;defaultValue&quot;:[&quot;&quot;],&quot;items&quot;:[{&quot;text&quot;:&quot;单元测试环节&quot;,&quot;value&quot;:&quot;unittest&quot;}]}"></div>
<div class="form-group required"><label class="form-label required" for="title">标题</label><input type="text" name="title" value="实机回归 Bug 1206-0249" /></div>
<div zui-create zui-create-pripicker="{&quot;name&quot;:&quot;pri&quot;,&quot;required&quot;:true,&quot;defaultValue&quot;:3,&quot;items&quot;:{&quot;3&quot;:&quot;3&quot;}}"></div>
<textarea name="precondition" rows="2"></textarea><input type="text" name="keywords" value="" />
</form></div></body></html>`

// 三张地盘列表页的行（22.7 实机 dtable 的 data）：待办的 status 是状态码、date
// 是待办日期；测试单的 status 是页面文字、状态码在 rawStatus 里；用例的行里
// 只有产品编号。
const (
	todoRows = `{"id":7,"name":"实机回归·待办·已完成","pri":3,"date":"2026-12-06","begin":"0950","end":"1020","status":"done","private":0,"assignedBy":"productManager","account":"productManager","type":"custom","assignedDate":"2026-12-06 09:50:09"},
{"id":6,"name":"实机回归·待办·进行中","pri":3,"date":"2026-12-06","begin":"0950","end":"1020","status":"doing","assignedDate":"2026-12-06 09:50:09"},
{"id":9,"name":"日期待定的待办","pri":1,"date":"2030-01-01","begin":"2400","end":"2400","status":"wait"}`

	testTaskRows = `{"id":2,"project":2,"product":1,"name":"实机回归·测试单","execution":3,"build":1,"owner":"productManager","pri":3,"begin":"2026-12-06","end":"2026-12-07","status":"未开始","members":"产品经理","createdDate":"2026-12-06 09:51:07","executionName":"企业网站第一期","projectName":"企业管理系统","productName":"公司企业网站建设","rawStatus":"wait"},
{"id":1,"name":"阻塞中的测试单","pri":2,"begin":"2026-12-01","end":"2026-12-02","status":"被阻塞","createdDate":"2026-12-01 08:00:00","executionName":"企业网站第一期","rawStatus":"blocked"}`

	testCaseRows = `{"id":5,"title":"实机回归·用例·Bug转用例","pri":3,"product":4,"status":"normal","openedBy":"productManager","openedDate":"2026-12-06 09:50:09","story":9,"fromBug":312132},
{"id":6,"title":"等我评审的用例","product":4,"status":"wait","openedBy":"dev2","openedDate":"2026-12-05 18:00:00"}`

	// 「指派给我」的用例一行是一次测试执行（run 是执行编号，task 是测试单）：
	// 用例 3 在两张测试单里各有一行。
	assignedCaseRows = `{"run":9,"task":2,"case":4,"version":1,"assignedTo":"productManager","lastRunner":"","lastRunDate":"","lastRunResult":"未执行","lastRunStatus":"normal","id":4,"project":0,"pri":3,"title":"成果展示测试用例","type":"feature","openedBy":"admin","openedDate":"2024-04-02 16:25:09","product":1,"status":"normal","story":3,"taskName":"实机回归·测试单","actions":[{"name":"runResult","disabled":false}]},
{"run":3,"task":1,"case":3,"version":1,"assignedTo":"productManager","lastRunner":"admin","lastRunDate":"2024-04-02 16:30:26","lastRunResult":"pass","lastRunStatus":"normal","id":3,"project":0,"pri":3,"title":"新闻中心的测试用例","type":"feature","openedBy":"admin","openedDate":"2024-04-02 16:24:38","product":1,"status":"normal","story":2,"taskName":"企业网站第一期测试任务"},
{"run":8,"task":2,"case":3,"version":1,"assignedTo":"productManager","lastRunner":"","lastRunDate":"","lastRunResult":"未执行","lastRunStatus":"normal","id":3,"project":0,"pri":3,"title":"新闻中心的测试用例","type":"feature","openedBy":"admin","openedDate":"2024-04-02 16:24:38","product":1,"status":"normal","story":2,"taskName":"实机回归·测试单"}`
)

// 三类对象的列表：类型、状态码、日期、地址各自取对；行里没有优先级时为 0。
func TestParseOtherObjectLists(t *testing.T) {
	todos, err := ParseMyTodos([]byte(dtableAssignedPage(3, 100, todoRows)), objectBase+"index.php?m=my&f=todo&browseType=all&userID=0&status=all")
	if err != nil {
		t.Fatalf("ParseMyTodos: %v", err)
	}
	want := []domain.Item{
		{ID: "7", Type: domain.ItemTodo, Title: "实机回归·待办·已完成", Project: "禅道待办", Status: "done", UpdatedAt: "2026-12-06 09:50:09",
			URL: objectBase + "index.php?f=view&m=todo&todoID=7", Deadline: "2026-12-06", Pri: 3},
		{ID: "6", Type: domain.ItemTodo, Title: "实机回归·待办·进行中", Project: "禅道待办", Status: "doing", UpdatedAt: "2026-12-06 09:50:09",
			URL: objectBase + "index.php?f=view&m=todo&todoID=6", Deadline: "2026-12-06", Pri: 3},
		{ID: "9", Type: domain.ItemTodo, Title: "日期待定的待办", Project: "禅道待办", Status: "wait", UpdatedAt: "",
			URL: objectBase + "index.php?f=view&m=todo&todoID=9", Deadline: "2030-01-01", Pri: 1},
	}
	if !reflect.DeepEqual(todos, want) {
		t.Fatalf("todos = %#v\nwant %#v", todos, want)
	}

	tasks, err := ParseMyTestTasks([]byte(dtableAssignedPage(2, 100, testTaskRows)), objectBase+"index.php?m=my&f=work&mode=testtask&browseType=wait&param=0")
	if err != nil {
		t.Fatalf("ParseMyTestTasks: %v", err)
	}
	wantTasks := []domain.Item{
		{ID: "2", Type: domain.ItemTestTask, Title: "实机回归·测试单", Project: "企业管理系统", Status: "wait", UpdatedAt: "2026-12-06 09:51:07",
			URL: objectBase + "index.php?f=view&m=testtask&testtaskID=2", Deadline: "2026-12-07", Pri: 3},
		{ID: "1", Type: domain.ItemTestTask, Title: "阻塞中的测试单", Project: "企业网站第一期", Status: "blocked", UpdatedAt: "2026-12-01 08:00:00",
			URL: objectBase + "index.php?f=view&m=testtask&testtaskID=1", Deadline: "2026-12-02", Pri: 2},
	}
	if !reflect.DeepEqual(tasks, wantTasks) {
		t.Fatalf("test tasks = %#v\nwant %#v", tasks, wantTasks)
	}

	cases, err := ParseMyTestCases([]byte(dtableAssignedPage(2, 100, testCaseRows)), objectBase+"index.php?m=my&f=contribute&mode=testcase&browseType=openedbyme&param=0")
	if err != nil {
		t.Fatalf("ParseMyTestCases: %v", err)
	}
	// 用例的行里只有产品编号：项目名先用占位，由网关换成产品的名字；没有优先级的
	// 行是 0。
	wantCases := []domain.Item{
		{ID: "5", Type: domain.ItemTestCase, Title: "实机回归·用例·Bug转用例", Project: "产品 #4", Status: "normal", UpdatedAt: "2026-12-06 09:50:09",
			URL: objectBase + "index.php?caseID=5&f=view&m=testcase", Pri: 3},
		{ID: "6", Type: domain.ItemTestCase, Title: "等我评审的用例", Project: "产品 #4", Status: "wait", UpdatedAt: "2026-12-05 18:00:00",
			URL: objectBase + "index.php?caseID=6&f=view&m=testcase"},
	}
	if !reflect.DeepEqual(cases, wantCases) {
		t.Fatalf("test cases = %#v\nwant %#v", cases, wantCases)
	}

	// 空列表与没有这张表都不是一回事。
	empty, err := ParseMyTodos([]byte(dtableAssignedPage(0, 100)), objectBase+"index.php?m=my&f=todo&browseType=undone")
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty todos = %#v, %v", empty, err)
	}
	// 禅道待办的「私人事务」：行里 private=1 才算，0 或没有都是 false。
	private, err := ParseMyTodos([]byte(dtableAssignedPage(1, 100, `{"id":11,"name":"私人事务","pri":3,"date":"2026-12-06","begin":"1030","end":"1100","status":"wait","private":1,"assignedDate":"2026-12-06 10:00:00"}`)), objectBase+"index.php?m=my&f=todo&browseType=undone")
	if err != nil || len(private) != 1 || !private[0].Private {
		t.Fatalf("a private todo parsed as %#v, %v", private, err)
	}
	if _, err := ParseMyTodos([]byte(`<html><body>没有权限</body></html>`), objectBase+"index.php?m=my&f=todo"); !errors.Is(err, ErrUnexpectedStructure) {
		t.Fatalf("a page without the table parsed as %v", err)
	}
}

// 地盘「指派给我的用例」一行是一次测试执行：同一条用例关联进两张测试单就有
// 两行，按用例合并成一条，页面上靠前的留下；状态列没显示出来时行里是状态码。
func TestParseAssignedCasesMergesRunsOfOneCase(t *testing.T) {
	cases, err := ParseMyTestCases([]byte(dtableAssignedPage(3, 100, assignedCaseRows)), objectBase+"index.php?m=my&f=work&mode=testcase&browseType=assigntome&param=0")
	if err != nil {
		t.Fatalf("ParseMyTestCases: %v", err)
	}
	want := []domain.Item{
		{ID: "4", Type: domain.ItemTestCase, Title: "成果展示测试用例", Project: "产品 #1", Status: "normal", UpdatedAt: "2024-04-02 16:25:09",
			URL: objectBase + "index.php?caseID=4&f=view&m=testcase", Pri: 3},
		{ID: "3", Type: domain.ItemTestCase, Title: "新闻中心的测试用例", Project: "产品 #1", Status: "normal", UpdatedAt: "2024-04-02 16:24:38",
			URL: objectBase + "index.php?caseID=3&f=view&m=testcase", Pri: 3},
	}
	if !reflect.DeepEqual(cases, want) {
		t.Fatalf("assigned cases = %#v\nwant %#v", cases, want)
	}

	// 别的列表里编号重复仍说明认错了行。
	duplicated := strings.Replace(testTaskRows, `"id":1,`, `"id":2,`, 1)
	if _, err := ParseMyTestTasks([]byte(dtableAssignedPage(2, 100, duplicated)), objectBase+"index.php?m=my&f=work&mode=testtask"); !errors.Is(err, ErrDuplicateItemID) {
		t.Fatalf("duplicate ids in a test task list parsed as %v", err)
	}
}

// 地盘列表的地址：禅道待办走 my&f=todo（userID=0 是当前账号，status 照地盘页签
// 自己的链接：未完成是 undone，其余是 all）；用例、测试单走「待处理 / 贡献」的
// 路由。服务层按页读到总数为止。
func TestServiceFetchOtherObjectLists(t *testing.T) {
	for _, tc := range []struct {
		name  string
		view  domain.MyListView
		path  string
		rows  string
		count int
		first domain.Item
	}{
		{"未完成的待办", domain.MyListView{Source: domain.MyListTodo, Kind: domain.ItemTodo, BrowseType: "undone"},
			"/biz/index.php?m=my&f=todo&browseType=undone&userID=0&status=undone&orderBy=id_desc&recTotal=0&recPerPage=100&pageID=1",
			todoRows, 3, domain.Item{ID: "7", Type: domain.ItemTodo}},
		{"指派给我的待办", domain.MyListView{Source: domain.MyListTodo, Kind: domain.ItemTodo, BrowseType: "all"},
			"/biz/index.php?m=my&f=todo&browseType=all&userID=0&status=all&orderBy=id_desc&recTotal=0&recPerPage=100&pageID=1",
			todoRows, 3, domain.Item{ID: "7", Type: domain.ItemTodo}},
		{"待定的待办", domain.MyListView{Source: domain.MyListTodo, Kind: domain.ItemTodo, BrowseType: "future"},
			"/biz/index.php?m=my&f=todo&browseType=future&userID=0&status=all&orderBy=id_desc&recTotal=0&recPerPage=100&pageID=1",
			todoRows, 3, domain.Item{ID: "7", Type: domain.ItemTodo}},
		{"指派给我的用例", domain.MyListView{Source: domain.MyListWork, Kind: domain.ItemTestCase, BrowseType: "assigntome"},
			"/biz/index.php?m=my&f=work&mode=testcase&browseType=assigntome&param=0&orderBy=id_desc&recTotal=0&recPerPage=100&pageID=1",
			testCaseRows, 2, domain.Item{ID: "5", Type: domain.ItemTestCase}},
		{"我建的用例", domain.MyListView{Source: domain.MyListContribute, Kind: domain.ItemTestCase, BrowseType: "openedbyme"},
			"/biz/index.php?m=my&f=contribute&mode=testcase&browseType=openedbyme&param=0&orderBy=id_desc&recTotal=0&recPerPage=100&pageID=1",
			testCaseRows, 2, domain.Item{ID: "5", Type: domain.ItemTestCase}},
		{"我参与的测试单", domain.MyListView{Source: domain.MyListWork, Kind: domain.ItemTestTask, BrowseType: "wait"},
			"/biz/index.php?m=my&f=work&mode=testtask&browseType=wait&param=0&orderBy=id_desc&recTotal=0&recPerPage=100&pageID=1",
			testTaskRows, 2, domain.Item{ID: "2", Type: domain.ItemTestTask}},
		{"已测的测试单", domain.MyListView{Source: domain.MyListContribute, Kind: domain.ItemTestTask, BrowseType: "done"},
			"/biz/index.php?m=my&f=contribute&mode=testtask&browseType=done&param=0&orderBy=id_desc&recTotal=0&recPerPage=100&pageID=1",
			testTaskRows, 2, domain.Item{ID: "2", Type: domain.ItemTestTask}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, requests := myWorkRequests(t, func(w http.ResponseWriter, r *http.Request, page, perPage int) {
				if r.URL.RequestURI() != tc.path {
					t.Errorf("unexpected request: %s", r.URL.RequestURI())
					http.NotFound(w, r)
					return
				}
				fmt.Fprint(w, dtableAssignedPage(tc.count, perPage, tc.rows))
			})
			client, err := New(server.URL+"/biz/", "test-user", "test-password")
			if err != nil {
				t.Fatal(err)
			}
			client.Edition = EditionStandard
			items, err := NewService(client).FetchMyListView(context.Background(), tc.view)
			if err != nil {
				t.Fatalf("FetchMyListView: %v", err)
			}
			if len(items) != tc.count || items[0].ID != tc.first.ID || items[0].Type != tc.first.Type {
				t.Fatalf("items = %#v, want %d starting with %#v", items, tc.count, tc.first)
			}
			// 用例行里只有产品编号：服务层原样留着「产品 #4」这个占位，由网关按
			// 产品目录换成名字。
			if tc.first.Type == domain.ItemTestCase && items[0].Project != "产品 #4" {
				t.Errorf("case project = %q, want the placeholder", items[0].Project)
			}
			if !reflect.DeepEqual(*requests, []string{tc.path}) {
				t.Fatalf("requests = %#v", *requests)
			}
		})
	}
	// 定义不合法的列表照常拒绝。
	if _, err := NewService(&Client{}).FetchMyListView(context.Background(), domain.MyListView{Source: domain.MyListWork, Kind: domain.ItemTodo, BrowseType: "undone"}); err == nil {
		t.Fatal("a todo in the work source was accepted")
	}
	if _, err := NewService(&Client{}).FetchMyListView(context.Background(), domain.MyListView{Source: domain.MyListContribute, Kind: domain.ItemTodo, BrowseType: "undone"}); err == nil {
		t.Fatal("a todo in the contribute source was accepted")
	}
}

// 三类对象的详情页：标题、状态、正文、操作链接与侧栏字段。待办与测试单的侧栏是
// 两列表格；状态没有 status- 类名，待办按工具条给的操作推，推不出再看侧栏的状态
// 文字。隐藏的弹窗、下拉菜单与悬浮工具条不进正文。
func TestParseOtherObjectDetailPages(t *testing.T) {
	todo, err := ParseItemDetail([]byte(todoViewPage22), objectBase+"index.php?m=todo&f=view&todoID=5", domain.ItemTodo, "5")
	if err != nil {
		t.Fatalf("todo detail: %v", err)
	}
	if todo.Title != "整理周报" || todo.Status != "wait" {
		t.Errorf("todo title/status = %q/%q", todo.Title, todo.Status)
	}
	if todo.Main != "描述\n\n周五下班前整理完" {
		t.Errorf("todo main = %q: hidden dialogs and the toolbar leaked into the body", todo.Main)
	}
	wantLinks := map[string]string{
		"start":  "index.php?m=todo&f=start&todoID=5",
		"edit":   "index.php?m=todo&f=edit&todoID=5",
		"finish": "index.php?m=todo&f=finish&todoID=5",
	}
	if !reflect.DeepEqual(todo.ActionLinks, wantLinks) {
		t.Errorf("todo action links = %#v, want %#v (view and delete are not app actions)", todo.ActionLinks, wantLinks)
	}
	wantFields := []domain.DetailField{
		{Label: "优先级", Value: "3"}, {Label: "状态", Value: "未开始"}, {Label: "类型", Value: "自定义"},
		{Label: "由谁创建", Value: "产品经理"}, {Label: "日期", Value: "2026-12-06"},
		{Label: "起止时间", Value: "09:50 ~ 10:20"}, {Label: "指派给", Value: "产品经理"},
	}
	if len(todo.Sections) != 1 || todo.Sections[0].Title != "基本信息" || !reflect.DeepEqual(todo.Sections[0].Fields, wantFields) {
		t.Errorf("todo sections = %#v", todo.Sections)
	}

	// 工具条里没有状态操作（周期待办、或账号没有权限）时按侧栏的状态文字推。
	noToolbar := strings.ReplaceAll(todoViewPage22, `class="ajax-submit ghost btn btn-default"`, `class="ghost btn btn-default" hidden`)
	noToolbar = strings.ReplaceAll(noToolbar, `href="/biz/index.php?m=todo&amp;f=start&amp;todoID=5"`, `href="#start"`)
	noToolbar = strings.ReplaceAll(noToolbar, `href="/biz/index.php?m=todo&amp;f=finish&amp;todoID=5"`, `href="#finish"`)
	noToolbar = strings.ReplaceAll(noToolbar, "<td>未开始</td>", "<td>已关闭</td>")
	closed, err := ParseItemDetail([]byte(noToolbar), objectBase+"index.php?m=todo&f=view&todoID=5", domain.ItemTodo, "5")
	if err != nil {
		t.Fatalf("todo detail without toolbar: %v", err)
	}
	if closed.Status != "closed" {
		t.Errorf("status without toolbar links = %q, want it read from the side table", closed.Status)
	}
	if _, ok := closed.ActionLinks["start"]; ok {
		t.Error("a link that does not point at the start action was accepted")
	}

	task, err := ParseItemDetail([]byte(testtaskViewPage22), objectBase+"index.php?m=testtask&f=view&testtaskID=2", domain.ItemTestTask, "2")
	if err != nil {
		t.Fatalf("testtask detail: %v", err)
	}
	if task.Title != "实机回归·测试单" || task.Status != "wait" || task.Main != "描述\n\n测一遍登录" {
		t.Errorf("testtask title/status/main = %q/%q/%q", task.Title, task.Status, task.Main)
	}
	if len(task.ActionLinks) != 1 || task.ActionLinks["edit"] != "index.php?m=testtask&f=edit&taskID=2" {
		t.Errorf("testtask action links = %#v, want only edit (the links use taskID)", task.ActionLinks)
	}
	if len(task.Sections) != 1 || task.Sections[0].Title != "基本信息" || len(task.Sections[0].Fields) != 8 {
		t.Fatalf("testtask sections = %#v", task.Sections)
	}
	if got := task.Sections[0].Fields[0]; got.Label != "所属执行" || got.Value != "企业网站第一期" || got.URL == "" {
		t.Errorf("所属执行 = %#v, want the execution link", got)
	}
	if got := task.Sections[0].Fields[7]; got.Label != "当前状态" || got.Value != "未开始" {
		t.Errorf("当前状态 = %#v", got)
	}

	testCase, err := ParseItemDetail([]byte(testcaseViewPage22), objectBase+"index.php?m=testcase&f=view&caseID=5", domain.ItemTestCase, "5")
	if err != nil {
		t.Fatalf("testcase detail: %v", err)
	}
	if testCase.Title != "实机回归·用例" || testCase.Status != "normal" {
		t.Errorf("testcase title/status = %q/%q", testCase.Title, testCase.Status)
	}
	if testCase.Scope != (domain.DetailScope{Product: "4", ProductLabel: "调度全链路测试"}) {
		t.Errorf("testcase scope = %#v", testCase.Scope)
	}
	if len(testCase.ActionLinks) != 0 {
		t.Errorf("testcase action links = %#v, want none for an account without review/edit", testCase.ActionLinks)
	}
	if len(testCase.Sections) != 1 || len(testCase.Sections[0].Fields) != 5 || testCase.Sections[0].Fields[4].Label != "用例状态" {
		t.Errorf("testcase sections = %#v", testCase.Sections)
	}
	// 换了界面语言、状态文字对不上时留空，不瞎猜。
	foreign := strings.ReplaceAll(testcaseViewPage22, "<span class=\"text\">正常</span>", "<span class=\"text\">Normal</span>")
	if got, _ := ParseItemDetail([]byte(foreign), objectBase+"index.php?m=testcase&f=view&caseID=5", domain.ItemTestCase, "5"); got.Status != "" {
		t.Errorf("unknown status text gave %q", got.Status)
	}
}

// 状态文字到状态码的对照只认以「状态」结尾的标签，值要在语言包的清单里。
func TestDetailStatusFromSections(t *testing.T) {
	sections := []domain.DetailSection{{Fields: []domain.DetailField{
		{Label: "优先级", Value: "3"}, {Label: "用例状态", Value: "被阻塞"}, {Label: "评审状态", Value: "未评审"},
	}}}
	if got := detailStatusFromSections(domain.ItemTestCase, sections); got != "blocked" {
		t.Errorf("case status = %q", got)
	}
	if got := detailStatusFromSections(domain.ItemTask, sections); got != "" {
		t.Errorf("tasks do not read status from text: %q", got)
	}
	if got := detailStatusFromSections(domain.ItemTodo, sections); got != "" {
		t.Errorf("a value outside the todo list gave %q", got)
	}
	blocked := []domain.DetailSection{{Fields: []domain.DetailField{{Label: "当前状态", Value: "被阻塞"}}}}
	if got := detailStatusFromSections(domain.ItemTestTask, blocked); got != "blocked" {
		t.Errorf("blocked test task = %q", got)
	}
	if todoStatusFromLinks(domain.ItemTask, map[string]string{"start": "x"}) != "" {
		t.Error("task links were read as a todo status")
	}
	for links, want := range map[string]string{
		"start|edit|finish": "wait", "edit|finish": "doing", "activate|close|edit": "done", "activate|edit": "closed", "edit": "",
	} {
		got := todoStatusFromLinks(domain.ItemTodo, linksOf(links))
		if got != want {
			t.Errorf("status for %q = %q, want %q", links, got, want)
		}
	}
}

func linksOf(names string) map[string]string {
	links := map[string]string{}
	for _, name := range strings.Split(names, "|") {
		if name != "" {
			links[name] = "index.php?m=todo&f=" + name + "&todoID=5"
		}
	}
	return links
}

// 操作地址：用例的编号参数是 caseID，测试单的操作是 taskID（详情页才是
// testtaskID）；企业版是「对象-方法-编号」。详情页里的伪静态链接也认。
func TestOtherObjectActionPaths(t *testing.T) {
	standard, err := New(objectBase, "test-user", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	enterprise, _ := New(objectBase, "test-user", "test-password")
	enterprise.Edition = EditionEnterprise
	for _, tc := range []struct{ object, action, id, query, pretty string }{
		{"todo", "start", "5", "index.php?m=todo&f=start&todoID=5", "todo-start-5.html"},
		{"todo", "assignTo", "5", "index.php?m=todo&f=assignTo&todoID=5", "todo-assignTo-5.html"},
		{"testcase", "review", "6", "index.php?m=testcase&f=review&caseID=6", "testcase-review-6.html"},
		{"testcase", "edit", "6", "index.php?m=testcase&f=edit&caseID=6", "testcase-edit-6.html"},
		{"testtask", "start", "2", "index.php?m=testtask&f=start&taskID=2", "testtask-start-2.html"},
		{"testtask", "block", "2", "index.php?m=testtask&f=block&taskID=2", "testtask-block-2.html"},
		{"testtask", "close", "2", "index.php?m=testtask&f=close&taskID=2", "testtask-close-2.html"},
		{"testtask", "activate", "2", "index.php?m=testtask&f=activate&taskID=2", "testtask-activate-2.html"},
	} {
		if got, err := standard.actionPagePath(tc.object, tc.action, tc.id); err != nil || got != tc.query {
			t.Errorf("standard %s %s = %q, %v; want %q", tc.object, tc.action, got, err, tc.query)
		}
		if got, err := enterprise.actionPagePath(tc.object, tc.action, tc.id); err != nil || got != tc.pretty {
			t.Errorf("enterprise %s %s = %q, %v; want %q", tc.object, tc.action, got, err, tc.pretty)
		}
	}
	// 没有的操作不认：待办没有删除、暂停；测试单没有指派。
	for _, tc := range [][2]string{{"todo", "delete"}, {"todo", "pause"}, {"testtask", "assignTo"}, {"testcase", "close"}, {"ticket", "edit"}} {
		if _, err := standard.actionPagePath(tc[0], tc[1], "5"); err == nil {
			t.Errorf("%s %s got a path", tc[0], tc[1])
		}
	}
	// 企业版详情页里的伪静态链接：testtask-… 不能被当成 task-…。
	page := []byte(`<a href="/biz/todo-start-5.html">开始</a><a href="/biz/testtask-start-2.html">开始</a><a href="/biz/testtask-edit-2.html">编辑</a><a href="/biz/testcase-review-6.html">评审</a>`)
	base, _ := url.Parse(objectBase)
	if links := parseActionLinks(page, base, "testtask", "2"); !reflect.DeepEqual(links, map[string]string{"start": "testtask-start-2.html", "edit": "testtask-edit-2.html"}) {
		t.Errorf("testtask links = %#v", links)
	}
	if links := parseActionLinks(page, base, "todo", "5"); !reflect.DeepEqual(links, map[string]string{"start": "todo-start-5.html"}) {
		t.Errorf("todo links = %#v", links)
	}
	if links := parseActionLinks(page, base, "testcase", "6"); !reflect.DeepEqual(links, map[string]string{"review": "testcase-review-6.html"}) {
		t.Errorf("testcase links = %#v", links)
	}
	if links := parseActionLinks(page, base, "task", "2"); len(links) != 0 {
		t.Errorf("testtask links were read as task actions: %#v", links)
	}
	// 请求即执行的只有禅道待办那四个；任务、测试单同名的开始 / 关闭是表单。
	for _, tc := range []struct {
		object, action string
		want           bool
	}{
		{"todo", "start", true}, {"todo", "FINISH", true}, {"todo", "activate", true}, {"todo", "close", true},
		{"todo", "assignTo", false}, {"todo", "edit", false}, {"task", "start", false}, {"task", "close", false},
		{"testtask", "start", false}, {"testtask", "close", false}, {"testcase", "review", false},
	} {
		if got := isDirectAction(tc.object, tc.action); got != tc.want {
			t.Errorf("isDirectAction(%s, %s) = %v", tc.object, tc.action, got)
		}
	}
}

// 读「表单」等于执行：禅道待办的开始 / 完成 / 激活 / 关闭不能当表单去读；测试单
// 的开始是表单页，照常读。
func TestTodoDirectActionsAreNeverFetchedAsForms(t *testing.T) {
	for _, action := range []string{"start", "finish", "activate", "close"} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t.Errorf("the %s page was requested: that executes the action (%s %s)", action, r.Method, r.URL.RequestURI())
			http.NotFound(w, r)
		}))
		client, err := New(server.URL+"/biz/", "test-user", "test-password")
		if err != nil {
			t.Fatal(err)
		}
		_, err = client.FetchActionForm(context.Background(), "todo", action, "5")
		if !errors.Is(err, ErrActionExecutesOnOpen) {
			t.Errorf("FetchActionForm(todo, %s) = %v, want ErrActionExecutesOnOpen", action, err)
		}
		if _, err = NewService(client).FetchActionForm(context.Background(), domain.ItemTodo, "5", action, ""); !errors.Is(err, ErrActionExecutesOnOpen) {
			t.Errorf("service FetchActionForm(todo, %s) = %v", action, err)
		}
		server.Close()
	}

	// 直接执行：按 AJAX 请求详情页给的链接，禅道回成功的 JSON 才算成功。
	var requested []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case isRefreshRandomRequest(r):
			fmt.Fprint(w, "123456")
		case isLoginRequest(r):
			fmt.Fprint(w, `{"result":"success"}`)
		case r.Method == http.MethodGet && r.URL.RequestURI() == "/biz/index.php?m=todo&f=start&todoID=5":
			requested = append(requested, "start")
			if r.Header.Get("X-Requested-With") != "XMLHttpRequest" {
				t.Errorf("start was not requested as AJAX: %v", r.Header)
			}
			fmt.Fprint(w, `{"result":"success","message":"保存成功","closeModal":true,"load":true}`)
		case r.Method == http.MethodGet && r.URL.RequestURI() == "/biz/index.php?m=todo&f=finish&todoID=5":
			requested = append(requested, "finish")
			fmt.Fprint(w, `{"result":"success","message":"保存成功","closeModal":true,"load":true}`)
		case r.Method == http.MethodGet && r.URL.RequestURI() == "/biz/index.php?m=todo&f=close&todoID=7":
			requested = append(requested, "close")
			fmt.Fprint(w, `{"result":"fail","message":"该待办不是已完成状态，不能关闭。"}`)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.RequestURI())
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client, err := New(server.URL+"/biz/", "alice", "secret")
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Login(context.Background()); err != nil {
		t.Fatal(err)
	}
	service := NewService(client)
	if err := service.RunItemActionWithFields(context.Background(), domain.ItemTodo, "5", "start", nil, "index.php?m=todo&f=start&todoID=5", ""); err != nil {
		t.Fatalf("start: %v", err)
	}
	// 没有链接时按「对象-方法-编号」拼。
	if err := service.RunItemAction(context.Background(), domain.ItemTodo, "5", "finish"); err != nil {
		t.Fatalf("finish: %v", err)
	}
	err = service.RunItemAction(context.Background(), domain.ItemTodo, "7", "close")
	var rejected *rejectedAction
	if !errors.As(err, &rejected) || rejected.detail != "该待办不是已完成状态，不能关闭。" {
		t.Fatalf("close = %v, want the reason ZenTao gave", err)
	}
	// 只读时在发任何请求之前拒绝。
	client.SetReadOnly(true)
	before := len(requested)
	if err := service.RunItemAction(context.Background(), domain.ItemTodo, "5", "start"); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("read-only start = %v", err)
	}
	if len(requested) != before {
		t.Fatal("a read-only instance was written to")
	}
	// 通道层自己也要认得出：禅道待办那几个地址一被 GET 就写（两种写法都算）；
	// 任务、需求的同名方法是表单页，地盘的待办列表只是读，都不算。
	for _, path := range []string{
		"index.php?m=todo&f=Start&todoID=5", "index.php?m=todo&f=finish&todoID=5",
		"index.php?m=todo&f=activate&todoID=7", "index.php?m=todo&f=close&todoID=7",
		"/biz/todo-finish-9.html", "/biz/todo-ACTIVATE-7.html",
	} {
		if client.readAllowed(http.MethodGet, path) {
			t.Errorf("readAllowed(GET %s) = true, want false", path)
		}
	}
	for _, path := range []string{
		"index.php?m=task&f=start&taskID=28", "index.php?m=story&f=activate&storyID=10", "index.php?m=todo&f=view&todoID=5",
		"/biz/task-close-28.html", "/biz/my-todo-undone-0-all-id_desc-0-100-1.html",
		"index.php?m=my&f=todo&browseType=undone&userID=0&status=undone",
	} {
		if !client.readAllowed(http.MethodGet, path) {
			t.Errorf("readAllowed(GET %s) = false, want true", path)
		}
	}
}

// 备注是通用的 action::comment：禅道待办、用例、测试单的详情页没有表单，取
// action/comment 弹窗页；地址里的编号参数按对象定（用例是 caseID）。不认识的
// 对象照旧拒绝。
func TestCommentOnOtherObjects(t *testing.T) {
	if got, _ := commentPagePath(domain.ItemTodo, "5"); got != "index.php?m=todo&f=view&todoID=5" {
		t.Errorf("todo comment page = %q", got)
	}
	if got, _ := commentPagePath(domain.ItemTestCase, "5"); got != "index.php?m=testcase&f=view&caseID=5" {
		t.Errorf("testcase comment page = %q", got)
	}
	if got, _ := commentDialogPath(domain.ItemTestTask, "2"); got != "index.php?m=action&f=comment&objectType=testtask&objectID=2" {
		t.Errorf("testtask comment dialog = %q", got)
	}
	for _, kind := range []domain.ItemType{"ticket", "feedback", ""} {
		if _, err := commentPagePath(kind, "5"); !errors.Is(err, ErrInvalidPagination) {
			t.Errorf("comment page for %q: %v", kind, err)
		}
	}

	var posted string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case isRefreshRandomRequest(r):
			fmt.Fprint(w, "123456")
		case isLoginRequest(r):
			fmt.Fprint(w, `{"result":"success"}`)
		case r.Method == http.MethodGet && r.URL.Query().Get("m") == "todo" && r.URL.Query().Get("f") == "view" && r.URL.Query().Get("todoID") == "5":
			// 详情页只有历史记录面板（「添加备注」按钮），没有表单。
			fmt.Fprint(w, `<html><body><div id="mainContent"><div class="detail-header"><div class="entity-title">整理周报</div></div></div></body></html>`)
		case r.Method == http.MethodGet && r.URL.Query().Get("m") == "action" && r.URL.Query().Get("f") == "comment":
			if r.URL.Query().Get("objectType") != "todo" || r.URL.Query().Get("objectID") != "5" {
				t.Errorf("unexpected comment dialog query: %s", r.URL.RawQuery)
			}
			fmt.Fprint(w, `<html><body><form class="comment-form" method="post"><zen-editor name="comment"></zen-editor><input type="hidden" name="uid" value="comment-token-5"></form></body></html>`)
		case r.Method == http.MethodPost && r.URL.Query().Get("f") == "comment":
			if err := r.ParseForm(); err != nil {
				t.Errorf("ParseForm: %v", err)
			}
			if got := r.PostForm.Get("comment"); got != "<p>备注一行</p>" {
				t.Errorf("comment = %q", got)
			}
			posted = r.URL.RequestURI()
			fmt.Fprint(w, `{"result":"success","closeModal":true}`)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.RequestURI())
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client, err := New(server.URL+"/biz/", "alice", "secret")
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Login(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := NewService(client).AddComment(context.Background(), domain.ItemTodo, "5", "备注一行"); err != nil {
		t.Fatalf("AddComment: %v", err)
	}
	if !strings.Contains(posted, "objectType=todo") || !strings.Contains(posted, "objectID=5") {
		t.Fatalf("posted path = %q", posted)
	}
	if err := NewService(client).AddComment(context.Background(), "ticket", "5", "备注"); !errors.Is(err, ErrInvalidPagination) {
		t.Fatalf("comment on an unknown object = %v", err)
	}
}

// 新建禅道待办：没有范围，地址固定带 date=today、from=todo；日期控件里的 today
// 换成今天的日期；类型与周期不摆成可填项。提交时类型按「自定义」、日期按今天，
// 走 JSON 视图（响应里才有编号）。
func TestCreateTodoWithoutScope(t *testing.T) {
	var postedPath string
	var postedQuery, postedBody url.Values
	_, service, _ := newCreateServer(t, func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("ParseForm: %v", err)
		}
		postedPath, postedQuery, postedBody = r.URL.Path, r.URL.Query(), r.PostForm
		jsonResponse(w, `{"result":"success","message":"保存成功","id":9}`)
	})
	service.now = func() time.Time { return time.Date(2026, 12, 6, 10, 30, 0, 0, time.Local) }
	ctx := context.Background()

	if scopes, err := service.FetchCreateScopes(ctx, domain.ItemTodo); err != nil || scopes != nil {
		t.Fatalf("todo scopes = %#v, %v; todos have no scope", scopes, err)
	}
	form, err := service.FetchCreateForm(ctx, domain.ItemTodo, "", domain.CreateContext{})
	if err != nil {
		t.Fatalf("todo form: %v", err)
	}
	names := make([]string, 0, len(form.Fields))
	for _, field := range form.Fields {
		names = append(names, field.Name)
		if field.Name == "date" && (field.Kind != domain.ActionFieldDate || field.Value != "2026-12-06" || field.Required) {
			t.Errorf("date = %#v, want today's date in a date picker", field)
		}
		if field.Name == "switchDate" && field.Label != "日期待定" {
			t.Errorf("switchDate label = %q", field.Label)
		}
		if field.Name == "switchTime" && field.Label != "时间待定" {
			t.Errorf("switchTime label = %q", field.Label)
		}
		if field.Name == "begin" && (field.Label != "开始时间" || field.Value != "1000") {
			t.Errorf("begin = %#v", field)
		}
		if field.Name == "end" && (field.Label != "结束时间" || field.Value != "1030") {
			t.Errorf("end = %#v", field)
		}
		if field.Name == "name" && (field.Label != "待办名称" || !field.Required) {
			t.Errorf("name = %#v", field)
		}
		if field.Name == "desc" && !field.HTML {
			t.Errorf("desc = %#v, want an HTML editor", field)
		}
	}
	// type（一律自定义）与 cycle（周期配置是空白的隐藏域）不在表单里。
	if got := strings.Join(names, " "); got != "date switchDate assignedTo private name pri desc begin end switchTime" {
		t.Fatalf("todo fields = %q", got)
	}

	id, err := service.CreateItem(ctx, domain.ItemTodo, "", domain.CreateContext{}, map[string][]string{
		"name": {"整理周报"}, "date": {""}, "switchDate": {"on"},
	}, nil, "")
	if err != nil {
		t.Fatalf("CreateItem: %v", err)
	}
	if id != "9" {
		t.Fatalf("created id = %q", id)
	}
	if postedPath != "/biz/index.php" || postedQuery.Get("t") != "json" {
		t.Errorf("posted to %s?t=%q: the id is only in the JSON view's reply", postedPath, postedQuery.Get("t"))
	}
	for key, want := range map[string]string{"m": "todo", "f": "create", "date": "today", "from": "todo"} {
		if got := postedQuery.Get(key); got != want {
			t.Errorf("query %s = %q, want %q", key, got, want)
		}
	}
	// 地址上的 date 还是页面自己的 today；提交内容里的日期由通道给出（禅道只认
	// 提交内容里的，勾了「日期待定」时它按待定处理）。周期的配置原样带着。
	for key, want := range map[string]string{"type": "custom", "name": "整理周报", "switchDate": "on", "date": "2026-12-06",
		"assignedTo": "productManager", "pri": "3", "begin": "1000", "end": "1030", "uid": "6b14bf8d49b1c", "config[type]": "day"} {
		if got := postedBody.Get(key); got != want {
			t.Errorf("body %s = %q, want %q", key, got, want)
		}
	}
	if _, has := postedBody["cycle"]; has {
		t.Errorf("cycle was submitted although it is not in the form: %v", postedBody["cycle"])
	}
}

// 新建待办时界面没带日期、也没勾「待定」：通道补上今天的日期（页面里的 today
// 原样提交会被禅道拒绝）。
func TestCreateTodoFillsTodayWhenTheDateIsMissing(t *testing.T) {
	var posted url.Values
	_, service, _ := newCreateServer(t, func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("ParseForm: %v", err)
		}
		posted = r.PostForm
		jsonResponse(w, `{"result":"success","id":10}`)
	})
	service.now = func() time.Time { return time.Date(2026, 12, 6, 10, 30, 0, 0, time.Local) }
	if _, err := service.CreateItem(context.Background(), domain.ItemTodo, "", domain.CreateContext{}, map[string][]string{"name": {"整理周报"}}, nil, ""); err != nil {
		t.Fatalf("CreateItem: %v", err)
	}
	if posted.Get("date") != "2026-12-06" || posted.Get("type") != "custom" {
		t.Fatalf("date = %q, type = %q", posted.Get("date"), posted.Get("type"))
	}
	if _, has := posted["switchDate"]; has {
		t.Errorf("switchDate was submitted although it was not checked: %v", posted["switchDate"])
	}
}

// 新建用例：范围是产品；Bug 转用例时地址带 from=bug 与 Bug 编号，表单的提交地址
// 自己带着它们（禅道靠它把用例关联到 Bug）。「自动化」勾选框不当必填。
func TestCreateCaseAndConvertFromBug(t *testing.T) {
	var requested []string
	var postedQuery, postedBody url.Values
	mux := http.NewServeMux()
	mux.HandleFunc("/biz/index.php", func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		if r.Method == http.MethodPost {
			if err := r.ParseForm(); err != nil {
				t.Errorf("ParseForm: %v", err)
			}
			if err := r.ParseForm(); err != nil {
				t.Errorf("ParseForm: %v", err)
			}
			postedQuery, postedBody = r.URL.Query(), r.PostForm
			jsonResponse(w, `{"result":"success","id":6}`)
			return
		}
		requested = append(requested, r.URL.RequestURI())
		switch query.Get("m") + "." + query.Get("f") {
		case "product.all":
			io.WriteString(w, productListPage22)
		case "testcase.create":
			io.WriteString(w, testcaseCreatePage22)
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
	service := NewService(client)
	ctx := context.Background()

	scopes, err := service.FetchCreateScopes(ctx, domain.ItemTestCase)
	if err != nil || len(scopes) != 2 || scopes[0].ID != "3" {
		t.Fatalf("case scopes = %#v, %v, want the product list", scopes, err)
	}
	fromBug := domain.CreateContext{FromBug: "312132", Branch: "0"}
	if !fromBug.ValidFor(domain.ItemTestCase) || (domain.CreateContext{FromBug: "312132", CopyOf: "312132"}).ValidFor(domain.ItemTestCase) ||
		(domain.CreateContext{FromStory: "9"}).ValidFor(domain.ItemTestCase) {
		t.Fatal("create contexts for cases are not validated")
	}
	if domain.CreateScopeField(domain.ItemTestCase) != "product" || domain.CreateScopeLabel(domain.ItemTestCase) != "产品" ||
		!domain.CreateNeedsScope(domain.ItemTestCase) || !domain.CreateNeedsScope(domain.ItemTask) || domain.CreateNeedsScope(domain.ItemTodo) ||
		!domain.CanCreate(domain.ItemTodo) || domain.CanCreate(domain.ItemTestTask) {
		t.Fatal("scope rules for cases/todos/test tasks are wrong")
	}
	requested = nil
	form, err := service.FetchCreateForm(ctx, domain.ItemTestCase, "4", fromBug)
	if err != nil {
		t.Fatalf("case form: %v", err)
	}
	// 新建页地址按 testcase::create 的形参顺序：产品、分支、模块、来源、Bug 编号。
	wantPage := "/biz/index.php?m=testcase&f=create&productID=4&branch=0&moduleID=0&from=bug&bugID=312132&storyID=0"
	if !reflect.DeepEqual(requested, []string{wantPage}) {
		t.Fatalf("requested = %#v", requested)
	}
	var names []string
	for _, field := range form.Fields {
		names = append(names, field.Name)
		switch field.Name {
		case "product":
			if !field.ReadOnly || field.Value != "4" {
				t.Errorf("product = %#v, want the read-only scope", field)
			}
		case "auto":
			if field.Required || field.Kind != domain.ActionFieldCheckbox {
				t.Errorf("auto = %#v, want an optional checkbox", field)
			}
		case "title":
			if !field.Required || field.Value != "实机回归 Bug 1206-0249" {
				t.Errorf("title = %#v, want the bug's title", field)
			}
		}
	}
	if got := strings.Join(names, " "); got != "product module auto type stage[] title pri precondition keywords" {
		t.Fatalf("case fields = %q", got)
	}

	id, err := service.CreateItem(ctx, domain.ItemTestCase, "4", fromBug, map[string][]string{"title": {"登录报错对应的用例"}}, nil, "")
	if err != nil {
		t.Fatalf("CreateItem: %v", err)
	}
	if id != "6" {
		t.Fatalf("created id = %q", id)
	}
	// 提交到表单自己的地址（带着 from=bug 与 Bug 编号）加 JSON 视图。
	// 提交地址是表单自己的（带着 from=bug 与 Bug 编号），再加 JSON 视图。
	if postedQuery.Get("from") != "bug" || postedQuery.Get("bugID") != "312132" || postedQuery.Get("productID") != "4" ||
		postedQuery.Get("moduleID") != "0" || postedQuery.Get("t") != "json" || postedQuery.Get("storyID") != "" {
		t.Errorf("posted to index.php?%s", postedQuery.Encode())
	}
	if postedBody.Get("title") != "登录报错对应的用例" || postedBody.Get("story") != "9" || postedBody.Get("type") != "feature" {
		t.Errorf("title = %q, story = %q, type = %q", postedBody.Get("title"), postedBody.Get("story"), postedBody.Get("type"))
	}
	if _, has := postedBody["auto"]; has {
		t.Errorf("the unchecked auto box was submitted: %v", postedBody["auto"])
	}

	// 普通新建（不带来路）的地址只带产品；企业版的写法照禅道 createLink 的规则。
	path, err := createPagePath(EditionStandard, domain.ItemTestCase, "4", domain.CreateContext{})
	if err != nil || path != "index.php?m=testcase&f=create&productID=4" {
		t.Errorf("plain case path = %q, %v", path, err)
	}
	if path, _ = createPagePath(EditionEnterprise, domain.ItemTestCase, "4", fromBug); path != "testcase-create-4-0-0-bug-312132-0.html" {
		t.Errorf("enterprise case path = %q", path)
	}
	if path, _ = createPagePath(EditionEnterprise, domain.ItemTodo, "", domain.CreateContext{}); path != "todo-create-today-todo.html" {
		t.Errorf("enterprise todo path = %q", path)
	}
	for _, tc := range []struct {
		kind  domain.ItemType
		scope string
		ctx   domain.CreateContext
	}{
		{domain.ItemTestTask, "1", domain.CreateContext{}},
		{domain.ItemTestCase, "", domain.CreateContext{}},
		{domain.ItemTodo, "", domain.CreateContext{FromBug: "312132"}},
	} {
		if _, err := createPagePath(EditionStandard, tc.kind, tc.scope, tc.ctx); !errors.Is(err, ErrCreateScope) {
			t.Errorf("create path for %s in %q with %#v: %v", tc.kind, tc.scope, tc.ctx, err)
		}
	}
	if fromBug, _, _ := createSourceOf("index.php?m=testcase&f=create&productID=4&branch=0&moduleID=0&from=bug&bugID=312132", domain.ItemTestCase); fromBug != "312132" {
		t.Errorf("source bug of the case form = %q", fromBug)
	}
	// 来路编号不是正整数时按 0（不带）处理，不把乱值拼进地址。
	if path, err := createPagePath(EditionStandard, domain.ItemTestCase, "4", domain.CreateContext{FromBug: "312132 OR 1=1"}); err != nil ||
		!strings.HasSuffix(path, "&from=bug&bugID=0&storyID=0") {
		t.Errorf("case path with an invalid source id = %q, %v", path, err)
	}
	if id := createdLinkID("index.php?m=testcase&f=view&caseID=6", domain.ItemTestCase); id != "6" {
		t.Errorf("created case id from a link = %q", id)
	}
}

// 待办表单的字段规矩：编辑页的「私人事务」没写 value 时按 on 提交（禅道只认 on）；
// 类型在新建、编辑页都不摆成可填项；几个「待定」按各自管的那一项命名。
func TestTodoFormFields(t *testing.T) {
	fields, err := ParseActionFields([]byte(todoEditPage22), "todo")
	if err != nil {
		t.Fatalf("ParseActionFields: %v", err)
	}
	var names []string
	for _, field := range fields {
		names = append(names, field.Name+"="+field.Label)
		switch field.Name {
		case "private":
			if field.Kind != domain.ActionFieldCheckbox || len(field.Options) != 1 || field.Options[0].Value != "on" {
				t.Errorf("private = %#v, want a checkbox that submits on", field)
			}
		case "dateSwitcher":
			if field.Label != "时间待定" {
				t.Errorf("dateSwitcher label = %q", field.Label)
			}
		case "switchDate":
			if field.Label != "日期待定" {
				t.Errorf("switchDate label = %q", field.Label)
			}
		}
	}
	if got := strings.Join(names, " "); got != "date=日期 switchDate=日期待定 private=私人事务 name=待办名称 begin=开始时间 end=结束时间 dateSwitcher=时间待定" {
		t.Fatalf("todo edit fields = %q", got)
	}
}

// 按编号打开与详情地址：用例是 caseID，测试单的详情是 testtaskID。
func TestDetailIDParamAndFetchOtherObjectDetail(t *testing.T) {
	for object, want := range map[string]string{"todo": "todoID", "testtask": "testtaskID", "testcase": "caseID", "task": "taskID"} {
		if got := DetailIDParam(object); got != want {
			t.Errorf("DetailIDParam(%s) = %q", object, got)
		}
	}
	for _, tc := range []struct {
		kind domain.ItemType
		id   string
		page string
		path string
	}{
		{domain.ItemTodo, "5", todoViewPage22, "/biz/index.php?m=todo&f=view&todoID=5"},
		{domain.ItemTestTask, "2", testtaskViewPage22, "/biz/index.php?m=testtask&f=view&testtaskID=2"},
		{domain.ItemTestCase, "5", testcaseViewPage22, "/biz/index.php?m=testcase&f=view&caseID=5"},
	} {
		var requested []string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requested = append(requested, r.Method+" "+r.URL.RequestURI())
			fmt.Fprint(w, tc.page)
		}))
		client, err := New(server.URL+"/biz/", "test-user", "test-password")
		if err != nil {
			t.Fatal(err)
		}
		client.Edition = EditionStandard
		detail, err := NewService(client).FetchItemDetail(context.Background(), tc.kind, tc.id)
		server.Close()
		if err != nil {
			t.Fatalf("%s detail: %v", tc.kind, err)
		}
		if !reflect.DeepEqual(requested, []string{"GET " + tc.path}) || detail.URL != server.URL+"/biz"+strings.TrimPrefix(tc.path, "/biz") {
			t.Errorf("%s requested = %#v, url = %q", tc.kind, requested, detail.URL)
		}
	}
	// 企业版沿用伪静态的详情地址。
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RequestURI() != "/biz/todo-view-5.html" {
			t.Errorf("unexpected request: %s", r.URL.RequestURI())
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, todoViewPage22)
	}))
	defer server.Close()
	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	client.Edition = EditionEnterprise
	if _, err := NewService(client).FetchItemDetail(context.Background(), domain.ItemTodo, "5"); err != nil {
		t.Fatalf("enterprise todo detail: %v", err)
	}
	if _, err := NewService(client).FetchItemDetail(context.Background(), "ticket", "5"); err == nil {
		t.Fatal("an unknown object type got a detail")
	}
}
