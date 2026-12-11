package ui

import (
	"time"

	"chandao/zentaotray/internal/application"
	"chandao/zentaotray/internal/domain"
	"chandao/zentaotray/internal/infrastructure/agentflow"
	"chandao/zentaotray/internal/infrastructure/notifyhistory"

	"github.com/nsgo-dev/nsgo/core"
)

// WorkbenchData is the presentation snapshot supplied by the application layer.
type WorkbenchData struct {
	BaseURL      string
	Edition      string
	Account      string
	NeedsLogin   bool
	Connected    bool
	Loading      bool
	LastSuccess  time.Time
	ErrorMessage string
	Items        []domain.Item
	// LocalItems 是本机基线里留存的全部事项（列表顺序）。按页模式下 Items 只是
	// 服务器当前页；基线里已不在当前指派中的记录归「其它」分类，从这里取。
	LocalItems  []domain.Item
	Totals      map[domain.ItemType]int
	Total       int
	Page        int
	PageSize    int
	PageLoading bool
	// PageReload 在手动刷新成功后加一，提醒按页列表重新取当前这一页。
	PageReload int
	// AllItems/AllLoaded/AllLoading/AllError 承载按页模式下的全量筛选集：
	// 项目概览与搜索必须覆盖全部未完成指派，而不是只覆盖当前已加载页。
	AllItems             []domain.Item
	AllLoaded            bool
	AllLoading           bool
	AllError             string
	Changes              []domain.Change
	PollSeconds          int
	NotificationsEnabled bool
	PopupSeconds         int
	// SyncMode 是本次登录固定下来的数据通道：api / hybrid / web；空串表示尚未探测。
	SyncMode string
	Agent    application.AgentSettings
	// CLI 是「处理流程」用到的 CLI 配置；默认关闭。
	CLI application.CLISettings
	// Sidebar 是左侧导航栏的个性化设置：标识了显示哪些项目。
	Sidebar application.SidebarSettings
	// Flows 是处理流程的记录（按更新时间倒序）。
	Flows []agentflow.Record
	// StartupLaunch 开机启动（读取系统实际生效状态）。
	StartupLaunch bool
	// ReadOnly 是当前禅道的只读开关（按禅道服务器保存）：只读时界面不给出
	// 禅道操作、备注这些写入口，也不给「生成方案」的入口。
	ReadOnly bool
	// AgentRuns 最近的智能体运行记录（时间倒序，至多 20 条）。
	AgentRuns []AgentRunView
}

// AgentRunView 是智能体运行记录的界面视图。
type AgentRunView struct {
	Dir        string
	ItemKey    string
	ItemType   string
	ItemID     string
	Suggest    string
	Status     string // launched / injected / degraded / done / timeout / abandoned
	Completion string
	Message    string
	StartedAt  time.Time
	FinishedAt time.Time
}

// AgentRunDetailView 是一条运行的完整记录：事件时间线 + 回报全文。
type AgentRunDetailView struct {
	Events   []AgentRunEventView
	Result   string
	Suggest  string
	ItemType string
	ItemID   string
}

// AgentRunEventView 是事件时间线里的一行。
type AgentRunEventView struct {
	Time    time.Time
	Type    string
	Message string
}

// LogEntryView 是一条可展示的日志：应用/看护日志行或崩溃报告。
type LogEntryView struct {
	Time    string
	Level   string
	Source  string
	Message string
}

// ItemActionRunner 对一条事项执行禅道操作；done 在 UI 线程收到人类可读的
// 错误（成功为空串）。fields 是用户在操作表单里改过的字段，空表示按禅道页面
// 默认值执行；pagePath 是详情页操作栏里该操作的链接；submit 是点中的提交
// 按钮在操作表单 Submits 里的 Status（如需求变更的「保存暂不提交」），空表示
// 主按钮。
type ItemActionRunner func(item domain.Item, action string, fields map[string][]string, pagePath, submit string, done func(errorMessage string))

