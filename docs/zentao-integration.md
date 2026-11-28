# 禅道集成指南

本文记录 chandao 与禅道服务器的集成方式、验证状态与排障方法，供后续
维护与实机校验使用。适用禅道 22.7（其余版本未验证，老版走 legacy 解析
分支，夹具见 `testdata/*_legacy.html`）。

## 数据同步（只读）

### 端点

指派列表统一走 `my` 模块，每页 100 条：

```
GET index.php?m=my&f={task|bug|story}&browseType=assignedTo&param=0&orderBy={id_desc|lastEditedDate_desc}&recTotal=0&recPerPage=100&pageID=N
```

- 全量同步按 `id_desc` 翻页，只保留未完结状态
- 增量同步按 `lastEditedDate_desc` 翻页，遇整页旧数据即停（含 2 分钟
  安全余量，覆盖时间戳精度与时钟偏差）
- 需求页没有项目列，项目名退回 `c-plan`，再退 `c-product`
- 任务/Bug/需求任一类抓取或解析失败，整轮刷新失败并保留上一基线：
  不会把「抓取失败」当成「该类已清零」

### 策略与预算（application/controller.go、zentao/service.go）

| 场景 | 行为 | 请求量 |
|---|---|---|
| 首次登录建基线 | 全量翻页 | 最多 200 页 / 2 万条 |
| 日常稳态 | 增量同步 | 通常每类 1~2 页 |
| 全量对账 | 每 20 轮一次 | 同首次 |
| 大账号（指派 > 1 万） | 对账硬性节流到 **1 次/小时** | 最多 200 页 / 次 |
| 增量超预算 | 单次 50 页上限，超了回退全量 | — |
| 防失控 | 超过 2 万条直接拒绝并保留旧基线 | 失败后退避 5 分钟 |

无变化的增量刷新只更新内存时间，每 10 轮写盘一次；列表切片未变化时复用，
避免每轮复制整张 map、排序和序列化。普通失败退避 1 分钟，资源限额失败退避
5 分钟，长任务结束后不会立即重试。

轮询间隔默认 60 秒，设置里可调 30~300 秒。对服务端的压力特征：查询走
`assignedTo` 索引、只触碰当前用户子集，与禅道总量（几百万行）无关；主要
成本是 PHP 页面渲染次数。唯一需要留意的是超大账号的首轮全量突发，建议
错峰登录。

### 解析

`parse.go` 支持两种页面形态：现代 dtable JSON 与老版 `<table>`（列位
映射）。夹具在 `testdata/`，解析器以「表格 ID + 单元格 class」定位：
任务 `tasktable`、Bug `bugList`、需求 `storyList`；项目列 `c-project`
（需求退 `c-plan`/`c-product`）、状态 `c-status`、更新时间
`c-lastEditedDate`、标题 `c-title`/`c-name`。

需求页已通过本地禅道 22.7 实机验证；若其它版本解析失败，按 `zentaoctl`
输出把真实页面拿回来对照修改即可。

## 数据通道（API 优先，自动回退）

登录时按顺序做一次只读探测：

1. `POST api.php/v1/tokens`（账号密码换 token，密码为明文，仅内存保存）
2. 任务使用 `search=1&assignedTo=<账号>`；Bug/需求先取产品列表，再按
   `product=<id>` 分页拉取并本地筛选当前账号，均按 `lastEditedDate` 倒序
3. 动作路由仅接受 `GET` 返回 405 的 POST-only 端点；返回 200 的空操作端点
   按不可用处理，写操作改用网页表单

三类列表全部通过 → 读同步走 REST API；任一项失败或产品总量超过 2 万条 →
整体回退网页抓取。其它边界：

- 某个动作的 API 路由不存在或不是 POST-only → 只有该动作改用网页表单；
  明确拒绝（`result=fail` 或 4xx 校验错误）不会二次提交
- token 过期（401/403）自动续期一次并重放；网络中断的写操作标记为
  「结果未知」，提示先刷新核实
- 顶部状态栏显示「API 同步」或「网页抓取」；API 模式下写操作仍可能按动作回退网页
- 增量仍用「倒序翻页到旧数据为止」，单类 50 页预算，超出回退全量对账

实机校验（只读，不写事项）：

```sh
go run ./cmd/zentaoctl -base http://192.168.2.225/biz/ \
    -account 账号 -password 密码 -api
```

输出会列出 token 是否可用、三类列表端点、增量能力与各动作路由；若
全部 ✗，应用登录后会固定为网页抓取。

## 事项操作（写）

### 实现方式（zentao/actions.go）

等效于在禅道页面上打开操作弹窗直接点「确定」：

1. `GET index.php?m={type}&f={action}&{type}ID={id}` 抓操作页
2. 解析表单：隐藏域（token 等）、输入框/下拉选中值/文本域的**页面预填值**
   全部回填（工时、解决方案等保持禅道默认）
