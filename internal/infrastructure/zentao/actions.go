// 禅道事项操作：抓取操作页表单（含隐藏 token 与页面预填值），原样回填
// 后提交——等效于在禅道页面上打开操作弹窗直接点确定。
package zentao

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"chandao/zentaotray/internal/domain"
	"golang.org/x/net/html"
)

var (
	// ErrActionFormNotFound 操作页里找不到可提交的表单。
	ErrActionFormNotFound = errors.New("zentao action form not found")
	// ErrActionFormTarget 表单目标不在当前禅道实例内。
	ErrActionFormTarget = errors.New("zentao action form target is outside the instance")
	// ErrActionRejected 禅道明确拒绝本次操作（校验错误或业务失败）。
	ErrActionRejected = errors.New("zentao rejected the action")
	// ErrActionOutcomeUnknown 已提交但无法确认结果；界面应提示刷新核实，
	// 而不是自动重试，避免重复执行写操作。
	ErrActionOutcomeUnknown = errors.New("zentao action outcome unknown")
	// ErrActionLinkRequired 该操作的地址带着只有详情页才知道的参数（如任务
	// 指派的执行编号），没有链接时拒绝执行，而不是拼一个可能指错的地址。
	ErrActionLinkRequired = errors.New("zentao action needs the link from the detail page")
	// ErrActionExecutesOnOpen 这条操作没有表单页：地址一被请求就执行（确认
	// 研发需求变动、撤销评审、待办的开始 / 完成 / 关闭 / 激活）。不能当表单去
	// 读，只能走 runDirectAction。
	ErrActionExecutesOnOpen = errors.New("zentao action executes as soon as its page is requested")
)

// ActionForm 是从禅道操作页解析出的表单：目标路径与全部字段。多值字段
// （多选、多个勾选的复选框）保留全部值，与浏览器提交一致。
type ActionForm struct {
	// Path 是表单的提交地址（相对 BaseURL）。
	Path string
	// Fields 含隐藏域（token 等）、输入框/下拉/文本域的页面预填值。
	Fields url.Values
	// plainTextComment 标出老的纯文本备注表单（名为 comment 的文本域）：
	// 文字按原文提交。22.7 的备注是 HTML 编辑器，文字要转成 HTML。
	plainTextComment bool
	// editors 记下表单里富文本编辑器（zen-editor）的提交名：这些字段的值是
	// HTML，纯文字要先转（见 encodeEditors）。
	editors map[string]bool
	// Submits 是表单里带 data-status 的提交按钮（页面顺序）。禅道的页面脚本
	// 按点中的按钮改写提交的字段，见 submitStatus。
	Submits []domain.ActionSubmit
}

// editor 判断 name 是不是表单里的富文本编辑器字段。
func (f *ActionForm) editor(name string) bool {
	return f != nil && f.editors[name]
}

// FetchActionForm 抓取 objectType 的 action 操作页并解析表单。
// 页面地址：普通版形如 index.php?m=task&f=start&taskID=123，企业版形如
// task-start-123.html（企业版不识别 query 形态，会落到首页）。
func (c *Client) FetchActionForm(ctx context.Context, objectType, action, id string) (*ActionForm, error) {
	return c.fetchActionForm(ctx, objectType, action, id, "")
}

// FetchActionFormAt 同 FetchActionForm，但操作页地址用详情页给出的 pagePath
// （见 actionPageFromLink）。
func (c *Client) FetchActionFormAt(ctx context.Context, objectType, action, id, pagePath string) (*ActionForm, error) {
	return c.fetchActionForm(ctx, objectType, action, id, pagePath)
}

func (c *Client) fetchActionForm(ctx context.Context, objectType, action, id, pagePath string) (*ActionForm, error) {
	if isDirectAction(objectType, action) {
		// 请求即执行：读「表单」等于替用户点了确认。
		return nil, fmt.Errorf("%w: %s %s", ErrActionExecutesOnOpen, objectType, action)
	}
	path, err := c.actionPagePathFor(objectType, action, id, pagePath)
	if err != nil {
		return nil, err
	}
	body, err := c.request(ctx, http.MethodGet, path, nil, "")
	if err != nil {
		return nil, fmt.Errorf("fetch zentao %s %s page: %w", objectType, action, err)
	}
	if isLoginPage(body) {
		return nil, ErrSessionExpired
	}
	form, err := parseActionForm(body, objectType, c.BaseURL+path, c.BaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse zentao %s %s form: %w", objectType, action, err)
	}
	return form, nil
}

// FetchActionPage 返回操作页原始 HTML（zentaoctl 存夹具用）。
func (c *Client) FetchActionPage(ctx context.Context, objectType, action, id string) ([]byte, error) {
	return c.fetchActionPage(ctx, objectType, action, id, "")
}

// fetchActionPage 读取操作页原始 HTML；pagePath 为空时按版本规则拼地址。
func (c *Client) fetchActionPage(ctx context.Context, objectType, action, id, pagePath string) ([]byte, error) {
	if isDirectAction(objectType, action) {
		// 请求即执行：读「操作页」等于替用户点了确认。
		return nil, fmt.Errorf("%w: %s %s", ErrActionExecutesOnOpen, objectType, action)
	}
	path, err := c.actionPagePathFor(objectType, action, id, pagePath)
	if err != nil {
		return nil, err
	}
	body, err := c.request(ctx, http.MethodGet, path, nil, "")
	if err != nil {
		return nil, fmt.Errorf("fetch zentao %s %s page: %w", objectType, action, err)
	}
	if isLoginPage(body) {
		return nil, ErrSessionExpired
	}
	return body, nil
}

