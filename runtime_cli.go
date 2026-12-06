package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"chandao/zentaotray/internal/autoflow"
	"chandao/zentaotray/internal/domain"
	"chandao/zentaotray/internal/infrastructure/agentcli"
	"chandao/zentaotray/internal/infrastructure/agentdispatch"
	"chandao/zentaotray/internal/ui"
	"github.com/nsgo-dev/nsgo/core"
)

// cliFlowState 保存所有自动处理记录与单并发控制。
type cliFlowState struct {
	mu      sync.Mutex
	records map[string]autoflow.Record // itemKey → 最近一条记录
	running bool
}

func (s *cliFlowState) snapshot() []autoflow.Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	records := make([]autoflow.Record, 0, len(s.records))
	for _, record := range s.records {
		records = append(records, record)
	}
	sort.Slice(records, func(i, j int) bool { return records[i].UpdatedAt.After(records[j].UpdatedAt) })
	return records
}

func (s *cliFlowState) get(key string) (autoflow.Record, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.records[key]
	return record, ok
}

func (s *cliFlowState) put(record autoflow.Record) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.records == nil {
		s.records = make(map[string]autoflow.Record)
	}
	s.records[record.ItemKey] = record
}

func (s *cliFlowState) busy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

func (s *cliFlowState) setRunning(value bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running = value
}

// cliRoot 是自动处理记录目录。
func (r *workbenchRuntime) cliRoot() string {
	return filepath.Join(r.dataDir, "auto")
}

// loadCLIFlows 在启动时把未完成的记录读回内存，界面才有历史可看。
func (r *workbenchRuntime) loadCLIFlows() {
	root := r.cliRoot()
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		runs, err := os.ReadDir(filepath.Join(root, entry.Name()))
		if err != nil {
			continue
		}
		for _, run := range runs {
			if !run.IsDir() {
				continue
			}
			path := filepath.Join(root, entry.Name(), run.Name(), "flow.json")
			data, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			var record autoflow.Record
			if err := json.Unmarshal(data, &record); err != nil || record.ItemKey == "" {
				continue
			}
			// 同一事项只保留最新一条。
			if existing, ok := r.cliFlows.get(record.ItemKey); ok && existing.UpdatedAt.After(record.UpdatedAt) {
				continue
			}
			r.cliFlows.put(record)
		}
	}
	r.publishCLIFlows()
}

// publishCLIFlows 把记录推给界面。
func (r *workbenchRuntime) publishCLIFlows() {
	records := r.cliFlows.snapshot()
	views := make([]ui.CLIFlowView, 0, len(records))
	for _, record := range records {
		views = append(views, ui.CLIFlowView{
			ItemKey:    record.ItemKey,
			Title:      record.Title,
			Project:    record.Project,
			Stage:      string(record.Stage),
			StageLabel: cliStageLabel(record.Stage),
			Complexity: record.Complexity,
			Plan:       record.Plan,
			Result:     record.Result,
			Review:     record.Review,
			Attempts:   record.Attempts,
			Error:      record.Error,
			UpdatedAt:  record.UpdatedAt,
		})
	}
	r.data.Update(func(data ui.WorkbenchData) ui.WorkbenchData {
		data.CLIFlows = views
		return data
	})
}

func cliStageLabel(stage autoflow.Stage) string {
	switch stage {
	case autoflow.StageTriaging:
		return "分诊中"
	case autoflow.StagePlanReview:
		return "待审方案"
	case autoflow.StageExecuting:
		return "执行中"
	case autoflow.StageReviewing:
		return "审核中"
	case autoflow.StageDone:
		return "已完成"
	case autoflow.StageRejected:
		return "方案已驳回"
	case autoflow.StageFailed:
		return "失败"
	}
	return string(stage)
}

// cliConfig 把保存的 CLISettings 变成一次流程的运行参数。
func (r *workbenchRuntime) cliConfig(item domain.Item) (autoflow.Config, error) {
	settings := r.data.Get()
	cli := settings.CLI
	if !cli.Enabled {
		return autoflow.Config{}, errors.New("CLI 自动处理未启用")
	}
	spec, ok := agentcli.SpecFor(agentcli.Kind(cli.Client))
	if !ok {
		return autoflow.Config{}, errors.New("请先在设置里选择 CLI（workbuddy / zcode / qoder）")
	}
	normalized := cli.Normalized()
	options := agentcli.Options{
		ExePath: cli.ExePath, Args: cli.Args, Model: cli.Model,
		Thinking: cli.Thinking, Context: cli.Context,
		Timeout: time.Duration(normalized.TimeoutMinutes) * time.Minute,
	}
	review := options
	if strings.TrimSpace(cli.ReviewModel) != "" {
		review.Model = strings.TrimSpace(cli.ReviewModel)
	}
	workdir := r.cliWorkdir(settings, item.Project)
	if workdir == "" {
		return autoflow.Config{}, errors.New("未找到项目「" + item.Project + "」对应的本地代码目录，请检查项目根路径与项目对照表")
	}
	return autoflow.Config{
		Spec:          spec,
		Options:       options,
		ReviewOptions: review,
		MaxRetries:    normalized.MaxRetries,
		Auto:          cli.AutoProject(item.Project),
		Workdir:       workdir,
		Root:          r.cliRoot(),
	}, nil
}

