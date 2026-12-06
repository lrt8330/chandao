// 新建任务、需求、Bug、用例与禅道待办。新建页与操作页是同一类表单（字段、带
// 状态的提交按钮、附件栏），读取与提交复用操作表单那一套；不同的是地址按范围
// 定（任务建在执行下，需求、Bug 与用例建在产品下，禅道待办没有范围），响应里
// 带着新事项的编号。
package zentao

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"chandao/zentaotray/internal/application"
	"chandao/zentaotray/internal/domain"
	"golang.org/x/net/html"
)

var (
	// ErrCreateScope 新建的范围不对：对象不是任务、需求、Bug、用例，或者执行 / 产品
	// 的编号不是正整数。
	ErrCreateScope = errors.New("invalid zentao create scope")
	// ErrCreatedIDUnknown 禅道收到了新建表单，但响应里读不出新事项的编号。
	// 事项多半已经建了：界面提示到禅道里确认，不自动重试。
	ErrCreatedIDUnknown = errors.New("zentao created the item but its id is unknown")
)

// createViewType 是提交新建表单时请求的视图类型。禅道按它决定响应的写法：
// JSON 视图下任务、需求、Bug、用例、待办都回 {"result":"success","id":新编号}；
// 普通视图里 Bug 的响应只有跳转地址，没有编号（22.7 实机），待办的响应里也
// 没有编号。t 是禅道的视图变量名
// （$config->viewVar），伪静态地址写成 .json 后缀。路由先摘掉它再按位置对
// 参数，不影响新建页自己的参数。
const createViewType = "json"

// catalogRecPerPage / maxCatalogPages 是读范围清单（执行、产品列表）时的每页
// 行数与最多翻的页数。
const (
	catalogRecPerPage = 100
	maxCatalogPages   = 10
)

// createPagePath 返回 itemType 在 scopeID 下的新建页地址：scopeID 是任务的
// 执行编号，需求、Bug 与用例的产品编号；禅道待办没有范围，scopeID 不用。企业版
// 的伪静态路由不认 index.php?m=… 的写法，要用「对象-方法-ID」（见
// actionPagePath）。
//
// createCtx 是来路（见 domain.CreateContext）。带来路时参数按新建方法的形参
// 顺序给全：禅道普通版按位置对参数，Bug 编号在任务新建方法里排第 7 个，前面
// 一个都不能省（22.7 实机：task&f=create&executionID=3&storyID=0&moduleID=0&
// taskID=0&todoID=0&cardPosition=&bugID=312132）。企业版带全参数的写法是照
// 禅道 createLink 的规则拼的，没有在企业版实例上实测。
func createPagePath(edition string, itemType domain.ItemType, scopeID string, createCtx domain.CreateContext) (string, error) {
	if !domain.CanCreate(itemType) || !createCtx.ValidFor(itemType) {
		return "", fmt.Errorf("%w: %s", ErrCreateScope, itemType)
	}
	// 禅道待办记在当前账号名下，不属于任何产品或执行：
	// todo::create(date='today', from='todo')。date 写 today，禅道按它填当天的日期。
	if !domain.CreateNeedsScope(itemType) {
		if edition == EditionEnterprise {
			return fmt.Sprintf("%s-create-today-todo.html", itemType), nil
		}
		return fmt.Sprintf("index.php?m=%s&f=create&date=today&from=todo", itemType), nil
	}
	if !validActionID(scopeID) {
		return "", fmt.Errorf("%w: %s in %q", ErrCreateScope, itemType, scopeID)
	}
	if createCtx.IsZero() {
		if edition == EditionEnterprise {
			return fmt.Sprintf("%s-create-%s.html", itemType, scopeID), nil
		}
		return fmt.Sprintf("index.php?m=%s&f=create&%s=%s", itemType, createScopeParam(itemType), scopeID), nil
	}
	params := createParams(itemType, scopeID, createCtx)
	if edition == EditionEnterprise {
		parts := make([]string, 0, len(params)+2)
		parts = append(parts, string(itemType), domain.ActionCreate)
		for _, param := range params {
			parts = append(parts, param.value)
		}
		return strings.Join(parts, "-") + ".html", nil
	}
	pairs := make([]string, 0, len(params)+2)
	pairs = append(pairs, "m="+string(itemType), "f="+domain.ActionCreate)
	for _, param := range params {
		pairs = append(pairs, param.name+"="+url.QueryEscape(param.value))
	}
	return "index.php?" + strings.Join(pairs, "&"), nil
}

