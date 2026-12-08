package zentao

import (
	"encoding/json"
	"net/url"
	"strconv"
	"strings"

	"chandao/zentaotray/internal/domain"
	"golang.org/x/net/html"
)

// 22.7 的详情页（zin 的 detail 布局）上分好组的内容：标题旁的父任务、正文里
// 的相关记录卡片与子任务表、侧栏各页签的字段与相关列表。旧版页面没有这些
// 结构，下面的函数都返回空，界面退回显示 Side 的整段文字。

// parseDetailSections 读出详情页上分好组的内容，按页面顺序：父任务、正文的
// 相关记录与子任务、侧栏各页签。itemType 与 id 是事项自己的类型与编号，用来
// 把指向自己的标题链接排除在「父任务」之外。
func parseDetailSections(root *html.Node, pageURL string, itemType domain.ItemType, id string) []domain.DetailSection {
	var sections []domain.DetailSection
	if parent := detailParentLink(root, pageURL, itemType, id); parent.URL != "" {
		sections = append(sections, domain.DetailSection{Title: detailParentTitle(itemType), Links: []domain.DetailLink{parent}})
	}
	main := firstByClass(root, "detail-main")
	if main == nil {
		// 企业版正文区没有 detail-main，是 .main-col 里若干 .detail。
		main = bizMainColumn(root)
	}
	sections = append(sections, parseDetailMainSections(main, pageURL)...)
	sections = append(sections, parseDetailSideSections(bizDetailSide(root), pageURL)...)
	return sections
}

// detailParentTitle 是标题旁那个上级链接的叫法。
func detailParentTitle(itemType domain.ItemType) string {
	switch itemType {
	case domain.ItemTask:
		return "父任务"
	case domain.ItemStory:
		return "父需求"
	}
	return "上级"
}

// detailParentLink 读标题里的上级链接。子任务的标题是「父任务 / 自己的标题」：
// 父任务是一个 entity-title-link。普通事项带链接的标题指向它自己，不算。
func detailParentLink(root *html.Node, pageURL string, itemType domain.ItemType, id string) domain.DetailLink {
	if root == nil {
		return domain.DetailLink{}
	}
	var title *html.Node
	walkElements(root, func(node *html.Node) {
		if title == nil && hasClass(node, "entity-title") && attr(node, "zui-key") == "title" {
			title = node
		}
	})
	if title == nil {
		return domain.DetailLink{}
	}
	var link domain.DetailLink
	walkElements(title, func(node *html.Node) {
		if link.URL == "" && node.Data == "a" && hasClass(node, "entity-title-link") {
			link = detailLinkOf(node, pageURL)
		}
	})
	if link.Kind == string(itemType) && link.ID == id {
		return domain.DetailLink{}
	}
	return link
}

// parseDetailMainSections 读正文区的各个板块里指向别的对象的链接：相关记录
// 卡片（如任务的相关研发需求）与列表（如子任务表）。描述与附件不在这里：
// 描述进 Main，附件另算。
func parseDetailMainSections(main *html.Node, pageURL string) []domain.DetailSection {
	if main == nil {
		return nil
	}
	var sections []domain.DetailSection
	walkElements(main, func(node *html.Node) {
		if !hasClass(node, "detail-sections") {
			return
		}
		// 只看直接挂在板块容器下的板块：相关记录卡片里还嵌着需求自己的
		// 「[需求描述]」这些小节，它们属于那张卡片。
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			if child.Type != html.ElementNode || !hasClass(child, "detail-section") {
				continue
			}
			if section := parseDetailMainSection(child, pageURL); section != nil {
				sections = append(sections, *section)
			}
		}
	})
	return sections
}

