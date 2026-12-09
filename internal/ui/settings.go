package ui

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"chandao/zentaotray/internal/application"
	"chandao/zentaotray/internal/infrastructure/agentcli"
	"chandao/zentaotray/internal/infrastructure/appdir"
	"chandao/zentaotray/internal/infrastructure/zentao"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

const (
	minPollSeconds   = 30
	maxPollSeconds   = 300
	maxPopupSeconds  = 60
	pollErrorText    = "轮询间隔必须是 30 到 300 之间的整数"
	popupErrorText   = "消息弹窗保留时间必须是 0 到 60 之间的整数"
	baseURLErrorText = "请输入有效的禅道服务地址。"
	agentErrorText   = "智能体客户端只能是 zcode 或 qoder；超时必须是 1 到 240 分钟"
	cliErrorText     = "CLI 配置不完整：请选择 CLI，超时 1-240 分钟"
)

// sendKeyText 空发送键按 enter 展示。
func sendKeyText(key string) string {
	if strings.ToLower(strings.TrimSpace(key)) == "ctrl+enter" {
		return "ctrl+enter"
	}
	return "enter"
}

// modeText 空模式按 manual 展示。
func modeText(mode string) string {
	if strings.ToLower(strings.TrimSpace(mode)) == "auto" {
		return "auto"
	}
	return "manual"
}

func editionValue(raw string) string {
	switch strings.TrimSpace(raw) {
	case zentao.EditionStandard:
		return zentao.EditionStandard
	case zentao.EditionEnterprise:
		return zentao.EditionEnterprise
	default:
		return zentao.EditionAuto
	}
}

func editionText(edition string) string {
	switch editionValue(edition) {
	case zentao.EditionStandard:
		return "普通版"
	case zentao.EditionEnterprise:
		return "企业版"
	default:
		return "自动识别（登录时探测）"
	}
}

