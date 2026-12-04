# 工作台、事项处理与智能体调度优化实施计划

> **For Claude:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task.

**Goal:** 修复全量筛选失败后无法就地重试、同一事项操作表单被旧响应覆盖、智能体调度在结果跟踪期间提前释放并发锁三个问题。

**Architecture:** 沿用现有 Signal、回调接缝与调度服务结构。只增加显式重试入口、表单请求序号、以及覆盖完整运行周期的并发标志持有，不引入新组件。

**Tech Stack:** Go 1.27.3、NSGo UI 测试桩（`internal/ui/nsgotest`）、`go test`、临时目录夹具。

**硬性约束：** 全程不得对正式禅道发起写操作。只允许运行单元测试与本地构建；测试一律使用 UI 测试桩、假客户端与 `t.TempDir()`，不启动真实应用、不调用任何禅道 HTTP 接口。

---

### Task 1: 工作台全量筛选失败可就地重试

**背景：** 按页模式下，项目/搜索筛选需要先拉全量未完成指派。`OnLoadAll` 失败后界面只显示「全部记录加载失败，项目/搜索仅筛选当前页」，用户必须重新输入筛选条件才能再试。项目概览对话框同样只降级统计，没有重试入口。

**Files:**
- Modify: `internal/ui/workbench.go:403`（把 `props.OnLoadAll` 传进列表）
- Modify: `internal/ui/workbench.go:410`（`workbenchList` 增加 `retryAll func()` 形参）
- Modify: `internal/ui/workbench.go:432-466`（状态行改为行容器，失败时追加「重试完整筛选」）
- Modify: `internal/ui/local_browse.go:160-166`（概览 Footer 增加「重试完整统计」）
- Test: `internal/ui/workbench_full_filter_test.go:202`、`:244`

**Step 1: 写失败场景的测试**

在 `internal/ui/workbench_full_filter_test.go` 末尾追加（保留已有测试）：

```go
func TestProjectOverviewRetriesFullLoadAfterFailure(t *testing.T) {
	var app *nsgotest.App
	var data *core.Signal[WorkbenchData]
	var calls int
	app = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		data = core.NewSignalFunc(cx, WorkbenchData{
			Connected: true,
			Totals:    map[domain.ItemType]int{domain.ItemTask: 1},
			Total:     1,
		}, nil)
		return Workbench(cx, WorkbenchProps{
			DataFunc: data.Get,
			OnLoadPage: func(_ domain.ItemType, _, _ int, done func([]domain.Item, int, string)) {
				done([]domain.Item{{ID: "1", Type: domain.ItemTask, Title: "本机任务", Project: "本机项目"}}, 1, "")
			},
			OnLoadAll: func() {
				calls++
				next := data.Get()
				next.AllLoading = false
				next.AllError = ""
				if calls == 1 {
					next.AllError = "模拟读取失败"
				} else {
					next.AllLoaded = true
					next.AllItems = []domain.Item{{ID: "2", Type: domain.ItemTask, Title: "完整列表任务", Project: "本机项目"}}
				}
				data.Set(next)
			},
		})
	}, workbenchTestOptions()...)
	app.Press("id:open-projects")
	app.Settle()
	app.Find("text:全部记录加载失败，暂按当前页统计")
	app.Press("id:retry-project-overview")
	app.Settle()
	app.Find("text:全部未完成指派 1 条")
	app.Find("id:local-projects >> text:任务 1 · 需求 0 · Bug 0")
	if calls != 2 {
		t.Fatalf("full-load attempts = %d, want 2", calls)
	}
}

func TestSearchFullLoadFailureCanBeRetried(t *testing.T) {
	var app *nsgotest.App
	var data *core.Signal[WorkbenchData]
	var calls int
	app = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		data = core.NewSignalFunc(cx, WorkbenchData{
			Connected: true,
			Totals:    map[domain.ItemType]int{domain.ItemTask: 1},
			Total:     1,
		}, nil)
		return Workbench(cx, WorkbenchProps{
			DataFunc: data.Get,
			OnLoadPage: func(_ domain.ItemType, _, _ int, done func([]domain.Item, int, string)) {
				done([]domain.Item{{ID: "1", Type: domain.ItemTask, Title: "匹配任务", Project: "项目"}}, 1, "")
			},
			OnLoadAll: func() {
				calls++
				next := data.Get()
				next.AllError = ""
				next.AllLoading = false
				if calls == 1 {
					next.AllError = "模拟读取失败"
				} else {
					next.AllLoaded = true
					next.AllItems = []domain.Item{{ID: "2", Type: domain.ItemTask, Title: "匹配任务", Project: "项目"}}
				}
				data.Set(next)
			},
		})
	}, workbenchTestOptions()...)
	app.Type("id:local-query", "匹配")
	app.Press("id:local-search")
	app.Settle()
	app.Find("id:retry-full-filter")
	app.Press("id:retry-full-filter")
	app.Settle()
	app.Find("text:1 条记录")
	if calls != 2 {
		t.Fatalf("full-load attempts = %d, want 2", calls)
	}
}
```

