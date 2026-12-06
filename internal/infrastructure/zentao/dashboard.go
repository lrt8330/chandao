package zentao

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"chandao/zentaotray/internal/domain"
	"golang.org/x/net/html"
)

// ParseMyDashboard extracts the native summary blocks from an authenticated
// /my dashboard page whose blocks are rendered inline. Flow charts and activity
// feeds are intentionally ignored.
//
// 22 起的地盘页不再内嵌区块：页面里只有一份区块配置，欢迎总览与项目列表要
// 另外请求（parseDashboardBlocks、parseWelcomeBlock、parseProjectListBlock），
// 由 Service.FetchMyDashboard 串起来。
func ParseMyDashboard(body []byte) (domain.MyDashboard, error) {
	doc, err := parseDashboardDocument(body)
	if err != nil {
		return domain.MyDashboard{}, err
	}
	welcome := firstByClass(doc, "block-welcome")
	if welcome == nil {
		return domain.MyDashboard{}, fmt.Errorf("%w: my welcome block missing", ErrUnexpectedStructure)
	}
	dashboard := domain.MyDashboard{
		Greeting: firstHeadingText(welcome),
	}
	if right := firstByClass(welcome, "col-right"); right != nil {
		if h4 := firstElementByTag(right, "h4"); h4 != nil {
			if small := firstElementByTag(h4, "small"); small != nil {
				dashboard.Date = normalizedText(small)
			}
		}
	}
	// 「已延期 N」只在 N 大于 0 时才显示，任务、Bug 各一条：数量相加；一条
	// 都没有就是 0。需求没有截止日期。
	tiles := 0
	for _, tile := range elementsByClass(welcome, "tile") {
		tiles++
		title := normalizedText(firstByClass(tile, "tile-title"))
		amount := normalizedText(firstByClass(tile, "tile-amount"))
		value, _ := strconv.Atoi(amount)
		switch title {
		case "我的任务":
			dashboard.TaskCount = value
		case "我的BUG", "我的Bug":
			dashboard.BugCount = value
		case "我的研发需求":
			dashboard.StoryCount = value
		}
		if overdue := firstByClass(tile, "tile-info"); overdue != nil {
			dashboard.Overdue += overdueCount(normalizedText(overdue))
		}
	}
	dashboard.OverdueKnown = tiles > 0
	if dashboard.Greeting == "" && dashboard.Date == "" {
		return domain.MyDashboard{}, fmt.Errorf("%w: my welcome content missing", ErrUnexpectedStructure)
	}
	dashboard.Projects = parseDashboardProjects(doc)
	return dashboard, nil
}

// overdueCount 取「已延期 3」这类标注里的数量，取文字里最后一个数；没写
// 数量时记 0。
var overdueNumberPattern = regexp.MustCompile(`\d+`)

func overdueCount(label string) int {
	numbers := overdueNumberPattern.FindAllString(label, -1)
	if len(numbers) == 0 {
		return 0
	}
	return atoiOrZero(numbers[len(numbers)-1])
}

func parseDashboardProjects(doc *html.Node) []domain.DashboardProject {
	table := firstByClass(doc, "block-programs")
	if table == nil {
		return nil
	}
	var projects []domain.DashboardProject
	for _, row := range allRows(table) {
		if directChild(row, "th") != nil {
			continue
		}
		cells := directCells(row, "td")
		if len(cells) < 9 {
			continue
		}
		project := domain.DashboardProject{
			Name:           normalizedText(firstElementByTag(cells[0], "a")),
			Owner:          normalizedText(cells[1]),
			Status:         normalizedText(cells[2]),
			People:         normalizedText(cells[3]),
			Consumed:       normalizedText(cells[4]),
			RemainingStory: atoiOrZero(normalizedText(cells[6])),
			RemainingTask:  atoiOrZero(normalizedText(cells[7])),
			RemainingBug:   atoiOrZero(normalizedText(cells[8])),
		}
		if project.Name == "" {
			project.Name = normalizedText(cells[0])
		}
		if project.Name == "" {
			continue
		}
		projects = append(projects, project)
	}
	return projects
}

