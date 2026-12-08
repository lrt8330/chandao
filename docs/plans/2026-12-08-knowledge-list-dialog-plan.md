# 业务知识单列审核工作台实施计划

> **For Codex:** 按任务顺序实现并在每个任务后运行针对性测试。

**Goal:** 将业务知识页改为高性能单列摘要列表，详情通过弹窗查看和审核。

**Architecture:** 保留现有 `KnowledgeEntry` 和 `FlowHandlers`，只重构 `internal/ui/knowledge_page.go` 的展示状态与节点树；列表采用分页信号，详情和编辑分别使用独立 Dialog。

**Tech Stack:** Go、NSGo core/ui、现有 UI 测试工具。

---

### Task 1: 重构列表状态与筛选

**Files:**
- Modify: `internal/ui/knowledge_page.go`
- Test: `internal/ui/knowledge_page_test.go`

1. 增加类型筛选和分页信号。
2. 将过滤字段限制为摘要字段和正文前 800 个字符。
3. 列表只渲染当前页，追加“加载更多”操作。

### Task 2: 改成单列摘要列表

**Files:**
- Modify: `internal/ui/knowledge_page.go`

1. 删除左右双栏编辑器布局。
2. 使用全宽列表容器和低密度摘要行。
3. 首屏自动显示统计概览，避免空白详情区。

### Task 3: 增加详情弹窗

**Files:**
- Modify: `internal/ui/knowledge_page.go`
- Test: `internal/ui/knowledge_page_test.go`

1. 行点击打开 `knowledge-detail-dialog`。
2. 弹窗复用正文、来源、质量指标和审核操作。
3. 关闭弹窗不清除搜索、筛选和列表分页状态。

### Task 4: 验证

运行：

```powershell
go test ./internal/ui -run 'TestKnowledge' -count=1
go vet ./...
git diff --check
```