func parseDetailMainSection(section *html.Node, pageURL string) *domain.DetailSection {
	if description := firstByClass(section, "legendDesc"); description != nil && !withinClass(description, "detail-card") {
		return nil
	}
	title := strings.TrimSpace(attr(section, "zui-key"))
	if title == "" {
		if heading := firstByClass(section, "detail-section-title"); heading != nil {
			title = normalizeInline(normalizedText(heading))
		}
	}
	var links []domain.DetailLink
	// 相关记录卡片：标题行里那个链接指向的对象（任务的相关研发需求）。
	if header := firstByClass(section, "detail-card-header"); header != nil {
		if entity := firstByClass(header, "entity-title"); entity != nil {
			walkElements(entity, func(node *html.Node) {
				if len(links) == 0 && node.Data == "a" {
					if link := detailLinkOf(node, pageURL); link.URL != "" {
						links = append(links, link)
					}
				}
			})
		}
	}
	widgetConfig(section, "dtable", func(config string) {
		links = append(links, parseDetailTable(config, pageURL)...)
	})
	if len(links) == 0 {
		return nil
	}
	return &domain.DetailSection{Title: title, Links: links}
}

// parseDetailTable 读详情页里的一张列表（子任务表这类 ZUI dtable，行数据在
// 组件配置里）：每行是一条指向那个对象的链接，带着状态与指派给谁。
func parseDetailTable(config, pageURL string) []domain.DetailLink {
	var rows []map[string]any
	if !decodeConfigKey(config, `"data"`, &rows) {
		return nil
	}
	var cols []map[string]any
	decodeConfigKey(config, `"cols"`, &cols)
	template, titleKey := "", "name"
	statusMap := map[string]string{}
	for _, col := range cols {
		if template == "" {
			switch link := col["link"].(type) {
			case string:
				template = link
			case map[string]any:
				template, _ = link["url"].(string)
			}
		}
		if kind, _ := col["type"].(string); kind == "title" || kind == "nestedTitle" {
			if name := scalarString(col, "name"); name != "" {
				titleKey = name
			}
		}
		if scalarString(col, "name") == "status" {
			if mapping, ok := col["statusMap"].(map[string]any); ok {
				for code, label := range mapping {
					if text, ok := label.(string); ok {
						statusMap[code] = text
					}
				}
			}
		}
	}
	var links []domain.DetailLink
	for _, row := range rows {
		id := scalarString(row, "id")
		label := scalarString(row, titleKey, "name", "title")
		if id == "" || label == "" {
			continue
		}
		status := scalarString(row, "status")
		if mapped := statusMap[status]; mapped != "" {
			status = mapped
		}
		if strings.EqualFold(status, "undefined") || status == "0" {
			status = ""
		}
		target := ""
		if template != "" {
			target = absoluteDetailURL(pageURL, strings.ReplaceAll(template, "{id}", id))
		}
		kind, objectID := objectReference(target)
		links = append(links, domain.DetailLink{
			Label: label, Meta: joinMeta(status, scalarString(row, "assignedToRealName", "assignedTo")),
			URL: target, Kind: kind, ID: objectID,
		})
	}
	return links
}

// parseDetailSideSections 读侧栏的页签：每个页签是一组「标签 → 值」的字段
// （基本信息、任务的一生、工时信息……），或者一组相关列表（相关 Bug、转任务……
// 的嵌套列表）。页签标题是组名。
func parseDetailSideSections(side *html.Node, pageURL string) []domain.DetailSection {
	if side == nil {
		return nil
	}
	titles := map[string]string{}
	walkElements(side, func(node *html.Node) {
		// zin 布局的页签项挂在 nav-item 里，企业版是 ul.nav-tabs > li > a。
		if node.Data != "a" || !(withinClass(node, "nav-item") || withinClass(node, "nav-tabs")) {
			return
		}
		href := strings.TrimSpace(attr(node, "href"))
		if id, found := strings.CutPrefix(href, "#"); found && id != "" {
			if title := normalizeInline(normalizedText(node)); title != "" {
				titles[id] = title
			}
		}
	})
	var sections []domain.DetailSection
	walkElements(side, func(node *html.Node) {
		if !hasClass(node, "tab-pane") {
			return
		}
		if fields := parseDetailSideFields(node, pageURL); len(fields) > 0 {
			sections = append(sections, domain.DetailSection{Title: titles[attr(node, "id")], Fields: fields})
		}
		widgetConfig(node, "nestedList", func(config string) {
			sections = append(sections, parseNestedList(config, pageURL)...)
		})
	})
	return sections
}