// actionMethods 是禅道 22.7 详情页操作栏里各对象的操作方法（module/*/
// config.php 的 actions->view）。方法名原样拼进地址：指派是 assignTo、记录
// 工时是 recordWorkhour、暂停后的继续是 restart；任务与 Bug 没有 transfer
// 这类方法。confirmStoryChange 与 recall 是请求即执行的两个（见
// directActions），只在详情页给出了链接时提供。
var actionMethods = map[string]string{
	"task":  "assignTo start recordWorkhour restart pause finish activate close cancel edit confirmStoryChange",
	"bug":   "confirm assignTo resolve close activate edit",
	"story": "change submitReview review assignTo close activate edit recall",
	// 禅道待办：开始 / 完成 / 激活 / 关闭是请求即执行的（见 directActions），
	// 指派与编辑是表单（module/todo/control.php）。
	"todo": "start finish activate close assignTo edit",
	// 测试单：开始 / 阻塞 / 关闭 / 激活 / 编辑都是表单页（POST 才执行）。
	// 地址里的编号参数是 taskID，见 actionIDParam。
	"testtask": "start close block activate edit",
	// 用例：评审与编辑是表单页；编号参数是 caseID。
	"testcase": "review edit",
}

// actionIDParam 是对象的操作地址里编号的参数名：用例是 caseID，测试单的操作
// 是 taskID（详情页却是 testtaskID），其余都是「对象名 + ID」。
func actionIDParam(objectType string) string {
	switch objectType {
	case "testcase":
		return "caseID"
	case "testtask":
		return "taskID"
	}
	return objectType + "ID"
}

// directActions 是请求即执行的链接操作，没有表单页可读：
//
//   - confirmStoryChange（任务）：关联的研发需求变更后，任务详情的标题旁给出
//     「确认」。请求返回 {"result":"success","load":true}，任务记下需求的最新
//     版本。
//   - recall（需求）：撤销评审 / 撤销变更。链接上带 confirm=no 时禅道只回一段
//     「确定要撤回吗」的确认脚本，不执行；换成 confirm=yes 才撤回（评审中 →
//     草稿，变更中 → 激活并回退到变更前的内容）。
//   - start / finish / activate / close（禅道待办）：没有 POST 分支，地址一被
//     GET 就执行（未开始 → 进行中 → 已完成 → 已关闭，激活把已完成 / 已关闭的
//     拉回未开始）。22.7 的待办详情页底部工具条里它们是 ajax-submit 链接。
//
// 按对象分：任务的 start、close 是表单页，待办的同名操作却是请求即执行的。
var directActions = map[string]map[string]bool{
	"task":  {"confirmStoryChange": true},
	"story": {"recall": true},
	"todo":  {"start": true, "finish": true, "activate": true, "close": true},
}

// isDirectAction 判断 objectType 的 action 是不是请求即执行的操作（别名也算）。
func isDirectAction(objectType, action string) bool {
	for name := range directActions[objectType] {
		if strings.EqualFold(name, action) {
			return true
		}
	}
	return false
}

// actionModule 判断链接里的模块名是不是这个对象的：需求的操作链接还可能
// 走 requirement 模块——用户需求（需求类型 requirement）的页面由禅道按需求
// 类型拼链接（22.7 的 story::recall 用 $story->type 当模块名）。
func actionModule(objectType, module string) bool {
	return strings.EqualFold(module, objectType) || objectType == "story" && strings.EqualFold(module, "requirement")
}

// actionMethodAliases 是同一操作在部分版本里的另一个方法名，键是 22.7 的规范
// 名。企业版的「确认 Bug」实测是 bug-confirmBug-{id}，开源版是 bug-confirm。
var actionMethodAliases = map[string][]string{
	"confirm":        {"confirmBug"},
	"recordWorkhour": {"recordEstimate"},
}

// actionMethod 返回 objectType 下 action 的规范方法名（别名归到规范名）；
// 不支持的对象或动作返回空串。
func actionMethod(objectType, action string) string {
	for _, method := range strings.Fields(actionMethods[objectType]) {
		if strings.EqualFold(method, action) {
			return method
		}
		for _, alias := range actionMethodAliases[method] {
			if strings.EqualFold(alias, action) {
				return method
			}
		}
	}
	return ""
}

// actionPagePathFor 返回实际请求的操作页地址：详情页给了该操作的链接就用
// 链接，否则按版本规则拼。
func (c *Client) actionPagePathFor(objectType, action, id, pagePath string) (string, error) {
	if strings.TrimSpace(pagePath) == "" {
		return c.actionPagePath(objectType, action, id)
	}
	return c.ActionPageFromLink(objectType, action, id, pagePath)
}

// actionPagePath 校验对象与动作白名单后拼出操作页地址。企业版的伪静态
// 路由不接受 index.php?m=…&f=… 形态（实测会返回首页而非操作页），必须用
// 「对象-方法-ID.html」。
func (c *Client) actionPagePath(objectType, action, id string) (string, error) {
	method := actionMethod(objectType, action)
	if method == "" || !validActionID(id) {
		return "", ErrInvalidPagination
	}
	// 伪静态地址按位置传参，任务指派是「执行-任务」两个参数：缺了执行编号会把
	// 任务编号送进执行参数，指到别的对象。这个操作只能用详情页里的链接。
	if objectType == "task" && method == "assignTo" {
		return "", ErrActionLinkRequired
	}
	if c.Edition == EditionEnterprise {
		return fmt.Sprintf("%s-%s-%s.html", objectType, method, id), nil
	}
	if c.usesPrettyStandardRoutes() {
		return fmt.Sprintf("%s-%s-%s.html", objectType, method, id), nil
	}
	return fmt.Sprintf("index.php?m=%s&f=%s&%s=%s", objectType, method, actionIDParam(objectType), id), nil
}

