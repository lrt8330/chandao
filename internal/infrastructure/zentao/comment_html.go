package zentao

import (
	"html"
	"regexp"
	"strconv"
	"strings"
)

// 禅道 22.7 的备注框（actioncomment）是 HTML 编辑器：原样提交纯文本会被
// 当成 HTML，换行折成一行，尖括号也被吃掉。这里先把文字转义，再按空行
// 分段，识别少量 Markdown 写法（智能体的结论多是这个格式）。

var (
	commentNamedLink = regexp.MustCompile(`\[([^\]\n]+)\]\((https?://[^)\s]+)\)`)
	commentCodeSpan  = regexp.MustCompile("`([^`\n]+)`")
	commentBold      = regexp.MustCompile(`\*\*([^*\n]+?)\*\*`)
	// 裸链接到空白或中英文标点为止，句末的「，。」「）」不算地址的一部分。
	commentBareLink = regexp.MustCompile(`https?://[^\s<>"'）】」，。；：！？、]+`)
	commentBullet   = regexp.MustCompile(`^\s{0,3}[-*+]\s+(.*)$`)
	commentOrdered  = regexp.MustCompile(`^\s{0,3}\d+[.)]\s+(.*)$`)
	commentHeading  = regexp.MustCompile(`^#{1,6}\s+(.*)$`)
)

func commentHTML(text string) string {
	text = strings.ReplaceAll(text, "\x00", "")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lines := strings.Split(text, "\n")
	var blocks, paragraph []string
	closeParagraph := func() {
		if len(paragraph) > 0 {
			blocks = append(blocks, "<p>"+strings.Join(paragraph, "<br>")+"</p>")
			paragraph = nil
		}
	}
	for index := 0; index < len(lines); index++ {
		line, trimmed := lines[index], strings.TrimSpace(lines[index])
		switch {
		case trimmed == "":
			closeParagraph()
		case strings.HasPrefix(trimmed, "```"):
			// 围栏代码块：里面的内容原样转义，不做任何行内替换。
			closeParagraph()
			var code []string
			for index++; index < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[index]), "```"); index++ {
				code = append(code, lines[index])
			}
			blocks = append(blocks, "<pre><code>"+html.EscapeString(strings.TrimRight(strings.Join(code, "\n"), "\n"))+"</code></pre>")
		case commentBullet.MatchString(line) || commentOrdered.MatchString(line):
			closeParagraph()
			pattern, tag := commentBullet, "ul"
			if commentOrdered.MatchString(line) {
				pattern, tag = commentOrdered, "ol"
			}
			var items []string
			for index < len(lines) {
				match := pattern.FindStringSubmatch(lines[index])
				if match == nil {
					break
				}
				items = append(items, "<li>"+commentInline(match[1])+"</li>")
				index++
			}
			index--
			blocks = append(blocks, "<"+tag+">"+strings.Join(items, "")+"</"+tag+">")
		case commentHeading.MatchString(trimmed):
			// 备注里的标题不必很大：一行加粗就够了。
			closeParagraph()
			blocks = append(blocks, "<p><strong>"+commentInline(commentHeading.FindStringSubmatch(trimmed)[1])+"</strong></p>")
		default:
			paragraph = append(paragraph, commentInline(line))
		}
	}
	closeParagraph()
	return strings.Join(blocks, "\n")
}

// commentInline 转义一行文字并识别行内写法：链接、行内代码、粗体。先做好的
// 片段存进占位符，免得链接里的地址再被当成裸链接包一层。
func commentInline(text string) string {
	text = html.EscapeString(strings.TrimSpace(text))
	var held []string
	hold := func(fragment string) string {
		held = append(held, fragment)
		return "\x00" + strconv.Itoa(len(held)-1) + "\x00"
	}
	text = commentNamedLink.ReplaceAllStringFunc(text, func(match string) string {
		groups := commentNamedLink.FindStringSubmatch(match)
		label := commentBold.ReplaceAllString(groups[1], "<strong>$1</strong>")
		return hold(`<a href="` + strings.TrimSpace(groups[2]) + `">` + label + "</a>")
	})
	text = commentCodeSpan.ReplaceAllStringFunc(text, func(match string) string {
		return hold("<code>" + commentCodeSpan.FindStringSubmatch(match)[1] + "</code>")
	})
	text = commentBold.ReplaceAllString(text, "<strong>$1</strong>")
	text = commentBareLink.ReplaceAllStringFunc(text, func(match string) string {
		address := strings.TrimRight(match, ".,;:!?)")
		return `<a href="` + address + `">` + address + "</a>" + match[len(address):]
	})
	for index, fragment := range held {
		text = strings.ReplaceAll(text, "\x00"+strconv.Itoa(index)+"\x00", fragment)
	}
	return text
}
