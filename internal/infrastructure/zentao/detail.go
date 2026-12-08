package zentao

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

// FetchItemDetail reads the full web detail page for one task, bug, or story.
func (s *Service) FetchItemDetail(ctx context.Context, itemType domain.ItemType, id string) (domain.ItemDetail, error) {
	if !itemType.Known() {
		return domain.ItemDetail{}, fmt.Errorf("invalid item type %q", itemType)
	}
	number, err := strconv.Atoi(id)
	if err != nil || number <= 0 {
		return domain.ItemDetail{}, fmt.Errorf("invalid item id %q", id)
	}
	// 普通版/开源版的伪静态路由会落到首页，必须用 index.php 查询串；
	// 企业版沿用 task-view-<id>.html 伪静态路由。
	path := fmt.Sprintf("%s-view-%d.html", itemType, number)
	if s.client.Edition == EditionStandard {
		// 用例详情的编号参数是 caseID，其余是「对象名 + ID」。
		path = fmt.Sprintf("index.php?m=%s&f=view&%s=%d", itemType, DetailIDParam(string(itemType)), number)
	}
	body, err := s.client.request(ctx, "GET", path, nil, "")
	if err != nil {
		return domain.ItemDetail{}, fmt.Errorf("fetch item detail: %w", serviceError(err))
	}
	if isLoginPage(body) {
		return domain.ItemDetail{}, ErrSessionExpired
	}
	return ParseItemDetail(body, s.client.BaseURL+path, itemType, strconv.Itoa(number))
}

// ParseItemDetail converts the visible detail body, side fields, and embedded
// history into AI-friendly plain text with absolute image and download URLs.
// itemType 与 id 用来在页面里认出该事项自己的操作链接。
func ParseItemDetail(body []byte, pageURL string, itemType domain.ItemType, id string) (domain.ItemDetail, error) {
	decoded, err := decodeAssignedHTML(body)
	if err != nil {
		return domain.ItemDetail{}, fmt.Errorf("%w: %v", ErrUnexpectedStructure, err)
	}
	// 事项不存在或没有权限时，禅道不渲染详情页：或回一段 JSON 提示，或只回
	// 一句 alert 脚本加跳转（22.7 实机：window.alert('抱歉，您访问的对象不存在！')）。
	// 这些都不是页面结构问题，单独报出来，提示才对得上原因。
	if isJSONReply(decoded) || isAlertReply(decoded) {
		return domain.ItemDetail{}, ErrItemNotFound
	}
	doc, err := html.Parse(bytes.NewReader(decoded))
	if err != nil {
		return domain.ItemDetail{}, fmt.Errorf("%w: parse HTML: %w", ErrUnexpectedStructure, err)
	}
	root := findByID(doc, "mainContent")
	if root == nil {
		return domain.ItemDetail{}, fmt.Errorf("%w: mainContent missing", ErrUnexpectedStructure)
	}
	var detail domain.ItemDetail
	// 22.7 的任务、需求、Bug、用例把正文放在 .detail-main 里；待办与测试单的
	// 详情页没有这一层，正文是 .section-list（描述、附件）。企业版（biz 主题）
	// 两个类名都没有，正文是 .main-col 里若干 .detail。都没有时退回整个内容区。
	main := firstByClass(root, "detail-main")
	if main == nil {
		main = firstByClass(root, "section-list")
	}
	bizLayout := false
	if main == nil {
		if column := bizMainColumn(root); column != nil {
			main, bizLayout = column, true
		}
	}
	if main == nil {
		main = root
	}
	detail.Main, detail.Images, err = renderDetailNode(main, pageURL)
	if err != nil {
		return domain.ItemDetail{}, err
	}
	if side := bizDetailSide(root); side != nil {
		detail.Side, _, err = renderDetailNode(side, pageURL)
		if err != nil {
			return domain.ItemDetail{}, err
		}
	}
	var history, historyImages []string
	var attachments []domain.DetailAttachment
	var editable *domain.EditableComment
	var workhours []domain.WorkhourEntry
	if bizLayout {
		// 企业版的历史记录是服务端渲染的 DOM，没有 zin 的历史面板配置。
		history, historyImages = parseBizHistory(root, pageURL)
	} else {
		history, historyImages, attachments, editable, workhours, err = parseHistoryPanel(root, pageURL)
		if err != nil {
			return domain.ItemDetail{}, err
		}
	}
	detail.History = history
	detail.EditableComment = editable
	detail.Workhours = workhours
	detail.Images = appendUnique(detail.Images, historyImages...)
	detail.Attachments = append(detail.Attachments, attachments...)
	detail.Attachments = collectDetailLinks(root, pageURL, detail.Attachments)
	detail.Images = uniqueStrings(detail.Images)
	detail.Attachments = uniqueAttachments(detail.Attachments)
	detail.Sections = parseDetailSections(root, pageURL, itemType, id)
	detail.ActionLinks = parseActionLinks(decoded, detailPageBase(pageURL), string(itemType), id)
	detail.Scope = parseDetailScope(root, pageURL, itemType)
	if itemType == domain.ItemBug {
		detail.Scope.Branch = parseDetailBranch(string(decoded))
	}
	detail.URL = pageURL
	detail.Title = detailPageTitle(doc, root)
	detail.Status = detailPageStatus(root, itemType)
	if detail.Status == "" {
		// 22.7 的待办详情页没有状态码，但底部工具条按状态给操作：开始 → 未开始，
		// 只有完成 → 进行中，关闭 → 已完成，只剩激活 → 已关闭（todo::isClickable）。
		detail.Status = todoStatusFromLinks(itemType, detail.ActionLinks)
	}
	if detail.Status == "" {
		// 当前账号没有操作权限时工具条是空的（或整页没有工具条）：再看侧栏
		// 「基本信息」里的状态文字。
		detail.Status = detailStatusFromSections(itemType, detail.Sections)
	}
	return detail, nil
}