// createParam 是新建页地址上的一个参数。
type createParam struct {
	name  string
	value string
}

// createParams 按各模块 create 方法的形参顺序列出带来路时的全部参数。
func createParams(itemType domain.ItemType, scopeID string, createCtx domain.CreateContext) []createParam {
	branch := createCtx.Branch
	if !validActionID(branch) {
		branch = "0"
	}
	id := func(value string) string {
		if validActionID(value) {
			return value
		}
		return "0"
	}
	switch itemType {
	case domain.ItemTask:
		// task::create(executionID, storyID, moduleID, taskID, todoID, cardPosition, bugID, type)
		return []createParam{
			{"executionID", scopeID}, {"storyID", id(createCtx.FromStory)}, {"moduleID", "0"},
			{"taskID", id(createCtx.CopyOf)}, {"todoID", "0"}, {"cardPosition", ""}, {"bugID", id(createCtx.FromBug)},
		}
	case domain.ItemStory:
		// story::create(productID, branch, moduleID, storyID, objectID, bugID, planID, todoID, extra, storyType)
		return []createParam{
			{"productID", scopeID}, {"branch", branch}, {"moduleID", "0"}, {"storyID", id(createCtx.CopyOf)},
			{"objectID", "0"}, {"bugID", id(createCtx.FromBug)}, {"planID", "0"}, {"todoID", "0"}, {"extra", ""}, {"storyType", "story"},
		}
	case domain.ItemTestCase:
		// testcase::create(productID, branch, moduleID, from, param, storyID, extras)。Bug 转用例
		// 时禅道自己的链接是 testcase::create(productID={产品}&branch={分支}&moduleID=0&from=bug&bugID={Bug 编号})
		// ——第五个形参叫 param，Bug 编号按位置对上去，名字照禅道的链接写。
		return []createParam{
			{"productID", scopeID}, {"branch", branch}, {"moduleID", "0"}, {"from", "bug"},
			{"bugID", id(createCtx.FromBug)}, {"storyID", "0"},
		}
	default:
		// bug::create(productID, branch, extras)。复制时 extras 说明从哪个 Bug
		// 带内容，禅道用逗号分隔、按位置无关地解析。
		return []createParam{
			{"productID", scopeID}, {"branch", branch},
			{"extras", "bugID=" + id(createCtx.CopyOf) + ",projectID=0,executionID=0,allBuilds=on"},
		}
	}
}

// createScopeParam 是新建页地址上范围参数的名字。
func createScopeParam(itemType domain.ItemType) string {
	if itemType == domain.ItemTask {
		return "executionID"
	}
	return "productID"
}

// catalogModule 返回范围清单所在的模块：任务是「所有执行」，需求、Bug 与用例
// 是产品列表。禅道待办没有范围，不在这里。
func catalogModule(itemType domain.ItemType) (string, bool) {
	switch itemType {
	case domain.ItemTask:
		return "execution", true
	case domain.ItemBug, domain.ItemStory, domain.ItemTestCase:
		return "product", true
	}
	return "", false
}

// catalogPath 是范围清单第 page 页的地址，每页 catalogRecPerPage 行。参数按
// 列表方法（execution::all、product::all）形参的顺序给：普通版按位置对参数，
// 名字只是照页面自己的链接写的。
func (c *Client) catalogPath(module string, page int) string {
	if c.Edition == EditionEnterprise {
		if module == "product" {
			return fmt.Sprintf("product-all-noclosed-order_asc-0-0-%d-%d-0.html", catalogRecPerPage, page)
		}
		return fmt.Sprintf("execution-all-undone-order_asc-0--0-%d-%d.html", catalogRecPerPage, page)
	}
	if module == "product" {
		return fmt.Sprintf("index.php?m=product&f=all&browseType=noclosed&orderBy=order_asc&param=0&recTotal=0&recPerPage=%d&pageID=%d&programID=0", catalogRecPerPage, page)
	}
	return fmt.Sprintf("index.php?m=execution&f=all&browseType=undone&orderBy=order_asc&productID=0&param=&recTotal=0&recPerPage=%d&page=%d", catalogRecPerPage, page)
}

