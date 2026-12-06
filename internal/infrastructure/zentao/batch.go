// 批量操作：列表里多选同类事项后一次提交，走禅道的批量接口（task / bug /
// story 的 batch* 方法）。禅道列表页的批量栏对它们是直接提交：编号清单放在
// POST 里（taskIdList[]、bugIdList[]、storyIdList[]），参数拼在地址上，没有
// 表单页。只读，除 RunBatchAction 外没有写入。
package zentao

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"chandao/zentaotray/internal/application"
	"chandao/zentaotray/internal/domain"
)

var (
	// ErrBatchUnsupported 这种对象没有这个批量操作（或对象不支持批量）。
	ErrBatchUnsupported = errors.New("unsupported zentao batch action")
	// ErrBatchInvalid 批量操作的编号或参数不对（空的清单、缺指派给的人、
	// 带了地址里放不得的字符）。
	ErrBatchInvalid = errors.New("invalid zentao batch request")
	// ErrBatchSkipped 批量操作里禅道跳过了一部分（已关闭的、状态不对的、没权限
	// 的……）：能处理的已经处理了，不是整批没接受。原话用 BatchSkipDetail 取。
	ErrBatchSkipped = errors.New("zentao skipped part of a batch action")
)

// skippedBatch 是跳过了一部分的批量操作，带着禅道说明的原因。
type skippedBatch struct{ detail string }

func (e *skippedBatch) Error() string {
	if e.detail == "" {
		return ErrBatchSkipped.Error()
	}
	return ErrBatchSkipped.Error() + ": " + e.detail
}

func (e *skippedBatch) Unwrap() error { return ErrBatchSkipped }

// BatchSkipDetail 返回禅道说明的批量操作里没处理的部分；不是跳过了一部分的
// 结果、或禅道没说明时返回空串。
func BatchSkipDetail(err error) string {
	var skipped *skippedBatch
	if errors.As(err, &skipped) {
		return skipped.detail
	}
	return ""
}

// batchValuePattern 是批量接口地址参数允许的写法：账号、解决方案、版本、
// 评审结果这些禅道自己的取值都是字母数字加连字符、下划线、点。
var batchValuePattern = regexp.MustCompile(`^[A-Za-z0-9_.@-]{1,64}$`)

// batchListField 是批量接口读编号清单的 POST 字段名，与禅道列表页脚本提交
// 的一致（大小写照禅道的写法：taskIdList、bugIdList、storyIdList）。
func batchListField(itemType domain.ItemType) string {
	switch itemType {
	case domain.ItemTask:
		return "taskIdList[]"
	case domain.ItemBug:
		return "bugIdList[]"
	case domain.ItemStory:
		return "storyIdList[]"
	}
	return ""
}

