package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"chandao/zentaotray/internal/application"
	"chandao/zentaotray/internal/domain"
	"chandao/zentaotray/internal/infrastructure/agentcli"
	"chandao/zentaotray/internal/infrastructure/agentdispatch"
	"chandao/zentaotray/internal/infrastructure/agentflow"
	"chandao/zentaotray/internal/infrastructure/applock"
	"chandao/zentaotray/internal/infrastructure/applog"
	"chandao/zentaotray/internal/infrastructure/desktopshortcut"
	"chandao/zentaotray/internal/infrastructure/localapi"
	"chandao/zentaotray/internal/infrastructure/security"
	"chandao/zentaotray/internal/infrastructure/zentao"
	"chandao/zentaotray/internal/ui"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
)

// workbenchRuntime coordinates blocking session work with the UI goroutine.
// Controller callbacks and all signal writes are marshaled through cx.Post.
type workbenchRuntime struct {
	cx          *core.Scope
	data        *core.Signal[ui.WorkbenchData]
	selectedKey *core.Signal[string]
	// focusedItem 是消息弹窗点击、按编号打开时带过来的事项，供详情在列表里
	// 找不到时兜底。
	focusedItem *core.Signal[domain.Item]
	// openedItems 是本次会话里按编号打开的事项，详情页每读一次就更新其中的
	// 标题与状态：界面据此给出操作按钮，控制器据此复核提交。
	openedItems *core.Signal[*[]domain.Item]
	// flows 保存处理流程的记录与单并发状态。
	flows *flowState
	// flowReminded 记已经提醒过的待办（见 remindFlowCandidates），只在 flowLoop
	// 的协程里读写。
	flowReminded map[string]bool
	// 下面三项是处理流程的依赖，测试里替换；留空用真实的。
	flowCli           agentflow.Runner
	flowVerifyCommand agentflow.CommandRunner
	flowFetchDetail   func(item domain.Item) (domain.ItemDetail, error)
	showWindow        func()
	// viewSession selects which account's history the workbench mounts. It is
	// written only from the UI goroutine.
	viewSession *core.Signal[*accountSession]
	popups      *ui.MessagePopupManager
	credentials application.CredentialStore
	dataDir     string
	baseURL     string
	edition     string

	agent       *agentdispatch.Service
	latestRun   *agentdispatch.Run
	runsMu      sync.Mutex
	log         *applog.Logger
	lockRelease func()

	localAPI *localapi.Server

	ctx    context.Context
	cancel context.CancelFunc

	// opMu 串行化会改变会话状态的路径：登录、刷新、事项操作、设置与地址
	// 切换。纯读取（图片下载、/my 概览、/my-work 列表）不参与该锁——它们
	// 直接走网关、只按会话身份判定结果归属，否则一个 30 秒超时的写请求会把
	// 图片和看板全部排住。controllerMu 单独保护 quit 与回调代际用的指针。
	opMu         sync.Mutex
	controllerMu sync.Mutex
	session      *accountSession
	generation   uint64
	pageRequest  atomic.Uint64
	myWorkCancel context.CancelFunc

	// lastLogged 让周期性的失败只在内容变化时记一条，否则每轮轮询都会把
	// 同一条错误写进日志。
	logOnceMu  sync.Mutex
	lastLogged map[string]string
}

func newWorkbenchRuntime(cx *core.Scope, data *core.Signal[ui.WorkbenchData], selectedKey *core.Signal[string], showWindow func()) *workbenchRuntime {
	ctx, cancel := context.WithCancel(cx.Context())
	dataDir := appDataDir(cx)
	baseURL := resolveZentaoBaseURL(dataDir)
	edition := resolveZentaoEdition(dataDir)
	initial := data.Get()
	initial.BaseURL = baseURL
	initial.Edition = edition
	data.Set(initial)
	r := &workbenchRuntime{
		cx:          cx,
		data:        data,
		selectedKey: selectedKey,
		focusedItem: core.NewSignal[domain.Item](cx, domain.Item{}),
		openedItems: core.NewSignal(cx, &[]domain.Item{}),
		flows:       &flowState{},
		showWindow:  showWindow,
		viewSession: core.NewSignal[*accountSession](cx, nil),
		credentials: security.SecretsCredentialStore{Secrets: cx.Secrets()},
		dataDir:     dataDir,
		baseURL:     baseURL,
		edition:     edition,
		log:         applog.Open(dataDir, 0),
		lockRelease: func() {},
		ctx:         ctx,
		cancel:      cancel,
		agent:       agentdispatch.NewService(),
	}
	// Use the runtime's centralized path helper so environments without
	// LOCALAPPDATA still fall back to the configured application data directory.
	if seeded, err := r.knowledgeStore().SeedCuratedKnowledge(); err != nil {
		r.log.Errorf("初始化审核业务知识卡失败: %v", err)
	} else if seeded > 0 {
		r.log.Infof("初始化审核业务知识卡: %d 条", seeded)
	}
	r.loadFlows()
	go r.flowLoop(ctx)
	// Windows 11 的窗口边框由 DWM 画，应用主题改不到；这里直接改成流动的香槟金。
	// 减弱动效的设置在界面线程里读：Untracked 会动当前运行时的依赖记录，
	// 放到别的协程上就和界面线程抢了。
	reduceMotion := core.Untracked(cx, cx.Env().ReduceMotion)
	go func() {
		if hr := animateWindowBorder(ctx, reduceMotion); hr == 0 {
			r.log.Infof("窗口边框已改为流动的香槟金")
			return
		} else {
			// Windows 10 没有 DWMWA_BORDER_COLOR，系统边框只能跟着强调色走。
			r.log.Infof("窗口边框保持系统默认：当前系统不支持自定义边框色（HRESULT=0x%X，需 Windows 11）", hr)
		}
	}()
	return r
}

func (r *workbenchRuntime) guardPanic(scope string) {
	value := recover()
	if value == nil {
		return
	}
	r.log.Errorf("%s 未捕获异常: %v\n%s", scope, value, debug.Stack())
	r.cx.Post(func() {
		r.postError("后台任务异常，已记录日志。", false)
	})
}

// loadReviewItems 读取「待我评审」的需求（my::story 的 reviewBy 浏览方式），
// 并把结果记为控制器的评审基线：这些需求不在指派列表里，读详情和做操作前
// 都按这份基线复核状态。
func (r *workbenchRuntime) loadReviewItems(done func([]domain.Item, string)) {
	if done == nil {
		return
	}
	if r.data.Get().NeedsLogin {
		done(nil, "请先登录禅道账号。")
		return
	}
	session := r.viewSession.Get()
	if session == nil {
		done(nil, "请先登录禅道账号。")
		return
	}
	gateway, ok := session.gateway.(application.ReviewGateway)
	if !ok {
		done(nil, "当前禅道版本暂不支持待我评审列表。")
		return
	}
	go func() {
		if r.viewSession.Get() != session {
			return
		}
		ctx, cancel := context.WithTimeout(r.ctx, 30*time.Second)
		items, err := gateway.FetchReviewItems(ctx)
		cancel()
		if err != nil {
			// 界面只显示归类后的文案，具体是哪一步解析失败记在这里。
			r.log.Errorf("待我评审列表读取失败: %v", err)
		} else {
			session.controller.SetReviewBaseline(items)
		}
		r.cx.Post(func() {
			if r.viewSession.Get() != session {
				return
			}
			if err != nil {
				done(nil, userMessage(err))
				return
			}
			done(items, "")
		})
	}()
}

// loadMyListView 读取「我的」页的一张地盘列表（我的任务、我创建的任务、我指派
// 的 Bug、需要我确认的 Bug……），并把结果记为控制器的又一份基线：这些事项多数
// 不在指派列表里，读详情、做操作前按这份基线复核状态。
func (r *workbenchRuntime) loadMyListView(view domain.MyListView, done func([]domain.Item, string)) {
	if done == nil {
		return
	}
	if r.data.Get().NeedsLogin {
		done(nil, "请先登录禅道账号。")
		return
	}
	session := r.viewSession.Get()
	if session == nil {
		done(nil, "请先登录禅道账号。")
		return
	}
	gateway, ok := session.gateway.(application.MyListViewGateway)
	if !ok {
		done(nil, "当前禅道版本暂不支持我的列表。")
		return
	}
	go func() {
		if r.viewSession.Get() != session {
			return
		}
		ctx, cancel := context.WithTimeout(r.ctx, 30*time.Second)
		items, err := gateway.FetchMyListView(ctx, view)
		cancel()
		if err != nil {
			// 界面只显示归类后的文案，具体是哪一步解析失败记在这里。
			r.log.Errorf("我的列表读取失败 列表=%s: %v", view.Key(), err)
		} else {
			session.controller.SetListBaseline(myListBaseline(view), items)
		}
		r.cx.Post(func() {
			if r.viewSession.Get() != session {
				return
			}
			if err != nil {
				done(nil, userMessage(err))
				return
			}
			done(items, "")
		})
	}()
}

// myListBaseline 是「我的」页某张列表在控制器里的基线名。
func myListBaseline(view domain.MyListView) string {
	return "my:" + view.Key()
}

// loadDashboard 按需读取 /my 概览，每次进入「我的」页时调用。
func (r *workbenchRuntime) loadDashboard(done func(domain.MyDashboard, string)) {
	if done == nil {
		return
	}
	if r.data.Get().NeedsLogin {
		done(domain.MyDashboard{}, "请先登录禅道账号。")
		return
	}
	session := r.viewSession.Get()
	if session == nil {
		done(domain.MyDashboard{}, "请先登录禅道账号。")
		return
	}
	gateway, ok := session.gateway.(application.DashboardGateway)
	if !ok {
		done(domain.MyDashboard{}, "当前禅道版本暂不支持我的概览。")
		return
	}
	go func() {
		if r.viewSession.Get() != session {
			return
		}
		ctx, cancel := context.WithTimeout(r.ctx, 30*time.Second)
		dashboard, err := gateway.FetchMyDashboard(ctx)
		cancel()
		if err != nil {
			// 界面只显示归类后的文案，具体是哪一步解析失败记在这里。
			r.log.Errorf("我的概览读取失败: %v", err)
		}
		r.cx.Post(func() {
			if r.viewSession.Get() != session {
				return
			}
			if err != nil {
				done(domain.MyDashboard{}, userMessage(err))
				return
			}
			done(dashboard, "")
		})
	}()
}

// runItemAction 在后台对一条事项执行生命周期操作（开始/完成/解决/关闭
// 等），成功后立即刷新；done 在 UI 线程收到人类可读的错误（成功为空串）。
// fields 是用户在操作表单里改过的字段，空表示按禅道页面默认值执行；
// pagePath 是详情页操作栏里该操作的链接；submit 是点中的提交按钮（操作
// 表单 Submits 项的 Status），空表示主按钮。
func (r *workbenchRuntime) runItemAction(item domain.Item, action string, fields map[string][]string, pagePath, submit string, done func(errorMessage string)) {
	r.submitItemAction(item, action, fields, nil, pagePath, submit, done)
}

// runItemActionWithFiles 与 runItemAction 相同，另外带操作表单附件栏里选的
// 附件。files 是用户在系统文件框里选的或粘贴进来的文件（尚未读取）。
func (r *workbenchRuntime) runItemActionWithFiles(item domain.Item, action string, fields map[string][]string, files []core.File, pagePath, submit string, done func(errorMessage string)) {
	r.submitItemAction(item, action, fields, files, pagePath, submit, done)
}