// isCreateTarget 判断表单的提交地址是不是 itemType 的新建接口。
func isCreateTarget(path string, itemType domain.ItemType) bool {
	file, query, hasQuery := strings.Cut(path, "?")
	if base, ok := strings.CutSuffix(file, ".html"); ok && strings.HasPrefix(base, string(itemType)+"-create-") {
		return true
	}
	if !hasQuery || file != "index.php" {
		return false
	}
	values, err := url.ParseQuery(query)
	return err == nil && strings.EqualFold(values.Get("m"), string(itemType)) && strings.EqualFold(values.Get("f"), domain.ActionCreate)
}

// createSubmitPath 把新建页地址改成提交用的：带上 JSON 视图类型（见
// createViewType）。
func createSubmitPath(path string) string {
	file, query, hasQuery := strings.Cut(path, "?")
	if base, ok := strings.CutSuffix(file, ".html"); ok {
		// 伪静态地址的视图类型是后缀。
		file = base + "." + createViewType
		if hasQuery && query != "" {
			return file + "?" + query
		}
		return file
	}
	view := "t=" + createViewType
	if hasQuery && query != "" {
		return file + "?" + query + "&" + view
	}
	return file + "?" + view
}

// FetchCreateScopes 读取新建的范围清单：任务的执行（「所有执行」列表，只留
// 当前账号还能建任务的），需求、Bug 与用例的产品（不含已关闭的）。每类按页取完。
// 禅道待办没有范围，清单为空。
func (s *Service) FetchCreateScopes(ctx context.Context, itemType domain.ItemType) ([]domain.CreateScope, error) {
	if !domain.CanCreate(itemType) {
		return nil, fmt.Errorf("%w: %s", ErrCreateScope, itemType)
	}
	if !domain.CreateNeedsScope(itemType) {
		return nil, nil
	}
	module, ok := catalogModule(itemType)
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrCreateScope, itemType)
	}
	var scopes []domain.CreateScope
	for page := 1; page <= maxCatalogPages; page++ {
		body, err := s.client.request(ctx, http.MethodGet, s.client.catalogPath(module, page), nil, "")
		if err != nil {
			return nil, serviceError(err)
		}
		if isLoginPage(body) {
			return nil, serviceError(ErrSessionExpired)
		}
		rows, err := catalogRows(body, itemType)
		if err != nil {
			return nil, noteDumpedPage(serviceError(err), "catalog-"+module, body)
		}
		for _, row := range rows {
			if scope, ok := row.scope(itemType); ok {
				scopes = append(scopes, scope)
			}
		}
		// 不满一页就是最后一页。
		if len(rows) < catalogRecPerPage {
			break
		}
	}
	return scopes, nil
}

// catalogRow 是「所有执行」、产品列表（dtable 的 data）里的一行。
type catalogRow struct {
	// ID 是行号：产品是编号，执行带项目前缀（pid3）。RawID 是执行自己的编号。
	ID      flexString `json:"id"`
	RawID   flexString `json:"rawID"`
	Name    string     `json:"name"`
	Status  string     `json:"status"`
	Deleted flexString `json:"deleted"`
	// ProjectName 是执行所属的项目，ProgramName 是产品所属的项目集。
	ProjectName string `json:"projectName"`
	ProgramName string `json:"programName"`
	// Actions 是执行行上当前账号能做的操作；createTask 标了 disabled 时这个
	// 执行里不让建任务。
	Actions []struct {
		Name     string `json:"name"`
		Disabled bool   `json:"disabled"`
	} `json:"actions"`
}

