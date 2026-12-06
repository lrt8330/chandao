// 禅道事项评论回写：抓取详情页的评论表单（含隐藏域），把结论作为备注
// 提交。等效于在详情页填写评论后点保存。
package zentao

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"chandao/zentaotray/internal/domain"
	"golang.org/x/net/html"
)

// ErrCommentFormNotFound 详情页里没有评论表单。
var ErrCommentFormNotFound = errors.New("zentao comment form not found")

// commentPagePath 返回详情页地址（评论表单所在）。禅道的备注是通用的
// action::comment，任务、需求、Bug、待办、用例、测试单都一样（22.7 实机：
// 三类新对象的详情页都带「添加备注」的历史记录面板）。
func commentPagePath(objectType domain.ItemType, id string) (string, error) {
	if !objectType.Known() {
		return "", ErrInvalidPagination
	}
	return fmt.Sprintf("index.php?m=%s&f=view&%s=%s", string(objectType), DetailIDParam(string(objectType)), url.QueryEscape(id)), nil
}

// DownloadAttachment 带会话下载同源附件内容，至多 maxBytes。
func (s *Service) DownloadAttachment(ctx context.Context, rawURL string, maxBytes int64) ([]byte, error) {
	return s.client.Download(ctx, rawURL, maxBytes)
}

// AddComment 在事项详情页提交一条评论（备注）。
// 评论始终走网页表单：API 模式下网页会话也已建立（Login 同时登录两路）。
// 企业版把评论表单放在详情页里；个人版是 ZUI 弹窗，详情页没有表单，
// 需要再取 action/comment 弹窗页。
func (s *Service) AddComment(ctx context.Context, objectType domain.ItemType, id, comment string) error {
	return s.AddCommentWithFiles(ctx, objectType, id, comment, nil)
}

// AddCommentWithFiles 提交一条可带附件的备注。22.7 的备注表单是 HTML 编辑器
// （actioncomment）加文件选择（files[]），在同一个表单里提交：文字按
// commentHTML 转成 HTML，附件作为 multipart 的文件段一起发；没有附件时仍是
// 普通的表单编码。禅道允许只带附件不写文字。
func (s *Service) AddCommentWithFiles(ctx context.Context, objectType domain.ItemType, id, comment string, files []domain.UploadFile) error {
	// 只读模式不去读备注表单，直接拒绝；提交本身也会在发出前被拦下。
	if s.client.ReadOnly() {
		return ErrReadOnly
	}
	pagePath, err := commentPagePath(objectType, id)
	if err != nil {
		return err
	}
	dialogPath, err := commentDialogPath(objectType, id)
	if err != nil {
		return err
	}
	var lastErr error
	for _, path := range []string{pagePath, dialogPath} {
		body, err := s.client.request(ctx, http.MethodGet, path, nil, "")
		if err != nil {
			return fmt.Errorf("fetch zentao %s comment page: %w", string(objectType), err)
		}
		if isLoginPage(body) {
			return serviceError(ErrSessionExpired)
		}
		form, err := parseCommentForm(body, string(objectType), s.client.BaseURL+path, s.client.BaseURL)
		if err != nil {
			lastErr = err
			continue
		}
		overrides := url.Values{}
		overrides.Set("comment", comment)
		if !form.plainTextComment {
			overrides.Set("comment", commentHTML(comment))
		}
		if len(files) > 0 {
			_, err = s.client.SubmitActionWithFiles(ctx, form, overrides, files)
		} else {
			_, err = s.client.SubmitAction(ctx, form, overrides)
		}
		if err != nil {
			return serviceError(err)
		}
		return nil
	}
	return fmt.Errorf("parse zentao %s comment form: %w", string(objectType), lastErr)
}

// EditComment 修改一条备注（禅道的「修改备注」）。禅道只允许改事项最后一条
// 操作记录上、当前账号写的备注；actionID 是那条记录的编号，取自详情页的
// EditableComment。备注框是 HTML 编辑器，文字与添加备注一样先转成 HTML；旧版
// 的纯文本框按原文提交。
func (s *Service) EditComment(ctx context.Context, objectType domain.ItemType, actionID, comment string) error {
	// 只读模式不去读修改页，直接拒绝；提交本身也会在发出前被拦下。
	if s.client.ReadOnly() {
		return ErrReadOnly
	}
	if !objectType.Known() {
		return ErrInvalidPagination
	}
	if !validActionID(actionID) {
		return ErrInvalidPagination
	}
	path := "index.php?m=action&f=editComment&actionID=" + actionID
	if s.client.Edition == EditionEnterprise {
		path = "action-editComment-" + actionID + ".html"
	}
	body, err := s.client.request(ctx, http.MethodGet, path, nil, "")
	if err != nil {
		return fmt.Errorf("fetch zentao edit comment page: %w", serviceError(err))
	}
	if isLoginPage(body) {
		return serviceError(ErrSessionExpired)
	}
	form, err := parseEditCommentForm(body, s.client.BaseURL+path, s.client.BaseURL, actionID)
	if err != nil {
		return err
	}
	overrides := url.Values{}
	if form.plainTextComment {
		overrides.Set("lastComment", comment)
	} else {
		overrides.Set("lastComment", commentHTML(comment))
	}
	if _, err := s.client.SubmitAction(ctx, form, overrides); err != nil {
		return serviceError(err)
	}
	return nil
}