// ItemActionFilesRunner 与 ItemActionRunner 相同，另外带操作表单附件栏里的
// 附件（系统文件框里选的或粘贴进来的文件，尚未读取）。没配这个回调时操作
// 表单里不给附件入口。
type ItemActionFilesRunner func(item domain.Item, action string, fields map[string][]string, files []core.File, pagePath, submit string, done func(errorMessage string))

// FlowHandlers 是处理流程的运行时回调。key 是流程编号（agentflow.Record 的
// Key）；done 都在界面线程收到给用户看的原因（完成为空）。
type FlowHandlers struct {
	// Start 从一条事项发起处理流程：只读地梳理，停在方案待确认。
	Start func(item domain.Item, done func(errorMessage string))
	// Approve 批准人改过的方案，接着做基线验证、执行与整体验证。
	Approve func(key string, plan agentflow.Plan, done func(errorMessage string))
	// Reinvestigate 带着意见重新梳理。
	Reinvestigate func(key, feedback string, done func(errorMessage string))
	// Reject 驳回方案，流程结束。
	Reject func(key, reason string, done func(errorMessage string))
	// Continue 是基线验证没过时带着已知失败继续。
	Continue func(key string, done func(errorMessage string))
	// Execute 重试失败的那一步，或带着意见重做。
	Execute func(key, feedback string, done func(errorMessage string))
	// AutoRepair 基于验证失败证据有限次数地自动修复，未取得进展时停下来等人。
	AutoRepair func(key string, done func(errorMessage string))
	// Accept 是兼容旧调用方的结果接受回调；新界面优先使用 AcceptWithResults。
	Accept func(key string, done func(errorMessage string))
	// AcceptWithResults 接收人对每条验收标准的判定与证据后进入写回待定。
	AcceptWithResults func(key string, results []agentflow.AcceptanceResult, done func(errorMessage string))
	// Abandon 放弃流程；改动留在工作目录里。
	Abandon func(key, reason string, done func(errorMessage string))
	// Stop 停掉正在推进的流程。
	Stop func(key string)
	// Comment 把人改好的备注写进禅道。
	Comment func(key, comment string, done func(errorMessage string))
	// Finish 结束流程并归档。
	Finish func(key string, done func(errorMessage string))
	// Analyze 对选中的多条流程做只读归纳，返回业务共性、风险和下一步建议。
	Analyze            func(keys []string, done func(result, errorMessage string))
	SaveKnowledge      func(project, title, content string, sourceKeys []string, done func(errorMessage string))
	LoadKnowledge      func(done func(entries []agentflow.KnowledgeEntry, errorMessage string))
	SaveKnowledgeEntry func(entry agentflow.KnowledgeEntry, done func(errorMessage string))
	SetKnowledgeStatus func(id, status string, done func(errorMessage string))
	KnowledgeProjects  func() []string
	// Timeline 读一条流程的事件流；File 读记录目录里的一个文件（差异、输出、
	// 提示词、验证结果）。
	Timeline func(key string, done func(events []agentflow.Event, errorMessage string))
	File     func(key, rel string, done func(content, errorMessage string))
	// OpenDir 在资源管理器里打开记录目录。
	OpenDir func(key string)
	// Projects 读项目根路径下各项目的处理配置，供设置页「项目处理配置」表
	// 回显；SaveProjects 把表格写回各项目目录，返回错误文案（成功为空）。
	Projects     func() []application.FlowProjectConfig
	SaveProjects func([]application.FlowProjectConfig) string
}