// scopeID 是这一行的执行 / 产品编号；读不出来时为空。
func (r catalogRow) scopeID() string {
	if id, ok := r.RawID.numericID(); ok {
		return id
	}
	id, ok := flexString(strings.TrimPrefix(strings.TrimSpace(string(r.ID)), "pid")).numericID()
	if !ok {
		return ""
	}
	return id
}

// canCreateTask 判断执行行上「建任务」是不是被禁用了；行上没带操作清单时
// 当作可以，交给新建页自己去拒。
func (r catalogRow) canCreateTask() bool {
	for _, action := range r.Actions {
		if action.Name == "createTask" {
			return !action.Disabled
		}
	}
	return true
}

// scope 把一行读成新建的范围；已删除的、已关闭的不算。产品只列名字；执行
// 带上所属的项目（企业管理系统/企业网站第一期），同名的执行不混。
func (r catalogRow) scope(itemType domain.ItemType) (domain.CreateScope, bool) {
	id, name := r.scopeID(), strings.TrimSpace(r.Name)
	if id == "" || name == "" || r.Deleted == "1" || strings.EqualFold(strings.TrimSpace(r.Status), "closed") {
		return domain.CreateScope{}, false
	}
	scope := domain.CreateScope{ID: id, Label: name}
	switch itemType {
	case domain.ItemTask:
		if !r.canCreateTask() {
			return domain.CreateScope{}, false
		}
		if project := strings.TrimSpace(r.ProjectName); project != "" {
			scope.Label = project + "/" + name
		}
	default:
		scope.Note = strings.TrimSpace(r.ProgramName)
	}
	return scope, true
}

// catalogRows 解出范围清单一页里的行。页面是 dtable 组件，行写在配置的
// data 里；配置是 JS 对象字面量，只有行数组本身是严格 JSON。
func catalogRows(body []byte, itemType domain.ItemType) ([]catalogRow, error) {
	decoded, err := decodeAssignedHTML(body)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnexpectedStructure, err)
	}
	doc, err := html.Parse(bytes.NewReader(decoded))
	if err != nil {
		return nil, fmt.Errorf("%w: parse HTML: %v", ErrUnexpectedStructure, err)
	}
	config, ok := findDtableConfig(doc)
	if !ok {
		return nil, fmt.Errorf("%w: %s list has no table", ErrUnexpectedStructure, itemType)
	}
	for rest := config; ; {
		location := dtableDataPattern.FindStringIndex(rest)
		if location == nil {
			break
		}
		var rows []catalogRow
		if json.NewDecoder(strings.NewReader(rest[location[1]-1:])).Decode(&rows) == nil {
			return rows, nil
		}
		rest = rest[location[1]:]
	}
	return nil, fmt.Errorf("%w: %s list has no rows", ErrUnexpectedStructure, itemType)
}

// FetchCreateForm 读取 itemType 在 scopeID（任务的执行、需求、Bug 与用例的产品）
// 下的新建页表单。范围字段（执行、产品）只读：换范围要走另一个新建页，模块、
// 父任务、相关需求这些候选跟着范围变。富文本字段预填的模板（Bug 的重现
// 步骤）按文字给出，提交时再转回 HTML（见 CreateItem）。createCtx 是来路
// （从 Bug、需求来，或复制），禅道按它预填标题、描述这些字段。
func (s *Service) FetchCreateForm(ctx context.Context, itemType domain.ItemType, scopeID string, createCtx domain.CreateContext) (domain.ActionForm, error) {
	_, form, err := s.fetchCreateForm(ctx, itemType, scopeID, createCtx)
	if err != nil {
		return domain.ActionForm{}, serviceError(err)
	}
	scopeField := domain.CreateScopeField(itemType)
	for index := range form.Fields {
		field := &form.Fields[index]
		if field.HTML {
			field.Value = editorText(field.Value)
		}
		if scopeField != "" && field.Name == scopeField {
			field.ReadOnly = true
		}
		if itemType == domain.ItemTodo && field.Name == "date" && strings.TrimSpace(field.Value) == todoDateToday {
			// 新建页的日期控件里写的是 today，由页面脚本换成当天的日期再提交
			// （原样提交禅道会报「日期应当为合法的日期」）。这里直接给出今天的
			// 日期：日期选择器认得，提交时也不用再换。
			field.Value = s.now().Format(domain.DateLayout)
		}
	}
	return form, nil
}

