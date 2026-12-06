package zentao

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"testing"

	"chandao/zentaotray/internal/application"
	"chandao/zentaotray/internal/domain"
)

// batchCall 是探针记下的一次批量请求：方法、地址、POST 的字段、是不是按
// AJAX 发的。
type batchCall struct {
	method, path string
	form         url.Values
	ajax         bool
}

// batchServer 模拟禅道的批量接口：每次请求按 reply 给的 JSON 回，并记下来。
func batchServer(t *testing.T, reply func(string) string) (*Service, *[]batchCall) {
	t.Helper()
	var got []batchCall
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		got = append(got, batchCall{method: r.Method, path: r.URL.RequestURI(), form: r.PostForm,
			ajax: r.Header.Get("X-Requested-With") == "XMLHttpRequest"})
		jsonResponse(w, reply(r.URL.RequestURI()))
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	client, err := New(server.URL+"/biz/", "test-user", "test-password")
	if err != nil {
		t.Fatal(err)
	}
	return NewService(client), &got
}

// 批量操作的地址与禅道列表页批量栏自己拼的一致：方法名、参数名、参数顺序
// 照各模块 control.php 的形参；Bug 指派的人是 base64；企业版按「对象-方法-
// 参数…」的伪静态路由。
func TestBatchRequestPaths(t *testing.T) {
	admin := base64.StdEncoding.EncodeToString([]byte("admin"))
	for _, tc := range []struct {
		kind   domain.ItemType
		action string
		ids    []string
		params map[string]string
		field  string
		path   string
	}{
		{domain.ItemTask, domain.BatchAssignTo, []string{"28", "29"}, map[string]string{"assignedTo": "dev2"}, "taskIdList[]",
			"index.php?m=task&f=batchAssignTo&executionID=0&assignedTo=dev2"},
		{domain.ItemTask, domain.BatchClose, []string{"28"}, nil, "taskIdList[]", "index.php?m=task&f=batchClose&confirm=yes"},
		{domain.ItemTask, domain.BatchCancel, []string{"28"}, nil, "taskIdList[]", "index.php?m=task&f=batchCancel"},
		{domain.ItemBug, domain.BatchAssignTo, []string{"108"}, map[string]string{"assignedTo": "admin"}, "bugIdList[]",
			"index.php?m=bug&f=batchAssignTo&assignedTo=" + url.QueryEscape(admin) + "&productID=0&type=product"},
		{domain.ItemBug, domain.BatchConfirm, []string{"108"}, nil, "bugIdList[]", "index.php?m=bug&f=batchConfirm"},
		{domain.ItemBug, domain.BatchClose, []string{"108"}, nil, "bugIdList[]", "index.php?m=bug&f=batchClose"},
		{domain.ItemBug, domain.BatchResolve, []string{"108"}, map[string]string{"resolution": "bydesign"}, "bugIdList[]",
			"index.php?m=bug&f=batchResolve&resolution=bydesign"},
		{domain.ItemBug, domain.BatchResolve, []string{"108"}, map[string]string{"resolution": "fixed", "resolvedBuild": "trunk"}, "bugIdList[]",
			"index.php?m=bug&f=batchResolve&resolution=fixed&resolvedBuild=trunk"},
		{domain.ItemStory, domain.BatchAssignTo, []string{"9"}, map[string]string{"assignedTo": "dev2"}, "storyIdList[]",
			"index.php?m=story&f=batchAssignTo&storyType=story&assignedTo=dev2"},
		{domain.ItemStory, domain.BatchReview, []string{"9"}, map[string]string{"result": "pass"}, "storyIdList[]",
			"index.php?m=story&f=batchReview&result=pass&storyType=story"},
		{domain.ItemStory, domain.BatchReview, []string{"9"}, map[string]string{"result": "reject", "reason": "postponed"}, "storyIdList[]",
			"index.php?m=story&f=batchReview&result=reject&reason=postponed&storyType=story"},
	} {
		field, path, err := batchRequest(EditionStandard, tc.kind, tc.action, tc.ids, tc.params)
		if err != nil || field != tc.field || path != tc.path {
			t.Errorf("%s %s: %q %q, %v; want %q %q", tc.kind, tc.action, field, path, err, tc.field, tc.path)
		}
	}
	for _, tc := range []struct {
		kind   domain.ItemType
		action string
		path   string
	}{
		{domain.ItemTask, domain.BatchAssignTo, "task-batchAssignTo-0-dev2.html"},
		{domain.ItemBug, domain.BatchResolve, "bug-batchResolve-fixed-trunk.html"},
		{domain.ItemStory, domain.BatchReview, "story-batchReview-reject-postponed-story.html"},
	} {
		params := map[string]string{"assignedTo": "dev2", "resolution": "fixed", "resolvedBuild": "trunk", "result": "reject", "reason": "postponed"}
		_, path, err := batchRequest(EditionEnterprise, tc.kind, tc.action, []string{"1"}, params)
		if err != nil || path != tc.path {
			t.Errorf("enterprise %s %s: %q, %v; want %q", tc.kind, tc.action, path, err, tc.path)
		}
	}
}