func settingsDialog(cx *core.Scope, props WorkbenchProps, open *core.Signal[bool]) core.Node {
	colors := ui.ColorsOf(cx)
	baseURLText := core.NewSignal(cx, props.data().BaseURL)
	baseURLError := core.NewSignal(cx, "")
	edition := core.NewSignal(cx, editionValue(props.data().Edition))
	editionError := core.NewSignal(cx, "")
	pollText := core.NewSignal(cx, strconv.Itoa(props.data().PollSeconds))
	notifications := core.NewSignal(cx, props.data().NotificationsEnabled)
	popupText := core.NewSignal(cx, strconv.Itoa(props.data().PopupSeconds))
	validationError := core.NewSignal(cx, "")
	popupError := core.NewSignal(cx, "")
	agentProjectsDir := core.NewSignal(cx, props.data().Agent.ProjectsDir)
	agentClient := core.NewSignal(cx, props.data().Agent.Client)
	agentExePath := core.NewSignal(cx, props.data().Agent.ExePath)
	agentWindowTitle := core.NewSignal(cx, props.data().Agent.WindowTitle)
	autoStart := core.NewSignal(cx, props.data().StartupLaunch)
	readOnlyError := core.NewSignal(cx, "")
	agentMode := core.NewSignal(cx, modeText(props.data().Agent.Mode))
	agentSendKey := core.NewSignal(cx, sendKeyText(props.data().Agent.SendKey))
	// 未设置过超时（0）按默认 30 分钟展示与保存。
	timeoutText := func(minutes int) string {
		if minutes <= 0 {
			return "30"
		}
		return strconv.Itoa(minutes)
	}
	agentTimeout := core.NewSignal(cx, timeoutText(props.data().Agent.TimeoutMinutes))
	// 处理流程用到的 CLI：草稿态与已保存值分开，保存前可以「试运行」验证。
	cliEnabled := core.NewSignal(cx, props.data().CLI.Enabled)
	cliClientValue := props.data().CLI.Client
	if cliClientValue == "" {
		cliClientValue = "zcode"
	}
	cliClient := core.NewSignal(cx, cliClientValue)
	cliExe := core.NewSignal(cx, props.data().CLI.ExePath)
	cliModel := core.NewSignal(cx, props.data().CLI.Model)
	cliThinking := core.NewSignal(cx, props.data().CLI.Thinking)
	cliContext := core.NewSignal(cx, props.data().CLI.Context)
	cliTimeout := core.NewSignal(cx, timeoutText(props.data().CLI.TimeoutMinutes))
	cliTestOutput := core.NewSignal(cx, "")
	cliTestError := core.NewSignal(cx, "")
	// 数据目录：默认在系统盘（%APPDATA%），C 盘紧张时换到别的盘。改完写
	// 配置文件，重启后由启动流程把旧目录里缺的文件补过去。
	dataDirDraft := core.NewSignal(cx, "")
	dataDirStatus := core.NewSignal(cx, "")
	dataDirError := core.NewSignal(cx, "")
	// applyDataDir 只写配置、不搬文件：搬动在下次启动时做，避免运行中
	// 一边写日志一边复制，也避免把正在用的 SQLite 拷成半个文件。
	applyDataDir := func() {
		dataDirError.Set("")
		dataDirStatus.Set("")
		raw := strings.TrimSpace(dataDirDraft.Get())
		current, _ := appdir.DataDir()
		if raw == "" {
			if err := appdir.SetRoot(""); err != nil {
				dataDirError.Set("恢复默认数据目录失败：" + err.Error())
				return
			}
			dataDirStatus.Set("已恢复默认数据目录，重启应用后生效")
			return
		}
		if !filepath.IsAbs(raw) {
			dataDirError.Set("请填绝对路径，例如 E:/ChandaoData")
			return
		}
		clean := filepath.Clean(raw)
		if clean == filepath.Clean(current) {
			dataDirStatus.Set("当前已经在用这个目录")
			return
		}
		if err := os.MkdirAll(clean, 0o755); err != nil {
			dataDirError.Set("无法创建目录：" + err.Error())
			return
		}
		if err := appdir.SetRoot(clean); err != nil {
			dataDirError.Set("保存失败：" + err.Error())
			return
		}
		dataDirStatus.Set("已保存，重启应用后生效；旧目录里缺的文件会在下次启动时复制过去")
	}
	cliDraft := func() application.CLISettings {
		minutes, err := strconv.Atoi(strings.TrimSpace(cliTimeout.Get()))
		if err != nil || minutes < 1 || minutes > 240 {
			minutes = 30
		}
		return application.CLISettings{
			Enabled:        cliEnabled.Get(),
			Client:         strings.ToLower(strings.TrimSpace(cliClient.Get())),
			ExePath:        strings.TrimSpace(cliExe.Get()),
			Model:          strings.TrimSpace(cliModel.Get()),
			Thinking:       strings.TrimSpace(cliThinking.Get()),
			Context:        strings.TrimSpace(cliContext.Get()),
			TimeoutMinutes: minutes,
		}
	}
	// 项目处理配置：每行三个输入（项目名、代码目录、验证命令），保存时写回
	// 项目根路径下 <项目名>/处理配置.json。表格只是那份文件的编辑器，不另存
	// 状态；行用序号做 key，输入时不会重建输入框。
	type flowRowSignal struct {
		name, repo, verify, brief *core.Signal[string]
	}
	flowRows := map[string]*flowRowSignal{}
	flowOrder := core.NewSignalFunc(cx, []string{}, nil)
	expandedFlow := core.NewSignal(cx, "")
	nextFlowRow := 0
	addFlowRow := func(name, repo, verify, brief string) {
		key := "flow-row-" + strconv.Itoa(nextFlowRow)
		nextFlowRow++
		flowRows[key] = &flowRowSignal{
			name:   core.NewSignal(cx, name),
			repo:   core.NewSignal(cx, repo),
			verify: core.NewSignal(cx, verify),
			brief:  core.NewSignal(cx, brief),
		}
		flowOrder.Set(append(append([]string{}, flowOrder.Get()...), key))
	}
	removeFlowRow := func(key string) {
		next := make([]string, 0, len(flowOrder.Get()))
		for _, k := range flowOrder.Get() {
			if k != key {
				next = append(next, k)
			}
		}
		flowOrder.Set(next)
		delete(flowRows, key)
	}
	draftFlowProjects := func() []application.FlowProjectConfig {
		var list []application.FlowProjectConfig
		for _, key := range flowOrder.Get() {
			row, ok := flowRows[key]
			if !ok {
				continue
			}
			if name := strings.TrimSpace(row.name.Get()); name != "" {
				list = append(list, application.FlowProjectConfig{
					Name:   name,
					Repo:   strings.TrimSpace(row.repo.Get()),
					Verify: strings.TrimSpace(row.verify.Get()),
					Brief:  row.brief.Get(),
				})
			}
		}
		return list
	}
	close := func() { open.Set(false) }
	save := func() {
		seconds, err := strconv.Atoi(strings.TrimSpace(pollText.Get()))
		if err != nil || seconds < minPollSeconds || seconds > maxPollSeconds {
			validationError.Set(pollErrorText)
			return
		}
		popupSeconds, err := strconv.Atoi(strings.TrimSpace(popupText.Get()))
		if err != nil || popupSeconds < 0 || popupSeconds > maxPopupSeconds {
			popupError.Set(popupErrorText)
			return
		}
		timeoutMinutes, err := strconv.Atoi(strings.TrimSpace(agentTimeout.Get()))
		if err != nil || timeoutMinutes < 1 || timeoutMinutes > 240 {
			validationError.Set(agentErrorText)
			return
		}
		client := strings.ToLower(strings.TrimSpace(agentClient.Get()))
		if client != "" && client != "zcode" && client != "qoder" {
			validationError.Set(agentErrorText)
			return
		}
		mode := strings.ToLower(strings.TrimSpace(agentMode.Get()))
		if mode != "manual" && mode != "auto" {
			mode = "manual"
		}
		sendKey := strings.ToLower(strings.TrimSpace(agentSendKey.Get()))
		if sendKey != "ctrl+enter" {
			sendKey = "enter"
		}
		finish := func() {
			// 同一张表服务两件事：代码目录写进 projectPaths（调度用），
			// 代码目录 + 验证命令写进项目目录的 处理配置.json（处理流程用）。
			drafts := draftFlowProjects()
			projectPaths := make(map[string]string, len(drafts))
			for _, config := range drafts {
				if config.Repo != "" {
					projectPaths[config.Name] = config.Repo
				}
			}
			if props.OnSettings != nil {
				props.OnSettings(seconds, notifications.Get(), popupSeconds)
			}
			if draft := cliDraft(); true {
				if draft.Enabled && draft.Client == "" {
					validationError.Set(cliErrorText)
					return
				}
				if err := draft.Validate(); err != nil {
					validationError.Set(cliErrorText)
					return
				}
				if props.OnCLISettings != nil {
					props.OnCLISettings(draft)
				}
			}
			if props.OnAgentSettings != nil {
				props.OnAgentSettings(application.AgentSettings{
					ProjectsDir:    strings.TrimSpace(agentProjectsDir.Get()),
					Client:         client,
					ExePath:        strings.TrimSpace(agentExePath.Get()),
					WindowTitle:    strings.TrimSpace(agentWindowTitle.Get()),
					Mode:           mode,
					SendKey:        sendKey,
					SendEnter:      mode == "auto",
					TimeoutMinutes: timeoutMinutes,
					ProjectPaths:   projectPaths,
				})
			}
			// 项目处理配置写的是项目目录里的文件，失败时留在对话框里让人改。
			if props.Flow.SaveProjects != nil {
				if message := props.Flow.SaveProjects(drafts); message != "" {
					validationError.Set(message)
					return
				}
			}
			close()
		}

		if props.OnBaseURL != nil {
			baseURL := strings.TrimSpace(baseURLText.Get())
			if baseURL == "" {
				baseURLError.Set(baseURLErrorText)
				return
			}
			if baseURL != strings.TrimSpace(props.data().BaseURL) {
				// Switching servers starts a fresh login and resets session-scoped
				// settings, so a successful switch closes the dialog without applying
				// drafts that belonged to the previous server.
				props.OnBaseURL(baseURL, func(message string) {
					if message != "" {
						baseURLError.Set(message)
						return
					}
					close()
				})
				return
			}
		}
		if props.OnEdition != nil && edition.Get() != editionValue(props.data().Edition) {
			// Like a server switch, changing the protocol starts a fresh login. Do
			// not apply drafts that belonged to the previous session.
			props.OnEdition(edition.Get(), func(message string) {
				if message != "" {
					editionError.Set(message)
					return
				}
				close()
			})
			return
		}
		finish()
	}

	wasOpen := false
	cx.Effect(func() {
		shown := open.Get()
		if !shown {
			wasOpen = false
			return
		}
		if wasOpen {
			return
		}
		wasOpen = true
		data := props.data()
		baseURLText.Set(data.BaseURL)
		baseURLError.Set("")
		edition.Set(editionValue(data.Edition))
		editionError.Set("")
		pollText.Set(strconv.Itoa(data.PollSeconds))
		notifications.Set(data.NotificationsEnabled)
		popupText.Set(strconv.Itoa(data.PopupSeconds))
		agentProjectsDir.Set(data.Agent.ProjectsDir)
		agentClient.Set(data.Agent.Client)
		agentExePath.Set(data.Agent.ExePath)
		agentWindowTitle.Set(data.Agent.WindowTitle)
		autoStart.Set(data.StartupLaunch)
		agentMode.Set(modeText(data.Agent.Mode))
		agentSendKey.Set(sendKeyText(data.Agent.SendKey))
		agentTimeout.Set(timeoutText(data.Agent.TimeoutMinutes))
		cliEnabled.Set(data.CLI.Enabled)
		cliClient.Set(defaultCLIClient(data.CLI.Client))
		cliExe.Set(data.CLI.ExePath)
		cliModel.Set(data.CLI.Model)
		cliThinking.Set(data.CLI.Thinking)
		cliContext.Set(data.CLI.Context)
		cliTimeout.Set(timeoutText(data.CLI.TimeoutMinutes))
		// 项目处理配置：代码目录来自「项目代码路径」映射，验证命令来自项目目录
		// 里的 处理配置.json，两边按项目名合并成一行；当前页事项的项目名也列
		// 出来，方便就地补配置。
		for key := range flowRows {
			delete(flowRows, key)
		}
		flowOrder.Set([]string{})
		nextFlowRow = 0
		repos := make(map[string]string, len(data.Agent.ProjectPaths))
		for name, path := range data.Agent.ProjectPaths {
			if name = strings.TrimSpace(name); name != "" {
				repos[name] = strings.TrimSpace(path)
			}
		}
		verifies := map[string]string{}
		briefs := map[string]string{}
		if props.Flow.Projects != nil {
			for _, config := range props.Flow.Projects() {
				name := strings.TrimSpace(config.Name)
				if name == "" {
					continue
				}
				verifies[name] = strings.TrimSpace(config.Verify)
				briefs[name] = config.Brief
				if repos[name] == "" {
					repos[name] = strings.TrimSpace(config.Repo)
				}
			}
		}
		names := make(map[string]struct{}, len(repos)+len(data.Items))
		for name := range repos {
			names[name] = struct{}{}
		}
		for name := range verifies {
			names[name] = struct{}{}
		}
		for _, item := range data.Items {
			if name := projectName(item.Project); name != "" && name != "未分组" {
				names[name] = struct{}{}
			}
		}
		projectList := make([]string, 0, len(names))
		for name := range names {
			projectList = append(projectList, name)
		}
		sort.Strings(projectList)
		for _, name := range projectList {
			addFlowRow(name, repos[name], verifies[name], briefs[name])
		}
		expandedFlow.Set("")
		validationError.Set("")
		popupError.Set("")
		readOnlyError.Set("")
	})

	return ui.Dialog{
		TestID: "settings-dialog", Title: "设置", Description: "调整禅道服务地址、自动刷新、消息弹窗和桌面通知。",
		Open: open.Get,
		OnOpenChange: func(shown bool, _ base.Reason) {
			if !shown {
				close()
			}
		},
		Style: settingsDialogChrome(cx),
		Children: []core.Node{
			ui.ScrollView{
				Style:        ui.FillRest,
				ContentStyle: core.Style{Gap: 12, Padding: core.Edges{Right: 4}},
				Children: []core.Node{
					settingsGroup(cx, []core.Node{
						core.Text{Content: "禅道服务地址", Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Text)},
						ui.Input{
							TestID: "zentao-base-url", Label: "禅道服务地址", Placeholder: "http://192.168.2.225/biz/",
							Value: baseURLText.Get,
							OnChange: func(text string) {
								baseURLText.Set(text)
								if baseURLError.Get() != "" {
									baseURLError.Set("")
								}
							},
							Invalid: func() bool { return baseURLError.Get() != "" },
							Style:   core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)},
						},
						core.Text{Content: "切换地址后会退出当前登录，凭据按服务器分别保存", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
						core.Show{
							// 明文 HTTP 无法防止局域网嗅探：明确提示，而不是默默接受。
							When: func() bool {
								return strings.HasPrefix(strings.ToLower(strings.TrimSpace(baseURLText.Get())), "http://")
							},
							Then: func(cx *core.Scope) core.Node {
								return core.Text{
									TestID:  "base-url-insecure-hint",
									Content: "当前使用明文 HTTP：登录凭据与事项内容在局域网内可能被嗅探，建议改用 https:// 地址。",
									Style:   ui.TypeCaption, StyleFunc: ui.Colored(colors.Warn),
								}
							},
						},
						core.Show{
							When: func() bool { return baseURLError.Get() != "" },
							Then: func(cx *core.Scope) core.Node {
								return settingsError(cx, baseURLError.Get, "base-url-error")
							},
						},
					}),
					settingsGroup(cx, []core.Node{
						core.Text{Content: "禅道版本", Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Text)},
						ui.Tabs[string]{
							Label: "禅道版本", Value: edition.Get,
							OnChange: func(value string) {
								edition.Set(value)
								if editionError.Get() != "" {
									editionError.Set("")
								}
							},
							Options: []ui.Option[string]{
								{Value: zentao.EditionAuto, Label: "自动识别", TestID: "edition-auto"},
								{Value: zentao.EditionStandard, Label: "普通版", TestID: "edition-standard"},
								{Value: zentao.EditionEnterprise, Label: "企业版", TestID: "edition-enterprise"},
							},
						},
						core.Text{Content: "切换版本后会退出当前登录，凭据按服务器分别保存", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
						core.Show{
							When: func() bool { return editionError.Get() != "" },
							Then: func(cx *core.Scope) core.Node {
								return settingsError(cx, editionError.Get, "edition-error")
							},
						},
					}),
					settingsGroup(cx, []core.Node{
						core.Text{Content: "轮询间隔（秒）", Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Text)},
						ui.Input{
							TestID: "poll-seconds", Label: "轮询间隔（秒）", Placeholder: "30–300",
							Value: pollText.Get,
							OnChange: func(text string) {
								pollText.Set(text)
								if validationError.Get() != "" {
									validationError.Set("")
								}
							},
							Invalid: func() bool { return validationError.Get() != "" },
							Style:   core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)},
						},
						core.Text{Content: "每 30–300 秒自动刷新一次", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
						core.Show{
							When: func() bool { return validationError.Get() != "" },
							Then: func(cx *core.Scope) core.Node {
								return settingsError(cx, validationError.Get, "settings-error")
							},
						},
					}),
					settingsGroup(cx, []core.Node{
						core.Text{Content: "消息弹窗保留时间（秒）", Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Text)},
						ui.Input{
							TestID: "popup-seconds", Label: "消息弹窗保留时间（秒）", Placeholder: "0–60",
							Value: popupText.Get,
							OnChange: func(text string) {
								popupText.Set(text)
								if popupError.Get() != "" {
									popupError.Set("")
								}
							},
							Invalid: func() bool { return popupError.Get() != "" },
							Style:   core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)},
						},
						core.Text{Content: "0 表示一直保留（不自动消失，需手动关闭）；鼠标悬停可暂停倒计时", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
						core.Show{
							// 填 0 时把后果说在前面：否则用户会以为弹窗坏了，或者
							// 以为填 0 等于关掉弹窗。
							When: func() bool { return popupIsSticky(popupText.Get()) },
							Then: func(cx *core.Scope) core.Node {
								return core.Text{
									TestID:  "popup-sticky-hint",
									Content: "当前填的是 0：消息弹窗不会自动消失，会一直留在屏幕上直到点关闭。",
									Style:   ui.TypeCaption, StyleFunc: ui.Colored(colors.Warn),
								}
							},
						},
						core.Show{
							When: func() bool { return popupError.Get() != "" },
							Then: func(cx *core.Scope) core.Node {
								return settingsError(cx, popupError.Get, "popup-settings-error")
							},
						},
					}),
					settingsGroup(cx, []core.Node{
						core.Text{Content: "数据通道 / 版本", Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Text)},
						core.Text{ContentFunc: func() string {
							return "禅道版本：" + editionText(props.data().Edition)
						}, TestID: "configured-edition", Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)},
						core.Text{ContentFunc: func() string {
							switch props.data().SyncMode {
							case "api":
								return "REST API（三类指派列表均支持 API 分页）"
							case "hybrid":
								return "API + 网页（按事项类型和分页能力选择）"
							case "web":
								return "网页抓取（API 不可用时自动回退）"
							}
							return "登录时自动探测"
						}, TestID: "sync-mode", Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)},
					}),
					settingsGroup(cx, []core.Node{
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12},
							Children: []core.Node{
								ui.Switch{
									TestID: "autostart-enabled", Label: "开机启动", Checked: autoStart.Get,
									OnChange: func(on bool) {
										autoStart.Set(on)
										if props.OnAutoStart != nil {
											props.OnAutoStart(on)
										}
									},
								},
								core.View{Style: core.Style{Gap: 4, FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}, Children: []core.Node{
									core.Text{Content: "开机启动", Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Text)},
									core.Text{Content: "登录 Windows 后自动运行禅道助手（默认开启，关闭一次即记住）", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
								}},
							},
						},
					}),
					// 只读模式切换后立即生效（不必点保存）：勾选状态读的是工作台数据，
					// 保存失败时开关自己弹回去。
					settingsGroup(cx, []core.Node{
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12},
							Children: []core.Node{
								ui.Switch{
									TestID: "readonly-mode", Label: "只读模式", Checked: func() bool { return props.data().ReadOnly },
									OnChange: func(on bool) {
										readOnlyError.Set("")
										if props.OnReadOnly == nil {
											readOnlyError.Set("当前版本不支持只读开关")
											return
										}
										props.OnReadOnly(on, func(message string) { readOnlyError.Set(message) })
									},
								},
								core.Text{Content: "只读模式", Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Text)},
							},
						},
						core.Text{TestID: "readonly-mode-hint", ContentFunc: func() string {
							if props.data().ReadOnly {
								return "已打开：这个禅道只看不改，不提交禅道操作和备注，也不能发起处理流程。"
							}
							return "打开后这个禅道只看不改：不提交禅道操作和备注，也不能发起处理流程。"
						}, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
						core.Text{Content: "按禅道服务器保存，换账号、重启都生效；切换后立即生效", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
						core.Show{
							When: func() bool { return readOnlyError.Get() != "" },
							Then: func(cx *core.Scope) core.Node {
								return settingsError(cx, readOnlyError.Get, "readonly-error")
							},
						},
					}),
					settingsGroup(cx, []core.Node{
						core.Text{Content: "桌面智能体（ZCode / Qoder）", Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Text)},
						core.Text{Content: "项目根路径下按禅道项目建子目录，每个目录需含 项目说明.md 与 Agent指引.md", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
						core.Text{Content: `名称不一致时在根目录建 项目对照表.json，例如 {"智慧停车云平台": "zhtc"}`, Selectable: core.SelectableOn,
							Style: ui.TypeCaption.Merge(core.Style{FontFamily: Mono}), StyleFunc: ui.Colored(colors.Muted)},
						core.Text{Content: "exe 可留空：客户端已启动时按窗口标题接管；未启动时填写安装路径", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
						ui.Input{TestID: "agent-projects-dir", Placeholder: "如 E:/1.1YPT/1Project", Value: agentProjectsDir.Get, OnChange: agentProjectsDir.Set},
						core.Text{Content: "项目根路径不要设成代码仓库：处理配置.json 和 项目说明.md 写在这里，进了仓库会被提交上去。", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
						core.View{Style: core.Style{Direction: core.Row, Gap: 8}, Children: []core.Node{
							ui.Input{TestID: "agent-client", Placeholder: "zcode / qoder", Value: agentClient.Get, OnChange: agentClient.Set, Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}},
							ui.Input{TestID: "agent-window-title", Placeholder: "默认 ZCode / Qoder", Value: agentWindowTitle.Get, OnChange: agentWindowTitle.Set, Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}},
						}},
						ui.Input{TestID: "agent-exe-path", Placeholder: "如 D:/Qoder CN/Qoder CN.exe（可留空）", Value: agentExePath.Get, OnChange: agentExePath.Set},
						core.Text{TestID: "agent-config-status", ContentFunc: func() string {
							var missing []string
							if strings.TrimSpace(agentProjectsDir.Get()) == "" {
								missing = append(missing, "项目根路径")
							}
							if strings.TrimSpace(agentClient.Get()) == "" {
								missing = append(missing, "客户端")
							}
							if len(missing) > 0 {
								return "待补全：" + strings.Join(missing, "、")
							}
							return "基本配置已就绪：先启动客户端，再点击「交给桌面智能体」"
						}, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Accent)},
						core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12}, Children: []core.Node{
							core.View{Style: core.Style{Width: core.Pt(150), FlexShrink: 0}, Children: []core.Node{
								ui.Input{TestID: "agent-timeout", Placeholder: "30", Value: agentTimeout.Get, OnChange: agentTimeout.Set},
							}},
							ui.Tabs[string]{
								Label: "调度模式", Value: agentMode.Get, OnChange: agentMode.Set,
								Options: []ui.Option[string]{
									{Value: "manual", Label: "手动（不发送）", TestID: "agent-mode-manual"},
									{Value: "auto", Label: "自动（发送）", TestID: "agent-mode-auto"},
								},
							},
						}},
						core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12}, Children: []core.Node{
							ui.Tabs[string]{
								Label: "发送键", Value: agentSendKey.Get, OnChange: agentSendKey.Set,
								Options: []ui.Option[string]{
									{Value: "enter", Label: "Enter", TestID: "agent-sendkey-enter"},
									{Value: "ctrl+enter", Label: "Ctrl+Enter", TestID: "agent-sendkey-ctrl"},
								},
							},
						}},
					}),
					settingsGroup(cx, []core.Node{
						core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
							ui.Switch{Label: "启用处理流程", TestID: "cli-enabled", Checked: cliEnabled.Get, OnChange: cliEnabled.Set},
							core.Text{Content: "启用处理流程", Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Text)},
						}},
						core.Text{Content: "打开后，事项详情里可以「生成方案」：先只读梳理、由你批准方案，再让智能体命令行版本在本地代码里改，验证结果由你确认，写不写回禅道也由你决定。不会自动处理任何待办，只提醒。", MaxLines: 4, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
						// 每个项目的代码目录与验证命令在项目目录的 处理配置.json 里；项目
						// 说明每次调用都带，业务细节拆到 业务/ 里按需读。
						core.Text{Content: "下面为每个项目填代码目录和验证命令：保存时写进项目根路径下「项目名/处理配置.json」，缺 项目说明.md 时放一份模板。项目说明每次调用都带；业务细节可以按主题拆到 业务/ 子目录，工具只列索引、CLI 按需读。", MaxLines: 4, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
						core.Dynamic(func(cx *core.Scope) core.Node {
							colors := ui.ColorsOf(cx)
							order := flowOrder.Get()
							rows := make([]core.Node, 0, len(order)+1)
							for _, key := range order {
								row, ok := flowRows[key]
								if !ok {
									continue
								}
								rowKey := key
								rows = append(rows, core.View{
									TestID: "flow-row-" + rowKey,
									Style:  core.Style{Direction: core.Column, Gap: 4},
									Children: []core.Node{
										core.View{
											Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
											Children: []core.Node{
												ui.Input{TestID: "flow-name-" + rowKey, Placeholder: "禅道项目名", Value: row.name.Get, OnChange: row.name.Set,
													Style: core.Style{Width: core.Pt(120), FlexShrink: 0}},
												ui.Input{TestID: "flow-repo-" + rowKey, Placeholder: "代码目录", Value: row.repo.Get, OnChange: row.repo.Set,
													Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}},
												ui.Input{TestID: "flow-verify-" + rowKey, Placeholder: "验证命令", Value: row.verify.Get, OnChange: row.verify.Set,
													Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}},
												ui.Button{Text: "说明", TestID: "flow-brief-toggle-" + rowKey, Variant: ui.ButtonGhost, Size: ui.SizeSmall,
													OnPress: func() {
														if expandedFlow.Get() == rowKey {
															expandedFlow.Set("")
															return
														}
														expandedFlow.Set(rowKey)
													}},
												ui.Button{Text: "删除", TestID: "flow-remove-" + rowKey, Variant: ui.ButtonGhost, Size: ui.SizeSmall,
													OnPress: func() { removeFlowRow(rowKey) }},
											},
										},
										core.Show{When: func() bool { return expandedFlow.Get() == rowKey }, Then: func(cx *core.Scope) core.Node {
											return core.View{Style: core.Style{Gap: 4}, Children: []core.Node{
												ui.Input{TestID: "flow-brief-" + rowKey, Multiline: true, Value: row.brief.Get, OnChange: row.brief.Set,
													Placeholder: "项目说明：项目是什么、技术栈、构建命令、注意事项……每次调用都会带进提示词",
													Style:       core.Style{MinHeight: core.Pt(120)}},
												core.Text{Content: "保存后写进「项目目录/项目说明.md」；业务细节可以按主题拆到 业务/ 子目录，工具只列索引、CLI 按需读。", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
											}}
										}},
									},
								})
							}
							if len(rows) == 0 {
								rows = append(rows, core.Text{Content: "还没有项目处理配置；点下面的「添加项目」新增一行。", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)})
							}
							rows = append(rows, ui.Button{Text: "添加项目", TestID: "flow-add", Variant: ui.ButtonOutline, Size: ui.SizeSmall,
								OnPress: func() { addFlowRow("", "", "", "") }})
							return core.View{TestID: "flow-projects", Style: core.Style{Gap: 6}, Children: rows}
						}),
						ui.Tabs[string]{
							Label: "CLI", Value: cliClient.Get, OnChange: cliClient.Set,
							Options: []ui.Option[string]{
								{Value: "workbuddy", Label: "WorkBuddy 国内版", TestID: "cli-client-workbuddy"},
								{Value: "workbuddy-ai", Label: "WorkBuddy AI 国际版", TestID: "cli-client-workbuddy-ai"},
								{Value: "zcode", Label: "ZCode CLI", TestID: "cli-client-zcode"},
								{Value: "qoder", Label: "Qoder CLI", TestID: "cli-client-qoder"},
							},
						},
						// 选中的 CLI 怎么装、怎么登录，模型、思考级别、上下文各填什么，
						// 都跟着选项变。WorkBuddy 的两个版本没登录时调用不出结果，
						// 所以先在这里说清楚。
						core.Dynamic(func(cx *core.Scope) core.Node {
							spec := cliSpecOf(cliClient.Get())
							colors := ui.ColorsOf(cx)
							children := make([]core.Node, 0, 2)
							if spec.Setup != "" {
								children = append(children, core.Text{TestID: "cli-setup-hint", Content: spec.Setup, Selectable: core.SelectableOn,
									Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Accent)})
							}
							if hints := cliFieldHints(spec); hints != "" {
								children = append(children, core.Text{TestID: "cli-field-hints", Content: hints, Selectable: core.SelectableOn,
									Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)})
							}
							return core.View{TestID: "cli-hints", Style: core.Style{Gap: 4}, Children: children}
						}),
						// 每个框都带固定标签：只靠 placeholder 说明字段的话，一旦填了值
						// 就再也看不出这个框是什么，很容易把模型名填进可执行文件框。
						core.View{Style: core.Style{Gap: 4}, Children: []core.Node{
							core.Text{Content: "可执行文件", Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Text)},
							ui.Input{TestID: "cli-exe", Placeholder: "留空则用 PATH 里的默认命令（如 codebuddy、zcode、qoder）", Value: cliExe.Get, OnChange: cliExe.Set},
						}},
						core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignEnd, Gap: 8}, Children: []core.Node{
							core.View{Style: core.Style{Gap: 4, FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}, Children: []core.Node{
								core.Text{Content: "模型", Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Text)},
								ui.Input{TestID: "cli-model", Placeholder: "留空用 CLI 默认", Value: cliModel.Get, OnChange: cliModel.Set},
							}},
							core.View{Style: core.Style{Gap: 4, FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}, Children: []core.Node{
								core.Text{Content: "思考级别", Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Text)},
								ui.Input{TestID: "cli-thinking", Placeholder: "low / medium / high", Value: cliThinking.Get, OnChange: cliThinking.Set},
							}},
							core.View{Style: core.Style{Gap: 4, FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}, Children: []core.Node{
								core.Text{Content: "上下文", Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Text)},
								ui.Input{TestID: "cli-context", Placeholder: "200k / 1m / max", Value: cliContext.Get, OnChange: cliContext.Set},
							}},
						}},
						core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12}, Children: []core.Node{
							core.View{Style: core.Style{Width: core.Pt(150), FlexShrink: 0}, Children: []core.Node{
								ui.Input{TestID: "cli-timeout", Placeholder: "超时 30", Value: cliTimeout.Get, OnChange: cliTimeout.Set},
							}},
							core.Text{Content: "分钟 / 梳理或执行一次调用的最长时间", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
						}},
						core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10}, Children: []core.Node{
							ui.Button{Text: "试运行 CLI", TestID: "test-cli", Variant: ui.ButtonOutline, OnPress: func() {
								cliTestOutput.Set("")
								cliTestError.Set("正在运行…")
								if props.OnTestCLI == nil {
									cliTestError.Set("当前版本不支持 CLI 自检")
									return
								}
								props.OnTestCLI(cliDraft(), func(output, message string) {
									cliTestOutput.Set(output)
									cliTestError.Set(message)
								})
							}},
							core.Text{TestID: "cli-test-status", ContentFunc: func() string { return cliTestError.Get() },
								MaxLines: 2, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Accent)},
						}},
						core.Show{When: func() bool { return strings.TrimSpace(cliTestOutput.Get()) != "" }, Then: func(cx *core.Scope) core.Node {
							return core.Text{TestID: "cli-test-output", Content: cliTestOutput.Get(), Selectable: core.SelectableOn,
								Style: ui.TypeCaption.Merge(core.Style{FontFamily: Mono}), StyleFunc: ui.Colored(colors.Muted)}
						}},
					}),
					settingsGroup(cx, []core.Node{
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12},
							Children: []core.Node{
								ui.Switch{
									TestID: "notifications-enabled", Label: "消息弹窗", Checked: notifications.Get, OnChange: notifications.Set,
								},
								core.View{Style: core.Style{Gap: 4, FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}, Children: []core.Node{
									core.Text{Content: "消息弹窗", Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Text)},
									core.Text{Content: "有新增或状态变化时在屏幕右下角提醒我", Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
								}},
							},
						},
					}),
					settingsGroup(cx, []core.Node{
						core.Text{Content: "数据目录", Style: ui.TypeLabel, StyleFunc: ui.Colored(colors.Text)},
						core.Text{Content: "日志、运行记录、项目配置和业务知识库都放在这里；默认在系统盘（%APPDATA%），C 盘紧张时可以换到别的盘。", MaxLines: 3, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
						core.Text{TestID: "data-dir-current", ContentFunc: func() string {
							dir, err := appdir.DataDir()
							if err != nil {
								return "读取失败：" + err.Error()
							}
							return "当前：" + dir
						}, Selectable: core.SelectableOn, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Text)},
						ui.Input{TestID: "data-dir-input", Placeholder: "如 E:/ChandaoData；留空恢复默认", Value: dataDirDraft.Get, OnChange: dataDirDraft.Set},
						core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, Wrap: core.Wrap}, Children: []core.Node{
							ui.Button{Text: "应用", TestID: "apply-data-dir", Variant: ui.ButtonOutline, OnPress: applyDataDir},
							core.Text{TestID: "data-dir-status", ContentFunc: dataDirStatus.Get, MaxLines: 2, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Accent)},
						}},
						core.Show{When: func() bool { return dataDirError.Get() != "" }, Then: func(cx *core.Scope) core.Node {
							return settingsError(cx, dataDirError.Get, "data-dir-error")
						}},
						core.Text{Content: "换目录后旧数据会保留在原处，需要的话可以自己删掉；想换回来把输入框留空点「应用」。", MaxLines: 3, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
					}),
				},
			},
		},
		Footer: []core.Node{
			ui.Button{Text: "取消", TestID: "cancel-settings", Variant: ui.ButtonOutline, OnPress: close},
			ui.Button{
				Text: "保存", TestID: "save-settings",
				Color:     ui.Fixed(core.RGB(accent)),
				TextStyle: core.Style{Color: core.RGB(0xFFFFFF)},
				OnPress:   save,
			},
		},
	}
}