// todoDateToday 是禅道待办新建页日期控件的占位值。
const todoDateToday = "today"

// fetchCreateForm 读取新建页，返回提交用的原始表单与给界面的字段清单。
func (s *Service) fetchCreateForm(ctx context.Context, itemType domain.ItemType, scopeID string, createCtx domain.CreateContext) (*ActionForm, domain.ActionForm, error) {
	path, err := createPagePath(s.client.Edition, itemType, scopeID, createCtx)
	if err != nil {
		return nil, domain.ActionForm{}, err
	}
	body, err := s.client.request(ctx, http.MethodGet, path, nil, "")
	if err != nil {
		return nil, domain.ActionForm{}, fmt.Errorf("fetch zentao %s create page: %w", itemType, err)
	}
	if isLoginPage(body) {
		return nil, domain.ActionForm{}, serviceError(ErrSessionExpired)
	}
	// 禅道不让在这个范围里新建时（如执行里禁了建任务）直接回一段 JSON，不是表单页。
	if message, ok := createRefused(body); ok {
		return nil, domain.ActionForm{}, &rejectedAction{detail: message}
	}
	pageURL := s.client.BaseURL + path
	doc, err := html.Parse(strings.NewReader(string(body)))
	if err != nil {
		return nil, domain.ActionForm{}, fmt.Errorf("parse HTML: %w", err)
	}
	forms, targetErr := findForms(doc, pageURL, s.client.BaseURL,
		func(string) bool { return true },
		func(path string) bool { return isCreateTarget(path, itemType) })
	for _, form := range forms {
		raw := rawFormOf(body, form.node, form.path)
		if raw == nil {
			continue
		}
		fields, submits := actionFieldsOf(form.node, string(itemType))
		return raw, domain.ActionForm{Action: domain.ActionCreate, Fields: fields, Submits: submits, Attachments: hasAttachmentField(form.node)}, nil
	}
	if targetErr != nil {
		return nil, domain.ActionForm{}, targetErr
	}
	return nil, domain.ActionForm{}, ErrActionFormNotFound
}

// createRefused 返回禅道拒绝在这个范围里新建时给的提示；不是这种响应时
// ok 为 false。
func createRefused(body []byte) (string, bool) {
	trimmed := strings.TrimSpace(string(body))
	if !strings.HasPrefix(trimmed, "{") {
		return "", false
	}
	var payload struct {
		Alert string `json:"alert"`
		Load  struct {
			Alert string `json:"alert"`
		} `json:"load"`
	}
	if json.Unmarshal([]byte(trimmed), &payload) != nil {
		return "", false
	}
	message := strings.TrimSpace(firstNonBlank(payload.Alert, payload.Load.Alert))
	return message, message != ""
}