// 编号或参数不对时不发请求：空的清单、放不进地址的编号与人名、缺指派给的人、
// 拒绝缺原因、没有的批量操作。
func TestBatchRequestRefusesBadInput(t *testing.T) {
	for name, tc := range map[string]struct {
		kind   domain.ItemType
		action string
		ids    []string
		params map[string]string
		want   error
	}{
		"no ids":           {domain.ItemTask, domain.BatchClose, nil, nil, ErrBatchInvalid},
		"zero id":          {domain.ItemTask, domain.BatchClose, []string{"28", "0"}, nil, ErrBatchInvalid},
		"negative id":      {domain.ItemTask, domain.BatchClose, []string{"-28"}, nil, ErrBatchInvalid},
		"non numeric id":   {domain.ItemTask, domain.BatchClose, []string{"28a"}, nil, ErrBatchInvalid},
		"no assignee":      {domain.ItemTask, domain.BatchAssignTo, []string{"28"}, nil, ErrBatchInvalid},
		"blank assignee":   {domain.ItemBug, domain.BatchAssignTo, []string{"108"}, map[string]string{"assignedTo": " "}, ErrBatchInvalid},
		"assignee with /":  {domain.ItemBug, domain.BatchAssignTo, []string{"108"}, map[string]string{"assignedTo": "a/b"}, ErrBatchInvalid},
		"no resolution":    {domain.ItemBug, domain.BatchResolve, []string{"108"}, nil, ErrBatchInvalid},
		"fixed no build":   {domain.ItemBug, domain.BatchResolve, []string{"108"}, map[string]string{"resolution": "fixed"}, ErrBatchInvalid},
		"no result":        {domain.ItemStory, domain.BatchReview, []string{"9"}, nil, ErrBatchInvalid},
		"revert":           {domain.ItemStory, domain.BatchReview, []string{"9"}, map[string]string{"result": "revert"}, ErrBatchInvalid},
		"reject no reason": {domain.ItemStory, domain.BatchReview, []string{"9"}, map[string]string{"result": "reject"}, ErrBatchInvalid},
		"task review":      {domain.ItemTask, domain.BatchReview, []string{"28"}, map[string]string{"result": "pass"}, ErrBatchUnsupported},
		"bug cancel":       {domain.ItemBug, domain.BatchCancel, []string{"108"}, nil, ErrBatchUnsupported},
		"unknown action":   {domain.ItemTask, "activate", []string{"28"}, nil, ErrBatchUnsupported},
	} {
		if _, _, err := batchRequest(EditionStandard, tc.kind, tc.action, tc.ids, tc.params); !errors.Is(err, tc.want) {
			t.Errorf("%s: error = %v, want %v", name, err, tc.want)
		}
	}
	// 不支持批量的对象没有清单字段名。
	if field := batchListField("testtask"); field != "" {
		t.Errorf("testtask list field = %q", field)
	}
}

// 提交：编号清单放 POST（字段名照禅道的写法），参数在地址上，一次请求；禅道
// 只对 AJAX 请求回 JSON，所以要带 AJAX 头。
func TestRunBatchActionPostsTheIDList(t *testing.T) {
	service, got := batchServer(t, func(string) string {
		return `{"result":"success","message":"保存成功","load":true}`
	})
	err := service.RunBatchAction(context.Background(), domain.ItemTask, domain.BatchAssignTo, []string{"28", "29"},
		map[string]string{"assignedTo": "dev2"})
	if err != nil {
		t.Fatalf("RunBatchAction: %v", err)
	}
	if len(*got) != 1 {
		t.Fatalf("requests = %d, want 1", len(*got))
	}
	call := (*got)[0]
	if call.method != http.MethodPost || !call.ajax ||
		call.path != "/biz/index.php?m=task&f=batchAssignTo&executionID=0&assignedTo=dev2" ||
		!reflect.DeepEqual(call.form["taskIdList[]"], []string{"28", "29"}) || len(call.form) != 1 {
		t.Fatalf("sent %+v", call)
	}
}

