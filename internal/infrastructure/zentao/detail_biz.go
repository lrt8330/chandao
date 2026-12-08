package zentao

import (
	"strings"

	"golang.org/x/net/html"
)

// 企业版（biz 主题）的详情页结构与 22.7 的 zin 布局完全不同：
//
//	#mainContent.main-row
//	  .main-col.col-8
//	    .cell > .detail           正文，一个事项可能有好几块
//	      .detail-title           分段标题（任务描述、验收标准……）
//	      .detail-content         正文
//	    .cell > .detail.histories#actionbox
//	      .detail-content > ol.histories-list > li   历史记录
//	    .main-actions             返回、指派、解决……
//	  .side-col.col-4
//	    .tabs > .nav-tabs > li > a[href=#legendBasic]  页签标题
//	    .tab-content > .tab-pane > table.table-data    标签 / 值两列
//
// zin 布局的 detail-main / detail-side / zui-create-historyPanel 在企业版页面
// 上一个都没有：解析器会把整个内容区（含历史、侧栏、操作栏）当正文，历史
// 记录里的备注也就读不出来。下面的函数只处理企业版结构，zin 布局不受影响。

// bizMainColumn 返回企业版正文所在的列；不是企业版页面时为 nil。
func bizMainColumn(root *html.Node) *html.Node {
	if root == nil {
		return nil
	}
	return firstByClass(root, "main-col")
}

// bizSideColumn 返回企业版侧栏；不是企业版页面时为 nil。
func bizSideColumn(root *html.Node) *html.Node {
	if root == nil {
		return nil
	}
	return firstByClass(root, "side-col")
}

// bizDetailSide 是详情解析要用的侧栏节点：zin 布局的 detail-side，或企业版的
// side-col。
func bizDetailSide(root *html.Node) *html.Node {
	if side := firstByClass(root, "detail-side"); side != nil {
		return side
	}
	return bizSideColumn(root)
}

// parseBizHistory 读企业版详情页的历史记录：ol.histories-list 里每条 li 是
// 一次操作，li 里可能有操作说明、字段变化（.history-changes）和备注
// （.article-content.comment）。与 zin 布局一样，一段内容作为一条历史文本。
func parseBizHistory(root *html.Node, pageURL string) ([]string, []string) {
	list := firstByClass(root, "histories-list")
	if list == nil {
		return nil, nil
	}
	var history []string
	var images []string
	for item := list.FirstChild; item != nil; item = item.NextSibling {
		if item.Type != html.ElementNode || !strings.EqualFold(item.Data, "li") {
			continue
		}
		parts, partImages := renderBizHistoryEntry(item, pageURL)
		history = append(history, parts...)
		images = append(images, partImages...)
	}
	return history, uniqueStrings(images)
}

// renderBizHistoryEntry 把一条历史记录拆成几段文本：操作说明（「2026-12-08
// 10:41:40, 由 刘梦迪 激活。」）、字段变化、备注。备注就是测试写在「添加备注」
// 里的说明，工具里要看到它，正是这条路径。
func renderBizHistoryEntry(item *html.Node, pageURL string) ([]string, []string) {
	var parts []string
	var images []string
	var header strings.Builder
	flushHeader := func() {
		if text := normalizeDetailText(header.String()); text != "" {
			parts = append(parts, text)
		}
		header.Reset()
	}
	for child := item.FirstChild; child != nil; child = child.NextSibling {
		switch {
		case child.Type == html.TextNode:
			writeInlineText(&header, child.Data)
		case child.Type != html.ElementNode:
		case strings.EqualFold(child.Data, "button"), strings.EqualFold(child.Data, "script"),
			strings.EqualFold(child.Data, "style"):
		case hasClass(child, "history-changes"), hasClass(child, "comment"):
			flushHeader()
			text, blockImages := renderBizHistoryBlock(child, pageURL)
			if text != "" {
				parts = append(parts, text)
			}
			images = append(images, blockImages...)
		default:
			text, blockImages := renderBizHistoryBlock(child, pageURL)
			if text != "" {
				header.WriteString(" " + text)
			}
			images = append(images, blockImages...)
		}
	}
	flushHeader()
	return parts, images
}

func renderBizHistoryBlock(node *html.Node, pageURL string) (string, []string) {
	text, images, err := renderDetailNode(node, pageURL)
	if err != nil {
		return "", nil
	}
	return text, images
}