// parseDashboardDocument 解码并解析一张地盘页；落在登录页上时报会话失效。
func parseDashboardDocument(body []byte) (*html.Node, error) {
	decoded, err := decodeAssignedHTML(body)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnexpectedStructure, err)
	}
	if isLoginPage(decoded) {
		return nil, ErrSessionExpired
	}
	doc, err := html.Parse(bytes.NewReader(decoded))
	if err != nil {
		return nil, fmt.Errorf("%w: parse HTML: %v", ErrUnexpectedStructure, err)
	}
	return doc, nil
}

// dashboardBlock 是地盘页区块配置里的一项。22 起地盘页只带一份配置
// （zui-create-dashboard），欢迎总览、项目列表这些区块的内容由浏览器按
// fetch 地址再各请求一次；区块属于哪个账号，地址里的编号就因账号而异。
type dashboardBlock struct {
	Module string `json:"module"`
	Code   string `json:"code"`
	Title  string `json:"title"`
	Fetch  string `json:"fetch"`
	Hidden int    `json:"hidden"`
}

// parseDashboardBlocks 取出地盘页里的区块配置；页面不是区块式地盘页（旧版
// 内嵌区块，或者根本不是地盘页）时返回 false。
func parseDashboardBlocks(body []byte) ([]dashboardBlock, bool) {
	doc, err := parseDashboardDocument(body)
	if err != nil {
		return nil, false
	}
	config := attrValue(doc, "zui-create-dashboard")
	if config == "" {
		return nil, false
	}
	raw, ok := extractJSONValue(config, "blocks", '[')
	if !ok {
		return nil, false
	}
	var blocks []dashboardBlock
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return nil, false
	}
	return blocks, true
}

// parseWelcomeBlock 解析「欢迎总览」区块：日期、问候语与「指派给我」的各项
// 数量。每项是一个大数字（div.num）加一行说明（任务数 / BUG数 / 研发需求数…），
// 带链接的数字指向对应的「我的」列表，按链接里的 mode 认类别最稳；没有链接
// （账号没有 my::work 权限）时按说明文字认。「待我评审」一栏的数字不算进来。
func parseWelcomeBlock(body []byte) (domain.MyDashboard, error) {
	doc, err := parseDashboardDocument(body)
	if err != nil {
		return domain.MyDashboard{}, err
	}
	welcome := firstByClass(doc, "block-welcome")
	if welcome == nil {
		return domain.MyDashboard{}, fmt.Errorf("%w: welcome block content missing", ErrUnexpectedStructure)
	}
	dashboard := domain.MyDashboard{}
	if heading := firstByClass(welcome, "panel-heading"); heading != nil {
		if cell := firstByClass(heading, "cell"); cell != nil {
			dashboard.Date = normalizedText(cell)
		}
	}
	if panel := firstByClass(welcome, "panel-body"); panel != nil {
		if strong := firstElementByTag(panel, "strong"); strong != nil {
			dashboard.Greeting = normalizedText(strong)
		}
		// 正文一行依次是：头像与问候、（分隔线）「待我评审」、（分隔线）
		// 「指派给我」。问候之后带 cell 的几格就是统计栏。
		sections := elementChildren(rowContainer(panel))
		start := 0
		for index, child := range sections {
			if firstElementByTag(child, "strong") != nil {
				start = index + 1
				break
			}
		}
		for _, section := range sections[start:] {
			if !hasClass(section, "cell") {
				continue
			}
			header := section
			if title := firstByClass(section, "font-bold"); title != nil {
				header = title
			}
			assigned := strings.Contains(normalizedText(header), "指派给我")
			for _, number := range elementsByClass(section, "num") {
				kind := welcomeNumberKind(number, assigned)
				value := atoiOrZero(normalizedText(number))
				switch kind {
				case domain.ItemTask:
					dashboard.TaskCount = value
				case domain.ItemBug:
					dashboard.BugCount = value
				case domain.ItemStory:
					dashboard.StoryCount = value
				}
			}
		}
	}
	if dashboard.Greeting == "" && dashboard.Date == "" {
		return domain.MyDashboard{}, fmt.Errorf("%w: my welcome content missing", ErrUnexpectedStructure)
	}
	return dashboard, nil
}