// 禅道「跳过了一部分」的答复写法不统一（22.7 实测源码与实机）：fail 带 message
// （批量解决跳过非激活的 Bug）；success 且 load 是带 confirm 的对象（批量关闭
// Bug）；success 带 ignoreMessage；success 且 callback 是一段弹窗脚本（批量
// 评审有不能评审 / 不能拒绝的）。都按 ErrBatchSkipped 回去并带原话——能处理
// 的已经处理了，不是整批没接受。
func TestRunBatchActionReportsWhatZenTaoSkipped(t *testing.T) {
	for name, tc := range map[string]struct{ reply, detail string }{
		"fail with message": {
			`{"result":"fail","message":"Bug #312157 已解决或已关闭，不再修改。"}`,
			"Bug #312157 已解决或已关闭，不再修改。"},
		"success with load.confirm": {
			`{"result":"success","message":"保存成功","load":{"confirm":"Bug 312151 不是已解决状态，不能关闭，将自动忽略。","confirmed":true,"canceled":true},"closeModal":true}`,
			"Bug 312151 不是已解决状态，不能关闭，将自动忽略。"},
		"success with ignoreMessage": {
			`{"result":"success","load":true,"ignoreMessage":"需求 #32 已关闭，已忽略。"}`,
			"需求 #32 已关闭，已忽略。"},
		"success with alert callback": {
			`{"result":"success","load":false,"callback":"zui.Modal.alert({icon: 'icon-exclamation-sign', iconClass: 'warning-pale rounded-full icon-2x', size: 'md', message: '\"#28\"为已变更的需求，无法评审为拒绝，本次操作已被过滤。'}).then((res) => {loadCurrentPage()});"}`,
			"\"#28\"为已变更的需求，无法评审为拒绝，本次操作已被过滤。"},
		"callback with an escaped quote": {
			`{"result":"success","callback":"zui.Modal.alert({message: 'it\\'s skipped'}).then((res) => {loadCurrentPage()});"}`,
			"it's skipped"},
	} {
		service, _ := batchServer(t, func(string) string { return tc.reply })
		err := service.RunBatchAction(context.Background(), domain.ItemBug, domain.BatchClose, []string{"108"}, nil)
		if !errors.Is(err, ErrBatchSkipped) || BatchSkipDetail(err) != tc.detail {
			t.Errorf("%s: error = %v (detail %q), want ErrBatchSkipped with %q", name, err, BatchSkipDetail(err), tc.detail)
		}
		if errors.Is(err, ErrActionRejected) {
			t.Errorf("%s: a skipped batch must not read as a rejected action", name)
		}
	}
}

// 全部处理了、别的答复与只读。
func TestRunBatchActionOtherReplies(t *testing.T) {
	for name, tc := range map[string]struct {
		reply string
		want  error
	}{
		"success":              {`{"result":"success","message":"保存成功","load":true}`, nil},
		"success without load": {`{"result":"success"}`, nil},
		"confirm callback":     {`{"result":"fail","callback":"zui.Modal.confirm('还有未完成的任务').then((res) => {if(res) $.ajaxSubmit(data);});"}`, ErrActionRejected},
		"unknown json":         {`{"foo":1}`, ErrActionOutcomeUnknown},
		"html page":            {`<html><body>maintenance</body></html>`, ErrActionOutcomeUnknown},
	} {
		service, got := batchServer(t, func(string) string { return tc.reply })
		err := service.RunBatchAction(context.Background(), domain.ItemTask, domain.BatchCancel, []string{"28"}, nil)
		if !errors.Is(err, tc.want) || BatchSkipDetail(err) != "" {
			t.Errorf("%s: error = %v, want %v", name, err, tc.want)
		}
		if len(*got) != 1 {
			t.Errorf("%s: requests = %d, want 1", name, len(*got))
		}
	}
	// 会话失效：带着登录页回来，按会话过期交给控制器重新登录。
	service, _ := batchServer(t, func(string) string {
		return `<html><body><form action="/biz/index.php?m=user&f=login" method="post"><input name="account"><input name="password" type="password"></form></body></html>`
	})
	if err := service.RunBatchAction(context.Background(), domain.ItemTask, domain.BatchCancel, []string{"28"}, nil); !errors.Is(err, application.ErrSessionExpired) {
		t.Fatalf("login page: %v, want ErrSessionExpired", err)
	}
	// 只读：请求根本没发出去。
	service, got := batchServer(t, func(string) string { return `{"result":"success"}` })
	service.client.SetReadOnly(true)
	if err := service.RunBatchAction(context.Background(), domain.ItemTask, domain.BatchCancel, []string{"28"}, nil); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("read only: %v, want ErrReadOnly", err)
	}
	if len(*got) != 0 {
		t.Fatalf("read only sent %d requests", len(*got))
	}
}

// 弹窗脚本里的提示文字：message 后的单引号串，里面的一撇写成 \'。
func TestBatchCallbackMessage(t *testing.T) {
	detail := batchSkipDetail([]byte(`{"result":"success","callback":"zui.Modal.alert({size: 'md', message: '#12, #13 没有评审权限'}).then((res) => {loadCurrentPage()});"}`))
	if detail != "#12, #13 没有评审权限" {
		t.Fatalf("detail = %q", detail)
	}
	if detail := batchSkipDetail([]byte(`{"result":"fail","message":"x"}`)); detail != "" {
		t.Fatalf("a failed reply is not read as a success with skips: %q", detail)
	}
	if detail := batchSkipDetail([]byte(`success`)); detail != "" {
		t.Fatalf("a bare success has no skip detail: %q", detail)
	}
	// 文字里的标记去掉，重复的只留一句。
	detail = batchSkipDetail([]byte(`{"result":"success","load":{"confirm":"<b>Bug 3</b> 不能关闭"},"ignoreMessage":"<b>Bug 3</b> 不能关闭"}`))
	if detail != "Bug 3 不能关闭" {
		t.Fatalf("detail = %q", detail)
	}
	if BatchSkipDetail(errors.New("other")) != "" || BatchSkipDetail(nil) != "" {
		t.Fatal("other errors carry no skip detail")
	}
}