// ErrItemNotFound 表示禅道没有给出事项的详情页：事项不存在，或者当前账号
// 没有权限查看。禅道这时返回的是一段提示（JSON 或 alert 脚本）而不是页面。
var ErrItemNotFound = errors.New("zentao item not found or not accessible")

// isJSONReply 判断响应是不是禅道的 JSON 提示（$this->send() 的输出）。
func isJSONReply(body []byte) bool {
	trimmed := bytes.TrimSpace(body)
	return bytes.HasPrefix(trimmed, []byte("{")) && bytes.Contains(trimmed, []byte(`"result"`))
}

// alertReplyPattern 匹配禅道「只弹一句提示就跳走」的回复（js::alert 的输出）：
// 整个响应就是几段 window.alert('…')、window.parent…、self.location… 脚本。
var alertReplyPattern = regexp.MustCompile(`window\.alert\('([^']*)'\)`)

// isAlertReply 判断响应是不是禅道的 alert 提示页。完整的禅道页面也可能在
// 内联脚本里调用 window.alert，所以只认很短、没有页面正文的响应。
func isAlertReply(body []byte) bool {
	return len(body) < 4096 && alertReplyPattern.Match(body)
}

// detailPageTitle 取详情页头部的事项标题：22.7 把它渲染成 .entity-title 里
// 的 .entity-title-text（带链接时是 .entity-title-link）。头部读不到时退回
// 页面 <title>。
func detailPageTitle(doc, root *html.Node) string {
	// 待办、测试单的详情头没有 entity-title-text，标题在 entity-title 自己的
	// 文字 / title 属性上。
	for _, class := range []string{"entity-title-text", "entity-title-link", "entity-title"} {
		if title := firstClassText(root, class); title != "" {
			return title
		}
	}
	if node := firstElementByTag(doc, "title"); node != nil {
		return normalizedText(node)
	}
	return ""
}

// firstClassText 返回 scope 里第一个带该类名的元素文本；节点里没有文字时
// 退回它的 title 属性（22.7 把完整标题同时写在 title 上）。
func firstClassText(scope *html.Node, class string) string {
	if scope == nil {
		return ""
	}
	found := ""
	walkElements(scope, func(node *html.Node) {
		if found != "" || !hasClass(node, class) {
			return
		}
		if found = normalizedText(node); found == "" {
			found = strings.TrimSpace(attr(node, "title"))
		}
	})
	return found
}