// rowContainer 是区块正文的直接容器：有 row 时是 row，否则是正文本身。
func rowContainer(panel *html.Node) *html.Node {
	if row := firstByClass(panel, "row"); row != nil {
		return row
	}
	return panel
}

// welcomeNumberKind 判断「欢迎总览」里一个数字属于哪一类事项；不属于三类
// 列表的（待我评审数、用例数……）返回空。
func welcomeNumberKind(number *html.Node, assigned bool) domain.ItemType {
	if link := firstElementByTag(number, "a"); link != nil {
		href := attrValue(link, "href")
		if !strings.Contains(href, "f=work&") {
			return ""
		}
		for _, mode := range []string{"task", "bug", "story"} {
			if strings.Contains(href, "mode="+mode) {
				return domain.ItemType(mode)
			}
		}
		return ""
	}
	if !assigned {
		return ""
	}
	// 说明文字在数字的下一个兄弟节点上。
	label := ""
	for sibling := number.NextSibling; sibling != nil; sibling = sibling.NextSibling {
		if sibling.Type == html.ElementNode {
			label = normalizedText(sibling)
			break
		}
	}
	switch strings.TrimSuffix(label, "数") {
	case "任务":
		return domain.ItemTask
	case "BUG", "Bug":
		return domain.ItemBug
	case "研发需求", "需求", "用户需求", "业务需求":
		return domain.ItemStory
	}
	return ""
}

// parseProjectListBlock 解析「未完成的项目列表」区块。区块里是一张由浏览器
// 渲染的表格（zui-create-dtable）：列定义、行数据与账号到姓名的对照都写在
// 属性里，和区块配置一样混着函数引用，按键名截取。
func parseProjectListBlock(body []byte) ([]domain.DashboardProject, error) {
	doc, err := parseDashboardDocument(body)
	if err != nil {
		return nil, err
	}
	root := firstByClass(doc, "block-project")
	if root == nil {
		return nil, fmt.Errorf("%w: project list block missing", ErrUnexpectedStructure)
	}
	config := attrValue(root, "zui-create-dtable")
	if config == "" {
		return nil, fmt.Errorf("%w: project list table missing", ErrUnexpectedStructure)
	}
	// 列定义排在行数据前面，列定义里也可能有名叫 data 的键：行数据和账号
	// 姓名对照从列定义之后找起。
	rest := config
	statusLabels := map[string]string{}
	if rawCols, ok := extractJSONValue(config, "cols", '['); ok {
		if end := strings.Index(config, string(rawCols)); end >= 0 {
			rest = config[end+len(rawCols):]
		}
		var cols []struct {
			Name      string            `json:"name"`
			StatusMap map[string]string `json:"statusMap"`
		}
		if err := json.Unmarshal(rawCols, &cols); err == nil {
			for _, column := range cols {
				if column.Name == "status" && column.StatusMap != nil {
					statusLabels = column.StatusMap
				}
			}
		}
	}
	rawRows, ok := extractJSONValue(rest, "data", '[')
	if !ok {
		return nil, fmt.Errorf("%w: project list rows missing", ErrUnexpectedStructure)
	}
	var rows []map[string]any
	if err := json.Unmarshal(rawRows, &rows); err != nil {
		return nil, fmt.Errorf("%w: project list rows: %v", ErrUnexpectedStructure, err)
	}
	realnames := map[string]string{}
	if rawUsers, ok := extractJSONValue(rest, "userMap", '{'); ok {
		_ = json.Unmarshal(rawUsers, &realnames)
	}
	var projects []domain.DashboardProject
	for _, row := range rows {
		name := jsonText(row["name"])
		if name == "" {
			continue
		}
		status := jsonText(row["status"])
		if label := statusLabels[status]; label != "" {
			status = label
		}
		owner := jsonText(row["PM"])
		if realname := realnames[owner]; realname != "" {
			owner = realname
		}
		projects = append(projects, domain.DashboardProject{
			Name:           name,
			Owner:          owner,
			Status:         status,
			People:         jsonText(row["teamCount"]),
			Consumed:       jsonText(row["consumed"]),
			RemainingStory: jsonNumber(row["leftStories"]),
			RemainingTask:  jsonNumber(row["leftTasks"]),
			RemainingBug:   jsonNumber(row["leftBugs"]),
		})
	}
	return projects, nil
}