**Step 2: 运行测试确认失败**

Run: `go test ./internal/ui -run 'TestProjectOverviewRetriesFullLoadAfterFailure|TestSearchFullLoadFailureCanBeRetried' -count=1`
Expected: FAIL，报找不到 `id:retry-project-overview` / `id:retry-full-filter`。

**Step 3: 状态行加重试按钮**

`internal/ui/workbench.go:403` 调用处补最后一个实参：

```go
workbenchList(cx, entries, totalItems, loadPage, page, pageSize, selection, onSelectionChange, emptyMessage, initialLoad, filter, changesOnly, browse, props.data, listRef, useFullSet, props.OnLoadAll),
```

`internal/ui/workbench.go:410` 签名末尾增加 `retryAll func()`：

```go
func workbenchList(cx *core.Scope, entries func() []listEntry, totalItems func() int, loadPage func(int, int), page, pageSize *core.Signal[int], selection *ui.Selection, onSelectionChange func(*ui.Selection), emptyMessage func() string, loading func() bool, filter *core.Signal[itemFilter], changesOnly *core.Signal[bool], browse *localBrowse, data func() WorkbenchData, listRef *core.Ref, useFullSet func() bool, retryAll func()) core.Node {
```

把原来的单行状态文本包进行容器，并在失败且存在筛选条件时给出按钮：

```go
core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Wrap: core.Wrap}, Children: []core.Node{
	core.Text{ContentFunc: func() string {
		scope := snapshotScope(data())
		if project := browse.project.Get(); project != "" {
			scope += " · 项目：" + project
		}
		if q := browse.query.Get(); q != "" {
			scope += " · 搜索：" + q
		}
		if loadPage != nil {
			switch {
			case data().AllLoading:
				scope += " · 正在加载全部未完成记录…"
			case useFullSet():
				scope += fmt.Sprintf(" · 项目/搜索覆盖全部未完成记录（共 %d 条）", len(data().AllItems))
			case data().AllError != "":
				scope += " · 全部记录加载失败，项目/搜索仅筛选当前页"
			case browse.project.Get() != "" || browse.query.Get() != "":
				scope += " · 项目/搜索仅筛选当前页"
			}
		}
		return scope
	}, MaxLines: 2, Style: ui.TypeCaption, StyleFunc: ui.Colored(colors.Muted)},
	core.Show{When: func() bool {
		return retryAll != nil && loadPage != nil && (browse.project.Get() != "" || browse.query.Get() != "") && data().AllError != "" && !data().AllLoading
	}, Then: func(*core.Scope) core.Node {
		return ui.Button{Text: "重试完整筛选", TestID: "retry-full-filter", Variant: ui.ButtonGhost, OnPress: func() {
			if data().AllError != "" {
				// 失败后不自动轮询重试，这里只响应用户的显式点击。
				retryAll()
			}
		}}
	}},
}},
```

**Step 4: 项目概览加重试按钮**

`internal/ui/local_browse.go` 的 `overview` 尾部，把单个「关闭」按钮换成：