// batchMethod 返回批量操作在禅道里的方法名与地址参数。参数按方法的形参顺序
// 给（禅道 22.7 各模块 control.php 的 batch* 方法，普通版按位置绑定参数），
// 名字照禅道列表页批量栏自己拼的写法：
//
//   - 任务指派 task::batchAssignTo(executionID, assignedTo)：executionID 只用来
//     拼回跳地址，列表来自多个执行时给 0。
//   - 任务关闭 task::batchClose(confirm)：列表页先以 confirm=no 提交，禅道对
//     未完成的任务回一段确认脚本，再以 confirm=yes 提交。应用里在对话框里
//     确认过，直接给 yes。
//   - Bug 指派 bug::batchAssignTo(assignedTo, objectID, type)：assignedTo 是
//     base64；列表页给的是 productID 与 type=product。
//   - Bug 解决 bug::batchResolve(resolution, resolvedBuild)：已解决（fixed）
//     才带解决版本。
//   - 需求评审 story::batchReview(result, reason, storyType)：拒绝才带原因。
func batchMethod(itemType domain.ItemType, action string, params map[string]string) (string, []createParam, error) {
	value := func(name string) (string, error) {
		value := strings.TrimSpace(params[name])
		if value == "" || !batchValuePattern.MatchString(value) {
			return "", fmt.Errorf("%w: %s %s needs a usable %s, got %q", ErrBatchInvalid, itemType, action, name, value)
		}
		return value, nil
	}
	switch {
	case itemType == domain.ItemTask && action == domain.BatchAssignTo:
		assignedTo, err := value("assignedTo")
		if err != nil {
			return "", nil, err
		}
		return "batchAssignTo", []createParam{{"executionID", "0"}, {"assignedTo", assignedTo}}, nil
	case itemType == domain.ItemTask && action == domain.BatchClose:
		return "batchClose", []createParam{{"confirm", "yes"}}, nil
	case itemType == domain.ItemTask && action == domain.BatchCancel:
		return "batchCancel", nil, nil
	case itemType == domain.ItemBug && action == domain.BatchAssignTo:
		assignedTo, err := value("assignedTo")
		if err != nil {
			return "", nil, err
		}
		return "batchAssignTo", []createParam{
			{"assignedTo", base64.StdEncoding.EncodeToString([]byte(assignedTo))}, {"productID", "0"}, {"type", "product"},
		}, nil
	case itemType == domain.ItemBug && action == domain.BatchConfirm:
		return "batchConfirm", nil, nil
	case itemType == domain.ItemBug && action == domain.BatchResolve:
		resolution, err := value("resolution")
		if err != nil {
			return "", nil, err
		}
		list := []createParam{{"resolution", resolution}}
		if resolution == "fixed" {
			build, err := value("resolvedBuild")
			if err != nil {
				return "", nil, err
			}
			list = append(list, createParam{"resolvedBuild", build})
		}
		return "batchResolve", list, nil
	case itemType == domain.ItemBug && action == domain.BatchClose:
		return "batchClose", nil, nil
	case itemType == domain.ItemStory && action == domain.BatchAssignTo:
		assignedTo, err := value("assignedTo")
		if err != nil {
			return "", nil, err
		}
		return "batchAssignTo", []createParam{{"storyType", "story"}, {"assignedTo", assignedTo}}, nil
	case itemType == domain.ItemStory && action == domain.BatchReview:
		result, err := value("result")
		if err != nil {
			return "", nil, err
		}
		switch result {
		case "pass", "clarify", "reject":
		default:
			return "", nil, fmt.Errorf("%w: unknown review result %q", ErrBatchInvalid, result)
		}
		list := []createParam{{"result", result}}
		if result == "reject" {
			reason, err := value("reason")
			if err != nil {
				return "", nil, err
			}
			list = append(list, createParam{"reason", reason})
		}
		return "batchReview", append(list, createParam{"storyType", "story"}), nil
	}
	return "", nil, fmt.Errorf("%w: %s %s", ErrBatchUnsupported, itemType, action)
}

// batchRequest 返回批量操作的 POST 字段名与地址。企业版的伪静态路由按
// 「对象-方法-参数…」拼（照禅道 createLink 的规则，未在企业版实例上实测）。
func batchRequest(edition string, itemType domain.ItemType, action string, ids []string, params map[string]string) (string, string, error) {
	field := batchListField(itemType)
	if field == "" || !domain.CanBatch(itemType, action) {
		return "", "", fmt.Errorf("%w: %s %s", ErrBatchUnsupported, itemType, action)
	}
	if len(ids) == 0 {
		return "", "", fmt.Errorf("%w: no items selected", ErrBatchInvalid)
	}
	for _, id := range ids {
		if !validActionID(id) {
			return "", "", fmt.Errorf("%w: item id %q", ErrBatchInvalid, id)
		}
	}
	method, methodParams, err := batchMethod(itemType, action, params)
	if err != nil {
		return "", "", err
	}
	pairs := make([]string, 0, len(methodParams)+2)
	parts := make([]string, 0, len(methodParams)+2)
	pairs = append(pairs, "m="+string(itemType), "f="+method)
	parts = append(parts, string(itemType), method)
	for _, param := range methodParams {
		pairs = append(pairs, param.name+"="+url.QueryEscape(param.value))
		parts = append(parts, param.value)
	}
	if edition == EditionEnterprise {
		return field, strings.Join(parts, "-") + ".html", nil
	}
	return field, "index.php?" + strings.Join(pairs, "&"), nil
}

