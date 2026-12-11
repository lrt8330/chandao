package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"chandao/zentaotray/internal/application"
	"chandao/zentaotray/internal/domain"
	"chandao/zentaotray/internal/infrastructure/agentcli"
	"chandao/zentaotray/internal/infrastructure/agentdispatch"
	"chandao/zentaotray/internal/infrastructure/agentflow"
	"chandao/zentaotray/internal/infrastructure/appdir"
	"chandao/zentaotray/internal/infrastructure/gitrepo"
	"chandao/zentaotray/internal/ui"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	// flowReminderFirstRun 是启动后第一次看「有没有待办可以生成方案」的等待。
	flowReminderFirstRun = time.Minute
	// flowReminderInterval 是之后每次检查的间隔。
	flowReminderInterval = 10 * time.Minute
	// maxFlowFileBytes 是界面里读出的记录文件上限（差异、输出、提示词）。
	maxFlowFileBytes = 256 << 10
	// maxProjectNotesBytes 是每份项目说明进提示词的上限。
	maxProjectNotesBytes = 16 << 10
	// flowMissingMessage 是记录已经不在（被删了）时的说明。
	flowMissingMessage = "没有找到这条流程记录。"
	// flowBusyMessage 是已有流程在推进、新的动作排不上时的说明。
	flowBusyMessage = "已有处理流程在推进，请等它结束或先停止它。"
	// flowLeaseStaleAfter 是心跳超过这个时长仍未更新时的中断判定。
	flowLeaseStaleAfter      = 30 * time.Second
	flowAutoRecoveryInterval = 15 * time.Second
	flowAutoRecoveryLimit    = 1
)

// flowState 保存全部处理流程的记录与单并发控制。
type flowState struct {
	mu      sync.Mutex
	records map[string]agentflow.Record // 流程编号 → 最近一次保存的记录
	run     *flowRun                    // 正在推进的那一条；空表示空闲
	// commentAttempts 是本进程内已经发起过的流程备注写回。备注请求和
	// 本地账本无法原子提交；保守地阻止同一流程再次发送，避免网络结果
	// 未知时重复写入禅道。
	commentAttempts map[string]bool
}

// flowRun 是正在推进的流程：占着唯一的名额，带着取消函数。
type flowRun struct {
	key    string
	cancel context.CancelFunc
}

func (s *flowState) snapshot() []agentflow.Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.records) == 0 {
		return nil
	}
	records := make([]agentflow.Record, 0, len(s.records))
	for _, record := range s.records {
		records = append(records, record)
	}
	sort.Slice(records, func(i, j int) bool { return records[i].UpdatedAt.After(records[j].UpdatedAt) })
	return records
}

func (s *flowState) get(key string) (agentflow.Record, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.records[key]
	return record, ok
}

func (s *flowState) put(record agentflow.Record) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.records == nil {
		s.records = map[string]agentflow.Record{}
	}
	s.records[record.Key()] = record
}

// update 在锁里改一条记录：写回记账这类小改动用，apply 里的 Flow 不要带
// OnUpdate，否则会回来拿同一把锁。
func (s *flowState) update(key string, apply func(agentflow.Record) (agentflow.Record, error)) (agentflow.Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.records[key]
	if !ok {
		return agentflow.Record{}, errors.New(flowMissingMessage)
	}
	updated, err := apply(record)
	if err != nil {
		return record, err
	}
	s.records[key] = updated
	return updated, nil
}

func (s *flowState) busy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.run != nil
}

// reserve 占住唯一的名额；已被占时返回 false。
func (s *flowState) reserve(cancel context.CancelFunc) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.run != nil {
		return false
	}
	s.run = &flowRun{cancel: cancel}
	return true
}

// reserveAction 原子地读取一条流程并占住动作名额。调用方拿到记录后在锁外
// 执行动作，完成后用 release 释放名额。名额覆盖所有会改变流程记录的动作，
// 不是只有 CLI 调用，这样写回、归档和接受结果不会互相覆盖。
func (s *flowState) reserveAction(key string, cancel context.CancelFunc) (agentflow.Record, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.run != nil {
		return agentflow.Record{}, false
	}
	record, ok := s.records[key]
	if !ok {
		return agentflow.Record{}, false
	}
	s.run = &flowRun{key: key, cancel: cancel}
	return record, true
}

// reserveCommentAttempt atomically reserves the only comment write for a
// process lifetime. The external request and local ledger are separate
// operations, so a timeout or crash must never trigger an automatic retry.
func (s *flowState) reserveCommentAttempt(key string, record agentflow.Record) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.commentAttempts == nil {
		s.commentAttempts = map[string]bool{}
	}
	if s.commentAttempts[key] {
		return false
	}
	// Rebuild the guard from the persisted ledger after an application restart.
	// A successful remote write may have been followed by a local crash before
	// the in-memory map was updated, so another click must remain conservative.
	for _, entry := range record.Writeback {
		if entry.Kind == agentflow.WritebackComment {
			s.commentAttempts[key] = true
			return false
		}
	}
	s.commentAttempts[key] = true
	return true
}

// reserveWriteback 原子地定位写回阶段的事项并占用动作名额。
func (s *flowState) reserveWriteback(itemKey string, cancel context.CancelFunc) (string, agentflow.Record, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.run != nil {
		return "", agentflow.Record{}, false
	}
	for key, record := range s.records {
		if record.ItemKey == itemKey && record.Stage == agentflow.StageWriteback {
			s.run = &flowRun{key: key, cancel: cancel}
			return key, record, true
		}
	}
	return "", agentflow.Record{}, false
}

// running 把名额记到一条流程名下。
func (s *flowState) running(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.run != nil {
		s.run.key = key
	}
}

func (s *flowState) release() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.run = nil
}

// cancel 停掉正在推进的流程；它正是 key 这条、或者还没记到名下时才算。
func (s *flowState) cancel(key string) bool {
	s.mu.Lock()
	if s.run == nil || s.run.key != "" && s.run.key != key {
		s.mu.Unlock()
		return false
	}
	cancel := s.run.cancel
	s.mu.Unlock()
	if cancel == nil {
		return false
	}
	// CancelFunc 可能同步触发 context 的回调；绝不能在持有 flowState.mu
	// 时调用，避免回调再次读取流程状态形成锁反入。
	cancel()
	return true
}

// open 报告某个事项上（itemKey）或某个代码目录上（repoDir）有没有未结束的
// 流程：同一个事项、同一个仓库同时只走一条，否则两次的改动会算到一起。
func (s *flowState) open(itemKey, repoDir string) (agentflow.Record, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, record := range s.records {
		if record.Stage.Finished() || itemKey == "" && repoDir == "" {
			continue
		}
		if itemKey != "" && record.ItemKey == itemKey || repoDir != "" && strings.EqualFold(record.Repo, repoDir) {
			return record, true
		}
	}
	return agentflow.Record{}, false
}