```go
}, Footer: []core.Node{
	core.Show{When: func() bool { return paged && data().AllError != "" && !data().AllLoading }, Then: func(*core.Scope) core.Node {
		return ui.Button{Text: "重试完整统计", TestID: "retry-project-overview", Variant: ui.ButtonOutline, OnPress: requestAll}
	}},
	ui.Button{Text: "关闭", Variant: ui.ButtonOutline, OnPress: func() { b.projectsOpen.Set(false) }},
}}
```

**Step 5: 运行测试确认通过**

Run: `go test ./internal/ui -run 'TestWorkbenchProjectFilterFallsBackWhenFullLoadFails|TestProjectOverviewRetriesFullLoadAfterFailure|TestSearchFullLoadFailureCanBeRetried' -count=1`
Expected: `ok chandao/zentaotray/internal/ui`

**Step 6: 提交**

```bash
git add internal/ui/workbench.go internal/ui/local_browse.go internal/ui/workbench_full_filter_test.go
git commit -m "fix: 全量筛选失败后就地重试"
```

---

### Task 2: 操作表单只接受当前请求的响应

**背景：** `open` 的回调用「事项 key + 动作 id」判断是否仍属于当前表单。同一事项同一动作关闭后立刻重开时，两个请求的 key 与动作完全相同，旧回调会通过校验并覆盖新表单的字段。

**Files:**
- Modify: `internal/ui/item_actions.go:93-101`（控制器增加请求序号）
- Modify: `internal/ui/item_actions.go:190-215`（`open` 递增序号并校验）
- Modify: `internal/ui/item_actions.go:221-226`（`closeForm` 递增序号）
- Test: `internal/ui/item_actions_test.go:213`

**Step 1: 写乱序回调的回归测试**

```go
func TestItemActionFormIgnoresResponseFromClosedRequest(t *testing.T) {
	items := []domain.Item{
		{ID: "110", Type: domain.ItemBug, Title: "竞态测试", Status: "active"},
	}
	var callbacks []func(domain.ActionForm, string)
	props := WorkbenchProps{Data: WorkbenchData{Connected: true, Items: items}}
	props.OnLoadItemActionForm = func(_ domain.Item, _ string, done func(domain.ActionForm, string)) {
		callbacks = append(callbacks, done)
	}
	app := startWorkbench(t, props)
	app.Press("id:item-list >> text:竞态测试")
	app.Settle()
	app.Press("id:item-action-resolve")
	app.Settle()
	app.Find("id:item-action-form-loading")
	app.Press("id:cancel-item-action")
	app.Press("id:item-action-resolve")
	app.Settle()
	if len(callbacks) != 2 {
		t.Fatalf("form-load requests = %d, want 2", len(callbacks))
	}
	app.Post(func() {
		callbacks[1](domain.ActionForm{Action: "resolve", Fields: []domain.ActionField{
			{Name: "latest", Label: "最新表单", Kind: domain.ActionFieldText, Value: "new"},
		}}, "")
		callbacks[0](domain.ActionForm{Action: "resolve", Fields: []domain.ActionField{
			{Name: "stale", Label: "过期表单", Kind: domain.ActionFieldText, Value: "old"},
		}}, "")
	})
	app.Settle()
	app.Find("text:最新表单")
	if app.Exists("text:过期表单") {
		t.Fatal("late response from the closed form replaced the active form")
	}
}
```

**Step 2: 运行测试确认失败**

Run: `go test ./internal/ui -run TestItemActionFormIgnoresResponseFromClosedRequest -count=1`
Expected: FAIL，`late response from the closed form replaced the active form`。

**Step 3: 加请求序号**

控制器结构体加字段（`formRequest` 只在 UI 线程读写，不需要锁）：

```go
type itemActionController struct {
	props       WorkbenchProps
	selected    func() domain.Item
	pending     *core.Signal[itemActionRequest]
	form        *core.Signal[itemActionFormState]
	values      *core.Signal[itemActionValues]
	formErr     *core.Signal[string]
	feedback    *core.Signal[itemActionFeedback]
	formRequest uint64
	// running 记录正在执行的事项；同一事项在完成前不接受重复提交。
	running *core.Signal[string]
	// reload 在写操作成功后自增，通知详情重新拉取正文与历史。
	reload *core.Signal[int]
}
```