func validActionID(id string) bool {
	number, err := strconv.Atoi(id)
	return err == nil && number > 0 && !strings.ContainsAny(id, "+- ")
}

// ActionPageFromLink 校验详情页给出的操作链接确实指向当前实例里该事项的该
// 操作，返回可以直接请求的相对路径。企业版伪静态按位置传参：任务指派是
// task-assignTo-{执行}-{任务}.html，需求的操作还带 storyType，这些参数只有
// 服务端拼得对，所以优先用详情页里的链接；对不上就拒绝，不退回猜的地址。
func (c *Client) ActionPageFromLink(objectType, action, id, link string) (string, error) {
	base, err := url.Parse(c.BaseURL)
	if err != nil {
		return "", ErrInvalidPagination
	}
	return actionPageFromLink(base, objectType, action, id, link)
}

func actionPageFromLink(base *url.URL, objectType, action, id, link string) (string, error) {
	method := actionMethod(objectType, action)
	if method == "" || base == nil || base.Host == "" || !validActionID(id) {
		return "", ErrInvalidPagination
	}
	reference, err := url.Parse(strings.TrimSpace(html.UnescapeString(link)))
	if err != nil || reference.User != nil {
		return "", ErrInvalidPagination
	}
	// 相对地址补全到实例内；绝对地址必须仍是当前实例，不跟着链接跳出禅道。
	if reference.Scheme != "" && !strings.EqualFold(reference.Scheme, base.Scheme) {
		return "", ErrInvalidPagination
	}
	if reference.Host != "" && !strings.EqualFold(reference.Host, base.Host) {
		return "", ErrInvalidPagination
	}
	basePath := base.Path
	if !strings.HasSuffix(basePath, "/") {
		basePath += "/"
	}
	target := base.ResolveReference(reference)
	if !strings.HasPrefix(target.Path, basePath) {
		return "", ErrInvalidPagination
	}
	return normalizeActionLink(objectType, method, id, strings.TrimPrefix(target.Path, basePath), target.RawQuery)
}

// normalizeActionLink 把相对实例根的操作页地址规范成「对象-方法-参数….html」
// 或 index.php 查询串，并确认对象、方法与事项编号都对得上。事项编号的位置
// 是固定的：需求的操作与 Bug 在第一个参数上，任务指派是「执行在前、任务在
// 后」。方法名保留链接里原来的写法（别名的服务器只认它自己的那个）。
func normalizeActionLink(objectType, method, id, file, rawQuery string) (string, error) {
	invalid := fmt.Errorf("%w: action link %q for %s %s %s", ErrInvalidPagination, file, objectType, method, id)
	if file == "" || strings.ContainsAny(file, `/\`) {
		return "", invalid
	}
	if file == "index.php" {
		query, err := url.ParseQuery(rawQuery)
		if err != nil || !actionModule(objectType, query.Get("m")) || actionMethod(objectType, query.Get("f")) != method || query.Get(actionIDParam(objectType)) != id {
			return "", invalid
		}
		// 禅道普通版按位置绑定参数：去掉 m、f 之后，剩下的参数按出现顺序对到
		// 方法的形参上，参数名不参与。需求的评审是「需求编号、来源、需求类型」，
		// 顺序一变就把 from 的值当成需求编号。所以保持链接里原来的顺序，只把
		// 模块名写在最前、去掉会话参数。模块名保留链接里的写法（用户需求的
		// 链接是 requirement，见 actionModule）。
		return "index.php?" + orderedActionQuery(rawQuery, query.Get("m")), nil
	}
	if !strings.HasSuffix(file, ".html") {
		return "", invalid
	}
	// 伪静态地址后面的查询串（?onlybody=yes、会话参数）不参与路由，直接丢掉：
	// 这里请求的是整页，不带弹窗参数。
	parts := strings.Split(strings.TrimSuffix(file, ".html"), "-")
	if len(parts) < 3 || !actionModule(objectType, parts[0]) || actionMethod(objectType, parts[1]) != method {
		return "", invalid
	}
	params := parts[2:]
	if objectType == "task" && method == "assignTo" {
		if len(params) < 2 || params[len(params)-1] != id {
			return "", invalid
		}
	} else if params[0] != id {
		return "", invalid
	}
	for _, param := range params {
		if strings.ContainsAny(param, `/"'\?#<>&=`) || strings.ContainsFunc(param, unicode.IsSpace) {
			return "", invalid
		}
	}
	return strings.Join(append([]string{parts[0], parts[1]}, params...), "-") + ".html", nil
}