// parseDetailSideFields 读侧栏一个页签里的字段：22.7 的任务、需求、Bug、用例
// 用 datalist（见 parseDetailFields）；待办与测试单是「标签 | 值」的两列表格
// （基本信息：优先级、状态、所属执行……），没有 datalist 时才按表格读。
func parseDetailSideFields(pane *html.Node, pageURL string) []domain.DetailField {
	if fields := parseDetailFields(pane, pageURL); len(fields) > 0 {
		return fields
	}
	return parseDetailTableRowFields(pane, pageURL)
}

// parseDetailTableRowFields 读两列表格里的字段：每行第一格是标签、第二格是值
// （值里的链接带着地址，如测试单的所属执行）。没有表头的行不算。
func parseDetailTableRowFields(scope *html.Node, pageURL string) []domain.DetailField {
	var fields []domain.DetailField
	walkElements(scope, func(node *html.Node) {
		if node.Data != "tr" || !withinClass(node, "table-data") {
			return
		}
		label, value := "", (*html.Node)(nil)
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			switch {
			case child.Type != html.ElementNode:
			case child.Data == "th" && label == "":
				label = normalizeInline(normalizedText(child))
			case child.Data == "td" && value == nil:
				value = child
			}
		}
		if label == "" || value == nil {
			return
		}
		fields = append(fields, domain.DetailField{Label: label, Value: normalizeInline(normalizedText(value)), URL: firstObjectURL(value, pageURL)})
	})
	return fields
}

// parseDetailFields 读一组「标签 → 值」的字段（datalist）。值为空的也保留
// （禅道把没填的字段也列出来）；值本身是链接时（所属执行、相关需求）带着地址。
func parseDetailFields(scope *html.Node, pageURL string) []domain.DetailField {
	var fields []domain.DetailField
	walkElements(scope, func(node *html.Node) {
		if !hasClass(node, "datalist-item") {
			return
		}
		label := ""
		if heading := firstByClass(node, "datalist-item-label"); heading != nil {
			if label = normalizeInline(normalizedText(heading)); label == "" {
				label = strings.TrimSpace(attr(heading, "title"))
			}
		}
		content := firstByClass(node, "datalist-item-content")
		if label == "" || content == nil {
			return
		}
		fields = append(fields, domain.DetailField{Label: label, Value: normalizeInline(normalizedText(content)), URL: firstObjectURL(content, pageURL)})
	})
	return fields
}

// parseNestedList 读一个相关列表（ZUI nestedList）：每个分组有标题、条数和
// 指向各个对象的条目。配置里带着函数、不是严格 JSON 时读不出来，返回空。
func parseNestedList(config, pageURL string) []domain.DetailSection {
	type entry struct {
		Title   string `json:"title"`
		URL     string `json:"url"`
		Content struct {
			HTML string `json:"html"`
		} `json:"content"`
	}
	var widget struct {
		Items []struct {
			Title   string  `json:"title"`
			Items   []entry `json:"items"`
			Content struct {
				HTML string `json:"html"`
			} `json:"content"`
		} `json:"items"`
	}
	if json.Unmarshal([]byte(config), &widget) != nil {
		return nil
	}
	var sections []domain.DetailSection
	for _, group := range widget.Items {
		section := domain.DetailSection{Title: strings.TrimSpace(group.Title)}
		if count, err := strconv.Atoi(stripTags(group.Content.HTML)); err == nil {
			section.Count, section.Counted = count, true
		}
		for _, item := range group.Items {
			if item.Title == "" && item.URL == "" {
				continue
			}
			link := detailLinkOfURL(item.URL, item.Title, stripTags(item.Content.HTML), pageURL)
			section.Links = append(section.Links, link)
		}
		sections = append(sections, section)
	}
	return sections
}

// widgetConfig 依次把 scope 里（含 scope 自己）名为 zui-create-<name> 的组件
// 配置交给 visit。HTML 解析器把属性名统一成小写，比较时不分大小写。
func widgetConfig(scope *html.Node, name string, visit func(config string)) {
	walkElements(scope, func(node *html.Node) {
		for _, attribute := range node.Attr {
			if strings.EqualFold(attribute.Key, "zui-create-"+name) {
				visit(attribute.Val)
				return
			}
		}
	})
}