// WorkbenchProps connects the workbench to application and platform actions.
type WorkbenchProps struct {
	Data        WorkbenchData
	DataFunc    func() WorkbenchData
	SelectedKey *core.Signal[string]
	// FocusItem 是消息弹窗点击时带过来的事项。它可能不在当前列表页里
	// （翻到别的页、只在 /my 工作台、或重启后补弹的待确认提醒），
	// 详情按 SelectedKey 找不到事项时用它兜底。
	FocusItem  func() domain.Item
	OnRefresh  func()
	OnLoadPage func(kind domain.ItemType, page, pageSize int, done func(items []domain.Item, total int, errMessage string))
	// OnLoadAll 在按页模式下按需拉取全部未完成指派，供项目/搜索跨页筛选。
	OnLoadAll  func()
	OnOpenURL  func(string)
	OnLogin    func(account, password string)
	OnBaseURL  func(baseURL string, done func(errorMessage string))
	OnEdition  func(edition string, done func(errorMessage string))
	OnSettings func(pollSeconds int, notificationsEnabled bool, popupSeconds int)
	// OnReadOnly 切换当前禅道的只读模式：立即生效，按禅道服务器记住；done 收到
	// 错误说明（成功为空串）。
	OnReadOnly func(readOnly bool, done func(errorMessage string))
	// 右侧内容区按左侧导航切换：「全部指派 / 本轮变化 / 其它 / 项目」是指派
	// 列表的不同范围，另外三页的数据由下面三个回调读取；回调为空时导航栏
	// 里不出现对应的入口。
	// OnLoadReviewItems 读取「待我评审」：等我评审的需求。
	OnLoadReviewItems func(done func([]domain.Item, string))
	// OnLoadMyDashboard 读取「我的」概览；OnLoadMyListView 读取「我的」页的某一张
	// 地盘列表（我的任务、我创建的任务、需要我确认的 Bug……），读哪一张由
	// domain.MyListView 指定。两个回调都配了，左侧导航里才出现「我的」。
	OnLoadMyDashboard func(done func(domain.MyDashboard, string))
	OnLoadMyListView  func(view domain.MyListView, done func([]domain.Item, string))
	// OnOpenItemByID 按类型和编号打开一条不在已加载列表里的事项：搜索框里
	// 写的是 bug:108 这类精确编号、而列表里没有它时，从空状态直接打开。
	// done 在 UI 线程带回事项（标题、状态码、地址取自详情页）或错误文案。
	OnOpenItemByID func(itemType domain.ItemType, id string, done func(domain.Item, string))
	// OpenedItems 是本次会话里按编号打开的事项。它们不在列表里，但详情
	// 与操作按它们最近一次读到的状态走，操作复核的基线里要有它们。
	OpenedItems func() []domain.Item
	// OnRunItemAction 对一条事项执行生命周期操作，见 ItemActionRunner。
	OnRunItemAction ItemActionRunner
	// OnRunItemActionWithFiles 带附件执行操作（操作表单的附件栏），见
	// ItemActionFilesRunner。
	OnRunItemActionWithFiles ItemActionFilesRunner
	// OnLoadItemActionForm 读取操作页字段（解决方案、备注、工时等）；pagePath
	// 是详情页操作栏里该操作的链接，为空时由网关按版本规则拼。
	OnLoadItemActionForm func(item domain.Item, action, pagePath string, done func(form domain.ActionForm, errorMessage string))
	// OnAddItemComment 在事项详情页追加一条备注，可带附件。files 是用户在
	// 系统文件框里选的文件（尚未读取）；文字与附件不能都为空。
	OnAddItemComment func(item domain.Item, comment string, files []core.File, done func(errorMessage string))
	// OnEditItemComment 修改一条自己写的备注：actionID 是详情页指出的可修改
	// 备注（禅道只允许改事项最后一条记录上、自己写的）；done 收到错误说明
	// （成功为空串）。没配时详情里不给修改入口。
	OnEditItemComment func(item domain.Item, actionID, comment string, done func(errorMessage string))
	// 新建任务、需求、Bug 的三个回调，三个都配了工具栏上才有「新建」：
	// OnLoadCreateScopes 读取某种对象能建在哪些范围里（任务的执行、需求与
	// Bug 的产品）；OnLoadCreateForm 读取该范围下禅道新建页的字段；
	// OnCreateItem 提交新建表单，done 在 UI 线程带回新事项（标题、状态取自
	// 详情页）或错误文案。button 是点中的提交按钮（需求「存为草稿」是
	// draft，空表示主按钮）；files 是表单附件栏里选的或粘贴的文件。createCtx
	// 是新建的来路（从 Bug、需求来，或复制，见 domain.CreateContext），零值
	// 是普通新建。
	OnLoadCreateScopes func(kind domain.ItemType, done func(scopes []domain.CreateScope, errorMessage string))
	OnLoadCreateForm   func(kind domain.ItemType, scopeID string, createCtx domain.CreateContext, done func(form domain.ActionForm, errorMessage string))
	OnCreateItem       func(kind domain.ItemType, scopeID string, createCtx domain.CreateContext, fields map[string][]string, files []core.File, button string, done func(item domain.Item, errorMessage string))
	// 列表里多选后的批量操作，两个回调都配了才有多选：OnLoadBatchForm 读勾选
	// 的第一条事项上该操作对应的单条表单（禅道的批量接口没有自己的表单页，
	// 指派给谁、解决方案这些选项照单条表单给的来）；OnRunBatchAction 一次提交
	// 勾选的同类事项，action 是 domain.Batch* 之一，params 是操作的参数
	// （assignedTo、resolution / resolvedBuild、result / reason），done 在 UI
	// 线程带回 BatchOutcome。
	OnLoadBatchForm  func(item domain.Item, action string, done func(form domain.ActionForm, errorMessage string))
	OnRunBatchAction func(items []domain.Item, action string, params map[string]string, done func(BatchOutcome))
	OnExportItem     func(item domain.Item, done func(detail domain.ItemDetail, errorMessage string))
	// OnLoadItemDetail loads the full Zentao detail body for an item panel.
	OnLoadItemDetail func(item domain.Item, done func(detail domain.ItemDetail, errorMessage string))
	// OnLoadImage downloads a session-protected Zentao image for display.
	OnLoadImage func(url string, done func(data []byte, errorMessage string))
	// OnLoadLogs reads recent application, watchdog and crash log entries.
	OnLoadLogs func(done func([]LogEntryView, string))
	// OnDispatchAgent 把事项交给桌面智能体处理；done 收到给用户看的说明。
	OnDispatchAgent func(item domain.Item, done func(message string))
	// OnAgentSettings 保存「交给桌面智能体」的配置。
	OnAgentSettings func(agent application.AgentSettings)
	// OnCLISettings 保存「CLI 自动处理」的配置。
	OnCLISettings func(cli application.CLISettings)
	// OnSidebarProjects 保存「在导航栏显示的项目」标识（即 Save 后的 Projects）。
	OnSidebarProjects func(projects []string)
	// OnTestCLI 用草稿配置试跑一次 CLI；done 收到输出或错误说明。
	OnTestCLI func(cli application.CLISettings, done func(output string, errMessage string))
	// Flow 是处理流程的回调。Start 为空时详情里没有「生成方案」的入口，导航
	// 里也没有「处理流程」。
	Flow FlowHandlers
	// OnImportAgentResult 从剪贴板导入最近一次运行的回报；done 收到提示。
	OnImportAgentResult func(done func(message string))
	// OnWriteBackComment 把最近一次运行的回报写回对应禅道事项备注。
	OnWriteBackComment func(done func(message string))
	// OnAgentRunDetail 读取一条运行的完整记录（事件时间线 + 回报全文）。
	OnAgentRunDetail func(dir string, done func(detail AgentRunDetailView, errMessage string))
	// OnFocusAgentRunItem 打开对应事项（选中并滚动到详情）。
	OnFocusAgentRunItem func(itemKey string)
	// OnAutoStart 切换开机启动；立即生效。
	OnAutoStart   func(enabled bool)
	NotifyHistory *notifyhistory.Store
}

// BatchOutcome 是一次批量操作的结果。Message 为空表示全部处理了。禅道的批量
// 接口能处理的先处理、其余的跳过：Skipped 为真时能处理的已经处理了，
// Message 里是禅道说明的没处理哪些——不是整批没接受，别让用户整批重做。
type BatchOutcome struct {
	Message string
	Skipped bool
}

func (props WorkbenchProps) data() WorkbenchData {
	if props.DataFunc != nil {
		return props.DataFunc()
	}
	return props.Data
}