func (r *workbenchRuntime) submitItemAction(item domain.Item, action string, fields map[string][]string, files []core.File, pagePath, submit string, done func(errorMessage string)) {
	if r.data.Get().NeedsLogin {
		done("请先登录禅道账号。")
		return
	}
	controller, generation, _, ok := r.currentController()
	if !ok {
		done("请先登录禅道账号。")
		return
	}
	writebackKey := r.flows.writingBack(item.Key())
	var releaseWriteback func()
	if writebackKey != "" {
		reservedKey, _, ok := r.flows.reserveWriteback(item.Key(), nil)
		if !ok {
			done(flowBusyMessage)
			return
		}
		writebackKey = reservedKey
		releaseWriteback = r.flows.release
	}
	go func() {
		if releaseWriteback != nil {
			defer releaseWriteback()
		}
		r.opMu.Lock()
		if !r.isCurrent(generation) {
			r.opMu.Unlock()
			return
		}
		ctx, cancel := context.WithTimeout(r.ctx, 30*time.Second)
		var err error
		switch {
		case len(files) > 0:
			var uploads []domain.UploadFile
			if uploads, err = readUploadFiles(files); err == nil {
				err = controller.RunItemActionWithFiles(ctx, item, action, fields, uploads, pagePath, submit)
			}
		case len(fields) > 0 || pagePath != "" || submit != "":
			err = controller.RunItemActionWithFields(ctx, item, action, fields, pagePath, submit)
		default:
			err = controller.RunItemAction(ctx, item, action)
		}
		cancel()
		r.opMu.Unlock()
		recordMessage := ""
		if err == nil && writebackKey != "" {
			entry := agentflow.Writeback{Kind: agentflow.WritebackStatus, Summary: "已执行：" + writebackActionLabel(action)}
			if recordErr := r.recordWriteback(writebackKey, entry); recordErr != nil {
				recordMessage = "禅道操作已成功，但本地流程记录失败：" + recordErr.Error()
			}
		}
		r.cx.Post(func() {
			if !r.isCurrent(generation) {
				return
			}
			if err != nil {
				done(userMessage(err))
				return
			}
			if recordMessage != "" {
				done(recordMessage)
				return
			}
			r.refresh()
			done("")
		})
	}()
}

// loadItemActionForm 读取禅道操作页字段，供界面渲染原生表单。pagePath 是
// 详情页操作栏里该操作的链接，为空时由网关按版本规则拼。
func (r *workbenchRuntime) loadItemActionForm(item domain.Item, action, pagePath string, done func(domain.ActionForm, string)) {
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
		defer r.guardPanic("读取操作表单")
		r.opMu.Lock()
		if !r.isCurrent(generation) {
			r.opMu.Unlock()
			return
		}
		ctx, cancel := context.WithTimeout(r.ctx, 20*time.Second)
		form, err := controller.FetchItemActionForm(ctx, item, action, pagePath)
		cancel()
		r.opMu.Unlock()
		r.cx.Post(func() {
			if !r.isCurrent(generation) {
				return
			}
			if err != nil {
				done(domain.ActionForm{}, userMessage(err))
				return
			}
			done(form, "")
		})
	}()
}

// loadCreateScopes 读取某种对象新建时能建在哪些范围里（任务的执行、需求与
// Bug 的产品），供「新建」的第一步选。
func (r *workbenchRuntime) loadCreateScopes(itemType domain.ItemType, done func(scopes []domain.CreateScope, errorMessage string)) {
	if done == nil {
		return
	}
	if r.data.Get().NeedsLogin {
		done(nil, "请先登录禅道账号。")
		return
	}
	controller, generation, _, ok := r.currentController()
	if !ok {
		done(nil, "请先登录禅道账号。")
		return
	}
	go func() {
		defer r.guardPanic("读取新建范围")
		r.opMu.Lock()
		if !r.isCurrent(generation) {
			r.opMu.Unlock()
			return
		}
		ctx, cancel := context.WithTimeout(r.ctx, 20*time.Second)
		scopes, err := controller.FetchCreateScopes(ctx, itemType)
		cancel()
		r.opMu.Unlock()
		r.cx.Post(func() {
			if !r.isCurrent(generation) {
				return
			}
			if err != nil {
				done(nil, userMessage(err))
				return
			}
			done(scopes, "")
		})
	}()
}

// loadCreateForm 读取 scopeID（任务的执行、需求与 Bug 的产品）下禅道新建页的
// 字段，供界面渲染原生表单。createCtx 是新建的来路（从 Bug、需求来，或
// 复制），禅道按它预填。
func (r *workbenchRuntime) loadCreateForm(itemType domain.ItemType, scopeID string, createCtx domain.CreateContext, done func(form domain.ActionForm, errorMessage string)) {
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
		defer r.guardPanic("读取新建表单")
		r.opMu.Lock()
		if !r.isCurrent(generation) {
			r.opMu.Unlock()
			return
		}
		ctx, cancel := context.WithTimeout(r.ctx, 20*time.Second)
		form, err := controller.FetchCreateForm(ctx, itemType, scopeID, createCtx)
		cancel()
		r.opMu.Unlock()
		r.cx.Post(func() {
			if !r.isCurrent(generation) {
				return
			}
			if err != nil {
				done(domain.ActionForm{}, userMessage(err))
				return
			}
			done(form, "")
		})
	}()
}

// createItem 新建一条事项：读出表单附件栏里的文件、提交禅道的新建页，再读
// 新事项的详情（标题、状态）交给界面。建成功但详情读不到时也按成功报告：
// 事项已经建了，再提交一次会建出两条，这时只带回编号。createCtx 是新建的
// 来路（从 Bug、需求来，或复制）。
func (r *workbenchRuntime) createItem(itemType domain.ItemType, scopeID string, createCtx domain.CreateContext, fields map[string][]string, files []core.File, button string, done func(item domain.Item, errorMessage string)) {
	if done == nil {
		return
	}
	if r.data.Get().NeedsLogin {
		done(domain.Item{}, "请先登录禅道账号。")
		return
	}
	controller, generation, _, ok := r.currentController()
	if !ok {
		done(domain.Item{}, "请先登录禅道账号。")
		return
	}
	go func() {
		defer r.guardPanic("新建事项")
		r.opMu.Lock()
		if !r.isCurrent(generation) {
			r.opMu.Unlock()
			return
		}
		uploads, err := readUploadFiles(files)
		var id string
		if err == nil {
			ctx, cancel := context.WithTimeout(r.ctx, 60*time.Second)
			id, err = controller.CreateItem(ctx, itemType, scopeID, createCtx, fields, uploads, button)
			cancel()
		}
		var item domain.Item
		if err == nil {
			// 与按编号打开同一条路：详情页的标题、状态是这条事项在界面上的样子。
			ctx, cancel := context.WithTimeout(r.ctx, 30*time.Second)
			detail, detailErr := controller.FetchItemDetailByID(ctx, itemType, id)
			cancel()
			if detailErr == nil {
				item = itemFromDetail(itemType, id, detail)
				controller.PinItem(item)
			}
		}
		r.opMu.Unlock()
		r.cx.Post(func() {
			if !r.isCurrent(generation) {
				return
			}
			if err != nil {
				done(domain.Item{}, userMessage(err))
				return
			}
			if item.ID == "" {
				item = domain.Item{ID: id, Type: itemType}
			} else {
				// 登记为打开的事项并选中它，详情随即打开；指派给我的那条等刷新进列表。
				r.setOpenedItem(item)
				r.focusedItem.Set(item)
				r.selectedKey.Set(item.Key())
			}
			r.refresh()
			done(item, "")
		})
	}()
}

// addItemComment 在事项详情页追加一条备注（可带附件），成功后刷新。files
// 是用户在系统文件框里选的文件，在后台读出内容后再提交。
func (r *workbenchRuntime) addItemComment(item domain.Item, comment string, files []core.File, done func(errorMessage string)) {
	if done == nil {
		return
	}
	if strings.TrimSpace(comment) == "" && len(files) == 0 {
		done("请先填写备注内容或选择附件。")
		return
	}
	if r.data.Get().NeedsLogin {
		done("请先登录禅道账号。")
		return
	}
	controller, generation, _, ok := r.currentController()
	if !ok {
		done("请先登录禅道账号。")
		return
	}
	go func() {
		defer r.guardPanic("添加备注")
		r.opMu.Lock()
		if !r.isCurrent(generation) {
			r.opMu.Unlock()
			return
		}
		uploads, err := readUploadFiles(files)
		if err == nil {
			ctx, cancel := context.WithTimeout(r.ctx, 30*time.Second)
			err = controller.AddCommentWithFiles(ctx, item, comment, uploads)
			cancel()
		}
		r.opMu.Unlock()
		r.cx.Post(func() {
			if !r.isCurrent(generation) {
				return
			}
			if err != nil {
				done(userMessage(err))
				return
			}
			r.noteItemWriteback(item, agentflow.Writeback{Kind: agentflow.WritebackComment, Summary: "已在详情页写备注"})
			r.refresh()
			done("")
		})
	}()
}

// editItemComment 修改一条自己写的备注（禅道的「修改备注」）。actionID 是详情
// 页指出的可修改备注；备注不改变事项状态，成功后由详情自己重读。
func (r *workbenchRuntime) editItemComment(item domain.Item, actionID, comment string, done func(errorMessage string)) {
	if done == nil {
		return
	}
	if strings.TrimSpace(comment) == "" {
		done("请先填写备注内容。")
		return
	}
	if r.data.Get().NeedsLogin {
		done("请先登录禅道账号。")
		return
	}
	controller, generation, _, ok := r.currentController()
	if !ok {
		done("请先登录禅道账号。")
		return
	}
	go func() {
		defer r.guardPanic("修改备注")
		r.opMu.Lock()
		if !r.isCurrent(generation) {
			r.opMu.Unlock()
			return
		}
		ctx, cancel := context.WithTimeout(r.ctx, 30*time.Second)
		err := controller.EditComment(ctx, item, actionID, comment)
		cancel()
		r.opMu.Unlock()
		r.cx.Post(func() {
			if !r.isCurrent(generation) {
				return
			}
			if err != nil {
				done(userMessage(err))
				return
			}
			done("")
		})
	}()
}

// errCommentAttachment 附件读不出来或超过上限。界面在选文件时已经按同样的
// 上限拦过一次，这里是提交前的兜底。
var errCommentAttachment = errors.New("comment attachment unreadable or over the limit")

// readUploadFiles 读出用户选的附件，并按 domain 里的上限逐个、合计检查。
func readUploadFiles(files []core.File) ([]domain.UploadFile, error) {
	if len(files) > domain.MaxCommentAttachments {
		return nil, errCommentAttachment
	}
	uploads := make([]domain.UploadFile, 0, len(files))
	var total int
	for _, file := range files {
		if file.Size > domain.MaxCommentAttachmentBytes {
			return nil, errCommentAttachment
		}
		opened, err := file.Open()
		if err != nil {
			return nil, errCommentAttachment
		}
		content, err := io.ReadAll(io.LimitReader(opened, domain.MaxCommentAttachmentBytes+1))
		opened.Close()
		if err != nil || len(content) > domain.MaxCommentAttachmentBytes {
			return nil, errCommentAttachment
		}
		if total += len(content); total > domain.MaxCommentUploadBytes {
			return nil, errCommentAttachment
		}
		uploads = append(uploads, domain.UploadFile{Name: file.Name, Content: content})
	}
	return uploads, nil
}