// CreateItem 在 scopeID（任务的执行、需求与 Bug 的产品）下新建一条 itemType，
// 返回新事项的编号：读取新建页，在页面预填值之上应用 fields 再提交，等价于
// 在禅道的新建页填完点保存。fields 的约定与 RunItemActionWithFields 相同
// （nil 值表示这个字段不提交）；submit 是点中的提交按钮（需求「存为草稿」
// 是 draft），空表示主按钮；files 是随表单上传的附件。createCtx 是来路
// （见 domain.CreateContext）：转需求保存后禅道自动关闭那条 Bug。
func (s *Service) CreateItem(ctx context.Context, itemType domain.ItemType, scopeID string, createCtx domain.CreateContext, fields map[string][]string, files []domain.UploadFile, submit string) (string, error) {
	// 只读模式不去读新建页，直接拒绝（提交也会在发出前被拦下）。
	if s.client.ReadOnly() {
		return "", ErrReadOnly
	}
	form, _, err := s.fetchCreateForm(ctx, itemType, scopeID, createCtx)
	if err != nil {
		return "", serviceError(err)
	}
	overrides := url.Values{}
	for key, list := range fields {
		if list == nil {
			overrides[key] = nil
			continue
		}
		overrides[key] = append([]string(nil), list...)
	}
	if itemType == domain.ItemTodo {
		s.prepareTodoCreate(form, overrides)
	}
	// 需求「保存」与「存为草稿」提交后的状态不同，照禅道页面脚本的规则写 status。
	status, ok, err := submitStatus(itemType, domain.ActionCreate, form, overrides, submit)
	if err != nil {
		return "", serviceError(err)
	}
	if ok {
		overrides.Set("status", status)
	}
	// 任务描述、重现步骤这些富文本字段：填的是纯文字就转成 HTML。
	encodeEditors(form, overrides)
	pagePath, err := createPagePath(s.client.Edition, itemType, scopeID, createCtx)
	if err != nil {
		return "", serviceError(err)
	}
	body, err := s.client.submitForm(ctx, createSubmitPath(createSubmitTarget(form.Path, pagePath, itemType, createCtx)), form, overrides, files)
	if err != nil {
		return "", serviceError(err)
	}
	return s.createdID(ctx, body, itemType, createTitle(itemType, overrides))
}

// prepareTodoCreate 把禅道待办新建表单的提交内容补齐（22.7 实机）：
//
//   - 类型：应用里建的待办一律是「自定义」。禅道只有类型正好是 custom 时才把
//     名称当必填；页面上的类型下拉没有默认值，照空提交会建出一条没有类型、
//     名称可以为空的待办。选了 Bug、任务这类类型后禅道还要再选关联的对象，
//     那一步只在它自己的网页上有。
//   - 日期：页面里写的是 today，要换成当天的日期（见 FetchCreateForm）；界面
//     没把日期带回来时在这里兜住。
func (s *Service) prepareTodoCreate(form *ActionForm, overrides url.Values) {
	if strings.TrimSpace(overrides.Get("type")) == "" && strings.TrimSpace(form.Fields.Get("type")) == "" {
		overrides.Set("type", "custom")
	}
	// 最终提交的日期：界面带回来的优先，没有就是页面预填的。
	date, present := overrides["date"]
	if !present {
		date = form.Fields["date"]
	}
	if len(date) == 0 || strings.TrimSpace(date[0]) == "" || strings.TrimSpace(date[0]) == todoDateToday {
		overrides.Set("date", s.now().Format(domain.DateLayout))
	}
}

// createSubmitTarget 是新建表单的提交地址（带上 JSON 视图类型，见
// createSubmitPath）。带来路时禅道靠地址上的参数知道是从哪条事项转来的
// （Bug 转需求保存后关闭那条 Bug，复制带出原内容）：22.7 的新建页表单
// action 自己带着这些参数，就用它；表单 action 不带时提交回带全参数的新建页
// 地址，否则转需求会建出一条不相干的需求、原 Bug 也不会关闭。
func createSubmitTarget(formPath, pagePath string, itemType domain.ItemType, createCtx domain.CreateContext) string {
	if createCtx.IsZero() || formCarriesContext(formPath, itemType, createCtx) {
		return formPath
	}
	return pagePath
}

// formCarriesContext 判断表单 action 上带着这次的来路参数（只看这一次带来
// 的那一个：复制任务的 action 上还带着原任务关联的需求编号，与来路无关）。
func formCarriesContext(path string, itemType domain.ItemType, createCtx domain.CreateContext) bool {
	fromBug, fromStory, copyOf := createSourceOf(path, itemType)
	switch {
	case createCtx.FromBug != "":
		return fromBug == createCtx.FromBug
	case createCtx.FromStory != "":
		return fromStory == createCtx.FromStory
	case createCtx.CopyOf != "":
		return copyOf == createCtx.CopyOf
	}
	return true
}

