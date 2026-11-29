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
	Account              string
	NeedsLogin           bool
	Connected            bool
	Loading              bool
	LastSuccess          time.Time
	ErrorMessage         string
	Items                []domain.Item
	Totals               map[domain.ItemType]int
	Total                int
	Page                 int
	PageSize             int
	PageLoading          bool
	Changes              []domain.Change
	PollSeconds          int
	NotificationsEnabled bool
	PopupSeconds         int
	// SyncMode 是本次登录固定下来的数据通道：api / web；空串表示尚未探测。
	SyncMode string
	Agent    application.AgentSettings
	// StartupLaunch 开机启动（读取系统实际生效状态）。
	StartupLaunch bool
}

// WorkbenchProps connects the workbench to application and platform actions.
type WorkbenchProps struct {
	Data         WorkbenchData
	DataFunc     func() WorkbenchData
	SelectedKey  *core.Signal[string]
	OnRefresh    func()
	OnLoadPage   func(kind domain.ItemType, page, pageSize int, done func(items []domain.Item, total int, errMessage string))
	OnOpenURL    func(string)
	OnLogin      func(account, password string)
	OnSettings   func(pollSeconds int, notificationsEnabled bool, popupSeconds int)
	OnOpenReport func()
	// OnRunItemAction 对一条事项执行生命周期操作；done 在 UI 线程收到
	// 人类可读的错误（成功为空串）。
	OnRunItemAction func(item domain.Item, action string, done func(errorMessage string))
	OnExportItem    func(item domain.Item, done func(detail domain.ItemDetail, errorMessage string))
	// OnDispatchAgent 把事项交给桌面智能体处理；done 收到给用户看的说明。
	OnDispatchAgent func(item domain.Item, done func(message string))
	// OnAgentSettings 保存「交给桌面智能体」的配置。
	OnAgentSettings func(agent application.AgentSettings)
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