func (r *workbenchRuntime) loadItemDetail(item domain.Item, done func(domain.ItemDetail, string)) {
	if done == nil {
		return
	}
	if r.data.Get().NeedsLogin {
		done(domain.ItemDetail{}, "请先登录禅道账号。")
		return
	}
	controller, generation, _, ok := r.currentController()
	if !ok {
		done(domain.ItemDetail{}, "请先登录禅道账号。")
		return
	}
	// 按编号打开的事项每次重读详情都跟着页面更新状态；它是不是这类事项，
	// 要在界面线程里先问清楚。
	opened, openedByID := r.openedItem(item.Key())
	go func() {
		r.opMu.Lock()
		if !r.isCurrent(generation) {
			r.opMu.Unlock()
			return
		}
		ctx, cancel := context.WithTimeout(r.ctx, 30*time.Second)
		detail, err := controller.FetchItemDetailByID(ctx, item.Type, item.ID)
		updated := opened
		if err == nil && openedByID {
			// 操作之后重读详情：页面上的状态是最新的事实，控制器按它复核
			// 后面的提交。
			if updated = withDetailFacts(opened, detail); updated != opened {
				controller.PinItem(updated)
			}
		} else if err == nil {
			// 列表里的事项：详情页的状态比本地新时回写基线。事项关闭后不再
			// 指派给我，轮询的指派列表里看不到它，不回写列表会一直停在关闭前。
			_ = controller.ObserveItem(ctx, withDetailFacts(item, detail))
		}
		cancel()
		r.opMu.Unlock()
		r.cx.Post(func() {
			if !r.isCurrent(generation) {
				return
			}
			if err != nil {
				done(domain.ItemDetail{}, userMessage(err))
				return
			}
			if openedByID && updated != opened {
				r.setOpenedItem(updated)
				if r.focusedItem.Get().Key() == updated.Key() {
					r.focusedItem.Set(updated)
				}
			}
			r.log.Infof("详情加载 事项=%s 正文=%d 图片=%d", item.Key(), len(detail.Main), len(detail.Images))
			done(detail, "")
		})
	}()
}

// openItemByID 按类型和编号打开一条不在列表里的事项（在别的页、已完结、
// 不是指派给我的）：详情页读到标题和状态后交给工作台，与消息弹窗点开的事
// 项走同一条路；它的状态登记进控制器，操作与列表里的事项同样复核。
func (r *workbenchRuntime) openItemByID(itemType domain.ItemType, id string, done func(domain.Item, string)) {
	if done == nil {
		return
	}
	if r.data.Get().NeedsLogin {
		done(domain.Item{}, "请先登录禅道账号。")
		return
	}
	controller, generation, _, ok := r.currentController()
	if !ok {
		done(domain.Item{}, "请先登录禅道账号。")
		return
	}
	go func() {
		r.opMu.Lock()
		if !r.isCurrent(generation) {
			r.opMu.Unlock()
			return
		}
		ctx, cancel := context.WithTimeout(r.ctx, 30*time.Second)
		detail, err := controller.FetchItemDetailByID(ctx, itemType, id)
		cancel()
		var item domain.Item
		if err == nil {
			item = itemFromDetail(itemType, id, detail)
			controller.PinItem(item)
		}
		r.opMu.Unlock()
		r.cx.Post(func() {
			if !r.isCurrent(generation) {
				return
			}
			if err != nil {
				r.log.Errorf("按编号打开失败 事项=%s:%s: %v", itemType, id, err)
				done(domain.Item{}, userMessage(err))
				return
			}
			r.setOpenedItem(item)
			r.focusedItem.Set(item)
			r.selectedKey.Set(item.Key())
			r.showWindow()
			done(item, "")
		})
	}()
}

// openedItem 返回本次会话里按编号打开的那条事项；不是的话 ok 为 false。
// 只在界面线程调用。
func (r *workbenchRuntime) openedItem(key string) (domain.Item, bool) {
	for _, item := range *r.openedItems.Get() {
		if item.Key() == key {
			return item, true
		}
	}
	return domain.Item{}, false
}

// openedItemsView 返回本次会话里按编号打开的事项，供工作台把它们算进操作
// 复核的基线。
func (r *workbenchRuntime) openedItemsView() []domain.Item {
	return *r.openedItems.Get()
}

// setOpenedItem 登记按编号打开的事项，同一条的旧记录被覆盖。只在界面线程
// 调用；控制器的登记由调用方在读详情的协程里完成。
func (r *workbenchRuntime) setOpenedItem(item domain.Item) {
	items := append([]domain.Item(nil), *r.openedItems.Get()...)
	replaced := false
	for index, opened := range items {
		if opened.Key() == item.Key() {
			items[index] = item
			replaced = true
		}
	}
	if !replaced {
		items = append(items, item)
	}
	r.openedItems.Set(&items)
}

// itemFromDetail 把详情页读到的标题、状态码和地址拼成一条事项。页面上没有
// 标题时用「类型 #编号」顶着，详情头至少认得出是哪一条。
func itemFromDetail(itemType domain.ItemType, id string, detail domain.ItemDetail) domain.Item {
	item := domain.Item{ID: id, Type: itemType, Status: detail.Status, URL: detail.URL}
	if title := strings.TrimSpace(detail.Title); title != "" {
		item.Title = title
	} else {
		item.Title = ui.ItemTypeLabel(itemType) + " #" + id
	}
	return item
}

// withDetailFacts 用详情页上读到的标题、状态码和地址更新事项，页面上没有
// 的保留原值。
func withDetailFacts(item domain.Item, detail domain.ItemDetail) domain.Item {
	if title := strings.TrimSpace(detail.Title); title != "" {
		item.Title = title
	}
	if detail.Status != "" {
		item.Status = detail.Status
	}
	if detail.URL != "" {
		item.URL = detail.URL
	}
	return item
}

func (r *workbenchRuntime) loadImage(rawURL string, done func([]byte, string)) {
	if done == nil {
		return
	}
	session := r.viewSession.Get()
	if session == nil {
		done(nil, "请先登录禅道账号。")
		return
	}
	go func() {
		if r.viewSession.Get() != session {
			return
		}
		ctx, cancel := context.WithTimeout(r.ctx, 30*time.Second)
		data, err := session.gateway.DownloadAttachment(ctx, rawURL, 8<<20)
		cancel()
		r.cx.Post(func() {
			if r.viewSession.Get() != session {
				return
			}
			if err != nil {
				done(nil, userMessage(err))
				return
			}
			done(data, "")
		})
	}()
}

func (r *workbenchRuntime) exportItem(item domain.Item, done func(domain.ItemDetail, string)) {
	if r.data.Get().NeedsLogin {
		done(domain.ItemDetail{}, "请先登录禅道账号。")
		return
	}
	controller, generation, _, ok := r.currentController()
	if !ok {
		done(domain.ItemDetail{}, "请先登录禅道账号。")
		return
	}
	go func() {
		r.opMu.Lock()
		if !r.isCurrent(generation) {
			r.opMu.Unlock()
			return
		}
		ctx, cancel := context.WithTimeout(r.ctx, 30*time.Second)
		detail, err := controller.FetchItemDetail(ctx, item)
		cancel()
		r.opMu.Unlock()
		r.cx.Post(func() {
			if !r.isCurrent(generation) {
				return
			}
			if err != nil {
				done(domain.ItemDetail{}, userMessage(err))
				return
			}
			done(detail, "")
		})
	}()
}

func (r *workbenchRuntime) start() {
	release, acquired, err := applock.Acquire(r.dataDir)
	if err != nil {
		r.log.Errorf("单实例锁创建失败 %s", err)
	} else if !acquired {
		// 已有实例：留下聚焦信号并退出，不重复打开。
		_ = os.WriteFile(filepath.Join(r.dataDir, "show.signal"), []byte(time.Now().Format(time.RFC3339Nano)), 0o644)
		r.log.Infof("已有实例运行，本次启动退出并聚焦旧窗口")
		r.cx.RequestQuit()
		return
	} else {
		r.lockRelease = release
	}
	r.cx.OnQuit(func(context.Context) { r.stop() })
	r.log.Infof("应用启动 base=%s", r.baseURL)
	if strings.HasPrefix(strings.ToLower(r.baseURL), "http://") {
		r.log.Infof("警告：禅道地址是明文 HTTP，登录凭据与事项内容在局域网内可能被嗅探，建议改用 HTTPS")
	}
	if api, err := localapi.Start(r.dataDir, r); err != nil {
		r.log.Errorf("本机 API 启动失败 %s", err)
	} else {
		r.localAPI = api
		r.log.Infof("本机 API 就绪")
	}
	go r.watchShowSignal()
	go r.ensureAutoStart()
	go r.ensureDesktopShortcut()
	go r.loadSavedCredentials()
}

// ensureDesktopShortcut 落实「安装后桌面有图标」：安装版启动时发现桌面没有
// 「禅道助手」就补建一个（安装程序静默安装时一律不建）。用户手动删过的不再建。
func (r *workbenchRuntime) ensureDesktopShortcut() {
	defer r.guardPanic("桌面图标")
	exe, err := os.Executable()
	if err != nil {
		r.log.Errorf("桌面图标检查失败: %v", err)
		return
	}
	result, err := desktopshortcut.Ensure(desktopshortcut.Options{DataDir: r.dataDir, ExePath: exe, Name: trayTooltip})
	switch {
	case err != nil:
		r.log.Errorf("桌面图标检查失败: %v", err)
	case result == desktopshortcut.ResultCreated:
		r.log.Infof("桌面图标已创建")
	case result == desktopshortcut.ResultRepaired:
		r.log.Infof("桌面图标已改为指向当前程序")
	}
}

// watchShowSignal 监听二次启动留下的聚焦信号：把已有窗口带到前台。
func (r *workbenchRuntime) watchShowSignal() {
	signal := filepath.Join(r.dataDir, "show.signal")
	start := time.Now()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-ticker.C:
			info, err := os.Stat(signal)
			if err != nil || !info.ModTime().After(start) {
				continue
			}
			_ = os.Remove(signal)
			r.cx.Post(func() { r.showWindow() })
		}
	}
}

// ensureAutoStart 落实「默认勾选开机启动」：用户从未明确关闭（无 opt-out
// 标记）时自动注册登录自启动；随后把系统实际生效状态同步到界面。
func (r *workbenchRuntime) ensureAutoStart() {
	optout := filepath.Join(r.dataDir, "autostart.optout")
	defaultOn := false
	if _, err := os.Stat(optout); errors.Is(err, fs.ErrNotExist) {
		defaultOn = true
	}
	// 平台接口必须在引擎线程调用：经 cx.Post 进入，避免与启动竞态。
	r.cx.Post(func() {
		if defaultOn {
			desktop.SetLaunchAtLogin(r.cx, true)
		}
		desktop.LaunchAtLogin(r.cx, func(on bool) {
			r.cx.Post(func() { r.setAutoStart(on, "") })
		})
	})
}

func (r *workbenchRuntime) updateAutoStart(enabled bool) {
	desktop.SetLaunchAtLogin(r.cx, enabled)
	optout := filepath.Join(r.dataDir, "autostart.optout")
	if enabled {
		_ = os.Remove(optout)
	} else {
		_ = os.WriteFile(optout, []byte("0"), 0o644)
	}
	desktop.LaunchAtLogin(r.cx, func(on bool) {
		r.cx.Post(func() { r.setAutoStart(on, "") })
	})
}

func (r *workbenchRuntime) setAutoStart(on bool, message string) {
	r.data.Update(func(data ui.WorkbenchData) ui.WorkbenchData {
		data.StartupLaunch = on
		if message != "" {
			data.ErrorMessage = message
		}
		return data
	})
}