// orderedActionQuery 按原来的顺序重排查询串：模块名（module）写在最前，会话
// 参数（zentaosid）不随链接留在本地状态里，与导出、附件链接的处理一致。不能
// 用 url.Values.Encode()：它按键名排序，会打乱禅道按位置绑定参数的顺序。
func orderedActionQuery(rawQuery, module string) string {
	parts := []string{"m=" + module}
	for _, pair := range strings.Split(rawQuery, "&") {
		if pair == "" {
			continue
		}
		rawKey, rawValue, _ := strings.Cut(pair, "=")
		key, err := url.QueryUnescape(rawKey)
		if err != nil {
			key = rawKey
		}
		if key == "m" || key == "zentaosid" {
			continue
		}
		value, err := url.QueryUnescape(rawValue)
		if err != nil {
			value = rawValue
		}
		parts = append(parts, url.QueryEscape(key)+"="+url.QueryEscape(value))
	}
	return strings.Join(parts, "&")
}

var (
	// actionLinkPattern 匹配页面文本里的「对象-方法-参数….html」伪静态地址。
	// 前面不能紧挨字母数字或连字符，避免把别的模块路径（my-task-…）截成 task。
	// requirement 是用户需求的需求类型，页面上按它拼操作链接（见 actionModule）。
	// testtask、testcase 排在 task 前面，才不会在 testtask-… 的后半截上先匹配到 task。
	actionLinkPattern = regexp.MustCompile(`(?:^|[^A-Za-z0-9_-])((?:task|bug|story|requirement|todo|testtask|testcase)-[A-Za-z][A-Za-z0-9]*(?:-[^-<>"'\s?#/=&]*)*\.html)`)
	// actionQueryPattern 匹配页面文本里的 index.php?m=对象&f=方法… 查询串地址。
	actionQueryPattern = regexp.MustCompile(`(?:^|[^A-Za-z0-9_-])(index\.php\?[A-Za-z0-9=&_.%+~-]*)`)
)

// parseActionLinks 从详情页里找出该事项各操作的链接（规范方法名 → 相对实例
// 根的路径）。禅道按当前账号的权限和事项状态生成操作栏，这里的地址带着
// 执行、需求类型等只有服务端才知道的参数；页面里读不到时返回空表。
func parseActionLinks(body []byte, base *url.URL, objectType, id string) map[string]string {
	links := map[string]string{}
	add := func(link string) {
		method := ""
		if query, ok := strings.CutPrefix(link, "index.php?"); ok {
			values, err := url.ParseQuery(query)
			if err != nil {
				return
			}
			method = values.Get("f")
		} else {
			method, _, _ = strings.Cut(strings.TrimPrefix(strings.TrimPrefix(link, "requirement-"), objectType+"-"), "-")
		}
		canonical := actionMethod(objectType, method)
		if canonical == "" {
			return
		}
		if _, exists := links[canonical]; exists {
			return
		}
		if path, err := actionPageFromLink(base, objectType, canonical, id, link); err == nil {
			links[canonical] = path
		}
	}
	decoded, err := decodeAssignedHTML(body)
	if err != nil {
		return links
	}
	// 链接可能写在 href / data-url 属性（&amp;）或页面脚本的 JSON 里，先统一
	// 还原转义再按地址形态找。
	text := html.UnescapeString(string(decoded))
	for _, location := range actionLinkPattern.FindAllStringSubmatchIndex(text, -1) {
		add(text[location[2]:location[3]])
	}
	for _, location := range actionQueryPattern.FindAllStringSubmatchIndex(text, -1) {
		add(text[location[2]:location[3]])
	}
	if len(links) == 0 {
		return nil
	}
	return links
}

// SubmitAction 提交操作表单。overrides 里的字段覆盖页面预填值（如备注）。
// 只有响应明确表示成功才返回 nil；登录页说明会话失效；业务失败返回
// ErrActionRejected；其余无法判定的响应返回 ErrActionOutcomeUnknown。
func (c *Client) SubmitAction(ctx context.Context, form *ActionForm, overrides url.Values) ([]byte, error) {
	return c.submitForm(ctx, form.Path, form, overrides, nil)
}

// SubmitActionWithFiles 提交带文件附件的表单（备注的 files[]）：字段与
// SubmitAction 相同，改用 multipart 编码，每个附件是一个 files[] 文件段。
// 结果判定也一样。
func (c *Client) SubmitActionWithFiles(ctx context.Context, form *ActionForm, overrides url.Values, files []domain.UploadFile) ([]byte, error) {
	return c.submitForm(ctx, form.Path, form, overrides, files)
}

// submitForm 把表单提交到 path（通常是表单自己的地址；新建表单要带上 JSON
// 视图类型，见 createSubmitPath）。没有附件是 url 编码，有附件是 multipart。
func (c *Client) submitForm(ctx context.Context, path string, form *ActionForm, overrides url.Values, files []domain.UploadFile) ([]byte, error) {
	values, err := actionFormValues(form, overrides)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		// 尚未发出请求，可以安全放弃或重试。
		return nil, err
	}
	if len(files) == 0 {
		body, err := c.request(ctx, http.MethodPost, path, values, "application/x-www-form-urlencoded")
		return c.submitted(ctx, body, err)
	}
	var payload bytes.Buffer
	writer := multipart.NewWriter(&payload)
	for key, list := range values {
		for _, value := range list {
			if err := writer.WriteField(key, value); err != nil {
				return nil, fmt.Errorf("encode zentao form: %w", err)
			}
		}
	}
	for _, file := range files {
		if file.Name == "" || len(file.Content) == 0 {
			continue
		}
		part, err := writer.CreateFormFile("files[]", file.Name)
		if err != nil {
			return nil, fmt.Errorf("encode zentao attachment: %w", err)
		}
		if _, err := part.Write(file.Content); err != nil {
			return nil, fmt.Errorf("encode zentao attachment: %w", err)
		}
	}
	if err := writer.Close(); err != nil {
		return nil, fmt.Errorf("encode zentao form: %w", err)
	}
	body, err := c.send(ctx, http.MethodPost, path, &payload, writer.FormDataContentType())
	return c.submitted(ctx, body, err)
}

