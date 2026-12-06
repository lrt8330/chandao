package main

import (
	"context"
	"errors"
	"strings"
	"time"

	"chandao/zentaotray/internal/application"
	"chandao/zentaotray/internal/domain"
	"chandao/zentaotray/internal/infrastructure/zentao"
	"chandao/zentaotray/internal/ui"
)

const (
	batchUnsupportedMessage = "当前禅道通道不支持这种批量操作。"
	batchEmptyMessage       = "请先勾选要处理的事项。"
	batchInvalidMessage     = "批量操作的参数不完整，请检查后重试。"
	batchSkippedMessage     = "禅道没有处理全部事项："
	batchStaleMessage       = "的状态已变化，这次没有提交；列表已刷新，请核对后重试。"
)

// loadBatchForm 读勾选的第一条事项上这个批量操作对应的「单条」表单。禅道的
// 批量接口没有自己的表单页，指派给谁、解决方案、解决版本、评审结果这些选项
// 照单条操作表单里给出的来。任务的指派地址带着只有详情页才知道的执行编号，
// 拿不到链接时读一次详情再读表单。只读。
func (r *workbenchRuntime) loadBatchForm(item domain.Item, action string, done func(domain.ActionForm, string)) {
	if done == nil {
		return
	}
	if r.data.Get().NeedsLogin {
		done(domain.ActionForm{}, "请先登录禅道账号。")
		return
	}
	controller, generation, _, ok := r.currentController()
	if !ok {
		done(domain.ActionForm{}, "请先登录禅道账号。")
		return
	}
	go func() {
		defer r.guardPanic("读取批量表单")
		r.opMu.Lock()
		if !r.isCurrent(generation) {
			r.opMu.Unlock()
			return
		}
		var form domain.ActionForm
		var err error
		ctx, cancel := context.WithTimeout(r.ctx, 30*time.Second)
		form, err = controller.FetchItemActionForm(ctx, item, action, "")
		if errors.Is(err, zentao.ErrActionLinkRequired) {
			var detail domain.ItemDetail
			if detail, err = controller.FetchItemDetailByID(ctx, item.Type, item.ID); err == nil {
				form, err = controller.FetchItemActionForm(ctx, item, action, detail.ActionLinks[action])
			}
		}
		cancel()
		r.opMu.Unlock()
		r.cx.Post(func() {
			if !r.isCurrent(generation) {
				return
			}
			if err != nil {
				done(domain.ActionForm{}, batchMessage(err))
				return
			}
			done(form, "")
		})
	}()
}

// runBatchAction 对勾选的同类事项一次提交批量操作，done 在 UI 线程带回结果
// （全部处理了时 Message 为空；禅道跳过了一部分时 Skipped 为真，Message 里是
// 跳过了哪些）。禅道的批量接口能做的先做、其余的跳过：跳过了几条也是
// 「处理了一部分」，所以不论成败都刷新列表。
func (r *workbenchRuntime) runBatchAction(items []domain.Item, action string, params map[string]string, done func(ui.BatchOutcome)) {
	if done == nil {
		return
	}
	if len(items) == 0 {
		done(ui.BatchOutcome{Message: batchEmptyMessage})
		return
	}
	if r.data.Get().NeedsLogin {
		done(ui.BatchOutcome{Message: "请先登录禅道账号。"})
		return
	}
	controller, generation, _, ok := r.currentController()
	if !ok {
		done(ui.BatchOutcome{Message: "请先登录禅道账号。"})
		return
	}
	go func() {
		defer r.guardPanic("批量操作")
		r.opMu.Lock()
		if !r.isCurrent(generation) {
			r.opMu.Unlock()
			return
		}
		ctx, cancel := context.WithTimeout(r.ctx, 60*time.Second)
		err := controller.RunBatchAction(ctx, items, action, params)
		cancel()
		r.opMu.Unlock()
		r.cx.Post(func() {
			if !r.isCurrent(generation) {
				return
			}
			r.refresh()
			done(ui.BatchOutcome{Message: batchMessage(err), Skipped: errors.Is(err, zentao.ErrBatchSkipped)})
		})
	}()
}

// batchMessage 把批量操作的错误说成人话；其余错误照 userMessage（禅道跳过了
// 一部分的按 batchSkippedMessage 转述，不按「禅道未接受此操作」说，免得
// 用户整批重做）。提交前复核出对不上基线的事项时一条都没提交，把这几条
// 都报出来。
func batchMessage(err error) string {
	if err == nil {
		return ""
	}
	var stale *application.BatchStaleError
	if errors.As(err, &stale) {
		names := make([]string, 0, len(stale.Keys))
		for _, key := range stale.Keys {
			names = append(names, batchItemName(key))
		}
		return strings.Join(names, "、") + batchStaleMessage
	}
	return userMessage(err)
}

// batchItemName 把事项的键（task:28）说成界面上的名字（任务 28）。
func batchItemName(key string) string {
	kind, id, ok := strings.Cut(key, ":")
	if !ok {
		return key
	}
	return ui.ItemTypeLabel(domain.ItemType(kind)) + " " + id
}