`open` 开头递增并捕获序号，回调里先比序号再比事项/动作：

```go
func (c *itemActionController) open(item domain.Item, def itemActionDef) {
	c.formRequest++
	request := c.formRequest
	c.feedback.Set(itemActionFeedback{})
	c.formErr.Set("")
	...
	c.props.OnLoadItemActionForm(item, def.id, func(form domain.ActionForm, errMessage string) {
		current := c.form.Get()
		if request != c.formRequest || current.item.Key() != item.Key() || current.action.id != def.id {
			return
		}
		...
	})
}
```

`closeForm` 也要让在途请求失效：

```go
func (c *itemActionController) closeForm() {
	c.formRequest++
	c.form.Set(itemActionFormState{})
	c.values.Set(itemActionValues{})
	c.formErr.Set("")
}
```

**Step 4: 运行测试确认通过**

Run: `go test ./internal/ui -run 'TestItemActionForm' -count=1`
Expected: `ok chandao/zentaotray/internal/ui`

**Step 5: 提交**

```bash
git add internal/ui/item_actions.go internal/ui/item_actions_test.go
git commit -m "fix: 操作表单忽略已关闭请求的响应"
```

---

### Task 3: 调度互斥覆盖结果跟踪周期

**背景：** `Dispatch` 用 `defer` 在返回时把 `running` 置回 false，但结果跟踪在后台 goroutine 里继续。注入完成到结果回收之间，用户可以再发起一次调度，两个任务同时运行，违反「全局单并发」。

**Files:**
- Modify: `internal/infrastructure/agentdispatch/dispatch.go:206-267`（`Dispatch` 早退释放、成功后移交）
- Modify: `internal/infrastructure/agentdispatch/dispatch.go:654-710`（`trackResult` 收尾释放）
- Test: `internal/infrastructure/agentdispatch/agentdispatch_test.go:422` 之后新增

**Step 1: 写「跟踪期间必须拒绝第二次调度」的测试**

```go
// 注入已返回、后台仍在等结果时，第二次调度必须被拒绝；跟踪收尾后恢复。
func TestDispatchHoldsConcurrencyUntilTrackingEnds(t *testing.T) {
	svc, _, root := dispatchFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finished := make(chan string, 1)
	settings := Settings{ProjectsRoot: root, Client: ClientZCode, ExePath: "zcode.exe", Timeout: 5 * time.Second}
	_, _, err := svc.Dispatch(DispatchRequest{
		Item:     domain.Item{ID: "108", Type: domain.ItemTask, Project: "Web 平台", Title: "长任务"},
		RunsRoot: root,
		Settings: settings,
		Ctx:      ctx,
		OnFinish: func(status, _ string) { finished <- status },
	})
	if err != nil {
		t.Fatalf("first Dispatch: %v", err)
	}
	// Dispatch 已返回（注入完成），但 result.md 还没出现。
	if _, _, err := svc.Dispatch(DispatchRequest{
		Item:     domain.Item{ID: "109", Type: domain.ItemTask, Project: "Web 平台", Title: "第二个任务"},
		RunsRoot: root,
		Settings: settings,
		Ctx:      context.Background(),
	}); err == nil || !strings.Contains(err.Error(), "已有智能体任务在执行") {
		t.Fatalf("second dispatch error = %v, want busy", err)
	}
	cancel()
	select {
	case status := <-finished:
		if status != "timeout" {
			t.Fatalf("first run status = %q, want timeout", status)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("后台结果跟踪没有收尾")
	}
	// 收尾后必须能再次调度；用短超时并等它结束，避免残留 goroutine。
	second := make(chan struct{}, 1)
	if _, _, err := svc.Dispatch(DispatchRequest{
		Item:     domain.Item{ID: "110", Type: domain.ItemTask, Project: "Web 平台", Title: "第三个任务"},
		RunsRoot: root,
		Settings: Settings{ProjectsRoot: root, Client: ClientZCode, ExePath: "zcode.exe", Timeout: 60 * time.Millisecond},
		Ctx:      context.Background(),
		OnFinish: func(string, string) { second <- struct{}{} },
	}); err != nil {
		t.Fatalf("dispatch after finish: %v", err)
	}
	select {
	case <-second:
	case <-time.After(3 * time.Second):
		t.Fatal("第二次调度没有收尾")
	}
}
```