// detailStatusCodes 是各类事项在详情页上会出现的 status-<状态码> 类名后缀。
var detailStatusCodes = map[domain.ItemType][]string{
	domain.ItemTask:  {"wait", "doing", "done", "cancel", "pause", "closed"},
	domain.ItemBug:   {"active", "resolved", "closed"},
	domain.ItemStory: {"draft", "reviewing", "changing", "active", "closed", "changed"},
	// 待办、用例、测试单的详情页（22.7 实测）只写状态文字、没有 status- 类名；
	// 列在这里是防别的版本有。
	domain.ItemTodo:     {"wait", "doing", "done", "closed", "pause", "postpone", "cancel"},
	domain.ItemTestCase: {"wait", "normal", "blocked", "investigate", "paused"},
	domain.ItemTestTask: {"wait", "doing", "blocked", "done"},
}

// detailPageStatus 读事项自己的状态码。22.7 把状态渲染成 status-<状态码>
// 的类名；侧栏「基本信息」里的那个是事项自己的，正文里关联记录（如子任务
// 表格）的状态排在它前面，所以先在侧栏里找。
func detailPageStatus(root *html.Node, itemType domain.ItemType) string {
	codes := detailStatusCodes[itemType]
	scan := func(scope *html.Node) string {
		if scope == nil {
			return ""
		}
		found := ""
		walkElements(scope, func(node *html.Node) {
			if found != "" {
				return
			}
			// 一个元素上常同时挂着类型与状态两个类名（status-bug status-active），
			// 只看第一个会拿到类型名，状态就丢了。
			if code := statusClassIn(node, codes); code != "" {
				found = code
			}
		})
		return found
	}
	if code := scan(bizDetailSide(root)); code != "" {
		return code
	}
	return scan(root)
}

// statusClassIn 返回元素上第一个落在 codes 里的 status-<状态码> 类名后缀。
func statusClassIn(node *html.Node, codes []string) string {
	for _, class := range strings.Fields(attr(node, "class")) {
		lower := strings.ToLower(class)
		if !strings.HasPrefix(lower, "status-") || len(class) <= len("status-") {
			continue
		}
		if value := class[len("status-"):]; slices.Contains(codes, value) {
			return value
		}
	}
	return ""
}

// detailPageBase 返回详情页所在目录的地址，页面里的相对链接都相对它。
func detailPageBase(pageURL string) *url.URL {
	parsed, err := url.Parse(pageURL)
	if err != nil {
		return nil
	}
	parsed.RawQuery, parsed.Fragment = "", ""
	if index := strings.LastIndex(parsed.Path, "/"); index >= 0 {
		parsed.Path = parsed.Path[:index+1]
	}
	return parsed
}

func renderDetailNode(node *html.Node, pageURL string) (string, []string, error) {
	var builder strings.Builder
	var images []string
	var walk func(*html.Node)
	walk = func(current *html.Node) {
		if current == nil || skipDetailNode(current) {
			return
		}
		switch current.Type {
		case html.TextNode:
			writeInlineText(&builder, current.Data)
			return
		case html.ElementNode:
		default:
			return
		}
		tag := strings.ToLower(current.Data)
		if tag == "img" {
			src := absoluteDetailURL(pageURL, attr(current, "src"))
			if src != "" && !strings.HasPrefix(strings.ToLower(src), "data:") {
				alt := normalizeInline(attr(current, "alt"))
				if alt == "" {
					alt = "图片"
				}
				builder.WriteString("![" + alt + "](" + src + ")")
				images = append(images, src)
			}
			return
		}
		if tag == "br" {
			builder.WriteString("\n")
			return
		}
		if tag == "a" {
			text := strings.TrimSpace(renderChildren(current, pageURL, &images))
			href := absoluteDetailURL(pageURL, attr(current, "href"))
			if text == "" {
				return
			}
			// 「返回」这类指回列表页的导航链接整条丢掉：它的地址是禅道按
			// 会话里最后一次列表页拼的，会带上应用自己的翻页参数
			// （如 recPerPage=10），对读者没有意义。
			if listPageHref(href) {
				return
			}
			// 本页锚点（story-view-2339.html#legendBasicInfo）是详情页自己的
			// 图例导航，文字也只是「基本信息」这类标签，同样不进正文。
			if samePageHref(pageURL, href) {
				return
			}
			builder.WriteString(text)
			if href != "" && !strings.HasPrefix(href, "#") && !strings.HasPrefix(strings.ToLower(href), "javascript:") {
				builder.WriteString(" (" + href + ")")
			}
			return
		}
		if isBlockTag(tag) {
			builder.WriteString("\n")
		}
		if tag == "li" {
			builder.WriteString("- ")
		}
		for child := current.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
		if tag == "td" || tag == "th" {
			builder.WriteString(" | ")
		}
		if isBlockTag(tag) {
			builder.WriteString("\n")
		}
	}
	walk(node)
	return normalizeDetailText(builder.String()), uniqueStrings(images), nil
}