// extractJSONValue 从一段「基本是 JSON」的配置文本里取出键 key 对应的数组或
// 对象原文。配置里混着 handleClickBlockMenu 这样的函数引用，整段不能直接
// 交给 json：按键名定位后按括号配对截取。同一个键名可能先出现在别的值里
// （比如一列的定义里），起始符对不上的那一个跳过。
func extractJSONValue(text, key string, opening byte) ([]byte, bool) {
	marker := `"` + key + `":`
	for offset := 0; offset < len(text); {
		at := strings.Index(text[offset:], marker)
		if at < 0 {
			return nil, false
		}
		offset += at + len(marker)
		for offset < len(text) && (text[offset] == ' ' || text[offset] == '\t' || text[offset] == '\r' || text[offset] == '\n') {
			offset++
		}
		if offset >= len(text) || text[offset] != '[' && text[offset] != '{' || text[offset] != opening {
			continue
		}
		start := offset
		depth, inString, escaped := 0, false, false
		for index := start; index < len(text); index++ {
			char := text[index]
			if inString {
				switch {
				case escaped:
					escaped = false
				case char == '\\':
					escaped = true
				case char == '"':
					inString = false
				}
				continue
			}
			switch char {
			case '"':
				inString = true
			case '[', '{':
				depth++
			case ']', '}':
				depth--
				if depth == 0 {
					return []byte(text[start : index+1]), true
				}
			}
		}
		return nil, false
	}
	return nil, false
}

// attrValue 返回子树里第一个带该属性的元素上它的值；没有时为空串。
func attrValue(root *html.Node, key string) string {
	value := ""
	walkElements(root, func(node *html.Node) {
		if node.Type != html.ElementNode || value != "" {
			return
		}
		for _, attr := range node.Attr {
			if attr.Key == key {
				value = attr.Val
			}
		}
	})
	return value
}

// elementChildren 返回直接子元素，按文档顺序。
func elementChildren(root *html.Node) []*html.Node {
	var children []*html.Node
	for child := root.FirstChild; child != nil; child = child.NextSibling {
		if child.Type == html.ElementNode {
			children = append(children, child)
		}
	}
	return children
}

// jsonText 把 JSON 解出来的标量写成显示用的文本；数字不带小数尾巴。
func jsonText(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case float64:
		if typed == math.Trunc(typed) && math.Abs(typed) < 1e15 {
			return strconv.FormatInt(int64(typed), 10)
		}
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(typed)
	}
	return ""
}

// jsonNumber 是数量字段：读不到或不是非负整数时记 0。
func jsonNumber(value any) int {
	number, err := strconv.Atoi(jsonText(value))
	if err != nil || number < 0 {
		return 0
	}
	return number
}

func firstHeadingText(root *html.Node) string {
	if h4 := firstElementByTag(root, "h4"); h4 != nil {
		return normalizedText(h4)
	}
	return ""
}

func firstElementByTag(root *html.Node, tag string) *html.Node {
	if root == nil {
		return nil
	}
	if root.Type == html.ElementNode && root.Data == tag {
		return root
	}
	for child := root.FirstChild; child != nil; child = child.NextSibling {
		if found := firstElementByTag(child, tag); found != nil {
			return found
		}
	}
	return nil
}

func elementsByClass(root *html.Node, class string) []*html.Node {
	var nodes []*html.Node
	walkElements(root, func(node *html.Node) {
		if hasClass(node, class) {
			nodes = append(nodes, node)
		}
	})
	return nodes
}

func directCells(row *html.Node, tag string) []*html.Node {
	var cells []*html.Node
	for child := row.FirstChild; child != nil; child = child.NextSibling {
		if child.Type == html.ElementNode && child.Data == tag {
			cells = append(cells, child)
		}
	}
	return cells
}

func atoiOrZero(value string) int {
	value = strings.TrimSpace(value)
	number, err := strconv.Atoi(value)
	if err != nil || number < 0 {
		return 0
	}
	return number
}