3. `POST` 表单 action 地址，`overrides` 可覆盖同名字段（当前 UI 未暴露）
4. 响应是登录页即视为会话失效；JSON `result=success` 才算成功，
   `result=fail` 或带错误提示的表单页算明确拒绝；其余响应标记为
   「结果未知」，提示先刷新核实，绝不自动重试写操作

动作与对象走白名单（task/bug/story × start/finish/pause/cancel/close/
activate/resolve/confirm/assign/transfer/recordEstimate），防注入。
Controller 在会话过期时自动重登录并重试一次。

### 按状态可用的操作（ui/item_actions.go）

| 对象 | 状态 | 按钮 |
|---|---|---|
| 任务 | wait | 开始 / 取消 |
| 任务 | doing | 完成 / 暂停 / 取消 |
| 任务 | pause | 继续 / 取消 |
| 任务 | done/cancel | 关闭 |
| Bug | active | 解决 / 关闭 |
| Bug | resolved | 激活 / 关闭 |
| Bug | closed | 激活 |
| 需求 | — | 暂不开放（只读） |

UI 上每一步都要过 AlertDialog 确认；确认时会用最新数据复核事项状态，
状态已变化则关闭确认框、不提交过期操作。请求执行期间同一事项的按钮
禁用，避免重复提交；成功后自动刷新，错误回显在对应事项的操作行。

### ✅ 验证状态（2026-11-28 本地禅道 22.7 实机）

- REST API：`POST api.php/v1/tokens` 成功；任务搜索模式、Bug/需求按产品查询
  均实测可用，应用状态栏显示「API 同步」。
- API 请求使用独立 HTTP 会话，不污染网页登录 Cookie；产品/项目 ID 会映射为
  名称，未指派事项不会进入当前账号列表。
- 22.7 的动作端点返回 200 但不执行动作，因此动作探测只认 405；API 模式下
  的写操作按动作回退网页表单。
- 真实写操作：测试 Bug `312124`、`312125` 均解决成功；测试任务 `9` 已通过
  网页回退暂停成功，数据库状态为 `pause`，API 读同步同步更新。

## 实机校验（zentaoctl）

网络可达时在仓库根目录执行：

```sh
go run ./cmd/zentaoctl -base http://192.168.2.225/biz/ \
    -account 账号 -password 密码
```

工具会：登录 → 抓取任务/Bug/需求三个指派列表首页 → 用仓库解析器即时
解析 → 存原始页面到 `testdata/live/` → 逐项报告 ✓/✗。

可选校验操作表单（默认只抓不提交）：

```sh
go run ./cmd/zentaoctl -base … -account … -password … -form task:start:108
# 确认字段无误后，加 -submit 真正提交（会写禅道）
```

任何 ✗ 项：把 `testdata/live/` 下对应页面发给维护者（或贴给 AI 会话），
对照调整解析器后重跑。

### 夹具更新流程

1. `zentaoctl` 抓到的页面在 `testdata/live/`
2. 对照 `testdata/assigned_*_modern.html` 的结构修正解析器或替换夹具
   （live 页面含真实数据，**不要直接提交**，脱敏后作为夹具）
3. `go test ./internal/infrastructure/zentao/` 回归

## 排障记录

- **「网络连接异常」横幅 + 列表一直骨架屏**：禅道服务器不可达。刷新
  请求有 30 秒超时，期间加载动画持续重绘。恢复后下一轮轮询（≤5 分钟）
  自动接上，无需重启。
- **改了代码但界面没变**：`nsgo build` 只写 `dist/`；日常使用的安装在
  `C:\Users\Administrator\AppData\Local\Programs\禅道助手\`，**两个位置
  都要更新**（历史坑：dist 新、安装目录旧，导致已修复的 bug「还在」）。
  校验方法：比对两个 exe 的 SHA256。
- **禅道返回 HTTP 500 / 页面结构变化**：解析器报
  `ErrUnexpectedStructure`/`ErrIncompletePage` 时先跑 `zentaoctl` 取
  真实页面对照；禅道升级后列名变化是最常见原因。
- **UI 自动化测试/截图时窗口「表面」频繁失效**：加载动画期间界面逐帧
  重绘所致，等加载结束再操作，属预期现象。

## 相关代码索引

| 层 | 文件 |
|---|---|
| HTTP 客户端（登录/翻页/操作表单） | `internal/infrastructure/zentao/client.go`、`actions.go` |
| 解析器 | `internal/infrastructure/zentao/parse.go` |
| 同步策略（全量/增量/对账/预算） | `internal/infrastructure/zentao/service.go`、`internal/application/controller.go` |
| 操作目录与确认弹窗 | `internal/ui/item_actions.go` |
| 夹具 | `testdata/` |
| 实机校验工具 | `cmd/zentaoctl/` |