func renderChildren(node *html.Node, pageURL string, images *[]string) string {
	var builder strings.Builder
	var walk func(*html.Node)
	walk = func(current *html.Node) {
		if current == nil || skipDetailNode(current) {
			return
		}
		if current.Type == html.TextNode {
			writeInlineText(&builder, current.Data)
			return
		}
		if current.Type != html.ElementNode {
			return
		}
		tag := strings.ToLower(current.Data)
		if tag == "img" {
			src := absoluteDetailURL(pageURL, attr(current, "src"))
			if src != "" && !strings.HasPrefix(strings.ToLower(src), "data:") {
				alt := normalizeInline(attr(current, "alt"))
				if alt == "" {
					alt = "图片"
				}
				builder.WriteString("![" + alt + "](" + src + ")")
				*images = append(*images, src)
			}
			return
		}
		if tag == "br" {
			builder.WriteString("\n")
			return
		}
		for child := current.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(node)
	return builder.String()
}

// parseHistoryPanel 读详情页的历史记录（zui-create-historyPanel 的配置）：
// 每条操作记录的内容、备注与字段变化，附件，以及禅道标成可以修改的那条备注
// （commentEditable：只有最后一条记录上、当前账号写的备注才会标）。
func parseHistoryPanel(root *html.Node, pageURL string) ([]string, []string, []domain.DetailAttachment, *domain.EditableComment, []domain.WorkhourEntry, error) {
	var history []string
	var images []string
	var attachments []domain.DetailAttachment
	var editable *domain.EditableComment
	var workhours []domain.WorkhourEntry
	var config string
	walkElements(root, func(node *html.Node) {
		if config != "" {
			return
		}
		for _, attribute := range node.Attr {
			if strings.EqualFold(attribute.Key, "zui-create-historyPanel") {
				config = attribute.Val
				return
			}
		}
	})
	if config == "" {
		return history, images, attachments, nil, nil, nil
	}
	fileURL := historyFileURL(config)
	marker := strings.Index(config, `"actions"`)
	if marker >= 0 {
		decoder := json.NewDecoder(strings.NewReader(strings.TrimLeft(config[marker+len(`"actions"`):], " \t\r\n:")))
		var actions []map[string]any
		if err := decoder.Decode(&actions); err == nil {
			for _, action := range actions {
				for _, key := range []string{"content", "comment", "historyChanges"} {
					fragment := scalarString(action, key)
					text, renderedImages, err := renderDetailFragment(fragment, pageURL)
					if err != nil {
						return nil, nil, nil, nil, nil, err
					}
					if text != "" {
						history = append(history, text)
					}
					images = append(images, renderedImages...)
					if key == "comment" && action["commentEditable"] == true {
						editable = &domain.EditableComment{ActionID: scalarString(action, "id"), Comment: strings.TrimSpace(text)}
					}
				}
				// 「记录工时」的历史记录就是工时明细：每条带着时间、登记人、耗时。
				if scalarString(action, "action") == "recordworkhour" {
					if entry, ok := workhourEntry(action); ok {
						workhours = append(workhours, entry)
					}
				}
				if files, ok := action["files"].([]any); ok {
					for _, value := range files {
						file, ok := value.(map[string]any)
						if !ok {
							continue
						}
						attachments = append(attachments, detailAttachment(file, fileURL, pageURL))
					}
				}
			}
		}
	}
	return history, images, attachments, editable, workhours, nil
}

var (
	workhourDatePattern   = regexp.MustCompile(`^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}`)
	workhourStrongPattern = regexp.MustCompile(`<strong>([^<]*)</strong>`)
	workhourNumberPattern = regexp.MustCompile(`\d+(?:\.\d+)?`)
)

// workhourEntry 把一条「记录工时」的历史记录读成一条工时明细。禅道把它写成
// 「时间, 由 <strong>某人</strong> 记录工时，消耗 <strong>0.5</strong> 小时。」：
// 时间在最前，登记人是第一个加粗的名字，耗时是正文里最后一个数字（各种语言
// 都排在句末的单位前面）。
func workhourEntry(action map[string]any) (domain.WorkhourEntry, bool) {
	content := scalarString(action, "content")
	text, _, err := renderDetailFragment(content, "")
	if err != nil {
		return domain.WorkhourEntry{}, false
	}
	text = strings.TrimSpace(text)
	date := workhourDatePattern.FindString(text)
	if date == "" {
		return domain.WorkhourEntry{}, false
	}
	entry := domain.WorkhourEntry{Date: date}
	if strong := workhourStrongPattern.FindStringSubmatch(content); len(strong) > 1 {
		entry.Account = normalizeInline(stripTags(strong[1]))
	}
	if numbers := workhourNumberPattern.FindAllString(text[len(date):], -1); len(numbers) > 0 {
		entry.Hours = numbers[len(numbers)-1]
	}
	if work, _, err := renderDetailFragment(scalarString(action, "comment"), ""); err == nil {
		entry.Work = strings.TrimSpace(work)
		// 工作内容是纯文本，禅道在历史里把它又转义了一遍（值成了
		// &lt;p&gt;…&lt;/p&gt;）：还原一层、去掉标签。
		if strings.HasPrefix(entry.Work, "<") {
			entry.Work = normalizeInline(stripTags(html.UnescapeString(entry.Work)))
		}
	}
	return entry, true
}

func renderDetailFragment(fragment, pageURL string) (string, []string, error) {
	if strings.TrimSpace(fragment) == "" {
		return "", nil, nil
	}
	doc, err := html.Parse(strings.NewReader("<div>" + fragment + "</div>"))
	if err != nil {
		return "", nil, fmt.Errorf("%w: history fragment: %v", ErrUnexpectedStructure, err)
	}
	body := firstElement(doc, "body")
	if body == nil {
		body = doc
	}
	wrapper := firstElement(body, "div")
	if wrapper == nil {
		wrapper = body
	}
	text, images, err := renderDetailNode(wrapper, pageURL)
	return text, images, err
}

func historyFileURL(config string) string {
	marker := strings.Index(config, `"fileUrl"`)
	if marker < 0 {
		return ""
	}
	decoder := json.NewDecoder(strings.NewReader(strings.TrimLeft(config[marker+len(`"fileUrl"`):], " \t\r\n:")))
	var value string
	if decoder.Decode(&value) == nil {
		return value
	}
	return ""
}

func detailAttachment(file map[string]any, template, pageURL string) domain.DetailAttachment {
	id := scalarString(file, "id")
	name := scalarString(file, "title", "name")
	if name == "" {
		name = "附件 " + id
	}
	rawURL := template
	if rawURL == "" {
		rawURL = "index.php?m=file&f=download&fileID=" + id
	} else {
		rawURL = strings.ReplaceAll(rawURL, "{id}", id)
	}
	return domain.DetailAttachment{
		Name: name,
		URL:  cleanDetailURL(absoluteDetailURL(pageURL, rawURL)),
		Size: scalarString(file, "size"),
	}
}

// collectDetailLinks 收集详情页附件区里的下载链接。链接文字是文件名加一个
// 灰色的文件大小（名字 (48B)），大小单独存。正文里相关记录卡片（任务的
// 相关研发需求）里嵌着的是别的对象的附件，不算这个事项的。
func collectDetailLinks(root *html.Node, pageURL string, attachments []domain.DetailAttachment) []domain.DetailAttachment {
	walkElements(root, func(node *html.Node) {
		if !strings.EqualFold(node.Data, "a") || withinClass(node, "detail-card") {
			return
		}
		href := attr(node, "href")
		parsed, err := url.Parse(href)
		if err != nil || parsed.Query().Get("m") != "file" || parsed.Query().Get("f") != "download" {
			return
		}
		name := fileLinkName(node)
		if name == "" {
			name = "附件 " + parsed.Query().Get("fileID")
		}
		attachments = append(attachments, domain.DetailAttachment{
			Name: name, Size: fileLinkSize(node), URL: cleanDetailURL(absoluteDetailURL(pageURL, href)),
		})
	})
	return attachments
}

// fileLinkName 是附件链接里的文件名：链接文字去掉灰色的大小标注。
func fileLinkName(anchor *html.Node) string {
	var builder strings.Builder
	var walk func(*html.Node)
	walk = func(current *html.Node) {
		if current != anchor && hasClass(current, "text-gray") {
			return
		}
		if current.Type == html.TextNode {
			builder.WriteString(current.Data)
		}
		for child := current.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(anchor)
	return normalizeInline(builder.String())
}

// fileLinkSize 是附件链接里灰色标注的文件大小（如 48B），没有时为空。
func fileLinkSize(anchor *html.Node) string {
	size := ""
	walkElements(anchor, func(node *html.Node) {
		if size == "" && hasClass(node, "text-gray") {
			size = strings.Trim(normalizeInline(normalizedText(node)), "()（） ")
		}
	})
	return size
}

func cleanDetailURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	query := parsed.Query()
	for _, key := range []string{"zentaosid", "session", "session_id", "mouse"} {
		query.Del(key)
	}
	parsed.RawQuery = query.Encode()
	return parsed.String()
}

func absoluteDetailURL(base, raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	if parsed.IsAbs() {
		return cleanDetailURL(parsed.String())
	}
	baseURL, err := url.Parse(base)
	if err != nil {
		return ""
	}
	if strings.HasPrefix(raw, "//") {
		parsed.Scheme = baseURL.Scheme
		return cleanDetailURL(parsed.String())
	}
	return cleanDetailURL(baseURL.ResolveReference(parsed).String())
}

// listPageHref 判断链接是否指回「我的地盘」列表页。禅道详情页顶部的「返回」
// 就是按会话里最后一次列表页拼出来的，企业版是
// my-story-type=assignedTo-id_desc-2273-10-1.html（带着应用自己的翻页参数），
// 开源版是 index.php?m=my&f=story&…。
func listPageHref(href string) bool {
	if href == "" {
		return false
	}
	target, err := url.Parse(href)
	if err != nil {
		return false
	}
	if strings.Contains(target.Path, "-type=assignedTo") {
		return true
	}
	query := target.Query()
	return query.Get("m") == "my" && query.Get("f") != ""
}

// samePageHref 判断链接是不是当前详情页的锚点（story-view-2339.html#legendBasicInfo）：
// 这种地址对正文读者没有意义，只保留文字。
func samePageHref(pageURL, href string) bool {
	base, err := url.Parse(pageURL)
	if err != nil {
		return false
	}
	target, err := url.Parse(href)
	if err != nil {
		return false
	}
	return target.Path == base.Path && target.RawQuery == base.RawQuery && target.Fragment != ""
}

func skipDetailNode(node *html.Node) bool {
	if node.Type != html.ElementNode {
		return false
	}
	switch strings.ToLower(node.Data) {
	case "script", "style", "noscript", "template", "svg", "button", "input", "select", "textarea":
		return true
	}
	// 22.7 待办详情页里「转化」要用的三个弹窗（选产品、选执行）带着整张表单，
	// 它的下拉菜单（转需求 / 转任务 / 转 Bug）平时都是隐藏的。待办、测试单
	// 详情底部那条悬浮工具条（返回、开始、完成……）是禅道的操作，不进正文。
	if hasClass(node, "modal") || hasClass(node, "dropdown-menu") || hasClass(node, "float-toolbar") {
		return true
	}
	// 企业版详情页：历史记录与底部操作栏各占一块，正文只取 .main-col 里的
	// 描述区，历史由 parseBizHistory 单独读。
	if hasClass(node, "histories") || hasClass(node, "main-actions") {
		return true
	}
	// 历史记录的字段变化在页面上同时给「文本格式」与「原始格式」两份，只留一份。
	if hasClass(node, "original") {
		return true
	}
	for _, attribute := range node.Attr {
		if strings.EqualFold(attribute.Key, "zui-key") && strings.EqualFold(attribute.Val, "historyWrapper") {
			return true
		}
	}
	return hasClass(node, "detail-actions")
}

func isBlockTag(tag string) bool {
	switch tag {
	case "p", "div", "section", "article", "header", "footer", "h1", "h2", "h3", "h4", "h5", "h6", "ul", "ol", "li", "table", "thead", "tbody", "tr", "blockquote", "pre":
		return true
	}
	return false
}

func writeInlineText(builder *strings.Builder, value string) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return
	}
	leading := len(value) > 0 && unicode.IsSpace(rune(value[0]))
	trailing := len(value) > 0 && unicode.IsSpace(rune(value[len(value)-1]))
	if leading && builder.Len() > 0 {
		current := builder.String()
		if last := current[len(current)-1]; last != '\n' && last != ' ' {
			builder.WriteByte(' ')
		}
	}
	builder.WriteString(normalizeInline(trimmed))
	if trailing {
		builder.WriteByte(' ')
	}
}