// actionFormValues 合并表单的页面预填值与覆盖值。nil 的覆盖值表示这个字段
// 不该出现在提交里（取消勾选/清空多选），与「提交空字符串」区分开。
func actionFormValues(form *ActionForm, overrides url.Values) (url.Values, error) {
	if form == nil || strings.TrimSpace(form.Path) == "" {
		return nil, ErrActionFormNotFound
	}
	values := url.Values{}
	for key, list := range form.Fields {
		values[key] = append([]string(nil), list...)
	}
	for key, list := range overrides {
		if list == nil {
			delete(values, key)
			continue
		}
		values[key] = append([]string(nil), list...)
	}
	return values, nil
}

// submitted 把一次表单提交的结果归类：请求没发成是结果未知（服务端可能
// 已经执行），登录页是会话失效，其余按响应内容判定。
func (c *Client) submitted(ctx context.Context, body []byte, err error) ([]byte, error) {
	if err != nil {
		if errors.Is(err, ErrReadOnly) {
			// 只读模式：请求根本没发出去，不是「可能已被执行、结果未知」。
			return nil, err
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		// 请求可能已被服务端执行：结果未知，提示刷新核实而非自动重试。
		return nil, fmt.Errorf("submit zentao action form: %w: %v", ErrActionOutcomeUnknown, err)
	}
	return classifyActionReply(body)
}

// classifyActionReply 按已经收到的响应判定一次写入的结果：登录页是会话失效，
// 其余按响应内容判定（见 actionResult）。表单提交与请求即执行的链接操作共用。
func classifyActionReply(body []byte) ([]byte, error) {
	if isLoginPage(body) {
		return nil, ErrSessionExpired
	}
	switch actionResult(body) {
	case actionSucceeded:
		return body, nil
	case actionRejected:
		return body, &rejectedAction{detail: actionRejectDetail(body)}
	default:
		return body, ErrActionOutcomeUnknown
	}
}

// rejectedAction 是禅道明确拒绝的操作，带着禅道给出的原因（可能为空）。
// errors.Is(err, ErrActionRejected) 仍然成立；原话用 ActionRejectDetail 取。
type rejectedAction struct {
	detail string
}

func (e *rejectedAction) Error() string {
	if e.detail == "" {
		return ErrActionRejected.Error()
	}
	return ErrActionRejected.Error() + ": " + e.detail
}

func (e *rejectedAction) Unwrap() error { return ErrActionRejected }

// ActionRejectDetail 返回禅道拒绝操作时给出的原话（去掉标记、限长），供界面
// 原样显示；不是明确拒绝或禅道没给原因时返回空串。
func ActionRejectDetail(err error) string {
	var rejected *rejectedAction
	if errors.As(err, &rejected) {
		return rejected.detail
	}
	return ""
}

// maxRejectDetailRunes 限制拒绝原因的长度：禅道把全部校验错误一起返回，
// 界面上显示前几条就够了。
const maxRejectDetailRunes = 200

// actionRejectDetail 提取禅道拒绝操作的原因。JSON 响应的 message 可能是
// 一句话、一组句子，或按字段分组的对象（22.7 实测：
// {"result":"fail","message":{"currentConsumed":["总计消耗为0时不能完成任务…"]}}）；
// 带错误提示的页面取第一段 alert 里的文字。
func actionRejectDetail(body []byte) string {
	trimmed := strings.TrimSpace(string(body))
	var lines []string
	if strings.HasPrefix(trimmed, "{") {
		var result struct {
			Result  string          `json:"result"`
			Outcome string          `json:"status"`
			Message json.RawMessage `json:"message"`
		}
		if json.Unmarshal([]byte(trimmed), &result) != nil {
			return ""
		}
		// 只在明确拒绝时取原因：成功或判不定的响应不冒充拒绝原因。
		switch strings.ToLower(strings.TrimSpace(result.Result)) {
		case "fail", "failed", "error", "false":
		default:
			switch strings.ToLower(strings.TrimSpace(result.Outcome)) {
			case "fail", "failed", "error":
			default:
				return ""
			}
		}
		lines = flattenMessage(result.Message, 0)
	} else {
		lower := strings.ToLower(trimmed)
		if start := strings.Index(lower, "alert-danger"); start >= 0 {
			segment := trimmed[start:]
			// 从提示块开始标签的结束处取文字。
			if open := strings.Index(segment, ">"); open >= 0 {
				segment = segment[open+1:]
			}
			if end := strings.Index(segment, "</div>"); end >= 0 {
				segment = segment[:end]
			}
			lines = []string{segment}
		}
	}
	unique := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(stripMarkup(html.UnescapeString(line)))
		if line == "" || slices.Contains(unique, line) {
			continue
		}
		unique = append(unique, line)
	}
	detail := strings.Join(unique, "；")
	if runes := []rune(detail); len(runes) > maxRejectDetailRunes {
		detail = string(runes[:maxRejectDetailRunes]) + "…"
	}
	return detail
}

