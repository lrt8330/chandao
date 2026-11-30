package zentao

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"

	"chandao/zentaotray/internal/domain"
	"golang.org/x/net/html"
)

// ParseMyDashboard extracts the native summary blocks from an authenticated
// /my dashboard page. Flow charts and activity feeds are intentionally ignored.
func ParseMyDashboard(body []byte) (domain.MyDashboard, error) {
	decoded, err := decodeAssignedHTML(body)
	if err != nil {
		return domain.MyDashboard{}, fmt.Errorf("%w: %v", ErrUnexpectedStructure, err)
	}
	if isLoginPage(decoded) {
		return domain.MyDashboard{}, ErrSessionExpired
	}
	doc, err := html.Parse(bytes.NewReader(decoded))
	if err != nil {
		return domain.MyDashboard{}, fmt.Errorf("%w: parse HTML: %v", ErrUnexpectedStructure, err)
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
	for _, tile := range elementsByClass(welcome, "tile") {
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
			dashboard.Overdue = normalizedText(overdue)
		}
	}
	if dashboard.Greeting == "" && dashboard.Date == "" {
		return domain.MyDashboard{}, fmt.Errorf("%w: my welcome content missing", ErrUnexpectedStructure)
	}
	dashboard.Projects = parseDashboardProjects(doc)
	return dashboard, nil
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
