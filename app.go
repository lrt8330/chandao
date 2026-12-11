// Command chandao is the NSGo desktop app for Zentao assigned work.
package main

import (
	"log"
	"os"

	"chandao/zentaotray/internal/infrastructure/appdir"
	"chandao/zentaotray/internal/ui"
	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/updater"
)

const (
	mainWindowKey = "workbench"
	trayTooltip   = "禅道助手"
)

func main() {
	if runWatchdogIfRequested(os.Args[1:]) {
		return
	}
	if isMCPMode() {
		runMCPMode()
		return
	}
	// 设置页换过数据目录时，先把系统默认目录里缺的文件补过去：第一次在新
	// 目录启动也能看到旧的日志、运行记录与项目配置。失败只记一行，不挡启动。
	if err := appdir.MigrateDefaults(); err != nil {
		log.Printf("禅道助手：%v", err)
	}
	nsgo.Run(App)
}

// appDataDir 是应用数据目录：优先用户在设置里选定的目录（或环境变量
// CHANDAO_DATA_DIR），读不到配置时退回 NSGo 的默认目录。
func appDataDir(cx *core.Scope) string {
	if dir, err := appdir.DataDir(); err == nil && dir != "" {
		return dir
	}
	return cx.DataDir()
}

// App mounts the workbench in the main desktop window. Runtime owns the
// session and application lifecycle; this scope owns the window and UI signals.
func App(cx *core.Scope) {
	startWatchdog(appDataDir(cx))
	// 反馈提示走独立置顶小窗：主窗口内的浮层会被别的程序和应用自己的
	// 置顶面板盖住。注销放在退出时，避免残留指针。
	toasts := ui.NewToastWindow(cx)
	ui.SetFeedbackWindow(toasts)
	cx.Cleanup(func() { ui.SetFeedbackWindow(nil) })
	mountWorkbench(cx)
}

