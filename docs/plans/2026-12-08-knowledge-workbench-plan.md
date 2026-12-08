# 业务知识库审核工作台实施计划

> **For Claude:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task.

**Goal:** 将业务知识页从基础表单升级为专业审核工作台，提升筛选、可信度判断、编辑和审批效率。

**Architecture:** 保留现有 `FlowHandlers` 和本地知识库回调；页面内部增加筛选信号、统计摘要、阅读态/编辑态切换和审核风险提示。数据保存继续通过现有本地回调，不触碰禅道接口。

**Tech Stack:** Go、nsgo UI、现有 `agentflow.KnowledgeEntry`、UI 单元测试。

---

### Task 1: 重构知识页布局

**Files:**
- Modify: `internal/ui/knowledge_page.go`
- Test: `internal/ui/knowledge_page_test.go`

**Steps:**
1. 增加状态、项目、类型筛选和统计摘要。
2. 左栏按待审核优先显示知识卡片，并显示状态、置信度、证据等级、更新时间。
3. 右栏默认显示阅读态，编辑态由“编辑”进入。
4. 在阅读态增加风险提示、来源流程和标签信息。
5. 固定底部审核操作栏，保存后回到草稿状态并刷新列表。
6. 补 UI 测试验证统计、筛选、阅读态和审核操作。

### Task 2: 验证

**Steps:**
1. 运行知识库 UI 测试。
2. 运行 `gofmt`、`go vet ./...`、`git diff --check`。
3. 运行 `go test ./... -count=1`。
4. 确认测试只使用假回调和本地临时数据。