func (r *workbenchRuntime) stop() {
	r.log.Infof("应用退出")
	if r.localAPI != nil {
		r.localAPI.Close()
	}
	r.lockRelease()
	r.cancel()
	r.opMu.Lock()
	defer r.opMu.Unlock()
	r.stopController()
}

// clearSessionView drops windows, timers, and the selected row that belonged
// to the previous account. Call on the UI goroutine only.
func (r *workbenchRuntime) clearSessionView() {
	if r.popups != nil {
		r.popups.Dispose()
		r.popups = nil
	}
	r.selectedKey.Set("")
	r.focusedItem.Set(domain.Item{})
	r.openedItems.Set(&[]domain.Item{})
	r.viewSession.Set(nil)
}

func (r *workbenchRuntime) login(account, password string) {
	account = strings.TrimSpace(account)
	if account == "" || strings.TrimSpace(password) == "" {
		r.postError("请输入禅道账号和密码。", true)
		return
	}
	if r.data.Get().Loading {
		return
	}
	// 切换账号：旧账号的列表、历史视图和待确认操作立即失效，避免新账号
	// 在旧数据上继续操作。
	r.clearSessionView()
	r.data.Set(ui.WorkbenchData{BaseURL: r.baseURL, Edition: r.edition, NeedsLogin: true, Loading: true, PollSeconds: 60, PopupSeconds: 8, NotificationsEnabled: true})
	go func() {
		r.opMu.Lock()
		defer r.opMu.Unlock()

		r.stopController()
		session, err := r.newSession(account, password)
		if err != nil {
			r.postError(userMessage(err), true)
			return
		}
		// Verify both login and assigned-item access before keeping credentials.
		result, err := session.controller.Refresh(r.ctx)
		if err != nil {
			session.close()
			r.log.Errorf("登录验证失败 类别=%s", err)
			// Any failed verification leaves the user on the login panel.
			r.postError(userMessage(err), true)
			return
		}
		r.log.Infof("登录成功 账号=%s 事项=%d", account, len(result.Snapshot.Items))
		if err := saveLogin(r.credentials, r.baseURL, loginSecret{Account: account, Password: password}); err != nil {
			session.close()
			r.postError(secureSaveMessage, true)
			return
		}
		r.activate(session, result, false)
	}()
}

func (r *workbenchRuntime) setBaseURL(raw string, done func(errorMessage string)) {
	if done == nil {
		done = func(string) {}
	}
	go func() {
		r.opMu.Lock()
		normalized, err := normalizeZentaoBaseURL(raw)
		if err != nil {
			r.opMu.Unlock()
			r.cx.Post(func() { done(baseURLMessage) })
			return
		}
		if normalized == r.baseURL {
			r.opMu.Unlock()
			r.cx.Post(func() { done("") })
			return
		}

		// Persist before disturbing the active session. A failed write leaves the
		// current server and login state untouched.
		if _, err := saveZentaoBaseURL(r.dataDir, normalized); err != nil {
			r.log.Errorf("禅道服务地址保存失败 类别=%s", err)
			r.opMu.Unlock()
			r.cx.Post(func() { done(serverSaveMessage) })
			return
		}

		previous := r.baseURL
		r.stopController()
		r.baseURL = normalized
		r.runsMu.Lock()
		r.latestRun = nil
		r.runsMu.Unlock()
		r.log.Infof("禅道服务地址已切换 old=%s new=%s", previous, normalized)
		r.opMu.Unlock()

		r.cx.Post(func() {
			r.clearSessionView()
			r.data.Set(ui.WorkbenchData{
				BaseURL:              normalized,
				Edition:              r.edition,
				NeedsLogin:           true,
				PollSeconds:          60,
				PopupSeconds:         8,
				NotificationsEnabled: true,
				StartupLaunch:        r.data.Get().StartupLaunch,
				// 只读开关按实例保存：换到另一个禅道，按那一个的开关来。
				ReadOnly: instanceReadOnly(r.dataDir, normalized),
			})
			done("")
		})
	}()
}

func (r *workbenchRuntime) setEdition(raw string, done func(errorMessage string)) {
	if done == nil {
		done = func(string) {}
	}
	go func() {
		r.opMu.Lock()
		edition, err := normalizeZentaoEdition(raw)
		if err != nil {
			r.opMu.Unlock()
			r.cx.Post(func() { done(userMessage(err)) })
			return
		}
		if edition == r.edition {
			r.opMu.Unlock()
			r.cx.Post(func() { done("") })
			return
		}

		// Persist before disturbing the active session. A failed write leaves the
		// current edition, controller, and login state untouched.
		if _, err := saveZentaoEdition(r.dataDir, edition); err != nil {
			r.log.Errorf("禅道版本保存失败 类别=%s", err)
			r.opMu.Unlock()
			r.cx.Post(func() { done(editionSaveMessage) })
			return
		}

		previous := r.edition
		r.stopController()
		r.edition = edition
		r.runsMu.Lock()
		r.latestRun = nil
		r.runsMu.Unlock()
		r.log.Infof("禅道版本已切换 old=%s new=%s", previous, edition)
		r.opMu.Unlock()

		r.cx.Post(func() {
			r.clearSessionView()
			r.data.Set(ui.WorkbenchData{
				BaseURL:              r.baseURL,
				Edition:              edition,
				NeedsLogin:           true,
				PollSeconds:          60,
				PopupSeconds:         8,
				NotificationsEnabled: true,
				StartupLaunch:        r.data.Get().StartupLaunch,
				ReadOnly:             r.data.Get().ReadOnly,
			})
			done("")
		})
	}()
}

func (r *workbenchRuntime) loadSavedCredentials() {
	r.opMu.Lock()
	defer r.opMu.Unlock()

	secret, found, err := readLogin(r.credentials, r.baseURL)
	if err != nil {
		r.postError(secureReadMessage, true)
		return
	}
	if !found {
		return
	}
	account := strings.TrimSpace(secret.Account)
	if account == "" || strings.TrimSpace(secret.Password) == "" {
		r.postError("已保存的登录凭据不完整，请重新登录。", true)
		return
	}

	session, err := r.newSession(account, secret.Password)
	if err != nil {
		r.postError(userMessage(err), true)
		return
	}
	// 启动即渲染该账号持久化快照，首轮全量刷新完成前界面不空等。
	r.activate(session, application.RefreshResult{Snapshot: session.controller.CurrentSnapshot()}, true)
}

func (r *workbenchRuntime) newSession(account, password string) (*accountSession, error) {
	client, err := zentao.New(r.baseURL, account, password)
	if err != nil {
		return nil, err
	}
	client.Edition = r.edition
	var session *accountSession
	gateway := zentao.OpenGateway(client)
	// API 说某类首页为空而网页复核又失败时，通道会降级成「该类 0 条」继续
	// 轮询；原因只在这里留痕，否则界面上看不出任何异常。
	gateway.SetWebCheckFailureHandler(func(kind domain.ItemType, err error) {
		r.logChanged("web-check:"+string(kind), "API 报告 %s 首页为空，网页复核失败: %v", kind, err)
	})
	var notify messagePopupNotifier = func(changes []domain.Change) {
		r.cx.Post(func() {
			// 迟到的变化只属于产生它的会话；账号切换或退出登录后丢弃。
			if r.viewSession.Get() != session || r.popups == nil || r.data.Get().NeedsLogin {
				return
			}
			r.popups.Show(changes, r.data.Get().PopupSeconds)
		})
	}
	session, err = openAccountSession(r.ctx, r.dataDir, r.baseURL, account, gateway, notify, gateway.Mode)
	return session, err
}

// activate is called with opMu held. It publishes the account's history and
// report window generation, then lets the controller poll. Results from a
// superseded generation are dropped by isCurrent.
func (r *workbenchRuntime) activate(s *accountSession, result application.RefreshResult, restoring bool) {
	r.controllerMu.Lock()
	r.generation++
	generation := r.generation
	r.session = s
	r.controllerMu.Unlock()
	r.cx.Post(func() {
		if !r.isCurrent(generation) {
			return
		}
		r.cx.Batch(func() {
			r.clearSessionView()
			r.popups = ui.NewMessagePopupManager(r.cx, func(item domain.Item) {
				// 弹窗可能对应别的列表页、/my 工作台或重启后补弹的事项，
				// 事项随点击一起交给工作台，详情才打得开。
				r.focusedItem.Set(item)
				r.selectedKey.Set(item.Key())
				r.showWindow()
			}, r.showWindow)
			r.popups.SetOnAcknowledge(func(keys []string) {
				if r.viewSession.Get() != s {
					return
				}
				go func() {
					// 确认要抢 refreshMu：轮询正在读页面时可能等上十几秒，
					// 超时设太短会保存失败、提醒留在待确认里，重启后又弹一遍。
					ctx, cancel := context.WithTimeout(r.ctx, 30*time.Second)
					defer cancel()
					if err := s.controller.AcknowledgeNotifications(ctx, keys); err != nil {
						r.log.Errorf("确认通知失败 数量=%d: %v", len(keys), err)
					}
				}()
			})
			next := applyRefresh(ui.WorkbenchData{BaseURL: r.baseURL, Edition: r.edition, PollSeconds: 60, PopupSeconds: 8, NotificationsEnabled: true, StartupLaunch: true}, s.account, result)
			next.SyncMode = s.syncMode()
			next.ReadOnly = s.readOnly()
			next.Items = nil
			next.Page = 1
			next.PageSize = 10
			next.PageLoading = true
			if restoring {
				// 持久化快照先展示，连接状态等首轮刷新回来再点亮。
				next.Connected = false
				next.Loading = true
			}
			r.data.Set(next)
			// 启动时 loadFlows 先于账号会话建立，activate 会整体重置
			// WorkbenchData；这里把已加载的处理流程记录重新推回界面。
			r.publishFlows()
			r.viewSession.Set(s)
			// 上次退出时尚未确认的提醒在这里补弹，点击或关闭后才从快照清除。
			if changes := s.controller.PendingNotifications(application.PendingNotificationMaxAge); len(changes) > 0 && next.NotificationsEnabled {
				r.popups.Show(changes, next.PopupSeconds)
			}
		})
		// Ask only after an explicit, successful login. A denial is
		// asynchronous and does not affect the established session.
		if !restoring && result.Snapshot.NotificationsEnabled {
			r.cx.RequestNotificationPermission(nil)
		}
	})
	r.startControllerWithMode(s.controller, s.account, restoring)
	r.startMyWorkWatcher(s)
}

func (r *workbenchRuntime) refresh() {
	if r.data.Get().Loading || r.data.Get().NeedsLogin {
		return
	}
	// 手动刷新是「重新取数」的语义：全量筛选集一并作废，仍在筛选时由界面
	// 重新拉取，避免拿着旧的全量结果继续过滤。
	r.data.Update(func(data ui.WorkbenchData) ui.WorkbenchData {
		data.AllItems = nil
		data.AllLoaded = false
		data.AllError = ""
		return data
	})
	r.setLoading(true)
	go func() {
		defer r.guardPanic("刷新")
		r.opMu.Lock()
		defer r.opMu.Unlock()

		controller, generation, account, ok := r.currentController()
		if !ok {
			r.postError("请先登录禅道账号。", true)
			return
		}
		result, err := controller.Refresh(r.ctx)
		if err != nil {
			r.log.Errorf("手动刷新失败 类别=%s", err)
			r.postControllerError(generation, account, err)
			return
		}
		r.cx.Post(func() {
			if !r.isCurrent(generation) {
				return
			}
			r.applyResult(account, result)
			// 手动刷新是「重新取数」：刷新结果只更新状态与本轮变化，按页列表
			// 要跟着重新取当前这一页。
			r.data.Update(func(data ui.WorkbenchData) ui.WorkbenchData {
				data.PageReload++
				return data
			})
		})
	}()
}