func mountWorkbench(cx *core.Scope) *workbenchRuntime {
	desktop.SetShutdownMode(cx, desktop.ShutdownOnExplicit)
	dataDir := appDataDir(cx)
	baseURL := resolveZentaoBaseURL(dataDir)
	data := core.NewSignalFunc(cx, ui.WorkbenchData{
		BaseURL:              baseURL,
		Edition:              resolveZentaoEdition(dataDir),
		NeedsLogin:           true,
		PollSeconds:          60,
		NotificationsEnabled: true,
		PopupSeconds:         8,
		StartupLaunch:        true,
		ReadOnly:             instanceReadOnly(dataDir, baseURL),
	}, nil)
	selectedKey := core.NewSignal(cx, "")

	var window *desktop.Window
	showWindow := func() {
		if window != nil {
			window.Show()
			window.Focus()
		}
	}
	runtime := newWorkbenchRuntime(cx, data, selectedKey, showWindow)
	workbench := func(windowCx *core.Scope) core.Node {
		// 账号决定历史库与报表窗体：切换账号时重建整棵工作台，旧账号的
		// 记录、选择与待确认操作随旧作用域一起失效。
		return ui.WindowChrome(windowCx, trayTooltip, core.Dynamic(func(viewCx *core.Scope) core.Node {
			session := runtime.viewSession.Get()
			props := ui.WorkbenchProps{
				DataFunc:                 data.Get,
				SelectedKey:              selectedKey,
				FocusItem:                runtime.focusedItem.Get,
				OnLogin:                  runtime.login,
				OnBaseURL:                runtime.setBaseURL,
				OnEdition:                runtime.setEdition,
				OnRefresh:                runtime.refresh,
				OnLoadPage:               runtime.loadPage,
				OnLoadAll:                runtime.loadAllItems,
				OnSettings:               runtime.updateSettings,
				OnReadOnly:               runtime.setReadOnly,
				OnOpenURL:                runtime.openURL,
				OnLoadReviewItems:        runtime.loadReviewItems,
				OnLoadMyDashboard:        runtime.loadDashboard,
				OnLoadMyListView:         runtime.loadMyListView,
				OnOpenItemByID:           runtime.openItemByID,
				OpenedItems:              runtime.openedItemsView,
				OnRunItemAction:          runtime.runItemAction,
				OnRunItemActionWithFiles: runtime.runItemActionWithFiles,
				OnLoadItemActionForm:     runtime.loadItemActionForm,
				OnLoadCreateScopes:       runtime.loadCreateScopes,
				OnLoadCreateForm:         runtime.loadCreateForm,
				OnCreateItem:             runtime.createItem,
				OnLoadBatchForm:          runtime.loadBatchForm,
				OnRunBatchAction:         runtime.runBatchAction,
				OnAddItemComment:         runtime.addItemComment,
				OnEditItemComment:        runtime.editItemComment,
				OnDispatchAgent:          runtime.dispatchAgent,
				OnAgentSettings:          runtime.updateAgentSettings,
				OnCLISettings:            runtime.updateCLISettings,
				OnSidebarProjects:        runtime.updateSidebarProjects,
				OnTestCLI:                runtime.testCLI,
				Flow: ui.FlowHandlers{
					Start:              runtime.startFlow,
					Approve:            runtime.approveFlow,
					Reinvestigate:      runtime.reinvestigateFlow,
					Reject:             runtime.rejectFlow,
					Continue:           runtime.continueFlow,
					Execute:            runtime.executeFlow,
					AutoRepair:         runtime.autoRepairFlow,
					Accept:             runtime.acceptFlow,
					AcceptWithResults:  runtime.acceptFlowWithResults,
					Abandon:            runtime.abandonFlow,
					Stop:               runtime.stopFlow,
					Comment:            runtime.commentFlow,
					Finish:             runtime.finishFlow,
					Analyze:            runtime.analyzeFlows,
					SaveKnowledge:      runtime.saveFlowKnowledge,
					LoadKnowledge:      runtime.loadKnowledge,
					SaveKnowledgeEntry: runtime.saveKnowledgeEntry,
					SetKnowledgeStatus: runtime.setKnowledgeStatus,
					KnowledgeProjects: func() []string {
						configs := runtime.flowProjects()
						projects := make([]string, 0, len(configs))
						for _, config := range configs {
							projects = append(projects, config.Name)
						}
						return projects
					},
					Timeline:     runtime.flowTimeline,
					File:         runtime.flowFile,
					OpenDir:      runtime.openFlowDir,
					Projects:     runtime.flowProjects,
					SaveProjects: runtime.saveFlowProjects,
				},
				OnAutoStart:         runtime.updateAutoStart,
				OnImportAgentResult: runtime.importAgentResult,
				OnWriteBackComment:  runtime.writeBackComment,
				OnAgentRunDetail:    runtime.agentRunDetail,
				OnFocusAgentRunItem: func(itemKey string) { selectedKey.Set(itemKey) },
				OnExportItem:        runtime.exportItem,
				OnLoadItemDetail:    runtime.loadItemDetail,
				OnLoadImage:         runtime.loadImage,
				OnLoadLogs:          runtime.loadLogs,
			}
			var view core.Node
			viewCx.Untrack(func() {
				if session != nil {
					props.NotifyHistory = session.history
				}
				view = ui.Workbench(viewCx, props)
			})
			return view
		}), ui.WindowSubtitle)
	}

	// WindowClosing has no Forced flag in NSGo v0.3.4. QuitRequest does, so
	// remember a system shutdown before any later close event reaches the window.
	allowWindowClose := false
	desktop.OnQuitRequest(cx, func(request *desktop.QuitRequest) {
		if request.Forced() {
			allowWindowClose = true
		}
	})

	window = desktop.OpenWindow(cx, desktop.WindowOptions{
		Key: mainWindowKey, Title: trayTooltip, Width: 1200, Height: 900,
	}, workbench)
	if window == nil {
		// Platforms without independent windows use their one main surface.
		cx.SetMainView(workbench)
	} else {
		desktop.SetMainWindow(cx, window)
		window.OnClosing(cx, func(closing *desktop.WindowClosing) {
			if allowWindowClose {
				return
			}
			closing.Cancel()
			window.Hide()
		})
		window.Show()
	}

	desktop.NewTray(cx, workbenchTrayOptions(showWindow, func() []desktop.MenuItem {
		return buildTrayMenu(data.Get(), showWindow, runtime.refresh, runtime.updateSettings, func() {
			// 手动检查更新；启动后与之后每隔一段时间的后台检查由 WinSparkle
			// 自己调度（nsgo.yaml 的 updates.automatic），这里不用再催。
			updater.Check(cx)
		}, func() {
			desktop.RequestQuit(cx)
		})
	}))
	runtime.start()
	return runtime
}

func workbenchTrayOptions(showWindow func(), menu func() []desktop.MenuItem) desktop.TrayOptions {
	return desktop.TrayOptions{
		Icon:    trayIcon,
		Title:   trayTooltip,
		Tooltip: trayTooltip,
		OnClick: showWindow,
		Menu:    menu,
	}
}

func buildTrayMenu(data ui.WorkbenchData, showWindow, refresh func(), updateSettings func(int, bool, int), checkUpdates, quit func()) []desktop.MenuItem {
	return []desktop.MenuItem{
		{Label: "打开工作台", OnSelect: showWindow},
		{Label: "立即刷新", Disabled: data.Loading || data.NeedsLogin, OnSelect: refresh},
		{Separator: true},
		{
			Label:     "消息弹窗",
			Checkable: true,
			Checked:   data.NotificationsEnabled,
			OnSelect: func() {
				updateSettings(data.PollSeconds, !data.NotificationsEnabled, data.PopupSeconds)
			},
		},
		// 手动检查更新（updater.Check）：有新版本时提示，没有就说已是最新；
		// 开发构建、没配 updates 的构建说明这一种不检查更新。
		{Label: "检查更新…", OnSelect: checkUpdates},
		{Label: "退出", OnSelect: quit},
	}
}
