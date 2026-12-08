# 处理流程决策驾驶舱界面实施计划

> **For Claude:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task.

**Goal:** 将处理流程页面调整为先展示人工决策、风险和下一步动作的决策驾驶舱。

**Architecture:** 复用现有 `flowsBody`、`flowOverview`、`flowCard`、`flowPanel.head` 和阶段面板，在 UI 层增加纯函数计算风险与下一步文案。业务状态机、FlowHandlers 和记录格式保持不变。

**Tech Stack:** Go、nsgo UI、现有 `nsgotest` UI 测试。

---

### Task 1: 增加流程风险与下一步纯函数

**Files:**
- Modify: `internal/ui/flows_page.go`
- Test: `internal/ui/flows_page_test.go`

**Steps:**
1. 为等待、运行、失败、结果待确认、写回和归档阶段定义用户可读的下一步文案。
2. 汇总验证失败、保护路径、仓库约束、方案偏离、人工决策和自动恢复耗尽为风险计数与短文案。
3. 添加纯函数测试覆盖无风险、验证失败和等待人工决策。

### Task 2: 重排首页概览与流程卡片

**Files:**
- Modify: `internal/ui/flows_page.go`
- Test: `internal/ui/flows_page_test.go`

**Steps:**
1. 将概览指标改为待我处理、运行中、有风险、已归档。
2. 在流程卡片中加入下一步文案和风险徽标，保留阶段色标、编号和最近更新时间。
3. 调整首屏间距和文字层级，使下一步和风险位于标题下方。
4. 更新 UI 测试检查四个指标、下一步和风险徽标。

### Task 3: 优化详情头部与阶段面板首屏

**Files:**
- Modify: `internal/ui/flows_page.go`, `internal/ui/flows_plan_panel.go`, `internal/ui/flows_result_panel.go`
- Test: `internal/ui/flows_page_test.go`

**Steps:**
1. 在详情头部增加当前决策摘要和风险摘要。
2. 方案面板将人工问题、验收标准和风险提示放到可编辑内容之前。
3. 结果面板将验证、改动规模、风险摘要放在 CLI 结论和证据之前。
4. 保持现有 TestID 和操作回调兼容，补充风险摘要测试。

### Task 4: 格式化与验证

**Steps:**
1. 运行 `gofmt`。
2. 运行 `go test ./internal/ui -count=1`。
3. 运行 `go vet ./...`、`git diff --check` 和必要的全量测试。