// flowStore 是处理流程的记录目录：<数据目录>/flow/<类型>-<编号>/<发起时间>/。
func (r *workbenchRuntime) flowStore() agentflow.Store {
	return agentflow.Store{Root: filepath.Join(r.dataDir, "flow")}
}

// loadFlows 在启动时读回全部记录。等人的流程照旧等人；上次退出时还在推进的
// 那几条先不发布成「进行中」，收尾成失败后再交给界面，由人决定重来还是放弃。
func (r *workbenchRuntime) loadFlows() {
	records, err := r.flowStore().List()
	if err != nil {
		r.log.Errorf("读取处理流程记录失败: %v", err)
		return
	}
	var stale []agentflow.Record
	for _, record := range records {
		if record.Stage.Busy() {
			stale = append(stale, record)
			continue
		}
		r.flows.put(record)
	}
	r.publishFlows()
	for _, record := range stale {
		go r.recoverFlow(record)
	}
}

// recoverFlow 收尾一条上次退出时还在推进的流程。
func (r *workbenchRuntime) recoverFlow(record agentflow.Record) {
	defer r.guardPanic("收尾中断的处理流程")
	ctx, cancel := context.WithTimeout(r.ctx, time.Minute)
	defer cancel()
	flow := &agentflow.Flow{Store: r.flowStore(), OnUpdate: r.flowUpdated}
	if repo, err := gitrepo.Open(record.Repo); err == nil {
		flow.Repo = repo
	}
	lease, leaseErr := r.flowStore().LoadLease(record)
	_ = flow.CloseLease(record)
	record = flow.Recover(ctx, record)
	if leaseErr == nil && lease.StopRequested {
		record.AutoRecoveryState = agentflow.AutoRecoveryStateFailed
		record.AutoRecoveryReason = "用户已停止这条流程，等待人工接管"
		_ = flow.EmitAutoRecoveryState(&record, agentflow.AutoRecoveryStateFailed)
	}
	r.flows.put(record)
	if record.Stage == agentflow.StageExecFailed && record.AutoRecoveryState != agentflow.AutoRecoveryStateFailed {
		r.autoRecoverFlow(record)
	}
	r.log.Infof("处理流程收尾 事项=%s 编号=%s 阶段=%s 原因=%s", record.ItemKey, record.ID, record.Stage, record.Error)
}

// publishFlows 把记录推给界面。在界面线程调用。
func (r *workbenchRuntime) publishFlows() {
	records := r.flows.snapshot()
	r.data.Update(func(data ui.WorkbenchData) ui.WorkbenchData {
		data.Flows = records
		return data
	})
}

// flowUpdated 是流程每保存一次时的回调：更新内存里的记录、刷新界面；刚停下
// 来等人时发一次桌面通知。在推进流程的协程里调用。
func (r *workbenchRuntime) flowUpdated(record agentflow.Record) {
	previous, existed := r.flows.get(record.Key())
	r.flows.put(record)
	r.cx.Post(r.publishFlows)
	if title, body := waitingNotice(record, existed && previous.Stage == record.Stage); title != "" {
		notification := core.Notification{ID: "flow-wait-" + record.Key() + "-" + string(record.Stage), Title: title, Body: body}
		r.cx.Post(func() { _ = r.cx.ShowNotification(notification, nil) })
	}
}

// waitingNotice 给刚进入等待阶段的流程配一条通知；不需要通知时标题为空。
func waitingNotice(record agentflow.Record, alreadyWaiting bool) (string, string) {
	if alreadyWaiting || !record.Stage.Waiting() || record.Stage == agentflow.StageWriteback {
		return "", ""
	}
	switch record.Stage {
	case agentflow.StagePlanReview:
		return "方案待确认", "「" + record.Title + "」的梳理报告出来了，确认方案后才会动代码。"
	case agentflow.StageBaselineFailed:
		return "基线验证未通过", "「" + record.Title + "」：验证命令在改动之前就没通过，选择继续还是放弃。"
	case agentflow.StageExecFailed:
		return "处理流程停下了", "「" + record.Title + "」：" + record.Error
	case agentflow.StageResultReview:
		return "结果待确认", "「" + record.Title + "」改完了，请确认结果，再决定写不写回禅道。"
	}
	return "", ""
}

// flowSetup 是前置检查通过后定下来的运行参数。
type flowSetup struct {
	config     agentflow.Config
	spec       agentcli.Spec
	options    agentcli.Options
	notes      string
	projectDir string
}

// flowPreflight 是发起前的检查，任何一项不过都说明怎么补。不读禅道。
func (r *workbenchRuntime) flowPreflight(item domain.Item) (flowSetup, *gitrepo.Repo, string) {
	var setup flowSetup
	switch item.Type {
	case domain.ItemBug, domain.ItemTask, domain.ItemStory:
	default:
		return setup, nil, "只有 Bug、任务和需求能生成方案。"
	}
	if domain.Finished(item.Status) {
		return setup, nil, "这条事项已经完结，不再生成方案。"
	}
	if strings.TrimSpace(item.Project) == "" {
		return setup, nil, "这条事项读不到项目名，定位不到代码目录：请从列表里打开它再试。"
	}
	if r.readOnly() {
		return setup, nil, readOnlyMessage
	}
	settings := r.data.Get()
	cli := settings.CLI
	if !cli.Enabled {
		return setup, nil, "请先在设置里打开「处理流程」的开关。"
	}
	spec, ok := agentcli.SpecFor(agentcli.Kind(cli.Client))
	if !ok {
		return setup, nil, "请先在设置里选择 CLI（WorkBuddy 国内版、WorkBuddy AI 国际版、ZCode 或 Qoder）。"
	}
	if len(spec.ReadOnlyArgs) == 0 {
		return setup, nil, "当前 CLI 没有可验证的只读模式，不能用于处理流程。"
	}
	exe := strings.TrimSpace(cli.ExePath)
	if exe == "" {
		exe = spec.Executable
	}
	if !cliInstalled(exe) {
		// 有的 CLI 要另外装、要先登录，定义里带着一句话说明。
		message := "找不到 CLI 可执行文件：" + exe + "。请在设置里改正，或先安装它。"
		if spec.Setup != "" {
			message += spec.Setup
		}
		return setup, nil, message
	}
	if record, ok := r.flows.open(item.Key(), ""); ok {
		return setup, nil, "这条事项已经有一条处理流程（" + record.Stage.Label() + "），先处理它。"
	}
	projectDir, err := agentdispatch.ProjectContextDir(settings.Agent.ProjectsDir, item.Project)
	if err != nil {
		return setup, nil, "找不到项目「" + item.Project + "」的目录：" + err.Error()
	}
	config, err := agentflow.LoadConfig(projectDir)
	if err != nil {
		return setup, nil, "项目「" + item.Project + "」还不能处理：" + err.Error()
	}
	if record, ok := r.flows.open("", config.Repo); ok {
		return setup, nil, "代码目录上已有一条处理流程（「" + record.Title + "」，" + record.Stage.Label() + "），同一个仓库同时只走一条。"
	}
	repo, err := gitrepo.Open(config.Repo)
	if err != nil {
		return setup, nil, "处理配置里的代码目录不可用：" + err.Error()
	}
	normalized := cli.Normalized()
	options := agentcli.Options{
		ExePath: cli.ExePath, Args: cli.Args, Model: cli.Model,
		Thinking: cli.Thinking, Context: cli.Context,
		Timeout: time.Duration(normalized.TimeoutMinutes) * time.Minute,
	}
	if config.Model != "" {
		options.Model = config.Model
	}
	return flowSetup{config: config, spec: spec, options: options, notes: projectNotes(projectDir), projectDir: projectDir}, repo, ""
}