// cliWorkdir 找项目的本地代码目录：与桌面调度一致，先看设置里的项目代码
// 路径，再读项目根下的对照表，最后退回同名目录。CLI 会在该目录里改代码，
// 解析不到时必须拒绝执行，绝不能落到应用自己的当前目录。
func (r *workbenchRuntime) cliWorkdir(settings ui.WorkbenchData, project string) string {
	dir, _, _, err := agentdispatch.ResolveWorkdir(settings.Agent.ProjectsDir, project, settings.Agent.ProjectPaths)
	if err != nil {
		return ""
	}
	return dir
}

// newFlow 组装一条流程，阶段变化时刷新界面。
func (r *workbenchRuntime) newFlow(config autoflow.Config, gateway autoflow.Gateway) *autoflow.Flow {
	return &autoflow.Flow{
		Gateway: gateway, Runner: agentcli.Runner{}, Config: config,
		OnUpdate: func(record autoflow.Record) {
			previous, existed := r.cliFlows.get(record.ItemKey)
			r.cliFlows.put(record)
			r.cx.Post(func() { r.publishCLIFlows() })
			// 复杂事项停在待审方案时主动提醒；否则自动流程可能一直挂着没人批。
			if record.Stage == autoflow.StagePlanReview && (!existed || previous.Stage != autoflow.StagePlanReview) {
				r.cx.Post(func() {
					_ = r.cx.ShowNotification(core.Notification{
						ID:    "cli-plan-" + record.ItemKey,
						Title: "CLI 方案待批准",
						Body:  record.Title + "：请在工作台「CLI 流程」里确认方案",
					}, nil)
				})
			}
		},
	}
}

// startCLIFlow 手动把一条事项交给 CLI 流程。
func (r *workbenchRuntime) startCLIFlow(item domain.Item) {
	go func() {
		defer r.guardPanic("CLI 自动处理")
		r.runCLIFlow(item, false)
	}()
}

// runCLIFlow 跑一条流程；manual 为 true 表示用户手动触发（不受自动开关限制）。
// 只读模式下不起流程：流程末尾要写回禅道（备注与操作），跑了也是白跑。
func (r *workbenchRuntime) runCLIFlow(item domain.Item, manual bool) {
	if r.readOnly() {
		r.postNotice(readOnlyMessage)
		return
	}
	if r.cliFlows.busy() {
		r.postError("已有 CLI 任务在执行，请等它结束。", false)
		return
	}
	config, err := r.cliConfig(item)
	if err != nil {
		r.postError(userMessage(err), false)
		return
	}
	gateway, ok := r.cliGateway()
	if !ok {
		r.postError("请先登录禅道账号。", false)
		return
	}
	r.log.Infof("CLI 流程开始 事项=%s 项目=%s 模型=%s 工作目录=%s", item.Key(), item.Project, config.Options.Model, config.Workdir)
	r.cliFlows.setRunning(true)
	defer r.cliFlows.setRunning(false)

	flow := r.newFlow(config, gateway)
	record := flow.Start(r.ctx, item)
	r.log.Infof("CLI 流程结束 事项=%s 阶段=%s 错误=%s", item.Key(), record.Stage, record.Error)
	r.notifyCLIFlowDone(item, record)
}

// approveCLIFlow 批准待审方案并继续执行。
func (r *workbenchRuntime) approveCLIFlow(itemKey string) {
	go func() {
		defer r.guardPanic("CLI 批准方案")
		record, ok := r.cliFlows.get(itemKey)
		if !ok || record.Stage != autoflow.StagePlanReview {
			return
		}
		if r.readOnly() {
			r.postNotice(readOnlyMessage)
			return
		}
		if r.cliFlows.busy() {
			r.postError("已有 CLI 任务在执行，请等它结束。", false)
			return
		}
		config, err := r.cliConfig(domain.Item{Type: domain.ItemType(record.ItemType), ID: record.ItemID, Title: record.Title, Project: record.Project})
		if err != nil {
			r.postError(userMessage(err), false)
			return
		}
		gateway, ok := r.cliGateway()
		if !ok {
			r.postError("请先登录禅道账号。", false)
			return
		}
		r.cliFlows.setRunning(true)
		defer r.cliFlows.setRunning(false)

		flow := r.newFlow(config, gateway)
		updated := flow.Approve(r.ctx, record)
		r.notifyCLIFlowDone(domain.Item{Type: domain.ItemType(record.ItemType), ID: record.ItemID, Title: record.Title, Project: record.Project}, updated)
	}()
}

// rejectCLIFlow 驳回方案。
func (r *workbenchRuntime) rejectCLIFlow(itemKey, reason string) {
	record, ok := r.cliFlows.get(itemKey)
	if !ok {
		return
	}
	flow := r.newFlow(autoflow.Config{Root: r.cliRoot()}, nil)
	rejected := flow.Reject(record, reason)
	r.notifyCLIFlowDone(domain.Item{Type: domain.ItemType(record.ItemType), ID: record.ItemID}, rejected)
}