// popupIsSticky 判断输入框里的值是否表示「弹窗不自动消失」（0 秒）。
// 只用于界面提示，真正的校验仍走 0–60 的区间检查。
func popupIsSticky(raw string) bool {
	seconds, err := strconv.Atoi(strings.TrimSpace(raw))
	return err == nil && seconds == 0
}

// settingsGroup 是对话框里的浅底列表组：字段、辅文和错误按 iOS 设置的
// 分组排布，组间用间距分隔，不再给每组画卡片边框。
func settingsGroup(cx *core.Scope, children []core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		Style: core.Style{Gap: 8, Padding: core.All(12)},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Inset(), CornerRadius: 12, BorderCurve: core.BorderCurveContinuous}
		},
		Children: children,
	}
}

func settingsError(cx *core.Scope, message func() string, testID string) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: testID, Role: core.RoleAlert,
		Style: core.Style{Padding: core.Symmetric(8, 10), Gap: 8, CornerRadius: ui.RadiusControl},
		StyleFunc: func() core.Style {
			return core.Style{Background: ui.Alpha(colors.Danger(), 0.08), BorderColor: ui.Alpha(colors.Danger(), 0.25)}
		},
		Children: []core.Node{core.Text{ContentFunc: message, Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Danger)}},
	}
}

// defaultCLIClient 给界面一个默认选中项，不改动已保存的配置。
func defaultCLIClient(client string) string {
	if strings.TrimSpace(client) == "" {
		return "zcode"
	}
	return client
}

// cliSpecOf 取选中的 CLI 的内置定义；选得不对时得到的是空定义。
func cliSpecOf(client string) agentcli.Spec {
	spec, _ := agentcli.SpecFor(agentcli.Kind(strings.ToLower(strings.TrimSpace(client))))
	return spec
}

// cliFieldHints 把一个 CLI 的模型、思考级别、上下文三条填写提示拼成一句。
func cliFieldHints(spec agentcli.Spec) string {
	var hints []string
	for _, hint := range []string{spec.ModelHint, spec.ThinkingHint, spec.ContextHint} {
		if hint = strings.TrimSpace(hint); hint != "" {
			hints = append(hints, hint)
		}
	}
	if len(hints) == 0 {
		return ""
	}
	return strings.Join(hints, "；") + "。"
}