// parseEditCommentForm 在「修改备注」页里定位表单：目标必须是对这条备注的
// editComment（按编号核对，别把页面上别的表单当成它）；隐藏域（uid）原样
// 带上。22.7 的备注框是 zen-editor（HTML 编辑器），旧版是名为 lastComment
// 的纯文本框。
func parseEditCommentForm(body []byte, pageURL, baseURL, actionID string) (*ActionForm, error) {
	doc, err := html.Parse(strings.NewReader(string(body)))
	if err != nil {
		return nil, fmt.Errorf("parse HTML: %w", err)
	}
	var found *ActionForm
	var targetErr error
	walkHTMLElements(doc, func(node *html.Node) {
		if found != nil || node.Data != "form" {
			return
		}
		raw := strings.TrimSpace(attr(node, "action"))
		if !isEditCommentTarget(raw, actionID) {
			return
		}
		path, err := formTargetPath(raw, pageURL, baseURL)
		if err != nil {
			// 目标越界是配置/安全错误，如实上报，不当作没有表单。
			targetErr = err
			return
		}
		form := &ActionForm{Path: path, Fields: url.Values{}, plainTextComment: formHasNamedControl(node, "textarea", "lastComment")}
		collectFormFields(node, form.Fields)
		found = form
	})
	if found == nil {
		if targetErr != nil {
			return nil, targetErr
		}
		return nil, ErrCommentFormNotFound
	}
	return found, nil
}

// isEditCommentTarget 判断表单的 action 是不是对这条备注的修改：查询串写法
// （m=action&f=editComment&actionID=编号）或伪静态写法
// （action-editComment-编号.html）。actionID 已校验过是正整数。
func isEditCommentTarget(raw, actionID string) bool {
	lowered := strings.ToLower(raw)
	if strings.Contains(lowered, "action-editcomment-"+actionID+".html") {
		return true
	}
	// 查询串里的参数逐对比对：actionid=650 不能被 actionid=6501 蒙过去。
	_, query, _ := strings.Cut(lowered, "?")
	var idMatch, edit bool
	for _, pair := range strings.Split(query, "&") {
		switch pair {
		case "actionid=" + actionID:
			idMatch = true
		case "f=editcomment":
			edit = true
		}
	}
	return idMatch && edit
}

// formHasNamedControl 判断表单里有没有指定名字的这类控件（如名为 comment 的
// textarea）。
func formHasNamedControl(form *html.Node, tag, name string) bool {
	found := false
	walkHTMLElements(form, func(node *html.Node) {
		if node.Data == tag && strings.EqualFold(strings.TrimSpace(attr(node, "name")), name) {
			found = true
		}
	})
	return found
}

// commentDialogPath 是 ZUI 页面的评论弹窗地址（action/comment）。
func commentDialogPath(objectType domain.ItemType, id string) (string, error) {
	if !objectType.Known() {
		return "", ErrInvalidPagination
	}
	return fmt.Sprintf("index.php?m=action&f=comment&objectType=%s&objectID=%s", string(objectType), url.QueryEscape(id)), nil
}

// parseCommentForm 在详情页里定位评论表单：action 含 f=comment（或表单里
// 有名为 comment 的文本域），收集隐藏域与预填值。
func parseCommentForm(body []byte, objectType, pageURL, baseURL string) (*ActionForm, error) {
	doc, err := html.Parse(strings.NewReader(string(body)))
	if err != nil {
		return nil, fmt.Errorf("parse HTML: %w", err)
	}
	var found *ActionForm
	var targetErr error
	walkHTMLElements(doc, func(node *html.Node) {
		if found != nil || node.Data != "form" {
			return
		}
		action := strings.ToLower(attr(node, "action"))
		class := strings.ToLower(attr(node, "class"))
		elementID := strings.ToLower(attr(node, "id"))
		// ZUI 评论弹窗的文本域没有 name，只能靠 action/class 识别。
		isComment := strings.Contains(action, "f=comment") ||
			strings.Contains(class, "comment-form") || strings.Contains(elementID, "comment-form")
		if !isComment && !formHasCommentTextarea(node) {
			return
		}
		form := &ActionForm{Fields: url.Values{}, plainTextComment: formHasCommentTextarea(node)}
		collectFormFields(node, form.Fields)
		// 评论文本域在页面上通常为空，提交时由 overrides 覆盖。
		raw := strings.TrimSpace(attr(node, "action"))
		if raw == "" {
			raw = pageURL
		}
		path, err := formTargetPath(raw, pageURL, baseURL)
		if err != nil {
			targetErr = err
			return
		}
		form.Path = path
		found = form
	})
	if found == nil {
		if targetErr != nil {
			return nil, targetErr
		}
		return nil, ErrCommentFormNotFound
	}
	return found, nil
}

func formHasCommentTextarea(form *html.Node) bool {
	has := false
	walkHTMLElements(form, func(node *html.Node) {
		if node.Data == "textarea" && strings.TrimSpace(attr(node, "name")) == "comment" {
			has = true
		}
	})
	return has
}
