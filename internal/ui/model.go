package ui

import (
	"time"

	"chandao/zentaotray/internal/application"
	"chandao/zentaotray/internal/infrastructure/notifyhistory"

	"chandao/zentaotray/internal/domain"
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
	// CLI 是「CLI 自动处理」配置；默认关闭。
	CLI application.CLISettings
	// Sidebar 是左侧导航栏的个性化设置：标识了显示哪些项目。
	Sidebar application.SidebarSettings
	// CLIFlows 是 CLI 自动处理记录（按更新时间倒序）。
	CLIFlows []CLIFlowView
	// StartupLaunch 开机启动（读取系统实际生效状态）。
	StartupLaunch bool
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

// CLIFlowView 是一条 CLI 自动处理记录（界面展示用）。
type CLIFlowView struct {
	ItemKey    string
	Title      string
	Project    string
	Stage      string
	StageLabel string
	Complexity string
	Plan       string
	Result     string
	Review     string
	Attempts   int
	Error      string
	UpdatedAt  time.Time
}

// AwaitingApproval 表示方案已出、等人工批准。
func (v CLIFlowView) AwaitingApproval() bool { return v.Stage == "plan_review" }

// CLIFlowDetailView 是一条流程最近一次运行的每步命令与输出。
type CLIFlowDetailView struct {
	Dir   string
	RunID string
	Steps []CLIStepView
}

// CLIStepView 是流程里的一步（分诊/执行/重做/审核）。
type CLIStepView struct {
	Label     string
	Command   string
	Output    string
	Truncated bool
}

// LogEntryView 是一条可展示的日志：应用/看护日志行或崩溃报告。
type LogEntryView struct {
	Time    string
	Level   string
	Source  string
	Message string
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
	// 右侧内容区按左侧导航切换：「全部指派 / 本轮变化 / 其它 / 项目」是指派
	// 列表的不同范围，另外三页的数据由下面三个回调读取；回调为空时导航栏
	// 里不出现对应的入口。
	// OnLoadReviewItems 读取「待我评审」：等我评审的需求。
	OnLoadReviewItems func(done func([]domain.Item, string))
	// OnLoadMyDashboard 读取「我的」概览；OnLoadMyDashboardItems 读取「我的」
	// 里某一类的列表（我的任务 / 研发需求 / Bug）。
	OnLoadMyDashboard      func(done func(domain.MyDashboard, string))
	OnLoadMyDashboardItems func(kind domain.ItemType, done func([]domain.Item, string))
	// OnLoadCreatedBugs 读取「我创建的 Bug」：禅道地盘「贡献 → Bug」那份列表，
	// 是「我的」页的同名页签；回调为空时不出这一页签。
	OnLoadCreatedBugs func(done func([]domain.Item, string))
	// OnOpenItemByID 按类型和编号打开一条不在已加载列表里的事项：搜索框里
	// 写的是 bug:108 这类精确编号、而列表里没有它时，从空状态直接打开。
	// done 在 UI 线程带回事项（标题、状态码、地址取自详情页）或错误文案。
	OnOpenItemByID func(itemType domain.ItemType, id string, done func(domain.Item, string))
	// OpenedItems 是本次会话里按编号打开的事项。它们不在列表里，但详情
	// 与操作按它们最近一次读到的状态走，操作复核的基线里要有它们。
	OpenedItems func() []domain.Item
	// OnRunItemAction 对一条事项执行生命周期操作；done 在 UI 线程收到
	// 人类可读的错误（成功为空串）。fields 是用户在操作表单里改过的字段，
	// 空表示按禅道页面默认值执行；pagePath 是详情页操作栏里该操作的链接。
	OnRunItemAction func(item domain.Item, action string, fields map[string][]string, pagePath string, done func(errorMessage string))
	// OnLoadItemActionForm 读取操作页字段（解决方案、备注、工时等）；pagePath
	// 是详情页操作栏里该操作的链接，为空时由网关按版本规则拼。
	OnLoadItemActionForm func(item domain.Item, action, pagePath string, done func(form domain.ActionForm, errorMessage string))
	// OnAddItemComment 在事项详情页追加一条备注，可带附件。files 是用户在
	// 系统文件框里选的文件（尚未读取）；文字与附件不能都为空。
	OnAddItemComment func(item domain.Item, comment string, files []core.File, done func(errorMessage string))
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
	// OnStartCLIFlow 把一条事项交给 CLI 流程（分诊→执行/出方案→审核→写回）。
	OnStartCLIFlow func(item domain.Item)
	// OnApproveCLIFlow 批准待审方案并继续执行；参数是事项 key。
	OnApproveCLIFlow func(itemKey string)
	// OnRejectCLIFlow 驳回待审方案。
	OnRejectCLIFlow func(itemKey string)
	// OnRetryCLIFlow 重新跑一条失败记录。
	OnRetryCLIFlow func(itemKey string)
	// OnCLIFlowDetail 读取一条流程最近一次运行的命令与输出。
	OnCLIFlowDetail func(itemKey string, done func(detail CLIFlowDetailView, errMessage string))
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

func (props WorkbenchProps) data() WorkbenchData {
	if props.DataFunc != nil {
		return props.DataFunc()
	}
	return props.Data
}