// retryCLIFlow 重新跑一条失败记录。复杂事项会重新分诊，再次停在待审方案
// 等人工确认；不会因为旧记录是 failed 就被自动扫描永久跳过。
func (r *workbenchRuntime) retryCLIFlow(itemKey string) {
	record, ok := r.cliFlows.get(itemKey)
	if !ok || record.Stage != autoflow.StageFailed {
		return
	}
	if r.cliFlows.busy() {
		r.postError("已有 CLI 任务在执行，请等它结束。", false)
		return
	}
	r.startCLIFlow(domain.Item{
		Type: domain.ItemType(record.ItemType), ID: record.ItemID,
		Title: record.Title, Project: record.Project, Status: "active",
	})
}

func (r *workbenchRuntime) notifyCLIFlowDone(item domain.Item, record autoflow.Record) {
	if record.Stage == autoflow.StageFailed {
		r.postError("CLI 处理「"+item.Title+"」失败："+record.Error, false)
		return
	}
}

// autoDiscoverCLI 定时扫描待办，把候选事项交给 CLI 流程。
// 只有启用且配置了 CLI 时才动作；正在跑的时候跳过本轮。
func (r *workbenchRuntime) autoDiscoverCLI() {
	settings := r.data.Get()
	if !settings.CLI.Enabled || strings.TrimSpace(settings.CLI.Client) == "" {
		return
	}
	// 只读模式下不自动起流程：末尾的写回会被拦下，跑完只会留下一串失败记录。
	if settings.ReadOnly {
		return
	}
	// 离线/未登录时不要把事项跑成「失败」——失败记录会被当作已处理，
	// 恢复连接后也不会再自动重试。
	if settings.NeedsLogin || !settings.Connected {
		return
	}
	if r.cliFlows.busy() {
		return
	}
	for _, item := range r.cliCandidates(settings) {
		r.runCLIFlow(item, false)
		return // 单并发：一轮只起一条
	}
}

// cliCandidates 挑出还没处理过的未完成任务/Bug。
func (r *workbenchRuntime) cliCandidates(settings ui.WorkbenchData) []domain.Item {
	items := settings.Items
	if len(settings.AllItems) > 0 {
		items = settings.AllItems
	}
	candidates := make([]domain.Item, 0, len(items))
	for _, item := range items {
		if item.Type != domain.ItemTask && item.Type != domain.ItemBug {
			continue
		}
		if domain.Finished(item.Status) {
			continue
		}
		// 待审方案必须等人工批准，不能被下一轮扫描重新起一条流程；
		// 已完成/失败/驳回的记录也不再自动重跑。
		if record, ok := r.cliFlows.get(item.Key()); ok {
			if record.Finished() || record.Stage == autoflow.StagePlanReview {
				continue
			}
		}
		candidates = append(candidates, item)
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].Key() < candidates[j].Key() })
	return candidates
}

// currentGateway 取当前会话的禅道网关（自动流程用）。
func (r *workbenchRuntime) cliGateway() (autoflow.Gateway, bool) {
	r.controllerMu.Lock()
	session := r.session
	r.controllerMu.Unlock()
	if session == nil || session.gateway == nil {
		return nil, false
	}
	gateway, ok := session.gateway.(autoflow.Gateway)
	return gateway, ok
}

// cliFlowDetail 读取一条流程最近一次运行的每步命令与输出。产物是磁盘上
// 的 triage/execute/review 文件，读取失败时明确报错而不是显示空列表。
func (r *workbenchRuntime) cliFlowDetail(itemKey string, done func(ui.CLIFlowDetailView, string)) {
	if done == nil {
		return
	}
	record, ok := r.cliFlows.get(itemKey)
	if !ok {
		done(ui.CLIFlowDetailView{}, "没有找到这条流程记录。")
		return
	}
	root := r.cliRoot()
	go func() {
		defer r.guardPanic("读取 CLI 流程详情")
		detail, err := autoflow.LoadRunDetail(root, record)
		r.cx.Post(func() {
			if err != nil {
				done(ui.CLIFlowDetailView{}, userMessage(err))
				return
			}
			view := ui.CLIFlowDetailView{Dir: detail.Dir, RunID: detail.RunID}
			for _, step := range detail.Steps {
				view.Steps = append(view.Steps, ui.CLIStepView{
					Label:     cliStepLabel(step.Label),
					Command:   step.Command,
					Output:    step.Output,
					Truncated: step.Truncated,
				})
			}
			done(view, "")
		})
	}()
}

// cliStepLabel 把产物前缀翻成界面上的步骤名。
func cliStepLabel(label string) string {
	switch {
	case label == "triage":
		return "分诊"
	case label == "execute":
		return "执行"
	case strings.HasPrefix(label, "execute-retry"):
		return "重做"
	case label == "review":
		return "审核"
	}
	return label
}

// cliLoop 每分钟检查一次是否有可自动处理的事项。
func (r *workbenchRuntime) cliLoop(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.autoDiscoverCLI()
		}
	}
}