// flattenMessage 把 message 里的文字按出现的顺序摊平成句子。
func flattenMessage(raw json.RawMessage, depth int) []string {
	if len(raw) == 0 || depth > 6 {
		return nil
	}
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return nil
	}
	switch value := value.(type) {
	case string:
		return []string{value}
	case float64:
		return []string{strconv.FormatFloat(value, 'f', -1, 64)}
	case []any:
		var lines []string
		for _, item := range value {
			encoded, _ := json.Marshal(item)
			lines = append(lines, flattenMessage(encoded, depth+1)...)
		}
		return lines
	case map[string]any:
		keys := make([]string, 0, len(value))
		for key := range value {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		var lines []string
		for _, key := range keys {
			encoded, _ := json.Marshal(value[key])
			lines = append(lines, flattenMessage(encoded, depth+1)...)
		}
		return lines
	}
	return nil
}

type actionStatus int

const (
	actionUnknown actionStatus = iota
	actionSucceeded
	actionRejected
)

// actionResult 判定禅道对写操作的响应。禅道对 AJAX 提交返回 JSON；明确的
// 业务失败也可能以带错误提示的页面返回。无法确定成功时不报成功。
func actionResult(body []byte) actionStatus {
	trimmed := strings.TrimSpace(string(body))
	if strings.HasPrefix(trimmed, "{") {
		// message 可能是句子，也可能是按字段分组的对象，不能按字符串读：
		// 读失败会把一次明确的拒绝当成「结果未知」。22.7 实测任务的完成被
		// 拒绝时 message 是 {"currentConsumed": ["…"]}。
		var result struct {
			Result  string          `json:"result"`
			Outcome string          `json:"status"`
			Message json.RawMessage `json:"message"`
		}
		if err := json.Unmarshal([]byte(trimmed), &result); err == nil {
			switch strings.ToLower(strings.TrimSpace(result.Result)) {
			case "success":
				return actionSucceeded
			case "fail", "failed", "error", "false":
				return actionRejected
			}
			switch strings.ToLower(strings.TrimSpace(result.Outcome)) {
			case "success", "ok":
				return actionSucceeded
			case "fail", "failed", "error":
				return actionRejected
			}
			// 只有 message 没有 result/status 的 JSON 不足以判定成功或失败。
			return actionUnknown
		}
	}
	lower := strings.ToLower(trimmed)
	for _, marker := range []string{
		`class="alert alert-danger"`, `class='alert alert-danger'`,
		`class="alert-danger"`, `class='alert-danger'`,
		`class="form-error"`, `class='form-error'`,
		`class="text-error"`, `class='text-error'`,
		`class="has-error"`, `class='has-error'`,
	} {
		if strings.Contains(lower, marker) {
			return actionRejected
		}
	}
	// 非 AJAX 请求成功且没有提示文字时，禅道只回一个光秃秃的 success
	// （control::send 对非 AJAX 请求的写法）。
	if strings.EqualFold(trimmed, "success") {
		return actionSucceeded
	}
	// 旧页面/ZUI 弹窗成功时输出 reload 脚本（如 parent.location.reload(true)），
	// 没有 JSON 结果；这是操作已成功的明确信号。
	for _, marker := range []string{"parent.location.reload", "window.location.reload", "location.reload(true)"} {
		if strings.Contains(lower, marker) {
			return actionSucceeded
		}
	}
	return actionUnknown
}

// ParseActionForm 解析操作页 HTML（zentaoctl 存完夹具后用同一份内容校验）。
func ParseActionForm(body []byte, objectType, pageURL, baseURL string) (*ActionForm, error) {
	return parseActionForm(body, objectType, pageURL, baseURL)
}

// parseActionForm 找出 action 属性含 objectType 的表单，收集全部字段的
// 当前值：input 取 value（含 hidden/checkbox），select 取选中项（缺省第一
// 项），textarea 取文本。pageURL 用于在表单未写 action 时回到当前操作页。
func parseActionForm(body []byte, objectType, pageURL, baseURL string) (*ActionForm, error) {
	doc, err := html.Parse(strings.NewReader(string(body)))
	if err != nil {
		return nil, fmt.Errorf("parse HTML: %w", err)
	}
	forms, targetErr := findForms(doc, pageURL, baseURL,
		// action 省略时按当前页提交，也算这个对象的表单。
		func(rawAction string) bool { return rawAction == "" || strings.Contains(rawAction, objectType) },
		func(string) bool { return true })
	for _, form := range forms {
		parsed := rawFormOf(body, form.node, form.path)
		if parsed != nil {
			return parsed, nil
		}
	}
	if targetErr != nil {
		// 目标越界是配置/安全错误，必须如实上报而不是当作没有表单。
		return nil, targetErr
	}
	return nil, ErrActionFormNotFound
}

// formCandidate 是页面上一个表单及它在实例内的提交地址。
type formCandidate struct {
	node *html.Node
	path string
}

// findForms 依次给出页面里 candidate 认可、提交地址在当前实例内、accept
// 认可的表单。candidate 收到表单 action 属性原样的小写写法（省略时为空
// 串），accept 收到解析后的提交地址（相对 BaseURL）。
//
// candidate 认可的表单要是有目标越界的，返回第一个这样的错误：那是配置或
// 安全错误，必须如实上报而不是当作没有表单。
func findForms(doc *html.Node, pageURL, baseURL string, candidate func(rawAction string) bool, accept func(path string) bool) ([]formCandidate, error) {
	var forms []formCandidate
	var targetErr error
	walkHTMLElements(doc, func(node *html.Node) {
		if node.Data != "form" {
			return
		}
		raw := strings.TrimSpace(attr(node, "action"))
		if !candidate(strings.ToLower(raw)) {
			return
		}
		// 省略 action 的表单按浏览器语义提交到当前页。
		target := raw
		if target == "" {
			target = pageURL
		}
		path, err := formTargetPath(target, pageURL, baseURL)
		if err != nil {
			if targetErr == nil {
				targetErr = err
			}
			return
		}
		if !accept(path) {
			return
		}
		forms = append(forms, formCandidate{node: node, path: path})
	})
	return forms, targetErr
}