// RunBatchAction 对编号在 ids 里的事项一次提交批量操作（指派、关闭、取消、
// 确认、解决、评审），等价于在禅道列表里勾选它们、点批量栏里的那个按钮。
// params 是操作的参数：指派是 assignedTo；解决是 resolution，已解决（fixed）
// 还要 resolvedBuild；评审是 result（pass / clarify / reject），拒绝还要 reason。
//
// 禅道的批量接口能做的先做，其余的跳过。跳过了任何一条时返回
// ErrBatchSkipped（原话用 BatchSkipDetail 取）：能处理的已经处理了，不是
// 整批没接受——调用方照常刷新列表。
func (s *Service) RunBatchAction(ctx context.Context, itemType domain.ItemType, action string, ids []string, params map[string]string) error {
	// 只读模式在发任何请求之前拒绝。
	if s.client.ReadOnly() {
		return ErrReadOnly
	}
	field, path, err := batchRequest(s.client.Edition, itemType, action, ids, params)
	if err != nil {
		return serviceError(err)
	}
	form := url.Values{}
	for _, id := range ids {
		form.Add(field, id)
	}
	body, err := s.client.request(ctx, http.MethodPost, path, form, "application/x-www-form-urlencoded")
	if err != nil {
		return serviceError(err)
	}
	if _, err := classifyActionReply(body); err != nil {
		// 禅道以 result=fail 带着原因回来（dao 出错、批量解决时跳过了非激活的
		// Bug）：前面的已经处理了，按「跳过了一部分」回去。
		if errors.Is(err, ErrActionRejected) {
			if detail := ActionRejectDetail(err); detail != "" {
				return serviceError(&skippedBatch{detail: detail})
			}
		}
		return serviceError(err)
	}
	if detail := batchSkipDetail(body); detail != "" {
		return &skippedBatch{detail: detail}
	}
	return nil
}

// batchReply 是批量接口的答复里与「没处理完」有关的几个字段。禅道 22.7 各批量
// 方法在跳过了一部分时的写法并不统一（见 batchSkipDetail）。
type batchReply struct {
	Result   string          `json:"result"`
	Load     json.RawMessage `json:"load"`
	Ignore   string          `json:"ignoreMessage"`
	Callback string          `json:"callback"`
}

// batchSkipDetail 返回禅道在成功的答复里说明的「没有处理的」事项；没说返回
// 空串。22.7 实测源码：
//   - 批量关闭 Bug：result=success，load 是 {confirm: "…", confirmed: true}；
//   - 批量指派需求：result=success，带 ignoreMessage（已关闭的被忽略）；
//   - 批量评审需求：result=success，load=false，callback 是一段
//     zui.Modal.alert({…, message: '…'})（不能评审 / 不能拒绝的）。
//
// 以 result=fail 回来的（dao 出错、批量解决跳过了非激活的 Bug）走
// classifyActionReply 的拒绝分支，由 skippedBatch 带着原话回去。
func batchSkipDetail(body []byte) string {
	trimmed := strings.TrimSpace(string(body))
	if !strings.HasPrefix(trimmed, "{") {
		return ""
	}
	var reply batchReply
	if json.Unmarshal([]byte(trimmed), &reply) != nil || !strings.EqualFold(strings.TrimSpace(reply.Result), "success") {
		return ""
	}
	lines := make([]string, 0, 3)
	if reply.Ignore != "" {
		lines = append(lines, reply.Ignore)
	}
	var load struct {
		Confirm string `json:"confirm"`
	}
	if len(reply.Load) > 0 && json.Unmarshal(reply.Load, &load) == nil && load.Confirm != "" {
		lines = append(lines, load.Confirm)
	}
	if match := batchCallbackMessage.FindStringSubmatch(reply.Callback); match != nil {
		lines = append(lines, strings.ReplaceAll(match[1], `\'`, "'"))
	}
	unique := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(stripMarkup(line))
		if line == "" || slices.Contains(unique, line) {
			continue
		}
		unique = append(unique, line)
	}
	return strings.Join(unique, "、")
}

// batchCallbackMessage 从禅道拼的弹窗脚本里取出提示文字：
// zui.Modal.alert({…, message: '…'}).then(…)。
var batchCallbackMessage = regexp.MustCompile(`message:\s*'((?:\\.|[^'\\])*)'`)

var _ application.BatchGateway = (*Service)(nil)