**Step 2: 运行测试确认失败**

Run: `go test ./internal/infrastructure/agentdispatch -run TestDispatchHoldsConcurrencyUntilTrackingEnds -count=1`
Expected: FAIL，`second dispatch error = <nil>, want busy`。

**Step 3: 把释放移到跟踪收尾**

`Dispatch` 中删除原 `defer`，改为「早退释放 + 成功后移交」：

```go
s.mu.Lock()
if s.running {
	s.mu.Unlock()
	return nil, "", errors.New("已有智能体任务在执行，请等它结束")
}
s.running = true
s.mu.Unlock()

// 注入完成后 Dispatch 就返回，但结果跟踪还在后台；并发标志由
// trackResult 收尾释放。解析目录、建 run、写 prompt 失败属于早退，
// 在这里释放，避免一次失败把服务永久锁死。
handedOff := false
defer func() {
	if !handedOff {
		s.releaseRunning()
	}
}()
```

在启动后台跟踪前标记移交：

```go
handedOff = true
go s.trackResult(req, run, callback, injected, message)
return run, message, nil
```

新增释放方法：

```go
// releaseRunning 释放全局并发标志；重复调用无害。
func (s *Service) releaseRunning() {
	s.mu.Lock()
	s.running = false
	s.mu.Unlock()
}
```

`trackResult` 用 `sync.Once` 保证只释放一次，并且在回调前释放，让 `OnFinish` 里可以立刻发起下一次调度：

```go
func (s *Service) trackResult(req DispatchRequest, run *Run, callback *callbackServer, injected bool, injectedMessage string) {
	ctx, cancel := context.WithTimeout(req.Ctx, req.Settings.Timeout)
	defer cancel()
	defer callback.close()
	ticker := time.NewTicker(s.pollInterval)
	defer ticker.Stop()
	if s.pollInterval <= 0 {
		ticker.Reset(time.Second)
	}

	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(s.releaseRunning) }
	// 兜底：panic 或异常返回也不能把并发标志留在 true。
	defer release()

	finish := func(status, message string) {
		// 先释放再回调：OnFinish 里可以直接发起下一次调度。
		release()
		if req.OnFinish != nil {
			req.OnFinish(status, message)
		}
	}
	...
}
```

**Step 4: 运行测试确认通过**

Run: `go test ./internal/infrastructure/agentdispatch -count=1`
Expected: `ok chandao/zentaotray/internal/infrastructure/agentdispatch`

**Step 5: 提交**

```bash
git add internal/infrastructure/agentdispatch/dispatch.go internal/infrastructure/agentdispatch/agentdispatch_test.go
git commit -m "fix: 调度并发锁持有到结果跟踪结束"
```

---

### Task 4: 集成验证（不触碰正式禅道）

**Step 1: 相关包测试**

Run: `go test -count=1 ./internal/ui ./internal/infrastructure/agentdispatch`
Expected: 两个包均 `ok`。

**Step 2: 全量测试**

Run: `go test -count=1 ./...`
Expected: 全部 `ok`，无 FAIL。

**Step 3: 静态检查与格式**

Run: `go vet ./... && gofmt -l . && git diff --check`
Expected: `go vet` 无输出；`gofmt -l .` 只允许出现 `.nsgo` 生成物；`git diff --check` 无输出。

**Step 4: 确认验证链路无禅道写操作**

Run: `git grep -n "zentao" -- internal/ui/workbench_full_filter_test.go internal/ui/item_actions_test.go internal/infrastructure/agentdispatch/agentdispatch_test.go`
Expected: 只匹配包导入路径 `chandao/zentaotray/internal/domain` 与 `https://zentao.example.invalid/...` 示例地址；没有任何可解析的真实主机名。测试只使用 `nsgotest` 桩、假平台与临时目录，不启动应用、不访问任何禅道地址。