// rawFormOf 收集一个表单控件的当前值、隐藏域与带状态的提交按钮。没有具名
// 控件的表单不是要找的表单，返回 nil。
func rawFormOf(body []byte, form *html.Node, path string) *ActionForm {
	fields := url.Values{}
	collectFormFields(form, fields)
	if len(fields) == 0 {
		return nil
	}
	applyKuidField(body, fields)
	return &ActionForm{
		Path:             path,
		Fields:           fields,
		plainTextComment: formHasPlainTextComment(form),
		editors:          formEditors(form),
		Submits:          collectSubmits(form),
	}
}

// formEditors 记下表单里富文本编辑器（zen-editor）的提交名。
func formEditors(form *html.Node) map[string]bool {
	editors := map[string]bool{}
	walkHTMLElements(form, func(node *html.Node) {
		if node.Data == "zen-editor" {
			if name := strings.TrimSpace(attr(node, "name")); name != "" {
				editors[name] = true
			}
		}
	})
	return editors
}

// formHasPlainTextComment 判断表单里的备注是不是纯文本框（名为 comment 的
// textarea）。旧版是；22.7 的操作页是 zen-editor（HTML 编辑器），备注要先
// 转成 HTML 再提交，否则换行折成一行、尖括号也被吃掉。
func formHasPlainTextComment(form *html.Node) bool {
	plain := false
	walkHTMLElements(form, func(node *html.Node) {
		if node.Data == "textarea" && strings.EqualFold(strings.TrimSpace(attr(node, "name")), "comment") {
			plain = true
		}
	})
	return plain
}

// collectSubmits 收集表单里带 data-status 的提交按钮。普通提交按钮不改变
// 提交内容，不收；带状态的按钮（需求的「保存」「保存暂不提交」）由页面脚本
// 按点中的那一个改写字段，提交时要知道点的是哪个。
func collectSubmits(form *html.Node) []domain.ActionSubmit {
	var submits []domain.ActionSubmit
	walkHTMLElements(form, func(node *html.Node) {
		if node == form {
			return
		}
		var label string
		switch node.Data {
		case "button":
			if !strings.EqualFold(attr(node, "type"), "submit") {
				return
			}
			label = strings.Join(strings.Fields(textContent(node)), " ")
		case "input":
			if !strings.EqualFold(attr(node, "type"), "submit") {
				return
			}
			label = strings.TrimSpace(attr(node, "value"))
		default:
			return
		}
		status := strings.TrimSpace(attr(node, "data-status"))
		if status == "" {
			return
		}
		submits = append(submits, domain.ActionSubmit{Label: label, Status: status})
	})
	return submits
}

// kuidPattern 匹配禅道页面内联脚本里的 kuid（提交时由 JS 补成隐藏字段）。
var kuidPattern = regexp.MustCompile(`(?i)\bkuid\s*=\s*['"]([A-Za-z0-9_-]+)['"]`)

// applyKuidField 把页面里的 kuid 补成隐藏字段 uid：禅道在提交时由 JS 动态
// 插入（防重复提交、附件归属），解析器需要自己补上才能和浏览器提交一致。
func applyKuidField(body []byte, fields url.Values) {
	if fields.Get("uid") != "" {
		return
	}
	if match := kuidPattern.FindSubmatch(body); len(match) == 2 {
		fields.Set("uid", string(match[1]))
	}
}

// formTargetPath 把表单 action 解析为相对 BaseURL 的提交路径，并确认目标
// 仍在当前禅道实例内，防止表单把会话凭据提交到外部地址。
func formTargetPath(raw, pageURL, baseURL string) (string, error) {
	base, err := url.Parse(baseURL)
	if err != nil {
		return "", ErrActionFormTarget
	}
	page, err := url.Parse(pageURL)
	if err != nil {
		return "", ErrActionFormTarget
	}
	reference, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", ErrActionFormTarget
	}
	target := page.ResolveReference(reference)
	if target.User != nil || target.Host != "" && !strings.EqualFold(target.Host, base.Host) ||
		!strings.EqualFold(target.Scheme, base.Scheme) {
		return "", ErrActionFormTarget
	}
	basePath := strings.TrimSuffix(base.Path, "/")
	if !strings.HasPrefix(target.Path, basePath+"/") {
		return "", ErrActionFormTarget
	}
	path := strings.TrimPrefix(target.Path, basePath+"/")
	if path == "" {
		return "", ErrActionFormTarget
	}
	if target.RawQuery != "" {
		path += "?" + target.RawQuery
	}
	return path, nil
}