// createSourceOf 按位置读出新建地址上的来路参数，顺序与 createParams 对应。
// 禅道普通版按位置对参数，所以不看参数名：任务的 Bug 编号排第 7 个，需求的
// 排第 6 个，被复制的编号分别是第 4、第 4 个；Bug 的在 extras 里。
func createSourceOf(path string, itemType domain.ItemType) (fromBug, fromStory, copyOf string) {
	var params []string
	file, query, hasQuery := strings.Cut(path, "?")
	if hasQuery || file == "index.php" {
		for _, pair := range strings.Split(query, "&") {
			rawKey, rawValue, _ := strings.Cut(pair, "=")
			if key, err := url.QueryUnescape(rawKey); err == nil && (key == "m" || key == "f") {
				continue
			}
			value, err := url.QueryUnescape(rawValue)
			if err != nil {
				value = rawValue
			}
			params = append(params, value)
		}
	} else {
		parts := strings.Split(strings.TrimSuffix(strings.TrimSuffix(file, ".html"), ".json"), "-")
		if len(parts) >= 2 {
			params = parts[2:]
		}
	}
	at := func(index int) string {
		if index < len(params) && validActionID(params[index]) {
			return params[index]
		}
		return ""
	}
	switch itemType {
	case domain.ItemTask:
		return at(6), at(1), at(3)
	case domain.ItemStory:
		return at(5), "", at(3)
	case domain.ItemTestCase:
		// 转用例：Bug 编号是第 5 个参数（testcase::create 的 $param）。
		return at(4), "", ""
	default:
		if len(params) < 3 {
			return "", "", ""
		}
		for _, item := range strings.Split(params[2], ",") {
			if key, value, ok := strings.Cut(item, "="); ok && key == "bugID" && validActionID(value) {
				return "", "", value
			}
		}
	}
	return "", "", ""
}

// createTitle 是提交内容里新事项的标题：任务与待办叫 name，需求、Bug 与用例叫
// title。
func createTitle(itemType domain.ItemType, values url.Values) string {
	if itemType == domain.ItemTask || itemType == domain.ItemTodo {
		return strings.TrimSpace(values.Get("name"))
	}
	return strings.TrimSpace(values.Get("title"))
}

// encodeEditors 把富文本编辑器字段（见 ActionForm.editors）里的纯文字转成
// HTML：换行才留得住，尖括号也不会被当成标签吃掉。已经是 HTML 的（编辑时
// 带着原有内容改的）不动。备注由调用方按自己的规则处理，这里不碰。
func encodeEditors(form *ActionForm, overrides url.Values) {
	for name, values := range overrides {
		if len(values) == 0 || name == "comment" || !form.editor(name) || looksLikeHTML(values[0]) {
			continue
		}
		overrides[name] = []string{commentHTML(values[0])}
	}
}

// markupLead 匹配已经写成 HTML 的文字：以一个标签开头（<p>、<br/>、</div>）。
var markupLead = regexp.MustCompile(`^\s*<(?:[a-zA-Z][a-zA-Z0-9]*(?:[\s/>]|$)|/[a-zA-Z][a-zA-Z0-9]*\s*>)`)

func looksLikeHTML(text string) bool {
	return markupLead.MatchString(text)
}

// editorBlockTags 是富文本里自成一段的标签：它们之间要换行。
var editorBlockTags = map[string]bool{
	"p": true, "div": true, "li": true, "tr": true, "h1": true, "h2": true, "h3": true,
	"h4": true, "h5": true, "h6": true, "blockquote": true, "pre": true,
}

var editorBlankLines = regexp.MustCompile(`\n{3,}`)

// editorText 把富文本编辑器里的 HTML 还原成多行文字：块级标签之间空一行，
// 行内标记去掉。新建页预填的模板（Bug 的重现步骤）在表单里按文字显示，
// 用户改完再由 encodeEditors 转回去。不是 HTML 时原样返回。
func editorText(markup string) string {
	if !looksLikeHTML(markup) {
		return markup
	}
	doc, err := html.Parse(strings.NewReader("<div>" + markup + "</div>"))
	if err != nil {
		return markup
	}
	var text strings.Builder
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		switch node.Type {
		case html.TextNode:
			text.WriteString(node.Data)
		case html.ElementNode:
			switch node.Data {
			case "br":
				text.WriteString("\n")
			case "img":
				label := strings.TrimSpace(attr(node, "alt"))
				text.WriteString("[" + firstNonBlank(label, "图片") + "]")
				return
			}
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
		if node.Type == html.ElementNode && editorBlockTags[node.Data] {
			text.WriteString("\n")
		}
	}
	walk(doc)
	return strings.TrimSpace(editorBlankLines.ReplaceAllString(text.String(), "\n\n"))
}