func (r *workbenchRuntime) loadPage(kind domain.ItemType, page, pageSize int, done func(items []domain.Item, total int, errMessage string)) {
	if r.data.Get().NeedsLogin {
		done(nil, 0, "请先登录禅道账号。")
		return
	}
	controller, generation, _, ok := r.currentController()
	if !ok {
		done(nil, 0, "请先登录禅道账号。")
		return
	}
	request := r.pageRequest.Add(1)
	r.data.Update(func(data ui.WorkbenchData) ui.WorkbenchData {
		data.PageLoading = true
		data.ErrorMessage = ""
		return data
	})
	go func() {
		r.opMu.Lock()
		if !r.isCurrent(generation) || request != r.pageRequest.Load() {
			r.opMu.Unlock()
			return
		}
		result, err := controller.FetchAssignedPage(r.ctx, kind, page, pageSize)
		r.opMu.Unlock()
		r.cx.Post(func() {
			if !r.isCurrent(generation) || request != r.pageRequest.Load() {
				return
			}
			if err != nil {
				r.data.Update(func(data ui.WorkbenchData) ui.WorkbenchData {
					data.PageLoading = false
					data.ErrorMessage = userMessage(err)
					return data
				})
				done(nil, 0, userMessage(err))
				return
			}
			r.data.Update(func(data ui.WorkbenchData) ui.WorkbenchData {
				data.Items = result.Items
				data.Total = result.Total
				data.Page = result.Page
				data.PageSize = result.PageSize
				data.PageLoading = false
				data.ErrorMessage = ""
				if kind != "" {
					if data.Totals == nil {
						data.Totals = make(map[domain.ItemType]int)
					}
					data.Totals[kind] = result.Total
				}
				return data
			})
			done(result.Items, result.Total, "")
		})
	}()
}

// loadAllItems 按需拉取全部未完成指派，供按页模式下的项目/搜索跨页筛选。
// 结果缓存在 WorkbenchData 里：手动刷新、切换账号或重新登录时失效。
func (r *workbenchRuntime) loadAllItems() {
	data := r.data.Get()
	if data.NeedsLogin || data.AllLoaded || data.AllLoading {
		return
	}
	controller, generation, _, ok := r.currentController()
	if !ok {
		return
	}
	r.data.Update(func(data ui.WorkbenchData) ui.WorkbenchData {
		data.AllLoading = true
		data.AllError = ""
		return data
	})
	go func() {
		defer r.guardPanic("全量筛选")
		r.opMu.Lock()
		items, err := controller.FetchAllAssigned(r.ctx)
		r.opMu.Unlock()
		r.cx.Post(func() {
			if !r.isCurrent(generation) {
				return
			}
			r.data.Update(func(data ui.WorkbenchData) ui.WorkbenchData {
				data.AllLoading = false
				if err != nil {
					r.log.Errorf("全量筛选数据加载失败 类别=%s", err)
					data.AllError = userMessage(err)
					return data
				}
				// 全量集按列表顺序排列，翻页与按页模式看到的一致。
				ui.SortItemsForList(items)
				data.AllItems = items
				data.AllLoaded = true
				data.AllError = ""
				return data
			})
		})
	}()
}

func (r *workbenchRuntime) updateSettings(pollSeconds int, notificationsEnabled bool, popupSeconds int) {
	go func() {
		r.opMu.Lock()
		defer r.opMu.Unlock()

		controller, generation, account, ok := r.currentController()
		if !ok {
			r.postError("请先登录后再保存设置。", true)
			return
		}
		if err := controller.UpdateSettings(r.ctx, pollSeconds, notificationsEnabled, popupSeconds); err != nil {
			r.postControllerError(generation, account, err)
			return
		}
		r.cx.Post(func() {
			if !r.isCurrent(generation) {
				return
			}
			r.data.Update(func(data ui.WorkbenchData) ui.WorkbenchData {
				data.SyncMode = r.sessionMode()
				data.PollSeconds = pollSeconds
				data.NotificationsEnabled = notificationsEnabled
				data.PopupSeconds = popupSeconds
				data.ErrorMessage = ""
				return data
			})
		})
	}()
}

// setReadOnly 打开或关闭当前禅道的只读模式：立即生效，并按实例记住（换账号、
// 重启都还在）。没登录也能设——开关跟着禅道服务器走，不跟着账号。
func (r *workbenchRuntime) setReadOnly(readOnly bool, done func(errorMessage string)) {
	if done == nil {
		done = func(string) {}
	}
	go func() {
		r.opMu.Lock()
		if err := saveInstanceReadOnly(r.dataDir, r.baseURL, readOnly); err != nil {
			r.log.Errorf("只读开关保存失败 类别=%s", err)
			r.opMu.Unlock()
			r.cx.Post(func() { done(readOnlySaveMessage) })
			return
		}
		if session, ok := r.currentSession(); ok {
			session.setReadOnly(readOnly)
		}
		r.log.Infof("禅道只读模式已切换 server=%s readOnly=%t", r.baseURL, readOnly)
		r.opMu.Unlock()
		r.cx.Post(func() {
			r.data.Update(func(data ui.WorkbenchData) ui.WorkbenchData {
				data.ReadOnly = readOnly
				return data
			})
			done("")
		})
	}()
}

// updateCLISettings 保存「处理流程」的 CLI 配置。
func (r *workbenchRuntime) updateCLISettings(cli application.CLISettings) {
	go func() {
		r.opMu.Lock()
		defer r.opMu.Unlock()

		controller, generation, _, ok := r.currentController()
		if !ok {
			r.postError("请先登录后再保存 CLI 配置。", false)
			return
		}
		ctx, cancel := context.WithTimeout(r.ctx, 5*time.Second)
		defer cancel()
		if err := controller.UpdateCLISettings(ctx, cli); err != nil {
			r.cx.Post(func() {
				if !r.isCurrent(generation) {
					return
				}
				r.data.Update(func(data ui.WorkbenchData) ui.WorkbenchData {
					data.ErrorMessage = "CLI 配置保存失败，请检查可执行文件、模型与超时取值。"
					return data
				})
			})
			return
		}
		r.cx.Post(func() {
			if !r.isCurrent(generation) {
				return
			}
			r.data.Update(func(data ui.WorkbenchData) ui.WorkbenchData {
				data.CLI = cli
				return data
			})
		})
	}()
}

// updateSidebarProjects 保存「在导航栏显示的项目」标识。
func (r *workbenchRuntime) updateSidebarProjects(projects []string) {
	sidebar := application.SidebarSettings{Projects: projects}.Normalized()
	go func() {
		r.opMu.Lock()
		defer r.opMu.Unlock()

		controller, generation, _, ok := r.currentController()
		if !ok {
			r.postError("请先登录后再设置导航栏显示的项目。", false)
			return
		}
		ctx, cancel := context.WithTimeout(r.ctx, 5*time.Second)
		defer cancel()
		if err := controller.UpdateSidebarSettings(ctx, sidebar); err != nil {
			r.cx.Post(func() {
				if !r.isCurrent(generation) {
					return
				}
				r.data.Update(func(data ui.WorkbenchData) ui.WorkbenchData {
					data.ErrorMessage = "导航栏项目保存失败，请检查数据目录的写入权限。"
					return data
				})
			})
			return
		}
		r.cx.Post(func() {
			if !r.isCurrent(generation) {
				return
			}
			r.data.Update(func(data ui.WorkbenchData) ui.WorkbenchData {
				data.Sidebar = sidebar
				return data
			})
		})
	}()
}

// testCLI 用草稿配置跑一次 CLI 自检，把命令与输出交回界面。
func (r *workbenchRuntime) testCLI(cli application.CLISettings, done func(string, string)) {
	if done == nil {
		return
	}
	go func() {
		defer r.guardPanic("CLI 自检")
		spec, ok := agentcli.SpecFor(agentcli.Kind(cli.Client))
		if !ok {
			r.cx.Post(func() {
				done("", "请先选择 CLI（WorkBuddy 国内版、WorkBuddy AI 国际版、ZCode 或 Qoder）")
			})
			return
		}
		timeout := time.Duration(cli.TimeoutMinutes) * time.Minute
		if timeout <= 0 || timeout > 2*time.Minute {
			// 自检不需要等满生产超时。
			timeout = 2 * time.Minute
		}
		result, err := (agentcli.Runner{}).Run(r.ctx, spec, agentcli.Options{
			ExePath: cli.ExePath, Args: cli.Args, Model: cli.Model,
			Thinking: cli.Thinking, Context: cli.Context, Timeout: timeout,
		}, "这是一次连通性自检：请只回复 CLI OK，不要执行任何命令。", "")
		output := result.Command + "\n\n" + strings.TrimSpace(result.Stdout)
		message := ""
		if err != nil {
			// 自检失败都是 CLI 自己的事（没装、没登录、超时、退出码非零），
			// 不能走 userMessage：那是禅道错误的映射，兜底会把任何未知错误
			// 说成「网络连接异常或禅道暂时不可用」，让人跑去查禅道。
			message = "CLI 自检失败：" + err.Error()
			if result.Stderr != "" {
				output += "\n\n[stderr]\n" + strings.TrimSpace(result.Stderr)
			}
		}
		r.cx.Post(func() { done(output, message) })
	}()
}

func (r *workbenchRuntime) updateAgentSettings(agent application.AgentSettings) {
	go func() {
		r.opMu.Lock()
		defer r.opMu.Unlock()

		controller, generation, _, ok := r.currentController()
		if !ok {
			r.postError("请先登录后再保存智能体设置。", false)
			return
		}
		ctx, cancel := context.WithTimeout(r.ctx, 5*time.Second)
		defer cancel()
		if err := controller.UpdateAgentSettings(ctx, agent); err != nil {
			r.cx.Post(func() {
				if !r.isCurrent(generation) {
					return
				}
				r.data.Update(func(data ui.WorkbenchData) ui.WorkbenchData {
					data.ErrorMessage = "智能体设置保存失败，请检查客户端类型与超时取值。"
					return data
				})
			})
			return
		}
		r.cx.Post(func() {
			if !r.isCurrent(generation) {
				return
			}
			r.data.Update(func(data ui.WorkbenchData) ui.WorkbenchData {
				data.Agent = agent
				data.ErrorMessage = ""
				return data
			})
		})
	}()
}

// refreshAgentRuns 把最近的运行记录同步到界面数据。
func (r *workbenchRuntime) refreshAgentRuns() {
	runs := agentdispatch.ListRuns(r.dataDir, 20)
	views := make([]ui.AgentRunView, 0, len(runs))
	for _, run := range runs {
		views = append(views, ui.AgentRunView{
			Dir: run.Dir, ItemKey: run.ItemKey, ItemType: run.ItemType, ItemID: run.ItemID,
			Suggest: run.Suggest, Status: run.Status, Completion: run.Completion,
			Message: run.Message, StartedAt: run.StartedAt, FinishedAt: run.FinishedAt,
		})
	}
	r.cx.Post(func() {
		r.data.Update(func(data ui.WorkbenchData) ui.WorkbenchData {
			data.AgentRuns = views
			return data
		})
	})
}

// importAgentResult 把剪贴板里的正式回报作为最近一次运行的结果收尾。
func (r *workbenchRuntime) importAgentResult(done func(message string)) {
	r.runsMu.Lock()
	run := r.latestRun
	r.runsMu.Unlock()
	if run == nil {
		done("还没有进行过智能体调度。")
		return
	}
	message, err := r.agent.ImportClipboard(run)
	if err != nil {
		r.log.Errorf("剪贴板导入失败 %s", err)
		done(err.Error())
		return
	}
	r.log.Infof("剪贴板导入成功 事项=%s", run.ItemKey())
	r.refreshAgentRuns()
	done(message)
}