// decodeConfigKey 从组件配置里取出某个顶层键的值并解码成 JSON。配置是 JS 对象
// 字面量，整体未必是严格 JSON，所以从键后面开始只解码这一个值。
func decodeConfigKey(config, key string, into any) bool {
	marker := strings.Index(config, key)
	if marker < 0 {
		return false
	}
	return json.NewDecoder(strings.NewReader(strings.TrimLeft(config[marker+len(key):], " \t\r\n:"))).Decode(into) == nil
}

// stripTags 把一段 HTML 片段还原成一行文字。
func stripTags(fragment string) string {
	if strings.TrimSpace(fragment) == "" {
		return ""
	}
	doc, err := html.Parse(strings.NewReader("<div>" + fragment + "</div>"))
	if err != nil {
		return normalizeInline(fragment)
	}
	return normalizeInline(normalizedText(doc))
}

// withinClass 判断 node 是不是在某个带该类名的元素里面。
func withinClass(node *html.Node, class string) bool {
	for current := node.Parent; current != nil; current = current.Parent {
		if hasClass(current, class) {
			return true
		}
	}
	return false
}

// detailLinkOf 把一个链接元素读成指向对象的链接：文字取链接文字（为空时取
// title 属性），补充信息取它后面括注里的内容。
func detailLinkOf(anchor *html.Node, pageURL string) domain.DetailLink {
	label := strings.TrimSpace(normalizedText(anchor))
	if label == "" {
		label = strings.TrimSpace(attr(anchor, "title"))
	}
	return detailLinkOfURL(attr(anchor, "href"), label, "", pageURL)
}

// detailLinkOfURL 由地址、文字与补充信息拼出一条链接；地址指向别的对象时
// 顺带认出对象类型与编号。
func detailLinkOfURL(raw, label, meta, pageURL string) domain.DetailLink {
	target := absoluteDetailURL(pageURL, strings.TrimSpace(raw))
	if target == "" || strings.Contains(target, "{") || strings.HasPrefix(strings.TrimSpace(raw), "#") {
		return domain.DetailLink{}
	}
	kind, id := objectReference(target)
	return domain.DetailLink{Label: label, Meta: meta, URL: target, Kind: kind, ID: id}
}

// firstObjectURL 取字段值里第一个指向别的对象的地址；空值的字段（来源Bug
// 这类没填时）只有一个 {id} 占位的空链接，不算。
func firstObjectURL(content *html.Node, pageURL string) string {
	var target string
	walkElements(content, func(node *html.Node) {
		if target != "" || node.Data != "a" {
			return
		}
		raw := strings.TrimSpace(attr(node, "href"))
		if strings.Contains(raw, "{") || strings.HasPrefix(raw, "#") {
			return
		}
		target = absoluteDetailURL(pageURL, raw)
	})
	return target
}

// objectReference 认出一个地址指向的对象：查询串写法
// （index.php?m=task&f=view&taskID=28）或伪静态写法（task-view-28.html）。
// 认不出时返回空。
func objectReference(raw string) (kind, id string) {
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", ""
	}
	query := parsed.Query()
	if module := query.Get("m"); module != "" && query.Get("f") == "view" {
		for _, key := range []string{module + "ID", "id", module + "Id"} {
			if value := query.Get(key); validActionID(value) {
				return module, value
			}
		}
	}
	name := parsed.Path
	if slash := strings.LastIndex(name, "/"); slash >= 0 {
		name = name[slash+1:]
	}
	parts := strings.Split(strings.TrimSuffix(name, ".html"), "-")
	if len(parts) >= 3 && parts[1] == "view" && validActionID(parts[2]) {
		return parts[0], parts[2]
	}
	return "", ""
}

// joinMeta 把几段补充信息用「·」连起来，空段跳过。
func joinMeta(parts ...string) string {
	var kept []string
	for _, part := range parts {
		if part = strings.TrimSpace(part); part != "" {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, " · ")
}