func normalizeInline(value string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(value, "\u00a0", " ")), " ")
}

func normalizeDetailText(value string) string {
	lines := strings.Split(strings.ReplaceAll(value, "\r\n", "\n"), "\n")
	var cleaned []string
	blank := false
	for _, line := range lines {
		line = strings.TrimSpace(line)
		line = strings.Trim(line, "|")
		line = strings.Join(strings.Fields(line), " ")
		if line == "" {
			if len(cleaned) > 0 && !blank {
				cleaned = append(cleaned, "")
				blank = true
			}
			continue
		}
		// 导航链接被丢掉后，li 只剩一个空项目符号，不再保留。
		if line == "-" {
			continue
		}
		cleaned = append(cleaned, line)
		blank = false
	}
	return strings.TrimSpace(strings.Join(cleaned, "\n"))
}

func uniqueStrings(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	var result []string
	for _, value := range values {
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}

func appendUnique(current []string, values ...string) []string {
	return uniqueStrings(append(append([]string(nil), current...), values...))
}

func uniqueAttachments(values []domain.DetailAttachment) []domain.DetailAttachment {
	seen := make(map[string]struct{}, len(values))
	var result []domain.DetailAttachment
	for _, value := range values {
		if value.URL == "" {
			continue
		}
		if _, ok := seen[value.URL]; ok {
			continue
		}
		seen[value.URL] = struct{}{}
		result = append(result, value)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result
}

func firstByClass(root *html.Node, class string) *html.Node {
	var found *html.Node
	walkElements(root, func(node *html.Node) {
		if found == nil && hasClass(node, class) {
			found = node
		}
	})
	return found
}

// todoStatusFromLinks 按详情页给出的操作推出待办的状态码；推不出时为空，
// 界面沿用列表里的状态。
func todoStatusFromLinks(itemType domain.ItemType, links map[string]string) string {
	if itemType != domain.ItemTodo {
		return ""
	}
	switch {
	case links["start"] != "":
		return "wait"
	case links["finish"] != "":
		return "doing"
	case links["close"] != "":
		return "done"
	case links["activate"] != "":
		return "closed"
	}
	return ""
}

// detailStatusLabels 是侧栏「基本信息」里的状态文字（禅道 22.7 简体中文语言
// 包的 statusList）对应的状态码。待办、用例、测试单的详情页没有 status- 类名，
// 状态只写成文字。实例换了界面语言时对不上，推不出就留空，界面沿用列表里的
// 状态。
var detailStatusLabels = map[domain.ItemType]map[string]string{
	domain.ItemTodo:     {"未开始": "wait", "进行中": "doing", "已完成": "done", "已关闭": "closed"},
	domain.ItemTestCase: {"待评审": "wait", "正常": "normal", "被阻塞": "blocked", "研究中": "investigate"},
	domain.ItemTestTask: {"未开始": "wait", "进行中": "doing", "已关闭": "done", "被阻塞": "blocked"},
}

// detailStatusFromSections 按侧栏字段里的状态文字推出状态码：只认标签以「状态」
// 结尾的字段（状态、当前状态、用例状态），值在语言包的状态清单里才算；对不上
// 时为空。
func detailStatusFromSections(itemType domain.ItemType, sections []domain.DetailSection) string {
	labels := detailStatusLabels[itemType]
	if len(labels) == 0 {
		return ""
	}
	for _, section := range sections {
		for _, field := range section.Fields {
			if !strings.HasSuffix(strings.TrimSpace(field.Label), "状态") {
				continue
			}
			if code, ok := labels[strings.TrimSpace(field.Value)]; ok {
				return code
			}
		}
	}
	return ""
}