// writeBackComment 把最近一次运行的回报写回对应禅道事项的备注。
// 评论不校验事项状态（完结事项也可备注），走控制器的登录重试。
func (r *workbenchRuntime) writeBackComment(done func(message string)) {
	if r.readOnly() {
		done(readOnlyMessage)
		return
	}
	r.runsMu.Lock()
	run := r.latestRun
	r.runsMu.Unlock()
	if run == nil {
		done("还没有进行过智能体调度。")
		return
	}
	key := run.ItemKey()
	parts := strings.SplitN(key, ":", 2)
	if len(parts) != 2 {
		done("运行记录缺少事项信息，无法写回。")
		return
	}
	var itemType domain.ItemType
	switch parts[0] {
	case "task":
		itemType = domain.ItemTask
	case "bug":
		itemType = domain.ItemBug
	case "story":
		itemType = domain.ItemStory
	default:
		done("未知事项类型 " + parts[0] + "，无法写回。")
		return
	}
	result, err := os.ReadFile(filepath.Join(run.Dir(), "result.md"))
	if err != nil {
		done("运行记录里还没有回报内容，请先完成结果回收。")
		return
	}
	comment := strings.TrimSpace(string(result))
	if comment == "" {
		done("回报内容为空。")
		return
	}
	controller, generation, _, ok := r.currentController()
	if !ok {
		done("请先登录禅道账号。")
		return
	}
	item := domain.Item{ID: parts[1], Type: itemType}
	go func() {
		r.opMu.Lock()
		if !r.isCurrent(generation) {
			r.opMu.Unlock()
			return
		}
		ctx, cancel := context.WithTimeout(r.ctx, 30*time.Second)
		err := controller.AddComment(ctx, item, comment)
		cancel()
		r.opMu.Unlock()
		if err != nil {
			r.log.Errorf("评论写回失败 事项=%s 类别=%s", item.Key(), err)
		} else {
			r.log.Infof("评论写回成功 事项=%s 字数=%d", item.Key(), len(comment))
		}
		r.cx.Post(func() {
			if err != nil {
				done(userMessage(err))
				return
			}
			done("")
		})
	}()
}

// agentRunDetail 读取一条运行的完整记录（磁盘读取，不经控制器）。
func (r *workbenchRuntime) agentRunDetail(dir string, done func(detail ui.AgentRunDetailView, errMessage string)) {
	go func() {
		detail, err := agentdispatch.DetailFromDir(dir)
		if err != nil {
			r.cx.Post(func() { done(ui.AgentRunDetailView{}, err.Error()) })
			return
		}
		view := ui.AgentRunDetailView{Result: detail.Result, Suggest: detail.Suggest, ItemType: detail.ItemType, ItemID: detail.ItemID}
		for _, event := range detail.Events {
			view.Events = append(view.Events, ui.AgentRunEventView{Time: event.Time, Type: event.Type, Message: event.Message})
		}
		r.cx.Post(func() { done(view, "") })
	}()
}

// dispatchAgent 取回完整详情后把任务注入桌面智能体客户端窗口。
func (r *workbenchRuntime) dispatchAgent(item domain.Item, done func(message string)) {
	if r.agent == nil {
		done("智能体调度服务未初始化，请重启应用后再试。")
		return
	}
	if r.data.Get().NeedsLogin {
		done("请先登录禅道账号。")
		return
	}
	agentSettings := r.data.Get().Agent
	if !agentSettings.Configured() {
		done("请先在设置里配置桌面智能体：客户端与项目目录根路径。")
		return
	}
	controller, generation, _, ok := r.currentController()
	if !ok {
		done("请先登录禅道账号。")
		return
	}
	go func() {
		defer r.guardPanic("智能体调度")
		r.opMu.Lock()
		if !r.isCurrent(generation) {
			r.opMu.Unlock()
			return
		}
		ctx, cancel := context.WithTimeout(r.ctx, 30*time.Second)
		detail, err := controller.FetchItemDetail(ctx, item)
		cancel()
		r.opMu.Unlock()
		if err != nil {
			r.cx.Post(func() { done(userMessage(err)) })
			return
		}
		timeout := time.Duration(agentSettings.TimeoutMinutes) * time.Minute
		if timeout <= 0 {
			timeout = 30 * time.Minute
		}
		req := agentdispatch.DispatchRequest{
			Item:     item,
			Detail:   detail,
			RunsRoot: r.dataDir,
			Settings: agentdispatch.Settings{
				ProjectsRoot: agentSettings.ProjectsDir,
				Client:       agentdispatch.ClientKind(agentSettings.Client),
				ExePath:      agentSettings.ExePath,
				WindowTitle:  agentSettings.WindowTitle,
				Timeout:      timeout,
				SendEnter:    agentSettings.ShouldSend(),
				SendKey:      agentSettings.SendKey,
				ProjectPaths: agentSettings.ProjectPaths,
			},
			Ctx: r.ctx,
			FetchAttachment: func(ctx context.Context, rawURL string) ([]byte, error) {
				gateway := r.currentGateway()
				if gateway == nil {
					return nil, fmt.Errorf("no gateway")
				}
				return gateway.DownloadAttachment(ctx, rawURL, 20<<20)
			},
			OnFinish: func(status, message string) {
				r.log.Infof("智能体任务收尾 状态=%s 事项=%s 说明=%s", status, item.Key(), message)
				r.cx.Post(func() { r.notifyAgentFinished(item, status, message) })
				r.refreshAgentRuns()
			},
		}
		r.log.Infof("智能体调度开始 项目=%s 事项=%s", item.Project, item.Key())
		run, message, err := r.agent.Dispatch(req)
		if err == nil {
			r.runsMu.Lock()
			r.latestRun = run
			r.runsMu.Unlock()
			r.log.Infof("智能体注入完成 %s", message)
		} else {
			r.log.Errorf("智能体调度失败 %s", err)
		}
		r.cx.Post(func() { done(message) })
		if err == nil {
			r.refreshAgentRuns()
		}
	}()
}

// notifyAgentFinished 用系统通知告知结果跟踪的最终状态。
func (r *workbenchRuntime) notifyAgentFinished(item domain.Item, status, message string) {
	title := "桌面智能体已完成"
	if status == "done" {
		title = "桌面智能体已收到回报（待验证）"
	} else {
		title = "桌面智能体任务未闭环"
	}
	_ = r.cx.ShowNotification(core.Notification{
		ID:    "agent-dispatch-" + item.Key(),
		Title: title,
		Body:  message,
	}, nil)
}

func (r *workbenchRuntime) openURL(rawURL string) {
	rawURL = singleViewURL(rawURL)
	openError := "无法打开禅道页面，请检查链接或默认浏览器设置。"
	if core.CheckURL(rawURL) != nil {
		r.postError(openError, false)
		return
	}
	r.cx.OpenURL(rawURL, func(opened bool) {
		if !opened {
			r.postError(openError, false)
		}
	})
}

// singleViewURL keeps cached pre-fix links from landing in the blank SPA shell.
func singleViewURL(raw string) string {
	if strings.Contains(raw, "#") || !strings.Contains(raw, "/biz/") {
		return raw
	}
	return raw + "#_single"
}

func (r *workbenchRuntime) setLoading(loading bool) {
	r.data.Update(func(data ui.WorkbenchData) ui.WorkbenchData {
		data.Loading = loading
		data.ErrorMessage = ""
		return data
	})
}

// postNotice 在内容区顶部挂一条说明，但不算连接错误：连接状态不动。只读
// 模式下拦下一个写操作时用它——禅道连得好好的，只是不改。
func (r *workbenchRuntime) postNotice(message string) {
	r.cx.Post(func() {
		r.data.Update(func(data ui.WorkbenchData) ui.WorkbenchData {
			data.ErrorMessage = message
			return data
		})
	})
}

func (r *workbenchRuntime) postError(message string, needsLogin bool) {
	r.cx.Post(func() {
		r.data.Update(func(data ui.WorkbenchData) ui.WorkbenchData {
			data.Loading = false
			data.Connected = false
			data.NeedsLogin = needsLogin
			data.ErrorMessage = message
			return data
		})
	})
}

// logChanged 按键记一条日志，内容与上次相同则跳过：轮询类失败每轮都会重复，
// 日志只需要知道它什么时候开始、什么时候变了。
func (r *workbenchRuntime) logChanged(key, format string, args ...any) {
	message := fmt.Sprintf(format, args...)
	r.logOnceMu.Lock()
	defer r.logOnceMu.Unlock()
	if r.lastLogged == nil {
		r.lastLogged = make(map[string]string)
	}
	if r.lastLogged[key] == message {
		return
	}
	r.lastLogged[key] = message
	r.log.Errorf("%s", message)
}

func (r *workbenchRuntime) postControllerError(generation uint64, account string, err error) {
	// 界面只显示归类后的固定文案，具体原因（哪一类、哪一页、什么结构）记进
	// 应用日志，排障时不必靠猜。
	r.logChanged("refresh", "刷新失败: %v", err)
	r.cx.Post(func() {
		if !r.isCurrent(generation) {
			return
		}
		message := userMessage(err)
		r.data.Update(func(data ui.WorkbenchData) ui.WorkbenchData {
			data.Account = account
			data.Loading = false
			data.Connected = false
			data.NeedsLogin = requiresRelogin(err)
			data.ErrorMessage = message
			return data
		})
	})
}

func (r *workbenchRuntime) stopController() {
	r.controllerMu.Lock()
	session := r.session
	r.session = nil
	r.generation++
	r.controllerMu.Unlock()
	r.stopMyWorkWatcher()
	if session != nil {
		session.close()
	}
}

// startMyWorkWatcher polls the clickable /my-work lists alongside the main
// controller so tasks that appear only on the dashboard still raise popups.
func (r *workbenchRuntime) startMyWorkWatcher(session *accountSession) {
	if session == nil {
		return
	}
	gateway, ok := session.gateway.(application.MyWorkGateway)
	if !ok {
		return
	}
	r.stopMyWorkWatcher()
	ctx, cancel := context.WithCancel(r.ctx)
	r.controllerMu.Lock()
	r.myWorkCancel = cancel
	r.controllerMu.Unlock()

	go func() {
		defer r.guardPanic("我的工作轮询")
		// seen 记着本次会话里已经见过的事项及其状态，只增不减。事项暂时离开
		// 列表（翻页边界、服务端返回残页、列表重新排序）再回来时不能当成
		// 「新增」再弹一次——用户早就见过并关掉过它了，那正是「明明点过关闭
		// 又弹出来」的来源。
		seen := make(map[string]string)
		first := true
		var lastCycleStart time.Time
		for {
			interval := time.Duration(r.data.Get().PollSeconds) * time.Second
			if interval <= 0 {
				interval = time.Minute
			}
			delay := interval
			if !lastCycleStart.IsZero() {
				delay = myWorkPollDelay(interval, time.Since(lastCycleStart))
			}
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			lastCycleStart = time.Now()
			if r.viewSession.Get() != session || r.data.Get().NeedsLogin {
				continue
			}
			current := make(map[string]domain.Item)
			ok := true
			for _, kind := range []domain.ItemType{domain.ItemTask, domain.ItemStory, domain.ItemBug} {
				fetchCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
				items, err := gateway.FetchMyWorkItems(fetchCtx, kind)
				cancel()
				if err != nil {
					r.logChanged("my-work:"+string(kind), "我的工作列表读取失败 类别=%s: %v", kind, err)
					ok = false
					break
				}
				for _, item := range items {
					current[item.Key()] = item
				}
			}
			if !ok {
				continue
			}
			// 主轮询基线里已有的事项交给主轮询报，这里不重复弹。
			changes := myWorkChanges(seen, session.controller.KnownStatuses(), current, first)
			first = false
			if len(changes) == 0 || !r.data.Get().NotificationsEnabled {
				continue
			}
			queueCtx, cancelQueue := context.WithTimeout(ctx, 30*time.Second)
			if err := session.controller.QueueNotifications(queueCtx, changes); err != nil {
				r.log.Errorf("记录待确认通知失败 数量=%d: %v", len(changes), err)
			}
			cancelQueue()
			r.cx.Post(func() {
				if r.viewSession.Get() != session || r.popups == nil || r.data.Get().NeedsLogin {
					return
				}
				r.popups.Show(changes, r.data.Get().PopupSeconds)
			})
		}
	}()
}