// cliInstalled 判断 CLI 的可执行文件找得到：写的是名字就到 PATH 里找。
func cliInstalled(exe string) bool {
	if exe == "" {
		return false
	}
	if strings.ContainsAny(exe, `/\`) {
		_, err := os.Stat(exe)
		return err == nil
	}
	_, err := exec.LookPath(exe)
	return err == nil
}

// projectNotes 读项目目录里的说明与指引，给提示词当项目约定，每次调用 CLI 都
// 带；没有就不给。每份最多带到 maxProjectNotesBytes，太长的说明不把提示词
// 撑满——放不下的业务细节按主题拆到 业务/ 子目录里，那里只列索引、按需读。
func projectNotes(projectDir string) string {
	var parts []string
	for _, file := range []string{agentdispatch.ProjectBriefFile, agentdispatch.AgentGuideFile} {
		if data, err := os.ReadFile(filepath.Join(projectDir, file)); err == nil {
			if text := strings.TrimSpace(string(data)); text != "" {
				parts = append(parts, "### "+file+"\n"+clipProjectNotes(text))
			}
		}
	}
	return strings.Join(parts, "\n\n")
}

// clipProjectNotes 把一份项目说明截到上限以内，并注明截过。
func clipProjectNotes(text string) string {
	if len(text) <= maxProjectNotesBytes {
		return text
	}
	return cutAtRune(text, maxProjectNotesBytes) + "\n\n…（说明太长，已截断）"
}

// cutAtRune 把 text 截到不超过 max 字节，截点落在字的边界上：从 max 往回退到
// 下一个字的开头。只丢掉结尾的续字节不够——截点落在一个字的开头字节之后时，
// 还会留下半个字。
func cutAtRune(text string, max int) string {
	if len(text) <= max {
		return text
	}
	for max > 0 && text[max]&0xC0 == 0x80 {
		max--
	}
	return text[:max]
}

// startFlow 发起一条处理流程：前置检查、读事项详情、下附件，然后只读地梳理，
// 停在方案待确认。done 在界面线程收到给用户看的原因（发起成功为空）。
func (r *workbenchRuntime) startFlow(item domain.Item, done func(errorMessage string)) {
	if done == nil {
		return
	}
	go func() {
		defer r.guardPanic("发起处理流程")
		runCtx, cancel := context.WithCancel(r.ctx)
		if !r.flows.reserve(cancel) {
			cancel()
			r.cx.Post(func() { done(flowBusyMessage) })
			return
		}
		defer r.flows.release()
		setup, repo, message := r.flowPreflight(item)
		if message != "" {
			r.cx.Post(func() { done(message) })
			return
		}
		detail, message := r.flowItemDetail(item)
		if message == "" && domain.Finished(detail.Status) {
			message = "这条事项已经完结，不再生成方案。"
		}
		if message != "" {
			r.cx.Post(func() { done(message) })
			return
		}
		session, _ := r.currentSession()
		flow := &agentflow.Flow{
			Store: r.flowStore(), Repo: repo, Runner: r.flowRunner(), Spec: setup.spec, Options: setup.options,
			VerifyCommand: setup.config.Verify, VerifyTimeout: setup.config.VerifyTimeout(),
			ProtectedPaths: setup.config.ProtectedPaths, ProjectNotes: setup.notes,
			ProjectDir:       setup.projectDir,
			TargetVersion:    setup.config.TargetVersion,
			KnowledgeStore:   &agentflow.KnowledgeStore{DBPath: r.knowledgeStore().DBPath},
			FetchAttachments: r.flowAttachmentSaver(detail, session),
			RunCommand:       r.flowVerifyCommand,
			OnUpdate:         r.flowUpdated,
			Item:             item, Detail: detail,
		}
		record, err := flow.Start(runCtx, item)
		if err != nil {
			message = err.Error()
		}
		r.log.Infof("处理流程发起 事项=%s 项目=%s 代码目录=%s 模型=%s 阶段=%s 原因=%s",
			item.Key(), item.Project, setup.config.Repo, setup.options.Model, record.Stage, firstNonEmpty(record.Error, message))
		r.cx.Post(func() { done(message) })
	}()
}

// flowItemDetail 读事项的完整详情（正文、分组字段、备注历史、附件清单）。
func (r *workbenchRuntime) flowItemDetail(item domain.Item) (domain.ItemDetail, string) {
	if fetch := r.flowFetchDetail; fetch != nil {
		detail, err := fetch(item)
		if err != nil {
			return domain.ItemDetail{}, "读取事项详情失败：" + err.Error()
		}
		return detail, ""
	}
	if r.data.Get().NeedsLogin {
		return domain.ItemDetail{}, "请先登录禅道账号。"
	}
	controller, generation, _, ok := r.currentController()
	if !ok {
		return domain.ItemDetail{}, "请先登录禅道账号。"
	}
	r.opMu.Lock()
	if !r.isCurrent(generation) {
		r.opMu.Unlock()
		return domain.ItemDetail{}, "登录状态变了，请重新发起。"
	}
	ctx, cancel := context.WithTimeout(r.ctx, 30*time.Second)
	detail, err := controller.FetchItemDetailByID(ctx, item.Type, item.ID)
	cancel()
	r.opMu.Unlock()
	if err != nil {
		return domain.ItemDetail{}, "读取事项详情失败：" + userMessage(err)
	}
	return detail, ""
}

// flowAttachmentSaver 返回把事项附件下到流程目录的函数：单个失败跳过，不
// 影响流程。没登录、网关不支持下载时什么都不下。
func (r *workbenchRuntime) flowAttachmentSaver(detail domain.ItemDetail, session *accountSession) func(string) ([]agentflow.Attachment, error) {
	return func(dir string) ([]agentflow.Attachment, error) {
		if len(detail.Attachments) == 0 || session == nil {
			return nil, nil
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
		var saved []agentflow.Attachment
		for index, attachment := range detail.Attachments {
			if index >= domain.MaxCommentAttachments || strings.TrimSpace(attachment.URL) == "" {
				continue
			}
			ctx, cancel := context.WithTimeout(r.ctx, 30*time.Second)
			data, err := session.gateway.DownloadAttachment(ctx, attachment.URL, domain.MaxCommentAttachmentBytes)
			cancel()
			if err != nil {
				continue
			}
			path := filepath.Join(dir, fmt.Sprintf("%02d-%s", index+1, flowFileName(attachment.Name)))
			if err := os.WriteFile(path, data, 0o644); err != nil {
				continue
			}
			saved = append(saved, agentflow.Attachment{Name: attachment.Name, Path: path})
		}
		return saved, nil
	}
}

// flowFileName 把附件名理成能落盘的文件名。
func flowFileName(name string) string {
	cleaned := strings.TrimLeft(strings.NewReplacer(
		"\\", "_", "/", "_", ":", "_", "*", "_", "?", "_", "\"", "_", "<", "_", ">", "_", "|", "_",
	).Replace(strings.TrimSpace(name)), ".")
	if strings.TrimSpace(cleaned) == "" {
		return "attachment"
	}
	return cleaned
}

// flowRunner 是调 CLI 的执行器；留空用真实的那一个。
func (r *workbenchRuntime) flowRunner() agentflow.Runner {
	if r.flowCli != nil {
		return r.flowCli
	}
	return agentcli.Runner{}
}

// flowFor 为一条已有记录组装流程对象：验证命令、保护的路径用发起时记下的，
// CLI 参数用当前设置，事项数据从记录目录读回。项目约定每次调用都要带，所以
// 在这里重新读一遍（两次操作之间可能改过）。needRepo 为 false 时代码目录
// 不可用也不算错（驳回、放弃用不到它）。
func (r *workbenchRuntime) flowFor(record agentflow.Record, needRepo bool) (*agentflow.Flow, error) {
	settings := r.data.Get()
	cli := settings.CLI
	spec, _ := agentcli.SpecFor(agentcli.Kind(cli.Client))
	normalized := cli.Normalized()
	options := agentcli.Options{
		ExePath: cli.ExePath, Args: cli.Args, Model: cli.Model,
		Thinking: cli.Thinking, Context: cli.Context,
		Timeout: time.Duration(normalized.TimeoutMinutes) * time.Minute,
	}
	flow := &agentflow.Flow{
		Store: r.flowStore(), Runner: r.flowRunner(), Spec: spec, Options: options,
		VerifyCommand: record.VerifyCommand, ProtectedPaths: record.ProtectedPaths,
		KnowledgeStore: &agentflow.KnowledgeStore{DBPath: r.knowledgeStore().DBPath},
		RunCommand:     r.flowVerifyCommand, OnUpdate: r.flowUpdated,
	}
	if config, projectDir, err := r.flowProjectConfig(record.Project); err == nil {
		flow.VerifyTimeout = config.VerifyTimeout()
		flow.Limits.AutoRepair = config.AutoRepairLimitValue()
		flow.TargetVersion = config.TargetVersion
		if config.Model != "" {
			flow.Options.Model = config.Model
		}
		flow.ProjectNotes, flow.ProjectDir = projectNotes(projectDir), projectDir
	}
	repo, err := gitrepo.Open(record.Repo)
	if err != nil && needRepo {
		return nil, errors.New("代码目录不可用：" + err.Error())
	}
	flow.Repo = repo
	if err := flow.LoadFacts(record); err != nil && needRepo {
		return nil, err
	}
	return flow, nil
}

// flowProjectConfig 重新读一遍项目的处理配置：验证用时上限、模型可能改过。
// 顺带返回项目目录，项目约定也从它里面读。
func (r *workbenchRuntime) flowProjectConfig(project string) (agentflow.Config, string, error) {
	settings := r.data.Get()
	projectDir, err := agentdispatch.ProjectContextDir(settings.Agent.ProjectsDir, project)
	if err != nil {
		return agentflow.Config{}, "", err
	}
	config, err := agentflow.LoadConfig(projectDir)
	return config, projectDir, err
}

// flowProjects 读项目根路径下各项目目录的处理配置，供设置页的「项目处理
// 配置」表回显。读取是宽松的：缺字段也列出来，让人能在界面上补齐。
func (r *workbenchRuntime) flowProjects() []application.FlowProjectConfig {
	root := strings.TrimSpace(r.data.Get().Agent.ProjectsDir)
	if root == "" {
		return nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var list []application.FlowProjectConfig
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name() == "_template" {
			continue
		}
		path := filepath.Join(root, entry.Name(), agentflow.ConfigFileName)
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		item := application.FlowProjectConfig{Name: entry.Name()}
		var raw struct {
			Repo   string `json:"repo"`
			Verify string `json:"verify"`
		}
		if json.Unmarshal(data, &raw) == nil {
			item.Repo, item.Verify = raw.Repo, raw.Verify
		}
		if brief, err := os.ReadFile(filepath.Join(root, entry.Name(), agentdispatch.ProjectBriefFile)); err == nil {
			item.Brief = string(brief)
		}
		list = append(list, item)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	return list
}

// saveFlowProjects 把「项目处理配置」表写回各项目目录：建目录、写处理配置
// （保留手填的 timeout、protectedPaths 等字段），缺 项目说明.md 时放一份
// 模板。表格里删掉的项目只删处理配置，目录和说明留给用户自己处理。
func (r *workbenchRuntime) saveFlowProjects(list []application.FlowProjectConfig) string {
	root := strings.TrimSpace(r.data.Get().Agent.ProjectsDir)
	if root == "" {
		return "请先填写项目根路径"
	}
	// 处理配置和项目说明写在项目根路径下。根路径若落在 git 仓库里，这些文件
	// 会被一起提交上去——配置里带本地代码目录和验证命令，不该进版本管理。
	if inside, top := pathInsideGitRepo(root); inside {
		return "项目根路径在 git 仓库里（" + top + "），处理配置会被提交；请换一个代码仓库之外的目录"
	}
	keep := make(map[string]bool, len(list))
	for _, item := range list {
		name := strings.TrimSpace(item.Name)
		if name == "" {
			continue
		}
		repo := strings.TrimSpace(item.Repo)
		verify := strings.TrimSpace(item.Verify)
		if repo == "" || verify == "" {
			return "项目「" + name + "」要同时填代码目录和验证命令"
		}
		dirName := agentdispatch.DirName(name)
		if dirName == "" {
			return "项目名「" + name + "」不能用作目录名"
		}
		dir := filepath.Join(root, dirName)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "创建项目目录失败：" + err.Error()
		}
		keep[dirName] = true
		if err := writeFlowProjectConfig(dir, repo, verify); err != nil {
			return "写处理配置失败：" + err.Error()
		}
		if err := writeProjectBrief(dir, name, repo, verify, item.Brief); err != nil {
			return "写项目说明失败：" + err.Error()
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return ""
	}
	for _, entry := range entries {
		if !entry.IsDir() || keep[entry.Name()] || entry.Name() == "_template" {
			continue
		}
		_ = os.Remove(filepath.Join(root, entry.Name(), agentflow.ConfigFileName))
	}
	return ""
}

// pathInsideGitRepo 判断目录是否落在某个 git 仓库里，返回仓库根路径。
func pathInsideGitRepo(dir string) (bool, string) {
	cmd := exec.Command("git", "-C", dir, "rev-parse", "--show-toplevel")
	out, err := cmd.Output()
	if err != nil {
		return false, ""
	}
	top := strings.TrimSpace(string(out))
	if top == "" {
		return false, ""
	}
	return true, top
}

// writeFlowProjectConfig 更新处理配置里的 repo/verify，其余字段原样保留。
func writeFlowProjectConfig(dir, repo, verify string) error {
	path := filepath.Join(dir, agentflow.ConfigFileName)
	fields := map[string]any{}
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &fields)
	}
	fields["repo"] = repo
	fields["verify"] = verify
	data, err := json.MarshalIndent(fields, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

// writeProjectBrief 写项目说明：人改过的正文优先；留空时不动已有文件，缺
// 文件才放一份带占位符的模板。
func writeProjectBrief(dir, name, repo, verify, brief string) error {
	path := filepath.Join(dir, agentdispatch.ProjectBriefFile)
	if text := strings.TrimSpace(brief); text != "" {
		if !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		return os.WriteFile(path, []byte(text), 0o644)
	}
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	text := "# 项目说明：" + name + "\n\n" +
		"> 供桌面智能体在处理本项目禅道事项前了解项目背景，每次调用都会带上。\n\n" +
		"## 项目是什么\n\n- 一句话目标：\n- 服务对象 / 使用方：\n\n" +
		"## 仓库与运行位置\n\n- 本地仓库路径：`" + repo + "`\n- 分支策略（默认分支、功能分支命名）：\n\n" +
		"## 技术栈\n\n- 语言与框架：\n- 关键依赖：\n- 数据库 / 中间件：\n\n" +
		"## 构建与验证命令（智能体必须遵守）\n\n```sh\n" + verify + "\n```\n\n" +
		"## 注意事项\n\n- 不允许触碰的文件 / 模块：\n- 需要人工确认的操作（如改库、改配置）：\n"
	return os.WriteFile(path, []byte(text), 0o644)
}

// flowAction 是界面上对一条流程能做的一个动作。advance 为 true 表示会调 CLI
// 或跑验证：要占住唯一的名额，可以被「停止」打断。
type flowAction struct {
	advance    bool
	autoRepair bool
	run        func(ctx context.Context, flow *agentflow.Flow, record agentflow.Record) (agentflow.Record, error)
}

// actOnFlow 在后台对一条流程做一个动作。done 在界面线程收到给用户看的原因
// （完成为空）。
func (r *workbenchRuntime) actOnFlow(key, name string, action flowAction, done func(errorMessage string)) {
	if done == nil {
		done = func(string) {}
	}
	go func() {
		defer r.guardPanic(name)
		if _, ok := r.flows.get(key); !ok {
			r.cx.Post(func() { done(flowMissingMessage) })
			return
		}
		runCtx, cancel := context.WithCancel(r.ctx)
		record, ok := r.flows.reserveAction(key, cancel)
		if !ok {
			cancel()
			r.cx.Post(func() { done(flowBusyMessage) })
			return
		}
		released := false
		release := func() {
			if released {
				return
			}
			released = true
			r.flows.release()
			cancel()
		}
		defer release()
		flow, err := r.flowFor(record, action.advance)
		if err == nil && action.advance {
			finishLease, leaseErr := flow.BeginLease(record)
			if leaseErr != nil {
				err = fmt.Errorf("启动处理流程心跳失败：%w", leaseErr)
			} else {
				defer func() {
					if recovered := recover(); recovered != nil {
						panic(recovered)
					}
					_ = finishLease()
				}()
			}
		}
		if err == nil {
			var updated agentflow.Record
			updated, err = action.run(runCtx, flow, record)
			if err == nil && action.autoRepair {
				// 自动修复只在失败集合持续减少时继续；Flow 自己负责
				// 记录每轮证据、上限和停人原因。
				for updated.Stage == agentflow.StageResultReview && updated.FinalVerify != nil && !updated.FinalVerify.OK {
					var progressed bool
					updated, progressed = flow.AutoRepairAfterVerify(runCtx, updated)
					if !progressed {
						break
					}
				}
			}
			if err == nil {
				// 动作本身通常通过 Flow.emit 回调更新；这里再放一次最终记录，
				// 保证没有事件的轻量动作也不会只更新磁盘而漏掉界面状态。
				r.flows.put(updated)
				release()
				r.cx.Post(func() {
					r.publishFlows()
					done("")
				})
				return
			}
		}
		// 处理流程的错误本来就是写给用户看的，原样转述。
		r.log.Infof("处理流程%s没有完成 事项=%s：%v", name, record.ItemKey, err)
		message := err.Error()
		release()
		r.cx.Post(func() { done(message) })
	}()
}

func (r *workbenchRuntime) approveFlow(key string, plan agentflow.Plan, done func(string)) {
	r.actOnFlow(key, "批准方案", flowAction{advance: true, run: func(ctx context.Context, flow *agentflow.Flow, record agentflow.Record) (agentflow.Record, error) {
		return flow.Approve(ctx, record, plan)
	}}, done)
}

func (r *workbenchRuntime) reinvestigateFlow(key, feedback string, done func(string)) {
	r.actOnFlow(key, "重新梳理", flowAction{advance: true, run: func(ctx context.Context, flow *agentflow.Flow, record agentflow.Record) (agentflow.Record, error) {
		return flow.Reinvestigate(ctx, record, feedback)
	}}, done)
}

func (r *workbenchRuntime) rejectFlow(key, reason string, done func(string)) {
	r.actOnFlow(key, "驳回方案", flowAction{run: func(_ context.Context, flow *agentflow.Flow, record agentflow.Record) (agentflow.Record, error) {
		return flow.Reject(record, reason)
	}}, done)
}

func (r *workbenchRuntime) continueFlow(key string, done func(string)) {
	r.actOnFlow(key, "基线失败后继续", flowAction{advance: true, run: func(ctx context.Context, flow *agentflow.Flow, record agentflow.Record) (agentflow.Record, error) {
		return flow.ContinueAfterBaseline(ctx, record)
	}}, done)
}

// executeFlow 重试失败的那一步，或带着意见重做。
func (r *workbenchRuntime) executeFlow(key, feedback string, done func(string)) {
	r.actOnFlow(key, "重试", flowAction{advance: true, run: func(ctx context.Context, flow *agentflow.Flow, record agentflow.Record) (agentflow.Record, error) {
		return flow.Execute(ctx, record, feedback)
	}}, done)
}

func (r *workbenchRuntime) autoRepairFlow(key string, done func(string)) {
	r.actOnFlow(key, "自动修复", flowAction{advance: true, autoRepair: true, run: func(_ context.Context, _ *agentflow.Flow, record agentflow.Record) (agentflow.Record, error) {
		if record.Stage != agentflow.StageResultReview || record.FinalVerify == nil || record.FinalVerify.OK {
			return record, fmt.Errorf("当前结果没有可自动修复的验证失败")
		}
		return record, nil
	}}, done)
}

func (r *workbenchRuntime) acceptFlow(key string, done func(string)) {
	r.actOnFlow(key, "接受结果", flowAction{run: func(_ context.Context, flow *agentflow.Flow, record agentflow.Record) (agentflow.Record, error) {
		return flow.Accept(record)
	}}, done)
}

func (r *workbenchRuntime) acceptFlowWithResults(key string, results []agentflow.AcceptanceResult, done func(string)) {
	r.actOnFlow(key, "接受结果", flowAction{run: func(_ context.Context, flow *agentflow.Flow, record agentflow.Record) (agentflow.Record, error) {
		return flow.AcceptWithResults(record, results)
	}}, done)
}

func (r *workbenchRuntime) abandonFlow(key, reason string, done func(string)) {
	r.actOnFlow(key, "放弃流程", flowAction{run: func(_ context.Context, flow *agentflow.Flow, record agentflow.Record) (agentflow.Record, error) {
		return flow.Abandon(record, reason)
	}}, done)
}

// stopFlow 停掉正在推进的这条流程：CLI 被结束，这一步记为失败。
func (r *workbenchRuntime) stopFlow(key string) {
	if record, ok := r.flows.get(key); ok {
		_ = r.flowStore().RequestLeaseStop(record)
	}
	r.flows.cancel(key)
}

// commentFlow 把人改好的备注写进禅道，并把结果记到流程里。
func (r *workbenchRuntime) commentFlow(key, comment string, done func(errorMessage string)) {
	if done == nil {
		return
	}
	if _, ok := r.flows.get(key); !ok {
		done(flowMissingMessage)
		return
	}
	if strings.TrimSpace(comment) == "" {
		done("请先填写备注内容。")
		return
	}
	if r.readOnly() {
		done(readOnlyMessage)
		return
	}
	controller, generation, _, ok := r.currentController()
	if !ok {
		done("请先登录禅道账号。")
		return
	}
	runCtx, cancel := context.WithCancel(r.ctx)
	reserved, ok := r.flows.reserveAction(key, cancel)
	if !ok {
		cancel()
		done(flowBusyMessage)
		return
	}
	if !r.flows.reserveCommentAttempt(key, reserved) {
		r.flows.release()
		cancel()
		done("这条流程的备注写回已经发起过，请先核实禅道和本地写回记录。")
		return
	}
	item := domain.Item{ID: reserved.ItemID, Type: domain.ItemType(reserved.ItemType)}
	go func() {
		defer r.guardPanic("处理流程写备注")
		defer r.flows.release()
		r.opMu.Lock()
		if !r.isCurrent(generation) {
			r.opMu.Unlock()
			r.cx.Post(func() { done("登录状态变了，请重新发起。") })
			return
		}
		requestCtx, requestCancel := context.WithTimeout(runCtx, 30*time.Second)
		err := controller.AddCommentWithFiles(requestCtx, item, comment, nil)
		requestCancel()
		r.opMu.Unlock()
		entry := agentflow.Writeback{Kind: agentflow.WritebackComment, Summary: "已写备注：" + firstLine(comment)}
		message := ""
		if err != nil {
			entry.Err, message = userMessage(err), userMessage(err)
		}
		if recordErr := r.recordWriteback(key, entry); recordErr != nil && message == "" {
			message = "备注已写入禅道，但本地流程记录失败：" + recordErr.Error()
		}
		r.cx.Post(func() { done(message) })
	}()
}

// noteItemWriteback 把人在详情页做的写操作记到这条事项的流程里：只有停在
// 「写回待定」的流程才记。
func (r *workbenchRuntime) noteItemWriteback(item domain.Item, entry agentflow.Writeback) {
	key, _, ok := r.flows.reserveWriteback(item.Key(), nil)
	if !ok {
		return
	}
	go func() {
		defer r.guardPanic("记录写回")
		defer r.flows.release()
		if err := r.recordWriteback(key, entry); err != nil {
			r.log.Errorf("记录写回失败 流程=%s：%v", key, err)
		}
	}()
}

// writingBack 返回某个事项停在「写回待定」的那条流程的编号；没有时为空。
func (s *flowState) writingBack(itemKey string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, record := range s.records {
		if record.ItemKey == itemKey && record.Stage == agentflow.StageWriteback {
			return key
		}
	}
	return ""
}

// recordWriteback 往流程里记一项写回并刷新界面。
func (r *workbenchRuntime) recordWriteback(key string, entry agentflow.Writeback) error {
	flow := &agentflow.Flow{Store: r.flowStore()}
	record, ok := r.flows.get(key)
	if !ok {
		return errors.New(flowMissingMessage)
	}
	updated, err := flow.AddWriteback(record, entry)
	if err != nil {
		r.log.Errorf("记录写回失败 流程=%s：%v", key, err)
		return err
	}
	r.flows.put(updated)
	r.cx.Post(r.publishFlows)
	return nil
}

// finishFlow 结束流程：写没写回都归档。
func (r *workbenchRuntime) finishFlow(key string, done func(string)) {
	r.actOnFlow(key, "归档", flowAction{run: func(_ context.Context, flow *agentflow.Flow, record agentflow.Record) (agentflow.Record, error) {
		if len(record.Writeback) == 0 {
			var err error
			record, err = flow.AddWriteback(record, agentflow.Writeback{Kind: agentflow.WritebackLocal, Summary: "仅本地归档，跳过禅道写回"})
			if err != nil {
				return record, err
			}
		}
		return flow.FinishWriteback(record)
	}}, done)
}

// analyzeFlows 对多条已选流程做只读业务归纳：只把流程记录里的事项、方案、验证
// 和改动摘要交给 CLI，代码目录保持只读，结果不自动写回禅道或项目知识库。
func (r *workbenchRuntime) analyzeFlows(keys []string, done func(string, string)) {
	if done == nil {
		return
	}
	go func() {
		defer r.guardPanic("分析处理流程")
		if len(keys) == 0 {
			r.cx.Post(func() { done("", "请至少选择一条流程。") })
			return
		}
		var records []agentflow.Record
		for _, key := range keys {
			if record, ok := r.flows.get(key); ok {
				records = append(records, record)
			}
		}
		if len(records) == 0 {
			r.cx.Post(func() { done("", flowMissingMessage) })
			return
		}
		first := records[0]
		for _, record := range records[1:] {
			if record.Project != first.Project || !strings.EqualFold(record.Repo, first.Repo) {
				r.cx.Post(func() { done("跨流程分析必须选择同一项目和代码目录。", "") })
				return
			}
		}
		flow, err := r.flowFor(first, true)
		if err != nil {
			r.cx.Post(func() { done("", err.Error()) })
			return
		}
		prompt := agentflow.AnalysisPrompt(records)
		options := flow.Options
		options.ReadOnly = true
		result, runErr := flow.Runner.Run(r.ctx, flow.Spec, options, prompt, first.Repo)
		if runErr != nil {
			r.cx.Post(func() { done("", "流程分析失败："+runErr.Error()) })
			return
		}
		if strings.TrimSpace(result.Stdout) == "" {
			r.cx.Post(func() { done("", "流程分析没有返回内容。") })
			return
		}
		r.cx.Post(func() { done(result.Stdout, "") })
	}()
}

func (r *workbenchRuntime) saveFlowKnowledge(project, title, content string, sourceKeys []string, done func(string)) {
	if done == nil {
		return
	}
	entries := agentflow.ExtractKnowledgeCandidates(project, title, content, sourceKeys)
	if len(entries) == 0 {
		entries = []agentflow.KnowledgeEntry{{Title: title, Content: content, Project: project, SourceKeys: sourceKeys}}
	}
	var err error
	for _, entry := range entries {
		if addErr := r.knowledgeStore().AddDraft(entry); addErr != nil {
			err = addErr
			break
		}
	}
	if err != nil {
		done("保存业务知识草稿失败：" + err.Error())
		return
	}
	done("")
}

func (r *workbenchRuntime) knowledgeProjectDir(project string) (string, error) {
	_ = project
	path := appdir.KnowledgeDBPath()
	if path == "" {
		path = filepath.Join(r.dataDir, agentflow.KnowledgeDBName)
	}
	return filepath.Dir(path), nil
}

// knowledgeStore returns the one shared knowledge database used by every
// configured project. Project context folders still hold Markdown guidance and
// processing configuration, while mutable knowledge data stays centralized.
func (r *workbenchRuntime) knowledgeStore() agentflow.KnowledgeStore {
	path := appdir.KnowledgeDBPath()
	if path == "" {
		path = filepath.Join(r.dataDir, agentflow.KnowledgeDBName)
	}
	return agentflow.KnowledgeStore{DBPath: path}
}

func (r *workbenchRuntime) loadKnowledge(done func([]agentflow.KnowledgeEntry, string)) {
	if done == nil {
		return
	}
	go func() {
		defer r.guardPanic("读取业务知识")
		var all []agentflow.KnowledgeEntry
		entries, err := r.knowledgeStore().Load()
		if err != nil {
			r.cx.Post(func() { done(nil, "读取业务知识失败："+err.Error()) })
			return
		}
		all = append(all, entries...)
		sort.SliceStable(all, func(i, j int) bool { return all[i].UpdatedAt.After(all[j].UpdatedAt) })
		r.cx.Post(func() { done(all, "") })
	}()
}

func (r *workbenchRuntime) saveKnowledgeEntry(entry agentflow.KnowledgeEntry, done func(string)) {
	if done == nil {
		return
	}
	go func() {
		defer r.guardPanic("保存业务知识")
		var err error
		if entry.ID == "" {
			err = r.knowledgeStore().AddDraft(entry)
		} else {
			// The project field is editable. Locate the existing ID first so a
			// project rename does not strand the entry in the old database.
			err = errors.New("没有找到知识条目")
			store := r.knowledgeStore()
			entries, loadErr := store.Load()
			if loadErr != nil {
				err = loadErr
			} else {
				for _, existing := range entries {
					if existing.ID == entry.ID {
						err = store.Update(entry)
						break
					}
				}
			}
		}
		message := ""
		if err != nil {
			message = "保存业务知识失败：" + err.Error()
		}
		r.cx.Post(func() { done(message) })
	}()
}

func (r *workbenchRuntime) setKnowledgeStatus(id, status string, done func(string)) {
	if done == nil {
		return
	}
	go func() {
		defer r.guardPanic("更新业务知识状态")
		var found error = errors.New("没有找到知识条目")
		store := r.knowledgeStore()
		if err := store.SetStatus(id, status); err == nil {
			found = nil
		}
		message := ""
		if found != nil {
			message = "更新业务知识状态失败：" + found.Error()
		}
		r.cx.Post(func() { done(message) })
	}()
}

// flowTimeline 读一条流程的事件流。
func (r *workbenchRuntime) flowTimeline(key string, done func([]agentflow.Event, string)) {
	if done == nil {
		return
	}
	record, ok := r.flows.get(key)
	if !ok {
		done(nil, flowMissingMessage)
		return
	}
	go func() {
		defer r.guardPanic("读取处理流程时间线")
		events, err := r.flowStore().Timeline(record)
		if err != nil {
			r.cx.Post(func() { done(nil, "读取时间线失败："+err.Error()) })
			return
		}
		r.cx.Post(func() { done(events, "") })
	}()
}

// flowFile 读记录目录里的一个文件（差异、输出、提示词、验证结果）。
func (r *workbenchRuntime) flowFile(key, rel string, done func(content string, errorMessage string)) {
	if done == nil {
		return
	}
	record, ok := r.flows.get(key)
	if !ok {
		done("", flowMissingMessage)
		return
	}
	go func() {
		defer r.guardPanic("读取处理流程文件")
		data, err := r.flowStore().Read(record, rel)
		if err != nil {
			r.cx.Post(func() { done("", "读取失败："+err.Error()) })
			return
		}
		content := string(data)
		if len(content) > maxFlowFileBytes {
			content = cutAtRune(content, maxFlowFileBytes) + "\n…（文件太大，界面只显示开头部分，完整内容在记录目录里）"
		}
		r.cx.Post(func() { done(content, "") })
	}()
}

// openFlowDir 在资源管理器里打开一条流程的记录目录。
func (r *workbenchRuntime) openFlowDir(key string) {
	record, ok := r.flows.get(key)
	if !ok || record.Dir == "" {
		r.postNotice(flowMissingMessage)
		return
	}
	if err := openDirectory(record.Dir); err != nil {
		r.postNotice("无法打开记录目录：" + err.Error())
	}
}

// flowLoop 定时看有没有新的待办可以生成方案。只提醒、不动手。
func (r *workbenchRuntime) flowLoop(ctx context.Context) {
	first := time.NewTimer(flowReminderFirstRun)
	defer first.Stop()
	ticker := time.NewTicker(flowReminderInterval)
	defer ticker.Stop()
	recoveryTicker := time.NewTicker(flowAutoRecoveryInterval)
	defer recoveryTicker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-first.C:
			r.remindFlowCandidates()
		case <-ticker.C:
			r.remindFlowCandidates()
		case <-recoveryTicker.C:
			r.checkInterruptedFlows()
		}
	}
}

// checkInterruptedFlows 扫描本地心跳租约。只有 Busy 且租约过期的流程才会
// 进入自动恢复；活动令牌仍在时跳过，避免把慢任务误判为中断。
func (r *workbenchRuntime) checkInterruptedFlows() {
	now := time.Now()
	for _, record := range r.flows.snapshot() {
		if !record.Stage.Busy() {
			continue
		}
		lease, err := r.flowStore().LoadLease(record)
		if err != nil || !lease.Active || lease.StopRequested || now.Sub(lease.HeartbeatAt) < flowLeaseStaleAfter {
			continue
		}
		r.autoRecoverFlow(record)
	}
}

// autoRecoverFlow 先收尾中断步骤，再只续跑一次。基线验证中断不自动跳过，
// 因为未知的基线结果不能被工具默认为通过。
func (r *workbenchRuntime) autoRecoverFlow(record agentflow.Record) {
	r.actOnFlow(record.Key(), "自动恢复", flowAction{advance: true, run: func(ctx context.Context, flow *agentflow.Flow, current agentflow.Record) (agentflow.Record, error) {
		current = flow.Recover(ctx, current)
		if current.Stage == agentflow.StageBaselineFailed {
			current.AutoRecoveryState = agentflow.AutoRecoveryStateFailed
			current.AutoRecoveryReason = "基线验证中断，未知结果必须由人决定"
			if err := flow.EmitAutoRecoveryState(&current, agentflow.AutoRecoveryStateFailed); err != nil {
				return current, err
			}
			return current, nil
		}
		if current.Stage != agentflow.StageExecFailed {
			return current, nil
		}
		if current.AutoRecoveryCount >= flowAutoRecoveryLimit {
			current.AutoRecoveryState = agentflow.AutoRecoveryStateExhausted
			current.AutoRecoveryReason = fmt.Sprintf("自动恢复已达到上限 %d 次", flowAutoRecoveryLimit)
			if err := flow.EmitAutoRecoveryState(&current, agentflow.AutoRecoveryStateExhausted); err != nil {
				return current, err
			}
			return current, nil
		}
		current.AutoRecoveryCount++
		current.AutoRecoveryState = agentflow.AutoRecoveryStateRecovering
		current.AutoRecoveryReason = "检测到进程异常退出，正在从中断位置继续"
		if err := flow.EmitAutoRecoveryState(&current, agentflow.AutoRecoveryStateRecovering); err != nil {
			return current, err
		}
		var next agentflow.Record
		var err error
		if current.FailedAt == agentflow.FailedAtInvestigate {
			next, err = flow.Reinvestigate(ctx, current, "检测到上次进程异常退出，已自动从中断位置继续梳理。")
		} else {
			next, err = flow.Execute(ctx, current, "检测到上次进程异常退出，已自动从中断位置继续。")
		}
		if err != nil {
			current.AutoRecoveryState = agentflow.AutoRecoveryStateFailed
			current.AutoRecoveryReason = "自动恢复调用失败：" + err.Error()
			_ = flow.EmitAutoRecoveryState(&current, agentflow.AutoRecoveryStateFailed)
			return current, err
		}
		if next.Stage == agentflow.StageExecFailed {
			next.AutoRecoveryState = agentflow.AutoRecoveryStateFailed
			next.AutoRecoveryReason = "自动恢复后流程仍然失败，等待人工接管"
			if emitErr := flow.EmitAutoRecoveryState(&next, agentflow.AutoRecoveryStateFailed); emitErr != nil {
				return next, emitErr
			}
			return next, nil
		}
		next.AutoRecoveryState = agentflow.AutoRecoveryStateRecovered
		next.AutoRecoveryReason = fmt.Sprintf("自动恢复第 %d 次完成", next.AutoRecoveryCount)
		if emitErr := flow.EmitAutoRecoveryState(&next, agentflow.AutoRecoveryStateRecovered); emitErr != nil {
			return next, emitErr
		}
		return next, nil
	}}, nil)
}

// remindFlowCandidates 提醒有新的待办可以生成方案。要同时满足：处理流程已
// 打开、CLI 已选、禅道连着且不是只读、事项所在的项目配好了处理配置。同一条
// 事项只提醒一次。
func (r *workbenchRuntime) remindFlowCandidates() {
	settings := r.data.Get()
	if !settings.CLI.Enabled || strings.TrimSpace(settings.CLI.Client) == "" {
		return
	}
	if settings.ReadOnly || settings.NeedsLogin || !settings.Connected {
		return
	}
	items := settings.AllItems
	if len(items) == 0 {
		items = settings.Items
	}
	if r.flowReminded == nil {
		r.flowReminded = map[string]bool{}
	}
	seen := map[string]bool{}
	var fresh []domain.Item
	// 一个项目只查一次处理配置。
	configured := map[string]bool{}
	projectReady := func(project string) bool {
		if ready, known := configured[project]; known {
			return ready
		}
		projectDir, err := agentdispatch.ProjectContextDir(settings.Agent.ProjectsDir, project)
		if err == nil {
			_, err = agentflow.LoadConfig(projectDir)
		}
		configured[project] = err == nil
		return err == nil
	}
	for _, item := range items {
		seen[item.Key()] = true
		if !flowSupported(item) || domain.Finished(item.Status) || item.Project == "" || r.flowReminded[item.Key()] {
			continue
		}
		if _, open := r.flows.open(item.Key(), ""); open {
			continue
		}
		if !projectReady(item.Project) {
			continue
		}
		fresh = append(fresh, item)
	}
	// 列表里已经没有的事项不再占着「提醒过」的名额：它再出现时重新提醒。
	for key := range r.flowReminded {
		if !seen[key] {
			delete(r.flowReminded, key)
		}
	}
	if len(fresh) == 0 {
		return
	}
	for _, item := range fresh {
		r.flowReminded[item.Key()] = true
	}
	notification := core.Notification{ID: "flow-candidates", Title: "有新的待办可以处理", Body: flowCandidateBody(fresh)}
	r.cx.Post(func() { _ = r.cx.ShowNotification(notification, nil) })
}

// flowSupported 报告这种事项能不能走处理流程。
func flowSupported(item domain.Item) bool {
	switch item.Type {
	case domain.ItemBug, domain.ItemTask, domain.ItemStory:
		return true
	}
	return false
}

func flowCandidateBody(items []domain.Item) string {
	names := make([]string, 0, 3)
	for _, item := range items {
		if len(names) == 3 {
			break
		}
		names = append(names, "「"+item.Title+"」")
	}
	body := strings.Join(names, "、")
	if len(items) > 3 {
		body += fmt.Sprintf(" 等 %d 条", len(items))
	}
	return ui.ItemTypeLabel(items[0].Type) + " " + body + " 可以生成方案：打开事项详情，点「生成方案」。"
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// firstLine 取备注的第一行，作为写回记录的摘要。
func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	runes := []rune(line)
	if len(runes) > 60 {
		line = string(runes[:60]) + "…"
	}
	return line
}

// writebackActionLabel 是写回记录里对禅道操作的叫法。
func writebackActionLabel(action string) string {
	if label := map[string]string{
		"resolve": "解决", "finish": "完成", "close": "关闭", "activate": "激活", "start": "开始",
		"pause": "暂停", "cancel": "取消", "restart": "继续", "assignTo": "指派", "confirm": "确认",
		"recordWorkhour": "记录工时", "edit": "编辑", "change": "变更",
	}[action]; label != "" {
		return label
	}
	return action
}