// collectFormFields 收集表单控件的名字与当前值。批量表单的字段名带 []，
// 见 batchFieldName。
func collectFormFields(form *html.Node, fields url.Values) {
	batch := isBatchForm(form)
	walkHTMLElements(form, func(node *html.Node) {
		if node == form {
			return
		}
		name := batchFieldName(strings.TrimSpace(attr(node, "name")), batch)
		if name == "" {
			collectWidgetFields(node, fields, batch)
			return
		}
		collectWidgetFields(node, fields, batch)
		switch node.Data {
		case "input":
			inputType := strings.ToLower(attr(node, "type"))
			switch inputType {
			case "submit", "reset", "button", "image", "file":
				return
			}
			if inputType == "checkbox" || inputType == "radio" {
				// 裸 checked 也是勾选状态；value 缺省按 HTML 规则提交 "on"。
				if !hasAttribute(node, "checked") {
					return
				}
				value, ok := getAttr(node, "value")
				if !ok {
					value = "on"
				}
				fields.Add(name, value)
				return
			}
			fields.Set(name, attr(node, "value"))
		case "select":
			values := selectedValues(node)
			for _, value := range values {
				fields.Add(name, value)
			}
		case "textarea":
			fields.Set(name, textContent(node))
		case "zen-editor":
			// 富文本编辑器是自定义元素，内容在 initial-content 属性里；页面脚本
			// 在提交前才把它写进编辑器自己的表单控件。编辑页、复制页预填的
			// 描述就在这里：不收的话只改别的字段提交，描述会被清空（22.7 实机：
			// 复制出来的任务描述是空的）。
			fields.Set(name, attr(node, "initial-content"))
		}
	})
}

func collectWidgetFields(node *html.Node, fields url.Values, batch bool) {
	for _, attribute := range node.Attr {
		switch strings.ToLower(attribute.Key) {
		case "zui-create-picker", "zui-create-datetimepicker", "zui-create-datepicker", "zui-create-timepicker",
			// 优先级与严重程度也是带隐藏域的 picker（22.7 新建、编辑页）。
			"zui-create-pripicker", "zui-create-severitypicker":
			var config struct {
				Name         string `json:"name"`
				Multiple     bool   `json:"multiple"`
				DefaultValue any    `json:"defaultValue"`
			}
			if json.Unmarshal([]byte(attribute.Val), &config) != nil || strings.TrimSpace(config.Name) == "" {
				continue
			}
			addWidgetValue(fields, multipleFieldName(batchFieldName(config.Name, batch), config.Multiple), config.DefaultValue)
		}
	}
}

// isBatchForm 判断是不是 ZUI 的批量表单（禅道的记录工时、批量新建）。浏览器
// 提交时由脚本把每个字段名加上 []，禅道按「基准字段」的行数逐行读取；静态
// 页面里的名字不带 []，照原样提交禅道一行都读不到——返回「保存成功」却什么
// 都没记。22.7 实机核对：任务的记录工时。
func isBatchForm(form *html.Node) bool {
	if hasClass(form, "form-batch") {
		return true
	}
	for _, attribute := range form.Attr {
		if strings.EqualFold(attribute.Key, "zui-create-batchform") {
			return true
		}
	}
	return false
}

// multipleFieldName 给多选控件的字段名加上 []：多选的值是一组，浏览器提交
// 时名字带 []，禅道才按数组读（需求的变更里评审人是多选，按单个值提交会
// 让禅道报错）。已经带 [] 的不重复加。
func multipleFieldName(name string, multiple bool) string {
	if multiple && name != "" && !strings.HasSuffix(name, "[]") {
		return name + "[]"
	}
	return name
}

// batchFieldName 给批量表单的字段名加上 []（已经有的不重复加）。
func batchFieldName(name string, batch bool) string {
	if batch && name != "" && !strings.HasSuffix(name, "[]") {
		return name + "[]"
	}
	return name
}

func addWidgetValue(fields url.Values, name string, value any) {
	if values, ok := value.([]any); ok {
		for _, item := range values {
			fields.Add(name, widgetValueString(item))
		}
		return
	}
	fields.Set(name, widgetValueString(value))
}

func widgetValueString(value any) string {
	switch value := value.(type) {
	case nil:
		return ""
	case string:
		return value
	case float64:
		return strconv.FormatFloat(value, 'f', -1, 64)
	default:
		return fmt.Sprint(value)
	}
}

// selectedValues 返回 select 的浏览器提交值：显式选中的全部选项；单选且
// 未标明 selected 时，浏览器默认选中第一项。
func selectedValues(selectNode *html.Node) []string {
	var selected, options []string
	walkHTMLElements(selectNode, func(option *html.Node) {
		if option.Data != "option" {
			return
		}
		value, ok := getAttr(option, "value")
		if !ok {
			value = strings.TrimSpace(textContent(option))
		}
		options = append(options, value)
		if hasAttribute(option, "selected") {
			selected = append(selected, value)
		}
	})
	if len(selected) == 0 && !hasAttribute(selectNode, "multiple") && len(options) > 0 {
		return options[:1]
	}
	return selected
}

func hasAttribute(node *html.Node, name string) bool {
	_, ok := getAttr(node, name)
	return ok
}

// walkHTMLElements 先序遍历元素节点。
func walkHTMLElements(root *html.Node, visit func(node *html.Node)) {
	if root.Type == html.ElementNode {
		visit(root)
	}
	for child := root.FirstChild; child != nil; child = child.NextSibling {
		walkHTMLElements(child, visit)
	}
}

// textContent 拼接节点子树的文本。
func textContent(node *html.Node) string {
	var builder strings.Builder
	var walk func(*html.Node)
	walk = func(current *html.Node) {
		if current.Type == html.TextNode {
			builder.WriteString(current.Data)
		}
		for child := current.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(node)
	return strings.TrimSpace(builder.String())
}