// myWorkChanges 比较「我的工作」两轮快照，只报真正第一次见到的新增和真实的
// 状态变化。
//
// 两处都与「和上一轮做差集」不同：seen 只增不减，事项离开列表再回来不算新增；
// known 是主轮询各份基线里已有的事项，两边都看得到的事项只由主轮询报，避免同
// 一个 Bug 被两条轮询通道各弹一次、关掉之后又被另一条重新弹出来。
func myWorkChanges(seen, known map[string]string, current map[string]domain.Item, first bool) []domain.Change {
	changes := make([]domain.Change, 0, len(current))
	for key, item := range current {
		previous, existed := seen[key]
		seen[key] = item.Status
		if _, tracked := known[key]; tracked {
			continue
		}
		switch {
		case !existed:
			// 首轮只用来建立基线，历史事项不算新增。
			if !first {
				changes = append(changes, domain.Change{Kind: domain.ChangeNew, Item: item})
			}
		case previous != item.Status:
			changes = append(changes, domain.Change{Kind: domain.ChangeStatus, Item: item, Old: previous, New: item.Status})
		}
	}
	sort.Slice(changes, func(i, j int) bool {
		return changes[i].Item.Key() < changes[j].Item.Key()
	})
	return changes
}

func myWorkPollDelay(interval, cycleElapsed time.Duration) time.Duration {
	return max(interval-cycleElapsed, 0)
}

func (r *workbenchRuntime) stopMyWorkWatcher() {
	r.controllerMu.Lock()
	cancel := r.myWorkCancel
	r.myWorkCancel = nil
	r.controllerMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (r *workbenchRuntime) currentController() (*application.Controller, uint64, string, bool) {
	r.controllerMu.Lock()
	defer r.controllerMu.Unlock()
	if r.session == nil {
		return nil, 0, "", false
	}
	return r.session.controller, r.generation, r.session.account, true
}

func (r *workbenchRuntime) currentSession() (*accountSession, bool) {
	r.controllerMu.Lock()
	defer r.controllerMu.Unlock()
	return r.session, r.session != nil
}

// readOnly 表示当前会话所在的禅道是否只读；没登录时按可写处理（写操作
// 本来就会先要求登录）。
func (r *workbenchRuntime) readOnly() bool {
	session, ok := r.currentSession()
	return ok && session.readOnly()
}

func (r *workbenchRuntime) isCurrent(generation uint64) bool {
	r.controllerMu.Lock()
	defer r.controllerMu.Unlock()
	return r.session != nil && r.generation == generation
}

func (r *workbenchRuntime) startControllerWithMode(controller *application.Controller, account string, refreshImmediately bool) {
	r.controllerMu.Lock()
	generation := r.generation
	r.controllerMu.Unlock()
	onResult := func(result application.RefreshResult) {
		r.cx.Post(func() {
			if !r.isCurrent(generation) {
				return
			}
			r.applyResult(account, result)
		})
	}
	onError := func(err error) { r.postControllerError(generation, account, err) }
	if refreshImmediately {
		controller.Start(r.ctx, onResult, onError)
		return
	}
	controller.StartPolling(r.ctx, onResult, onError)
}

// messagePopupNotifier adapts change batches to the popup manager. History is
// recorded by the account session separately, so muting popups never loses it.
type messagePopupNotifier func([]domain.Change)

func (n messagePopupNotifier) Notify(_ context.Context, changes []domain.Change) {
	if n != nil {
		n(changes)
	}
}

// applyResult publishes a refresh result unless a newer one already landed.
// Manual refresh and polling can finish out of order; the older result must
// not overwrite the newer list, changes, or last-success time.
func (r *workbenchRuntime) applyResult(account string, result application.RefreshResult) {
	r.data.Update(func(data ui.WorkbenchData) ui.WorkbenchData {
		if !data.LastSuccess.IsZero() && result.Snapshot.LastSuccess.Before(data.LastSuccess) {
			return data
		}
		next := applyRefresh(data, account, result)
		next.SyncMode = r.sessionMode()
		// 全量筛选集已加载时只并入本轮变化，避免每次轮询都重拉全量。
		if next.AllLoaded && len(result.Changes) > 0 {
			next.AllItems = mergeAllItems(next.AllItems, result.Changes)
		}
		return next
	})
}

// mergeAllItems 把一轮变化并入全量筛选集：未完成事项更新或新增，已完结
// 事项移除。结果重新排成与按页列表一致的顺序。
func mergeAllItems(items []domain.Item, changes []domain.Change) []domain.Item {
	if len(changes) == 0 {
		return items
	}
	removed := make(map[string]struct{}, len(changes))
	upsert := make(map[string]domain.Item, len(changes))
	for _, change := range changes {
		key := change.Item.Key()
		if domain.Finished(change.Item.Status) {
			removed[key] = struct{}{}
			delete(upsert, key)
			continue
		}
		upsert[key] = change.Item
	}
	out := make([]domain.Item, 0, len(items)+len(upsert))
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		key := item.Key()
		if _, drop := removed[key]; drop {
			continue
		}
		if next, ok := upsert[key]; ok {
			item = next
			delete(upsert, key)
		}
		seen[key] = struct{}{}
		out = append(out, item)
	}
	for key, item := range upsert {
		if _, exists := seen[key]; exists {
			continue
		}
		out = append(out, item)
	}
	ui.SortItemsForList(out)
	return out
}

// AssignedItems 实现 localapi.Backend：从当前快照筛选指派事项。
func (r *workbenchRuntime) AssignedItems(ctx context.Context, itemType, project string) ([]domain.Item, error) {
	controller, _, _, ok := r.currentController()
	if !ok {
		return nil, errors.New("禅道助手未登录：请先在应用中登录")
	}
	snapshot := controller.CurrentSnapshot()
	items := make([]domain.Item, 0, len(snapshot.Items))
	for _, item := range snapshot.Items {
		if itemType != "" && string(item.Type) != itemType {
			continue
		}
		if project != "" && !strings.EqualFold(item.Project, project) {
			continue
		}
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Key() < items[j].Key() })
	return items, nil
}

// ItemDetail 实现 localapi.Backend：按 ID 读取详情（不要求在基线内）。
func (r *workbenchRuntime) ItemDetail(ctx context.Context, itemType domain.ItemType, id string) (domain.ItemDetail, error) {
	controller, _, _, ok := r.currentController()
	if !ok {
		return domain.ItemDetail{}, errors.New("禅道助手未登录：请先在应用中登录")
	}
	return controller.FetchItemDetailByID(ctx, itemType, id)
}

// MyList 实现 localapi.Backend：现读「我的」页的一张地盘列表（我创建的任务、
// 未完成的禅道待办……），不走快照；和界面一样读完记为控制器的基线。
func (r *workbenchRuntime) MyList(ctx context.Context, view domain.MyListView) ([]domain.Item, error) {
	session, ok := r.currentSession()
	if !ok {
		return nil, errors.New("禅道助手未登录：请先在应用中登录")
	}
	lister, ok := session.gateway.(application.MyListViewGateway)
	if !ok {
		return nil, errors.New("当前禅道版本暂不支持我的列表。")
	}
	items, err := lister.FetchMyListView(ctx, view)
	if err != nil {
		// 给外部进程的也只是归类后的文案，具体是哪一步解析失败记在这里。
		r.log.Errorf("我的列表读取失败 列表=%s: %v", view.Key(), err)
		return nil, errors.New(userMessage(err))
	}
	session.controller.SetListBaseline(myListBaseline(view), items)
	return items, nil
}

// ReportResult 实现 localapi.Backend：把外部智能体结论登记为运行记录。
func (r *workbenchRuntime) ReportResult(ctx context.Context, itemType domain.ItemType, id, analysis, completion, result string) (string, error) {
	key := string(itemType) + ":" + strings.TrimSpace(id)
	if strings.TrimSpace(id) == "" {
		return "", errors.New("事项编号不能为空")
	}
	text := strings.TrimSpace(result)
	if text == "" {
		text = "## 问题分析\n" + strings.TrimSpace(analysis)
		if completion != "" {
			text += "\n## 完成程度\n- " + completion
		}
	}
	run, err := agentdispatch.CreateExternalRun(r.dataDir, key, "mcp", text)
	if err != nil {
		return "", err
	}
	r.log.Infof("MCP 回报已登记 事项=%s run=%s", key, run.ID())
	r.refreshAgentRuns()
	return run.ID(), nil
}

// currentGateway 返回当前会话的网关（附件下载用）。
func (r *workbenchRuntime) currentGateway() application.ZentaoGateway {
	r.controllerMu.Lock()
	session := r.session
	r.controllerMu.Unlock()
	if session == nil {
		return nil
	}
	return session.gateway
}

// sessionMode 读取当前会话固定的数据通道；切换账号后由新会话提供。
func (r *workbenchRuntime) sessionMode() string {
	r.controllerMu.Lock()
	session := r.session
	r.controllerMu.Unlock()
	if session == nil {
		return ""
	}
	return session.syncMode()
}

// mergeChangedItems 把一轮变化并入按页列表：已在列表里的事项换成最新状态，
// 新出现的（例如刚指派过来的 Bug）按列表顺序接到当前页后面，保证马上能
// 看到。本地基线里其余的记录不进这个列表，归「其它」分类。
func mergeChangedItems(current []domain.Item, changes []domain.Change) []domain.Item {
	if len(changes) == 0 {
		return current
	}
	latest := make(map[string]domain.Item, len(changes))
	for _, change := range changes {
		latest[change.Item.Key()] = change.Item
	}
	merged := make([]domain.Item, 0, len(current)+len(latest))
	for _, item := range current {
		if next, ok := latest[item.Key()]; ok {
			item = next
			delete(latest, item.Key())
		}
		merged = append(merged, item)
	}
	if len(latest) == 0 {
		return merged
	}
	added := make([]domain.Item, 0, len(latest))
	for _, item := range latest {
		added = append(added, item)
	}
	ui.SortItemsForList(added)
	return append(merged, added...)
}

// localSnapshotItems 返回本机基线的事项列表，排成列表顺序（类型 + 编号
// 倒序）；基线没变时沿用旧切片，不每次轮询都重新分配。
func localSnapshotItems(current []domain.Item, byKey map[string]domain.Item) []domain.Item {
	items := snapshotItemsIfChanged(current, byKey)
	if len(items) > 0 && (len(current) == 0 || &items[0] != &current[0]) {
		ui.SortItemsForList(items)
	}
	return items
}