// createResponse 是禅道对新建表单提交的响应：JSON 视图带 id；普通视图里
// 任务、需求把编号放在 changes.objectList，Bug 只给跳转地址 load / locate。
type createResponse struct {
	Result  string     `json:"result"`
	ID      flexString `json:"id"`
	Locate  flexString `json:"locate"`
	Load    flexString `json:"load"`
	Changes struct {
		ObjectList []flexString `json:"objectList"`
	} `json:"changes"`
}

// createdLinkID 从跳转地址里取出新事项的编号（…&taskID=31、task-view-31.html）。
// 查询串里编号的参数名按对象定：用例是 caseID，其余是「对象名 + ID」。
func createdLinkID(target string, itemType domain.ItemType) string {
	kind := string(itemType)
	pattern := regexp.MustCompile(`[?&](?:amp;)?` + DetailIDParam(kind) + `=(\d+)|-` + kind + `-view-(\d+)`)
	for _, match := range pattern.FindAllStringSubmatch(target, -1) {
		for _, group := range match[1:] {
			if group != "" {
				return group
			}
		}
	}
	return ""
}

// createdID 从响应里读出新事项的编号。JSON 视图三类对象都带 id；普通视图里
// 任务、需求在 changes.objectList 里，Bug 只有跳转地址——那就到跳转的列表里
// （按编号倒序）按标题找最新的一条。都读不到时报 ErrCreatedIDUnknown：
// 事项多半已经建了，不自动重试。
func (s *Service) createdID(ctx context.Context, body []byte, itemType domain.ItemType, title string) (string, error) {
	var response createResponse
	if err := json.Unmarshal(body, &response); err != nil {
		return "", fmt.Errorf("%w: unreadable response", ErrCreatedIDUnknown)
	}
	if id, ok := response.ID.numericID(); ok {
		return id, nil
	}
	for _, value := range response.Changes.ObjectList {
		if id, ok := value.numericID(); ok {
			return id, nil
		}
	}
	for _, target := range []string{string(response.Locate), string(response.Load)} {
		if id := createdLinkID(target, itemType); id != "" {
			return id, nil
		}
	}
	if title != "" {
		for _, target := range []string{string(response.Load), string(response.Locate)} {
			if path, err := formTargetPath(target, s.client.BaseURL, s.client.BaseURL); err == nil {
				if id, found := s.newestTitled(ctx, path, itemType, title); found {
					return id, nil
				}
			}
		}
	}
	return "", ErrCreatedIDUnknown
}

// newestTitled 到一张列表页里按标题找最新的一条（编号最大的）。
func (s *Service) newestTitled(ctx context.Context, path string, itemType domain.ItemType, title string) (string, bool) {
	body, err := s.client.request(ctx, http.MethodGet, path, nil, "")
	if err != nil {
		return "", false
	}
	decoded, err := decodeAssignedHTML(body)
	if err != nil {
		return "", false
	}
	doc, err := html.Parse(bytes.NewReader(decoded))
	if err != nil {
		return "", false
	}
	config, ok := findDtableConfig(doc)
	if !ok {
		return "", false
	}
	records, err := decodeDtableRecords(config, string(itemType))
	if err != nil {
		return "", false
	}
	best, bestNumber := "", 0
	for _, record := range records {
		if record.title() != title {
			continue
		}
		number, err := strconv.Atoi(strings.TrimSpace(record.ID.String()))
		if err != nil || number <= bestNumber {
			continue
		}
		best, bestNumber = record.ID.String(), number
	}
	return best, best != ""
}

// firstNonBlank 返回第一个非空白值；都没有时为空串。
func firstNonBlank(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

var _ application.CreateGateway = (*Service)(nil)
