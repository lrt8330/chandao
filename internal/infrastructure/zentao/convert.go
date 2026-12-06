// 转化：带着一条已有事项打开新建页（Bug 转需求 / 建任务、需求建任务、复制），
// 以及请求即执行的链接操作（确认研发需求变动、撤销评审、待办的开始 / 完成 / 关闭 /
// 激活）。新建页本身
// 在 create.go 里，这里只放来路相关的读取与直连操作。
package zentao

import (
	"context"
	"regexp"
	"strings"

	"chandao/zentaotray/internal/domain"
	"golang.org/x/net/html"
)

// runDirectAction 执行请求即执行的链接操作（见 directActions）。这类地址不能
// 先去读「表单」：请求本身就是写入。只读时在发任何请求之前拒绝。pagePath
// 是详情页给出的链接，禅道把来源、需求类型这些参数拼在里面。
func (s *Service) runDirectAction(ctx context.Context, itemType domain.ItemType, id, action, pagePath string) error {
	if s.client.ReadOnly() {
		return ErrReadOnly
	}
	path, err := s.client.actionPagePathFor(string(itemType), action, id, pagePath)
	if err != nil {
		return serviceError(err)
	}
	// 与页面上点那条链接相同：按 AJAX 请求，禅道才回 JSON 的结果。
	body, err := s.client.ajaxGet(ctx, directActionPath(path, action))
	if err != nil {
		return serviceError(err)
	}
	if _, err := classifyActionReply(body); err != nil {
		return serviceError(err)
	}
	return nil
}

// directActionPath 把直连操作的地址改成「确认执行」的写法。撤销评审的链接
// 带着 confirm=no：禅道对它只回一段「确定要撤回吗」的确认脚本，不执行；要
// 换成 confirm=yes 才撤回。禅道普通版按位置对参数，没有链接时地址只拼到
// 需求编号，后面三个（来源、确认、需求类型）按 recall 的形参顺序补上。
func directActionPath(path, action string) string {
	if !strings.EqualFold(action, "recall") {
		return path
	}
	if file, query, hasQuery := strings.Cut(path, "?"); hasQuery || file == "index.php" {
		var parts []string
		if trimmed := strings.Trim(query, "&"); trimmed != "" {
			parts = strings.Split(trimmed, "&")
		}
		confirmed := false
		for index, pair := range parts {
			if key, _, _ := strings.Cut(pair, "="); key == "confirm" {
				parts[index] = "confirm=yes"
				confirmed = true
			}
		}
		if !confirmed {
			parts = append(parts, "from=view", "confirm=yes", "storyType=story")
		}
		return file + "?" + strings.Join(parts, "&")
	}
	// 伪静态地址：story-recall-需求编号-来源-确认-需求类型.html。
	parts := strings.Split(strings.TrimSuffix(path, ".html"), "-")
	if len(parts) < 3 {
		return path
	}
	head, params := parts[:3], parts[3:]
	if len(params) < 3 {
		params = append(params, []string{"view", "yes", "story"}[len(params):]...)
	}
	params[1] = "yes"
	return strings.Join(append(head[:3:3], params...), "-") + ".html"
}

// bugBranchPattern 匹配 Bug 详情页脚本里的分支编号（js::set 输出的常量）。
// 页面上还有取下拉框当前值的同名常量（const branchID = $branch.val();），
// 只认数字字面量。
var bugBranchPattern = regexp.MustCompile(`\bconst\s+branchID\s*=\s*(\d+)\s*;`)

// parseDetailScope 读出事项的归属（见 domain.DetailScope）：任务详情里「所属
// 执行」、需求与 Bug 详情里「所属产品」的链接，各是一个指向执行 / 产品
// 详情页的链接。不看字段名（界面语言会变），认的是链接指向的对象。
func parseDetailScope(root *html.Node, pageURL string, itemType domain.ItemType) domain.DetailScope {
	if root == nil {
		return domain.DetailScope{}
	}
	want := "product"
	if itemType == domain.ItemTask {
		want = "execution"
	}
	var scope domain.DetailScope
	walkElements(root, func(node *html.Node) {
		if node.Data != "a" {
			return
		}
		link := detailLinkOf(node, pageURL)
		if link.Kind != want || link.ID == "" {
			return
		}
		if itemType == domain.ItemTask {
			if scope.Execution == "" {
				scope.Execution, scope.ExecutionLabel = link.ID, link.Label
			}
			return
		}
		if scope.Product == "" {
			scope.Product, scope.ProductLabel = link.ID, link.Label
		}
	})
	return scope
}

// parseDetailBranch 读出 Bug 所在的分支编号（见 bugBranchPattern）；页面上
// 没有时为空。
func parseDetailBranch(page string) string {
	if match := bugBranchPattern.FindStringSubmatch(page); match != nil {
		return match[1]
	}
	return ""
}
