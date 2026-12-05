package zentao

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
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
	if itemType != domain.ItemTask && itemType != domain.ItemBug && itemType != domain.ItemStory {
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
		path = fmt.Sprintf("index.php?m=%s&f=view&%sID=%d", itemType, itemType, number)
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
	// 事项不存在或没有权限时，禅道不渲染详情页，只回一段 JSON 提示然后
	// 跳转。这不是页面结构问题，单独报出来，提示才对得上原因。
	if isJSONReply(decoded) {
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
	main := firstByClass(root, "detail-main")
	if main == nil {
		main = root
	}
	detail.Main, detail.Images, err = renderDetailNode(main, pageURL)
	if err != nil {
		return domain.ItemDetail{}, err
	}
	if side := firstByClass(root, "detail-side"); side != nil {
		detail.Side, _, err = renderDetailNode(side, pageURL)
		if err != nil {
			return domain.ItemDetail{}, err
		}
	}
	history, images, attachments, err := parseHistoryPanel(root, pageURL)
	if err != nil {
		return domain.ItemDetail{}, err
	}
	detail.History = history
	detail.Images = appendUnique(detail.Images, images...)
	detail.Attachments = append(detail.Attachments, attachments...)
	detail.Attachments = collectDetailLinks(root, pageURL, detail.Attachments)
	detail.Images = uniqueStrings(detail.Images)
	detail.Attachments = uniqueAttachments(detail.Attachments)
	detail.ActionLinks = parseActionLinks(decoded, detailPageBase(pageURL), string(itemType), id)
	detail.URL = pageURL
	detail.Title = detailPageTitle(doc, root)
	detail.Status = detailPageStatus(root, itemType)
	return detail, nil
}

// ErrItemNotFound 表示禅道没有给出事项的详情页：事项不存在，或者当前账号
// 没有权限查看。禅道这时返回的是一段 JSON 提示而不是页面。
var ErrItemNotFound = errors.New("zentao item not found or not accessible")

// isJSONReply 判断响应是不是禅道的 JSON 提示（$this->send() 的输出）。
func isJSONReply(body []byte) bool {
	trimmed := bytes.TrimSpace(body)
	return bytes.HasPrefix(trimmed, []byte("{")) && bytes.Contains(trimmed, []byte(`"result"`))
}

// detailPageTitle 取详情页头部的事项标题：22.7 把它渲染成 .entity-title 里
// 的 .entity-title-text（带链接时是 .entity-title-link）。头部读不到时退回
// 页面 <title>。
func detailPageTitle(doc, root *html.Node) string {
	for _, class := range []string{"entity-title-text", "entity-title-link"} {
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
			if code := statusClass(node); slices.Contains(codes, code) {
				found = code
			}
		})
		return found
	}
	if code := scan(firstByClass(root, "detail-side")); code != "" {
		return code
	}
	return scan(root)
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

func parseHistoryPanel(root *html.Node, pageURL string) ([]string, []string, []domain.DetailAttachment, error) {
	var history []string
	var images []string
	var attachments []domain.DetailAttachment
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
		return history, images, attachments, nil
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
						return nil, nil, nil, err
					}
					if text != "" {
						history = append(history, text)
					}
					images = append(images, renderedImages...)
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
	return history, images, attachments, nil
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

func collectDetailLinks(root *html.Node, pageURL string, attachments []domain.DetailAttachment) []domain.DetailAttachment {
	walkElements(root, func(node *html.Node) {
		if !strings.EqualFold(node.Data, "a") {
			return
		}
		href := attr(node, "href")
		parsed, err := url.Parse(href)
		if err != nil || parsed.Query().Get("m") != "file" || parsed.Query().Get("f") != "download" {
			return
		}
		name := normalizeInline(normalizedText(node))
		if name == "" {
			name = "附件 " + parsed.Query().Get("fileID")
		}
		attachments = append(attachments, domain.DetailAttachment{Name: name, URL: cleanDetailURL(absoluteDetailURL(pageURL, href))})
	})
	return attachments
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