func cloneTotals(totals map[domain.ItemType]int) map[domain.ItemType]int {
	cloned := make(map[domain.ItemType]int, len(totals))
	for kind, total := range totals {
		cloned[kind] = total
	}
	return cloned
}

func snapshotItems(items map[string]domain.Item) []domain.Item {
	result := make([]domain.Item, 0, len(items))
	for _, item := range items {
		result = append(result, item)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Key() < result[j].Key() })
	return result
}

func snapshotItemsIfChanged(current []domain.Item, items map[string]domain.Item) []domain.Item {
	if len(current) == len(items) {
		unchanged := true
		for _, item := range current {
			if latest, ok := items[item.Key()]; !ok || latest != item {
				unchanged = false
				break
			}
		}
		if unchanged {
			return current
		}
	}
	return snapshotItems(items)
}

func applyRefresh(current ui.WorkbenchData, account string, result application.RefreshResult) ui.WorkbenchData {
	current.Account = account
	current.NeedsLogin = false
	current.Connected = true
	current.Loading = false
	current.ErrorMessage = ""
	// 按页模式下 Items 是服务器当前页：只并入本轮变化里的事项，新指派过来的
	// 要马上看得到。本地基线整体记在 LocalItems，其中已不在当前指派中的记录
	// 归「其它」分类，不再并进分页列表（否则列表条数和分页对不上）。
	current.Items = mergeChangedItems(current.Items, result.Changes)
	current.LocalItems = localSnapshotItems(current.LocalItems, result.Snapshot.Items)
	current.Totals = cloneTotals(result.Snapshot.Totals)
	if current.Total == 0 {
		current.Total = current.Totals[domain.ItemTask] + current.Totals[domain.ItemBug] + current.Totals[domain.ItemStory]
	}
	current.Changes = result.Changes
	current.LastSuccess = result.Snapshot.LastSuccess
	current.PollSeconds = result.Snapshot.PollSeconds
	current.NotificationsEnabled = result.Snapshot.NotificationsEnabled
	current.PopupSeconds = result.Snapshot.PopupSeconds
	current.Agent = result.Snapshot.Agent
	current.CLI = result.Snapshot.CLI
	current.Sidebar = result.Snapshot.Sidebar
	return current
}

func requiresRelogin(err error) bool {
	return errors.Is(err, application.ErrSessionExpired) ||
		errors.Is(err, zentao.ErrSessionExpired) ||
		errors.Is(err, zentao.ErrLoginFailed) ||
		errors.Is(err, zentao.ErrMissingCredentials)
}

const (
	secureReadMessage             = "无法读取安全存储中的登录凭据，请重新登录。"
	secureSaveMessage             = "无法安全保存登录凭据，请检查系统凭据管理器后重试。"
	stateLoadMessage              = "本地状态文件读取失败，请检查数据目录后重试。"
	stateSaveMessage              = "本地状态保存失败，请检查数据目录的写入权限。"
	serverSaveMessage             = "禅道服务地址保存失败，请检查数据目录的写入权限。"
	editionSaveMessage            = "禅道版本保存失败，请检查数据目录的写入权限。"
	invalidEditionMessage         = "禅道版本配置无效，请选择自动识别、普通版或企业版。"
	editionDetectionMessage       = "无法自动识别禅道版本，请在设置中手动选择普通版或企业版。"
	loginMessage                  = "账号或密码不正确，请检查后重试。"
	loginChallengeMessage         = "登录挑战获取失败，请检查禅道地址或服务状态。"
	invalidLoginResponseMessage   = "禅道登录响应格式不兼容，请检查服务版本或联系管理员。"
	sessionMessage                = "禅道登录已过期，请重新登录。"
	parseMessage                  = "禅道页面数据解析失败，请稍后重试或联系管理员。"
	networkMessage                = "网络连接异常或禅道暂时不可用，请稍后重试。"
	settingsMessage               = "设置无效，轮询间隔必须为 30 到 300 秒。"
	cancelledMessage              = "操作已取消，请重试。"
	baseURLMessage                = "请输入有效的禅道服务地址。"
	responseSizeMessage           = "禅道返回的数据过大，请稍后重试。"
	snapshotTooLargeMessage       = "待办数据量超过安全上限，请缩小指派范围或联系管理员。"
	actionUnknownMessage          = "未能确认禅道是否已执行操作，请先刷新核实，不要直接重复提交。"
	actionRejectedMessage         = "禅道未接受此操作，请检查事项状态和表单要求。"
	actionLinkRequiredMessage     = "这个操作要用事项详情里的链接，请等详情加载完成后再试。"
	actionFormMissingMessage      = "禅道没有给出这个操作的表单：可能是没有权限、事项状态已变化，或禅道页面结构有变。"
	itemNotFoundMessage           = "禅道没有给出这条事项的详情：它可能已被删除，或者当前账号没有权限查看。"
	commentAttachmentMessage      = "附件读不出来或超过上限：单个不超过 20 MB，一条备注最多 10 个、合计不超过 50 MB。"
	commentFilesMessage           = "当前禅道通道不支持给备注上传附件，去掉附件后再试。"
	actionFilesMessage            = "当前禅道通道不支持给操作上传附件，去掉附件后再试。"
	commentNotEditableMessage     = "这条备注已经不能修改：禅道只允许改事项最后一条记录上、自己写的备注。"
	commentEditUnsupportedMessage = "当前禅道通道不支持修改备注。"
	commentEditMissingMessage     = "禅道没有给出修改备注的表单：可能是没有权限，或禅道页面结构有变。"
	itemChangedMessage            = "事项状态已变化，请刷新后重新选择操作。"
	createdIDUnknownMessage       = "事项可能已经新建，但禅道没有返回它的编号：请到禅道里确认，不要直接重复提交。"
	createUnsupportedMessage      = "当前禅道通道不支持新建事项。"
	readOnlyMessage               = "这个禅道已设为只读：不提交操作与备注，CLI 自动处理也不写回。要改动，先在设置里关掉「只读模式」。"
	readOnlySaveMessage           = "只读开关保存失败，请检查数据目录的写入权限。"
)

// userMessage maps internal failures to fixed Chinese text. Raw errors can
// contain local paths, request URLs, or transport details and are never shown.
func userMessage(err error) string {
	if err == nil {
		return ""
	}
	// 只读模式下的写请求根本没发出去：放在最前面，不能被说成「结果未知」。
	if errors.Is(err, zentao.ErrReadOnly) {
		return readOnlyMessage
	}
	// 写操作结果未知优先于超时/网络提示：不能让用户以为可以安全重试。
	if errors.Is(err, zentao.ErrActionOutcomeUnknown) {
		return actionUnknownMessage
	}
	// 新建的表单提交后读不到新编号：事项多半已经建了，同样不能直接重试。
	if errors.Is(err, zentao.ErrCreatedIDUnknown) {
		return createdIDUnknownMessage
	}
	if errors.Is(err, zentao.ErrBatchSkipped) {
		// 批量操作里禅道跳过了一部分：能处理的已经处理了，原样转述跳过了哪些。
		if detail := zentao.BatchSkipDetail(err); detail != "" {
			return batchSkippedMessage + detail
		}
		return batchSkippedMessage
	}
	if errors.Is(err, zentao.ErrActionRejected) {
		// 禅道给出了原因就原样转述（「总计消耗为0时不能完成任务」），比固定的
		// 「检查表单要求」有用；原话已去掉标记、限长。
		if detail := zentao.ActionRejectDetail(err); detail != "" {
			return "禅道未接受此操作：" + detail
		}
		return actionRejectedMessage
	}
	if errors.Is(err, application.ErrItemChanged) {
		return itemChangedMessage
	}
	if errors.Is(err, application.ErrBatchUnsupported) || errors.Is(err, zentao.ErrBatchUnsupported) {
		return batchUnsupportedMessage
	}
	if errors.Is(err, application.ErrBatchEmpty) {
		return batchEmptyMessage
	}
	if errors.Is(err, zentao.ErrBatchInvalid) {
		return batchInvalidMessage
	}
	if errors.Is(err, application.ErrActionFilesUnsupported) {
		return actionFilesMessage
	}
	if errors.Is(err, application.ErrCreateUnsupported) {
		return createUnsupportedMessage
	}
	if errors.Is(err, application.ErrCommentNotEditable) {
		return commentNotEditableMessage
	}
	if errors.Is(err, application.ErrCommentEditUnsupported) {
		return commentEditUnsupportedMessage
	}
	if errors.Is(err, zentao.ErrCommentFormNotFound) {
		return commentEditMissingMessage
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return cancelledMessage
	}
	if errors.Is(err, core.ErrSecretsUnavailable) {
		return secureReadMessage
	}
	if errors.Is(err, application.ErrStateLoad) {
		return stateLoadMessage
	}
	if errors.Is(err, application.ErrSessionExpired) || errors.Is(err, zentao.ErrSessionExpired) {
		return sessionMessage
	}
	if errors.Is(err, zentao.ErrLoginFailed) || errors.Is(err, zentao.ErrMissingCredentials) {
		return loginMessage
	}
	if errors.Is(err, zentao.ErrInvalidLoginChallenge) {
		return loginChallengeMessage
	}
	if errors.Is(err, zentao.ErrInvalidLoginResponse) {
		return invalidLoginResponseMessage
	}
	if errors.Is(err, application.ErrInvalidSettings) {
		return settingsMessage
	}
	if errors.Is(err, zentao.ErrInvalidEdition) {
		return invalidEditionMessage
	}
	if errors.Is(err, zentao.ErrEditionDetectionFailed) {
		return editionDetectionMessage
	}
	if errors.Is(err, zentao.ErrInvalidBaseURL) {
		return baseURLMessage
	}
	if errors.Is(err, zentao.ErrResponseTooLarge) {
		return responseSizeMessage
	}
	if errors.Is(err, application.ErrSnapshotTooLarge) || errors.Is(err, zentao.ErrSnapshotTooLarge) {
		return snapshotTooLargeMessage
	}
	if errors.Is(err, application.ErrStateSave) {
		return stateSaveMessage
	}
	// 操作类失败先于通用解析提示：这两种的出路不是「稍后重试」。
	if errors.Is(err, zentao.ErrActionLinkRequired) {
		return actionLinkRequiredMessage
	}
	if errors.Is(err, zentao.ErrActionFormNotFound) {
		return actionFormMissingMessage
	}
	// 按编号打开的事项不存在或无权限：出路不是「稍后重试」，先于解析提示。
	if errors.Is(err, zentao.ErrItemNotFound) {
		return itemNotFoundMessage
	}
	if errors.Is(err, errCommentAttachment) {
		return commentAttachmentMessage
	}
	if errors.Is(err, application.ErrCommentFilesUnsupported) {
		return commentFilesMessage
	}
	if isParseFailure(err) {
		return parseMessage
	}
	return networkMessage
}

// isParseFailure 判定解析类失败。判定依据是哨兵错误而不是错误文本：
// 文案随时会改，判定不该跟着改。
func isParseFailure(err error) bool {
	if errors.Is(err, zentao.ErrParse) {
		return true
	}
	return errors.Is(err, zentao.ErrUnexpectedStructure) ||
		errors.Is(err, zentao.ErrIncompletePage) ||
		errors.Is(err, zentao.ErrInvalidDetailURL) ||
		errors.Is(err, zentao.ErrDuplicateItemID) ||
		errors.Is(err, zentao.ErrInvalidPagination) ||
		errors.Is(err, zentao.ErrConflictingDuplicate) ||
		errors.Is(err, zentao.ErrPageLimitExceeded) ||
		errors.Is(err, zentao.ErrActionFormNotFound) ||
		errors.Is(err, zentao.ErrActionFormTarget)
}
