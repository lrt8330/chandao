# 禅道助手 · 功能分析

> 面向后续开发的功能清单与模块地图。代码结构以此为准，改动功能前先查本文档定位入口。
> 更新日期：2026-11-30（对应 main `fc0038e`）

## 1. 应用一句话

Windows 托盘常驻的禅道客户端：登录禅道，增量同步「指派给我」的任务/需求/Bug，
变化弹窗提醒、本地历史与报表，支持应用内完成生命周期操作、导出事项标题与
正文给 AI 分析；任务、需求和 Bug 分别探测 API，每类独立选择读取通道。

## 2. 模块地图（依赖由外向内）

```
app.go / runtime.go / profile.go / mcp_mode.go  窗口装配、会话运行时、账号隔离、--mcp 入口
internal/ui/                          工作台、详情、导出、弹窗、历史、报表、设置、命令面板、智能体运行记录
internal/application/                 控制器：轮询、增量/对账、操作、详情、评论、事件回调
internal/domain/                      Item / ItemDetail / Change / Finished 等纯模型
internal/infrastructure/zentao/       HTTP 客户端、网页解析、REST API 适配、通道网关、评论与附件下载
internal/infrastructure/agentdispatch 桌面智能体调度：项目目录、prompt、窗口注入、回传 API、runs
internal/infrastructure/localapi/     GUI 本机 HTTP API（MCP 子进程通道）
internal/mcpserver/                   --mcp stdio MCP 服务（三个工具）
internal/infrastructure/notifyhistory SQLite 通知历史 + 报表快照
internal/infrastructure/storage/      state.json 快照仓库
internal/infrastructure/security/     凭据管理器适配
internal/infrastructure/applock/      单实例锁
internal/infrastructure/applog/       应用日志
internal/infrastructure/desktopshortcut 安装版的桌面图标（Windows，COM 写 .lnk）
cmd/zentaoctl/                        实机校验工具（-api 只读探测 API 能力）
projects/                             智能体项目目录：模板、项目对照表、各项目上下文
```

依赖规则：ui → application → domain；infrastructure 实现 application 定义的
端口（`ports.go`）；domain 不依赖任何其他项目包。

## 3. 功能清单

### 3.1 登录与凭据

| 项 | 说明 |
|---|---|
| 入口 | 登录面板（`ui/login.go`）→ `runtime.login`；设置里可改服务地址 |
| 服务地址 | 启动优先级 `ZENTAO_BASE_URL` → 数据目录 `server.txt` → 默认 `http://192.168.2.225/biz/`；设置改地址保存后退出当前登录（`profile.go`） |
| 凭据 | 按「规范化实例地址哈希 + 账号哈希」存系统凭据管理器（`profile.go saveLogin/readLogin`） |
| 隔离 | 快照与历史库按 `profiles/<实例地址哈希>/<账号哈希>/` 分目录；切换账号重建视图 |
| 首次 | 升级后需重新登录一次（旧凭据不迁移） |

### 3.2 数据同步（双通道）

| 项 | 说明 |
|---|---|
| 通道选择 | 登录时分别探测三类指派列表。分页与最近变化优先走能按账号过滤且返回总数的 API；读取失败仅该类别回退网页。设置显示 api / hybrid / web（`zentao/gateway.go`） |
| API 适配 | 面向禅道 22.7：任务用 search 模式；Bug/需求 API 只能按产品查询且 `assignedTo` 不过滤，因此固定走网页指派页。API 请求使用独立 HTTP 会话，不污染网页 Cookie（`zentao/api.go`） |
| 增量 | 按 `lastEditedDate` 倒序翻页到旧数据（−2 分钟安全余量），单类 50 页预算，超限回退全量 |
| 全量 | 每 20 轮或超预算时对账；条目上限 2 万条（`maxSnapshotItems`）；大账号对账节流 1 小时 |
| 退避 | 刷新失败按指数退避重试，避免持续打挂服务端 |
| 落盘 | 快照无变化不写盘；基线在保存成功后才推进（copy-on-write） |
| 探测工具 | `go run ./cmd/zentaoctl … -api`（只读） |

### 3.3 工作台（`ui/workbench.go`）

- 终态定位：变化里已离开待办的终态事项（done/resolved 等）仍可在
  「本轮变化」中查看、可由通知点击定位；已离开基线的事项不显示
  应用内生命周期按钮（控制器按基线拒绝过期写入）
- 列表：按项目分组、类型筛选（全部/任务/需求/Bug）、「本轮变化」、本地搜索
  （标题/项目/`#编号`/`类型:编号`，输入即筛选；写的是精确编号而列表里没有时
  可按编号直接打开，见 3.4.2）、项目概览（离线可用）；
  按页模式下项目/搜索首次触发一次全量未完成指派抓取，之后本地筛选与
  翻页，概览统计也随之覆盖全部未完成事项
- **分页**：列表分页加载，默认每页 10 条，可选 20/50/100 条；`OnLoadPage`
  只在翻页时取数，已浏览页在控制器内缓存复用
- 列表口径：按页模式下列表就是服务器当前页，轮询只并入本轮变化里的事项
  （新指派的马上可见），本机基线不再并进分页列表；手动刷新成功后重新取
  当前页（`PageReload` 加一）。分页总数以轮询带回的分类总数为准，与筛选
  胶囊保持一致
- **其它**（导航栏「工作台」组）：本机基线里已不在当前指派中的记录
  （`WorkbenchData.LocalItems` 减去全量未完成指派），本地分页、类型筛选、
  搜索、按项目分组照常可用，点开能看详情。打开时按需拉一次全量集，用来
  判断哪些记录还在指派里；拉取失败则退回列出本机全部记录并给出重试；
  全量集到位前导航栏不显示这一行的计数
- 计数：类型筛选胶囊与导航栏各行的计数来自 `workbenchKPIs`（未完结口径）；
  「本轮变化」的计数是本轮检出的事件数
- 状态栏：连接状态 + 数据通道徽标（API 同步 / API + 网页 / 网页抓取）+ 上次刷新
- 左右布局（对齐「工作助手」officedestop 的界面，松绿主题 `ui/theme.go`）：
  - 左侧导航栏（`ui/sidebar.go`）是统一的路由：「工作台」（全部指派 / 本轮变化 /
    其它 / 待我评审 / 我的 / 报表）→「项目」→「处理」（智能体 / CLI 流程，带待批数）
    →「系统」（通知 / 日志），「设置」固定在底部。除「选择显示的项目」「项目概览」
    「设置」打开面板外，每一行都是右侧内容区的一页。「项目」分组只列出用户自己标识的项目：点
    「选择显示的项目」打开面板，按项目概览的顺序勾选，勾选即生效并保存到
    快照的 `sidebar.projects`（按账号落盘）；分组不按条数排序、不截断，
    没勾选时只留「选择显示的项目」和「项目概览」两个入口。按页模式打开面板
    时按需拉取全部未完成指派，以便列出全部项目，面板口径随数据状态说明；
    标识了项目时启动后也会按需拉全量，项目行的计数在全量集到位前不显示
    （不把不在当前页的项目数成 0），列表仍按服务器分页。
    选中态是浅底 + 左侧强调色竖线，跟着右侧内容区的当前页走；窗口窄于
    720 时收起，由搜索行首的按钮临时展开，选完一行自动收起
  - 右侧内容区（`workbenchContent`）按导航选中的那一页切换（`workbenchPanel`）：
    「全部指派 / 本轮变化 / 其它 / 项目行」都是指派列表的不同范围，列表页自上
    而下是 深松色标题卡（范围名 + 条数 / 快照口径 / 上次刷新）→ 搜索框与「立即
    刷新」→ 筛选胶囊（全部 / 任务 / 需求 / Bug / 本轮变化，已选项目是一枚可取消
    的胶囊）→ 列表卡（表头 + 列表 + 分页）→ 状态栏（账号 / 连接 / 上次刷新 /
    快捷键）；「待我评审」「我的」「报表」与「处理」「系统」两组里的「智能体」
    「CLI 流程」「通知」「日志」各是一页，点谁右侧显示谁，不再弹独立窗口
    （`Ctrl+K` 命令面板里的「查看报表」「通知历史」也走这里）。每次进入一页重新读数据；
    页面写成组件，轮询带来的数据更新不重建当前页；切走再回来，列表的筛选与选中    都还在；消息弹窗、智能体运行记录定位事项时，内容区自动回到列表
- 分栏视图：窗口宽度不小于 1100 时列表卡内左右分栏（`ui.ResizablePanelGroup`），
  分隔条可拖动，详情栏默认占内容区宽度的四成、最窄 320；详情按选中事项重建，
  换事项时滚动位置归零，未选中时显示空态提示；「列表」视图（或窗口更窄时）
  详情走弹窗（`itemDetailDialog`），两种形态共用字段、正文与底部操作区；
  切换视图时清掉选中，避免详情从右栏变成弹窗突然盖上来
- 离线快照：未连接时仍可浏览、搜索、筛选（`ui/local_browse.go`）
- 标题卡右端的动效插画（`ui/header_art.go`，264×98）：左下角一组头像是指派
  给我的人，任务 / 需求 / Bug 三张事项卡从头像后面沿一条流动的光点飞进右侧
  的「我的待办」托盘，每落进来一张，托盘一沉、落点荡开一圈。图层都是矢量，
  动效交给平台的原生动画（`AnimatedValue` + `ValueKeyframes`），每一帧不经过
  Go，一直循环的装饰动效按 30 帧走。窗口窄于 900 时让位给标题；系统开了
  「减弱动效」时不起动画，停在一张静止的画面上（任务卡在半路、需求卡挨着
  托盘）。2026-12-06 在真窗口里逐帧截图核对过构图、动效、静止画面与窄窗口

### 3.4 事项详情与操作

| 项 | 说明 |
|---|---|
| 详情 | 主栏 + 侧栏字段、变更历史、图片、附件（名称/URL/大小）、操作栏链接（`ItemDetail.ActionLinks`，禅道按权限与状态给出的操作地址） |
| 操作 | 方法与状态规则取自禅道 22.7（`itemActionCatalog`）：任务 开始/继续(restart)/暂停/完成/取消/激活/关闭/记录工时(recordWorkhour)/指派(assignTo)/编辑；Bug 确认/指派/解决/关闭/激活/编辑；需求 提交评审/评审/变更/指派/关闭/激活/编辑；禅道待办 开始/完成/激活/关闭/指派/编辑；测试单 开始/阻塞/关闭/激活/编辑；用例 评审/编辑（禅道待办的四个生命周期操作点了直接执行；测试单、用例只认详情页给出的链接，没有权限时禅道的操作栏是空的）。点击操作先读取禅道操作页字段（解决方案、解决版本、指派给、备注、工时等），在原生表单里填写后提交，未改动的字段保持页面默认值；读取失败可按默认值执行；成功后列表与详情自动刷新（`ui/item_actions.go`、`zentao/actionform.go`） |
| 操作地址 | 优先用详情页操作栏里的链接（任务指派带执行编号、需求的操作带 storyType，只有服务端拼得对），经「对象 + 方法 + 编号」校验后才请求；读不到链接时按状态规则给按钮并按版本规则拼地址，任务指派只在读到链接时出现（`zentao/actions.go` 的 `actionMethods` / `ActionPageFromLink`） |
| 备注 | 详情页「备注」直接追加评论到禅道历史记录，可带附件（`ui/item_comment.go`）。文字按 HTML 写入：先转义再分段，识别少量 Markdown（粗体、代码、列表、链接），换行在禅道里不会折成一行；附件走同一个表单的 `files[]`，单个 ≤ 20 MB、一条最多 10 个、合计 ≤ 50 MB，只有附件没有文字也能提交（`Controller.AddCommentWithFiles`、`zentao/comment.go`、`comment_html.go`） |
| 新建 | 列表工具栏「新建」任务 / 需求 / Bug：先选范围（任务的执行、需求与 Bug 的产品，清单读自禅道），再填禅道新建页的原生表单（必填项、日期选择器、富文本、附件栏）。需求的「保存」提交评审、「存为草稿」只保存。建完自动选中新事项；禅道没回编号时提示到禅道里确认、不重复提交（`zentao/create.go`、`ui/item_create.go`）。「我的」页里能新建的类型（任务 / 需求 / Bug / 禅道待办 / 用例）页签旁也有「新建」：禅道待办不用选范围，直接填表单（日期默认今天，可勾「日期待定」）；用例先选产品；建完原位重读列表 |
| 转化 | 详情操作栏的「转化」：Bug → 转需求（保存后禅道自动关闭这条 Bug）/ 转任务 / 转用例 / 复制 Bug；需求 → 建任务 / 复制需求；任务 → 复制任务。都是带着来路打开禅道的新建页，标题、描述、工时等预填；复制、转需求建在原产品 / 执行下，转任务、建任务要选执行；提交前复核来路事项没变（`domain/create.go` 的 `CreateContext`、`ui/item_convert.go`） |
| 点了就执行的操作 | 需求的「撤销评审」（评审中 → 草稿，变更中 → 回退到变更前）、任务的「确认需求变更」、禅道待办的 开始 / 完成 / 激活 / 关闭（未开始 → 进行中 → 已完成 → 已关闭，激活回到未开始）没有表单：只在详情页给出了链接时出现，点了先确认，再按 AJAX 执行那条链接。只读模式下拒绝，也永远不会当成表单去读（`zentao/convert.go`） |
| 批量操作 | 指派列表工具栏「批量」进入多选模式：行首勾选、表头全选、批量栏。一次处理同一类事项——任务 指派 / 关闭 / 取消，Bug 指派 / 确认 / 解决 / 关闭，需求 指派 / 评审。指派给谁、解决方案与解决版本、评审结果与拒绝原因在对话框里选，选项取自第一条事项的单条操作表单；提交前列出事项与状态，并提醒哪些会被禅道跳过。禅道能处理的先处理、其余跳过：跳过时转述禅道的原话，勾选留着；提交前逐条复核状态，对不上的整批不提交并一次报全。只读模式没有入口（`domain/batch.go`、`zentao/batch.go`、`ui/batch_actions.go`） |
| 边界 | 备注没有所见即所得编辑器；「需求拆分」是企业版功能，开源版 22.7 没有；转化入口在待办列表、按编号打开的详情与「我的」页各页签的详情里，「待我评审」页暂无；批量入口只在指派列表里，需求的批量关闭 / 送审、Bug 的批量激活（禅道要先出一张表单页）与批量编辑没接，用单条操作；禅道待办 / 用例 / 测试单不接批量，测试单不能在应用里新建，
     用例步骤保存后到禅道里补，工单 / 反馈开源版没有、未接入；新建、转化、批量与这三类
     只在普通版 22.7 上实机验证过，企业版未实测 |
| 提示 | 统一 NSGo toast 反馈（`ui/feedback.go`，`f136bda`） |
| 导出 | 「导出事项」独立窗口：抓取详情后只导出标题与正文，一键复制给 AI（`ui/item_export.go`、`zentao/detail.go`，`95804a0`） |

详情导出的数据链：`OnExportItem` → `runtime.exportItem` →
`Controller.FetchItemDetail`（会话过期自动重登录）→ 网关
`FetchItemDetail` → 网页详情页解析（API 模式同样走网页详情页）。

### 3.4.1 待我评审（右侧内容区的一页 `ui/review_panel.go`）

- 入口：登录后导航栏「工作台」分组的「待我评审」（`id:nav-review`），右侧内容区
  切到这一页
- 数据：`my::story` 的 `reviewBy` 浏览方式——我是评审人、还没评审的需求
  （`my-story-reviewBy-0-id_desc-{recTotal}-{recPerPage}-{pageID}.html`，普通版
  按名字传参），按页读到 `recTotal` 为止（`Gateway.FetchReviewItems`）
- 列表：类型与编号、标题与项目、状态；进入这一页、点「刷新」、读取失败后重试、
  以及一次操作成功之后都会重读
- 详情与操作：复用主工作台的详情弹窗与操作控制器，评审、指派、关闭、编辑走
  同一套操作表单（操作页链接来自详情页操作栏）；备注、交给桌面智能体、在
  禅道打开同样可用，没有导出
- 基线：这些需求不在「指派给我」的基线里，`Controller.SetReviewBaseline` 把
  列表的最新结果记为评审基线，读详情、做操作前按它复核状态；两张基线里都
  没有的事项一律拒绝（`ErrItemChanged`）
- 评审成功后列表重读，禅道已移出的需求从列表消失，选中的详情随之收起
- 2026-12-06 在本地普通版 22.7 上实机核对过 `reviewBy` 列表、评审表单的字段
  与提交（`reviewBy` 超过一页时的翻页没有足够的数据，未实测）；企业版未实测

### 3.4.2 按编号打开不在列表里的事项（`ui/open_reference.go`）

- 入口：搜索框写的是精确编号（`bug:108`，不区分大小写；只看某一类时也可以
  写 `#108`，「全部」下不猜类型），而已加载的列表里没有这条记录（在别的页、
  已完结、不是指派给我的）时，空状态里出现「直接打开 Bug #108」
  （`id:open-item-by-id`）；列表里已有这条记录时走正常的选中
- 数据：`OnOpenItemByID` → `runtime.openItemByID` → `Controller.FetchItemDetailByID`
  读详情页，标题、状态码、地址取自页面头部与侧栏（`ItemDetail.Title/Status/URL`），
  拼成一条事项交给工作台，与消息弹窗点开的事项同一条路（`FocusItem`）
- 操作：按编号打开的事项登记进控制器（`Controller.PinItem`），详情、禅道操作、
  备注、导出与列表里的事项同样可用；每次重读详情（含操作之后）按页面上的
  状态更新登记，操作按钮随之变化；切换账号、地址或版本时清空
- 失败：事项不存在或没有权限时禅道回的是 JSON 提示而不是页面
  （`ErrItemNotFound`），原因显示在按钮下面（`id:open-item-by-id-error`）
- 2026-12-06 在本地普通版 22.7 上实机核对过：从空状态按编号打开列表外的任务 /
  Bug / 需求，不存在的编号给出提示；禅道待办、用例、测试单同样能按编号打开。
  企业版未实测。见 docs/zentao-integration.md「按编号打开不在列表里的事项」

### 3.4.3 我的（右侧内容区的一页 `ui/my_dashboard.go`）

- 入口：登录后导航栏「工作台」分组的「我的」（`id:nav-my`），右侧内容区切到这一页
- 数据：概览（`OnLoadMyDashboard` → `runtime.loadDashboard` → `FetchMyDashboard`）与
  页签下的列表（`OnLoadMyListView` → `runtime.loadMyListView` → 网关
  `FetchMyListView`，读禅道地盘的各张列表，按页读到 `recTotal`）
- 概览读的是「地盘」页，地址按版本选：企业版 `my`，普通版/开源版
  `index.php?m=my&f=index`（这两个版本没有 `my` 这条路由，裸写会拿到站点首页）。
  旧版把欢迎总览与项目列表直接写在页面里；22 起页面只带一份区块配置，欢迎总览
  （日期、问候语）与「未完成的项目列表」要按配置里的地址各取一次再解析，其余
  区块不请求（`zentao/dashboard.go`、`service.go`）；区块被隐藏或删掉时对应内容
  为空，不报错
- 概览里的三个数量取三类列表的实际条数：22 的欢迎总览里数字取自度量库，实例
  没跑定时任务时全是 0，和列表对不上；列表读不到时才用区块里的数字
- 概览读取失败：错误照常显示并可重试，列表照常读出来，整页不会只剩一条错误；
  具体原因记在应用日志（「我的概览读取失败」）
- 页签：任务 / 研发需求 / Bug / 我创建的 Bug / 禅道待办 / 用例 / 测试单 / 项目。
  对象类型的页签下有「范围」（`myScopes`，名字与顺序照禅道地盘的浏览方式栏）：
  任务、需求、Bug 是 指派给我 / 我创建的 / 我完成的 / 我参与的 / 我关闭的 /
  我指派的……（Bug 另有「需要我确认」：禅道没有这种浏览方式，是从「指派给我」
  里筛出来的），禅道待办是 未完成 / 指派给我 / 今日 / 本周 / 本月 / 待定，用例是
  指派给我 / 我创建的，测试单是 我参与的 / 已测测试单；「我创建的 Bug」单独占
  一个页签
- 列表本地分页（每页 20 条）；点行在弹窗里看详情：禅道操作（按状态与详情页
  操作栏）、备注、转化、导出、交给桌面智能体、在禅道打开，与主工作台同一套
  回调。能新建的类型（任务 / 需求 / Bug / 禅道待办 / 用例）页签旁有「新建」
- 这些列表不在指派基线里：每张读完由 `Controller.SetListBaseline` 记为一份
  基线，读详情、做操作前按它复核状态；同时出现在指派基线里的事项（我创建、也
  指派给我）以轮询刷新的指派基线为准
- 操作或备注成功后详情重新拉取，列表原位重读（不清空、不翻回第一页），选中的
  那条换成列表里的最新状态，操作按钮跟着变——解决之后可以接着关闭，不用关掉
  详情重开；重读失败时保留旧列表并给出重试
- 每次进入这一页重新读概览与列表；没点过页签时初始页签跟随概览（有任务先看
  任务，否则有 Bug 看 Bug，再看需求）
- 2026-12-06 在本地普通版 22.7 上核对过：概览、项目列表、任务 / 需求 / Bug 的各张
  地盘列表（每张都读得出来；从列表里的详情编辑一条任务、确认一条别的账号报来的
  Bug 都已提交过），禅道待办 / 用例 / 测试单的十张列表与详情里的操作见 3.4.4。
  企业版与旧版内嵌结构按夹具实现，未实机验证

### 3.4.4 禅道待办 / 用例 / 测试单（「我的」页的三个页签）

- 入口：「我的」页的页签「禅道待办 / 用例 / 测试单」（`id:my-tab-todo` /
  `id:my-tab-testcase` / `id:my-tab-testtask`，配了读列表的回调才出现）。界面上叫
  「禅道待办」，是为了和应用自己的待办（指派列表）区分
- 列表：地盘里这三类的十张列表（范围见 3.4.3），复用任务 / Bug / 需求的 dtable
  列表解析与按页读取。「指派给我」的用例一行是一次测试执行（用例关联进测试单），
  同一条用例在几张测试单里就有几行，按用例合并成一条；用例的归属显示产品名
- 详情与操作：禅道待办 开始 / 完成 / 激活 / 关闭（点了直接执行，只在详情页给出
  了链接时才有）、指派（表单，未开始 / 进行中，私人事务不给）、编辑；测试单
  开始 / 阻塞 / 关闭 / 激活 / 编辑；用例 评审 / 编辑。后两类只认详情页给出的
  链接，账号没有权限时按钮不出现。备注、搜索框按编号打开（`todo:5`、
  `testcase:5`、`testtask:2`）、导出、交给桌面智能体、在禅道打开与其它事项一样
- 新建与转化：页签旁「新建禅道待办」（不选范围，日期默认今天，可勾「日期
  待定」）、「新建用例」（先选产品）；Bug 详情里「转用例」。测试单不能在应用
  里新建；用例步骤保存后到禅道里补
- 2026-12-06 在本地普通版 22.7 上实机走通（写入只打测试实例）：十张列表、
  详情、待办全流程、用例的评审与编辑、测试单的四个操作、只读拦截，记录见
  docs/zentao-integration.md「禅道待办 / 用例 / 测试单」。企业版未实测

### 3.5 通知与历史

- 检出的变化写 SQLite 历史（与弹窗开关解耦，静音仍记录）
- 弹窗：小批次逐条、大批次摘要卡；点击逐条弹窗直接打开该事项详情（弹窗把
  事项本身交给工作台，翻页后、只在 /my 工作台、重启后补弹的提醒同样能打开），
  摘要卡点击打开工作台；切换账号时注销旧弹窗
- 通知历史：最近 100 条、一键已读，是右侧内容区的「通知」页（见 3.6.1）
- 启动时裁剪历史到最近 1 万条

### 3.6 报表（右侧内容区的一页 `ui/report_dialog.go`）

- 入口：导航栏「工作台」分组的「报表」（`id:nav-report`，要有通知历史库才出现），
  或 `Ctrl+K` 命令面板的「查看报表」；右侧内容区切到这一页
- 待办总量趋势（快照序列，去重记录）、按天新增/状态变化统计、
  事件明细查询（范围/类型/关键字）、任务/Bug 构成
- 数据源 = 该账号自己的 notify.db；筛选按内容比较刷新

### 3.6.1 智能体 / CLI 流程 / 通知 / 日志（右侧内容区的四页）

四个入口原来各是一个弹窗，现在和前面几页一样由左侧导航切换；页面没有关闭
按钮，点别的导航行就离开。「设置」仍是弹窗。

- 智能体（`id:nav-agents`，`ui/agent_runs_page.go`）：左栏是最近 20 条运行
  （状态 / 完成程度 / 消息），点一行，右栏显示事件时间线、回报全文与建议的
  禅道操作；「打开事项确认执行」回到指派列表定位该事项。标题行右侧是
  「写回禅道备注」与「从剪贴板导入结果」
- CLI 流程（`id:nav-cli-flows`，带待批方案数，`ui/cli_flows_page.go`；要有
  CLI 自动处理入口才出现）：每条记录一张卡，待审方案可直接批准或驳回，
  失败记录可重试，「命令与输出」在卡片下方展开
- 通知（`id:nav-notify`，`ui/history_page.go`；要有通知历史库才出现）：最近
  100 条已通知的变化，「全部标为已读」一键已读；每次进入重读一遍，停在这一页
  时到达的通知按「刷新」查看
- 日志（`id:nav-logs`，`ui/logs_page.go`）：本机运行日志（应用 / 看护 /
  崩溃），按来源、级别、关键字筛选，点一行复制；每次进入读一遍，「刷新」
  重读，筛选条件是页内状态，刷新不丢
- 四页都写成组件：轮询带来的数据更新不重建当前页；读详情、读日志的回调在
  离开这一页之后才到达时不再写状态

### 3.7 桌面智能体调度（`infrastructure/agentdispatch`，已实现）

- 入口：详情操作行「交给桌面智能体」（`ui/item_detail.go` `id:dispatch-agent`）
- 链路：`runtime.dispatchAgent` → `FetchItemDetail` → `agentdispatch.Service.Dispatch`
- 项目目录：优先读 `<项目根路径>/项目对照表.json`（仓库默认
  `projects/项目对照表.json`；禅道项目名 → 本地目录，支持绝对路径或相对
  项目根路径），未列入时回落同名目录匹配（大小写不敏感、非法字符转 `-`）；
  `项目说明.md` + `Agent指引.md` 必须非空（仅用于目录定位/团队参考，不再进提示词）
- 提示词：只给事项本身（标题、正文、禅道链接，有附件时附本地目录与清单）+
  回报要求；类型/编号/状态/侧栏字段/变更历史、项目背景与工作规范都不注入
- 附件：详情附件（同源 URL）下载到 run 目录 `attachments/`（≤10 个、
  单个 ≤20 MiB，单失败不中断），提示词直接指向本地目录
- 注入：粘贴前先点击输入框区域（默认窗口底部中心 0.5/0.85）；粘贴后延迟
  900ms 才恢复用户剪贴板（webview 异步读取）；找不到窗口降级为
  「已复制到剪贴板，请手动粘贴」；客户端进程已在运行时不重复启动
  （Toolhelp32 进程快照检测）
- 模式：设置里「调度模式」二选一——手动（注入不发送，人工确认后再发送，
  默认）/ 自动（注入并发送，模型直接开工）；详情按钮文案随模式变化
- 发送键：Enter / Ctrl+Enter 可配（部分客户端以 Ctrl+Enter 发送）
- ZCode 深度集成：`--open-workspace <代码目录>` 精确打开项目（单实例
  转发），UIA 聚焦侧栏后 `Ctrl+N` 新建会话、按占位文案聚焦输入框，
  粘贴后读焦点元素校验（失败重试一次，仍失败则降级为手动粘贴并如实
  提示）。设计依据见 docs/plans/2026-11-30-zcode-deep-integration.md
- 记录：数据目录 `runs/<type>-<id>/<时间戳>/`（`task:108` → `task-108`）：
  `prompt.md`、`events.jsonl`、`status.json`；状态依次为 launched →
  injected / degraded，收尾为 done / timeout（`abandoned` 预留给人工放弃）；
  `result.md` 出现正式回报（`## 问题分析` 开头）即闭环，超时（默认 30 分钟）
  记 timeout 并发系统通知
- 回收三通道：result.md 轮询 / 回传 API（127.0.0.1 随机端口 + 单 run
  有效 token，prompt 里给 curl 示例）/ 剪贴板导入（「智能体」页标题行的
  按钮，要求回报以「## 问题分析」开头）；任何一条完成即回调并写
  result.md，run 目录始终自洽
- 设置：设置对话框「桌面智能体」分组（项目根路径、客户端 zcode/qoder、
  exe 路径、窗口标题、超时 1–240 分钟默认 30、调度模式、发送键
  Enter/Ctrl+Enter 默认 Enter），随快照持久化；调度模式默认手动，
  自动模式才发送
- 右侧内容区的「智能体」页（见 3.6.1）：最近 20 条运行（状态/完成程度/
  消息），左栏点行、右栏看事件时间线与回报全文；标题行「写回禅道备注」（评论走网页表单，
  完结事项也可备注）与「从剪贴板导入结果」——两者均针对最近一次调度
- 建议操作引导：回报里的「建议的禅道操作」解析后在详情里展示，
  一键跳转对应事项，由用户走既有确认流程执行
- 全局单并发；测试通过注入接缝（findWindow/setClipboard/paste/
  readClipboard 等）模拟，回传服务用 httptest 风格单测覆盖

### 3.8 开机启动

- 设置 → 「开机启动」开关（`id:autostart-enabled`）：默认开启，关闭一次即
  记住（数据目录 `autostart.optout` 标记）
- 实现：NSGo `desktop.SetLaunchAtLogin/LaunchAtLogin`（Windows 写用户
  Run key）；界面显示系统实际生效状态（被策略/启动应用禁用时显示关）
- 启动时落实默认值：无 opt-out 标记 → 自动注册

### 3.8.1 桌面图标

- 安装后桌面有「禅道助手」图标。NSGo 的安装程序只在交互安装勾选
  「Create a desktop shortcut」时才建桌面图标，静默安装（`install.ps1`、
  应用内更新的 `/S /RELAUNCH`、手工 `/S`）一律不建，也没有配置项；所以由
  应用启动时自己补（`runtime.start` → `ensureDesktopShortcut` →
  `desktopshortcut.Ensure`）
- 规则：程序目录里有安装程序留下的 `Uninstall.exe` 才算安装版，开发调试与
  测试进程不动桌面。桌面没有图标就建一个指向当前程序（工作目录是程序目录、
  图标取程序自带，与安装程序建的一致，卸载时一并删掉），并在数据目录写
  `desktop-shortcut.created`；图标已在且指向正确就不动；图标还指着上一次的
  安装位置（重装到了别的目录）就改指过来。桌面目录问资源管理器
  （`SHGetFolderPathW`），不拼 `%USERPROFILE%\Desktop`（桌面可能被重定向到
  别的盘）
- 用户删过就不再建：标记在、图标不在就是不想要。想找回：运行安装程序并
  勾选桌面图标，或者手动建。标记与 `autostart.optout` 一样放在数据目录顶层、
  卸载不清，所以卸载后保留数据目录重装，也不会自动再建

### 3.9 MCP 直连（`--mcp`）

- GUI 进程启动时在 127.0.0.1 随机端口起本地 API（每次启动随机 token，
  端点写入数据目录 `localapi.json`，退出删除）；发现文件权限 0600
- 本地 API 只接受 `POST` + `Authorization: Bearer <token>`：
  `/api/items`、`/api/item`、`/api/report`、`/api/my-list`；未登录时返回明确错误
- `禅道助手.exe --mcp` 以 stdio MCP 服务运行，工具经本地 API 转给 GUI：
  - `zentao_list_assigned`：列出指派事项（可按 type/project 过滤；读的是
    应用快照里的任务 / 需求 / Bug）
  - `zentao_list_my_items`：现读禅道「地盘 → 我的」里某一类事项的某一份
    （`type` + `scope`，范围留空用默认）：我创建的任务、需要我确认的 Bug、未完成
    的禅道待办、指派给我的用例、我参与的测试单等。范围的名字只认清单里有的
    （与「我的」页共用 `domain.MyListScopes`），不在清单里的报错并列出合法的
    范围；答复里带实际读的范围与它的显示名
  - `zentao_get_item`：读取完整详情（正文/侧栏/历史/附件清单），六类事项都行
    （任务 / 需求 / Bug / 禅道待办 / 用例 / 测试单）
  - `zentao_report_result`：把结论登记为运行记录（来源 mcp，可在应用内
    查看与写回禅道备注）；只登记记录，不直接写禅道
- 子进程不持有禅道凭据；GUI 未运行或未登录时工具返回明确错误
- 客户端配置示例（ZCode/Qoder 的 MCP 配置）：

```json
{
  "mcpServers": {
    "zentao-assistant": {
      "command": "C:/Users/<用户名>/AppData/Local/Programs/禅道助手/禅道助手.exe",
      "args": ["--mcp"]
    }
  }
}
```

`command` 必须是绝对路径（JSON 不展开 `%LOCALAPPDATA%`），且 MCP 子进程与
GUI 需使用同一用户的数据目录，否则读不到 `localapi.json`。

### 3.10 运维基础

- 附件下载见 3.7；开机启动的平台调用统一经引擎线程（cx.Post），修复
  启动期与登录项查询的数据竞态（-race 实测）
- 数据目录（Windows：`%APPDATA%\dev.chandao.zentaotray\`）：

```
server.txt                         当前禅道服务地址
localapi.json                      MCP 子进程发现文件（GUI 退出删除）
app.lock / show.signal             单实例锁持有者 PID（诊断）/ 二次启动聚焦信号
autostart.optout                   用户关闭过开机启动的标记
desktop-shortcut.created            桌面图标建过的标记（图标被删后不再自动建）
logs/app.log(.1)                   应用日志（2 MiB 轮转一代）
profiles/<实例地址哈希>/<账号哈希>/state.json     快照与设置
profiles/<实例地址哈希>/<账号哈希>/notify.db     通知历史与报表
runs/<type>-<id>/<时间戳>/         智能体运行记录（prompt/事件/状态/结果/附件）
```

- 应用日志：`数据目录/logs/app.log`（2 MiB 轮转一代，互斥写入）；记录
  启动/登录/刷新/调度/写回等关键节点与错误类别
- 单实例锁：Windows 用命名互斥体（`Local\dev.chandao.zentaotray.lock.<目录哈希>`）
  判定，进程退出即由内核释放，没有过期锁要清理、也没有 PID 复用误判；
  `数据目录/app.lock` 只写持有者 PID 供排障，不参与判定。
  二次启动只留下聚焦信号（show.signal）让已有窗口到前台，不重复打开
  （真机验证：进程数保持 1、signal 被旧实例消费删除）

### 3.11 其他

- 托盘：打开工作台、立即刷新、消息弹窗开关、检查更新…、退出
- 开机启动：见 3.8
- 命令面板 `Ctrl+K`；`Ctrl+R` 刷新
- 错误文案：内部错误统一映射为固定中文（`runtime.go userMessage`），不泄露 URL/路径

### 3.13 安装包、应用内更新与发布

- **构建**：`go run ./cmd/release -build -- -release-notes docs/releases/<版本>.md`
  等同于 `go tool nsgo build`，产出应用目录 `dist/禅道助手-<版本>-windows_x64`，
  以及 `dist/releases` 里的安装包 `zentaotray-<版本>-windows-x64-setup.exe`、
  `.sha256`、`appcast-windows_x64.xml`、一行安装脚本 `install.ps1` / `install.sh`
  与 winget 清单。**每次构建会先清空 `dist/releases`**，要留的旧安装包先挪走。
- **签名密钥**：`nsgo.yaml` 的 `updates.key` 是 EdDSA 公钥，安装包与 appcast
  用配对的私钥签名。私钥不进仓库：`go run ./cmd/release -init` 生成一对并把它
  存进 Windows 凭据管理器（目标名 `dev.chandao.zentaotray/updates-key`，只在本
  机这份用户配置里，不随域账号漫游），`-build` 时才放进子进程的环境变量
  `NSGO_UPDATES_KEY`；别的系统、CI 直接设置这个环境变量。`-public` 打印已存
  私钥对应的公钥。换密钥对（`-init -force`）之后，用旧公钥签过的已安装版本
  验不过新私钥签的 appcast，再也更新不了——只在没有用户装过旧版本时换。
- **发布前核对**：`go run ./cmd/release -verify dist/releases`：appcast 里每个
  安装包都在同一目录、长度与 SHA-256 一致、EdDSA 签名用 `updates.key` 验得过。
- **应用内更新**（NSGo 自带，Windows 上是随包的 WinSparkle）：`nsgo.yaml` 的
  `release.github` 指向发布仓库，应用读
  `https://github.com/<仓库>/releases/latest/download/appcast-windows_x64.xml`。
  托盘菜单「检查更新…」（`updater.Check`）；`updates.automatic` 打开时
  WinSparkle 自己在启动与之后每隔一段时间于后台检查。有新版本时提示，确认后
  下载安装包、验签，以 `/S /RELAUNCH` 静默运行安装包：退出应用、安装、启动
  新版本。开发构建和没配 `updates` 的构建里「检查更新…」只说明这一种不检查
  更新。
- **发布**：在 GitHub 建标签 `v<版本>` 的 Release，上传 `dist/releases` 里的
  安装包、`.sha256`、`appcast-windows_x64.xml`（和安装脚本）。已安装的版本
  下一次检查更新时就能看到。发新版本时一起改：`nsgo.yaml` 的 `version`、
  `docs/releases/<版本>.md`（更新说明，会进 appcast 和更新提示）、
  `internal/mcpserver` 里的 `Version`。
- **没有验证的**：真正从旧版本更新到新版本，要在 GitHub 上发出第一个带
  appcast 的 Release 之后才走得到（0.1.0 及更早不带更新组件，最后一次要手动
  安装）；安装包没有代码签名，SmartScreen 会拦；这台机器访问 GitHub 的发布件
  下载不稳定，检查更新可能失败，WinSparkle 会报错、下次检查再试。
- **2026-12-06 核对**（0.2.0）：`-verify` 通过；程序与安装包是 PE32+ AMD64、
  GUI 子系统，版本资源 0.2.0；随包的 `WinSparkle.dll` 与官方 0.9.4 x64 版逐
  字节一致；程序里编进了 appcast 文件名、公钥和发布地址；用临时数据目录启动
  过一次（不登录禅道）：进程稳定，`WinSparkle.dll` 已加载。
- **2026-12-06 核对**（0.2.1）：`-verify` 通过；静默覆盖安装后桌面上没有图标，
  启动一次后 2 秒内出现 `禅道助手.lnk`，目标、工作目录、图标都是安装目录里的
  程序，数据目录写了标记，日志记「桌面图标已创建」。这次启动用的是真实配置，
  设置里开着的「CLI 自动处理」跟着自动跑了一条（3.12）：做这类验证先用临时
  数据目录。

## 4. 核心数据模型（`domain`）

| 类型 | 要点 |
|---|---|
| `Item` | 类型/ID/标题/项目/状态/更新时间/URL、截止日期 `Deadline`、优先级 `Pri`；标记 `Unconfirmed`（未确认的 Bug）、`Private`（私人事务的禅道待办）；`Key()` = `type:id`；`Finished()` 判定终结状态。类型除了任务 / 需求 / Bug，还有禅道待办、用例、测试单 |
| `ItemDetail` | Main/Side 文本、History、Images、Attachments（`95804a0`）；22.7 的详情页另有标题 / 状态 / 地址、分组字段 `Sections`、归属 `Scope`（执行 / 产品 / 分支）、操作栏链接 `ActionLinks`、可修改的那条备注 `EditableComment` |
| `MyListView` | 「我的」页的一张地盘列表：栏目（待处理 / 贡献 / 待办）+ 对象类型 + 浏览方式；`Key()` 是控制器里基线的名字 |
| `CreateContext` / `CreateScope` | 新建与转化的来路（从哪条需求建任务、哪条 Bug 转过来、复制哪条）与可选的范围（执行 / 产品）；禅道待办不需要范围，测试单不能新建 |
| `DetailAttachment` | 附件名称/URL/大小；导出用清单，调度时可下载内容 |
| `Snapshot` | Items 索引 + LastSuccess/LastReconcile/Initialized + 设置（轮询/通知/弹窗秒数） |
| `Change` | Kind=new/status、Old/New 状态；成功保存后经 `SetOnChanges` 落历史 |

## 5. 关键调用链（改功能前先看）

```
登录:   WorkbenchProps.OnLogin → runtime.login → zentao.OpenGateway → Controller.Refresh（含 API 探测）
轮询:   Controller.run → Refresh → Gateway.FetchAssignedItems(UpdatedSince) → DetectChanges → Save → onChanges/onSnapshot
操作:   OnRunItemAction → Controller.RunItemAction（基线校验→登录→API 路由或网页表单）→ 成功后 refresh
详情:   OnExportItem → Controller.FetchItemDetail → Gateway.FetchItemDetail（网页详情页解析）
调度:   OnDispatchAgent → runtime.dispatchAgent → FetchItemDetail → agentdispatch.Dispatch（项目目录→prompt→注入→runs）
评论:   OnWriteBackComment → Controller.AddComment → Gateway.AddComment（网页评论表单）
我的:   OnLoadMyListView → runtime.loadMyListView → Gateway.FetchMyListView → Controller.SetListBaseline
新建:   OnCreateItem → Controller.CreateItem → Gateway.CreateItem（读禅道新建页，按 JSON 视图提交）
MCP:    --mcp → mcpserver → localapi.ClientFromDir（localapi.json）→ GUI /api/items|item|report
桌面图标: runtime.start → ensureDesktopShortcut → desktopshortcut.Ensure（非安装版跳过；COM 写 .lnk）
```

## 6. 测试地图

| 包 | 覆盖 |
|---|---|
| 根包 | 窗口/托盘装配（含「检查更新…」）、账号隔离（`profile_test.go`）、服务地址切换、错误文案映射、「我创建的 Bug」基线登记、本机 API 读「我的」列表时的基线登记、桌面图标检查不动非安装版（`desktopshortcut_runtime_test.go`） |
| application | 基线/增量/对账/预算/退避/操作校验/评论重登录/智能体设置校验/事件回调、评审与各张列表的额外基线、新建、批量 |
| infrastructure/zentao | 网页解析、API 通道选择与回退、动作成功/拒绝/未知、详情与评论表单、备注 HTML 与附件、附件下载、22.7 端点、地盘概览、「我创建的 Bug」列表（分页、回退首页、会话失效）；禅道待办 / 用例 / 测试单的列表（含按用例合并）、详情与状态推断、操作地址与请求即执行、只读判断、新建待办 / 用例、Bug 转用例、评审表单（`other_objects_test.go`） |
| cmd/release | 构建命令只把私钥放进环境变量、先用环境变量再去凭据管理器、appcast 核对（哈希 / 签名 / 公钥 / 安装包在不在） |
| infrastructure/agentdispatch | 项目对照表与目录解析、prompt 组装、注入接缝、回传 token、result.md 兜底、附件、发送键 |
| infrastructure/localapi | Bearer 鉴权、items/detail/report/my-list（默认范围、非法范围连同合法名字一起拒绝）、发现文件与错误 |
| infrastructure/desktopshortcut | 用真实的 COM 在临时目录里跑：新建、保留、改指新的安装位置、认领安装程序建的图标、尊重用户删除（含换了安装位置之后）、非安装版跳过、参数校验、桌面目录存在（`desktop_windows_test.go`） |
| mcpserver | 四个工具的输入校验与本地 API 调用（内存传输端到端） |
| ui | 工作台交互、分页、导出窗口、弹窗、历史、报表、模式徽标、智能体运行记录与建议操作、按状态操作与详情页链接、待我评审 / 我的 / 报表 / 智能体 / CLI 流程 / 通知 / 日志页面与导航切换、按编号打开、「我的」页的范围切换、各页签带操作的详情与新建、禅道待办 / 用例 / 测试单页签与 Bug 转用例（`other_objects_test.go`）、标题卡动效插画 |

命令：`go test ./...`；竞态逐包 `go test -race ./internal/...`；
构建 `go tool nsgo build -target windows_x64`（安装目录与 dist 哈希须一致，
见 docs/zentao-integration.md 排障节）。

## 7. 已知边界与注意点

1. 需求列表列名假设未经真实环境充分验证（夹具为合成），实机失败先跑 zentaoctl。
2. 详情抓取只走网页详情页；API 模式下详情、评论、附件下载仍走网页路径
   （评论 API 未验证）。
3. 导出文本只含标题与正文（正文里的附件链接按正文原样保留）；附件内容仅在
   桌面智能体调度时下载到 run 目录（同源 URL、最多 10 个、单文件 ≤20 MiB，
   单个失败不中断）。
4. 数据通道以混合模式为主：列表分页与最近变化在 22.7 是任务 API +
   Bug/需求网页；Bug/需求 API 只能按产品全量查询并在本地过滤指派，
   不作为分页数据源。
5. 窗口注入仅 Windows，依赖窗口标题、前台焦点与剪贴板；失败降级为
   「已复制到剪贴板，请手动粘贴」。MCP 是不依赖窗口的替代入口。
6. MCP 依赖 GUI 运行且已登录；`--mcp` 子进程不持有禅道凭据，
   `zentao_report_result` 只登记运行记录，写回禅道仍需人工在应用内操作。
7. 写操作语义：只有明确成功才报成功；「结果未知」提示刷新核实，绝不自动重试。
8. `tmp-seed/` 为本机诊断脚本（已 gitignore），不入库。
9. 企业版指派列表的伪静态路径按位置传参，有两种写法（带/不带 `$param` 位），
   客户端按类别自动选用能解析出列表的那一种（`client.go` 的 `assignedPathStyle`）。
   不能写成 `my-bug-type=assignedTo-…`：服务端把 `type=assignedTo` 整个当成
   browseType，Bug/任务列表为空、需求列表不过滤指派人。
10. 「我的」页的列表（`/my-work-{task|bug|story}`）按页读到 `recTotal` 为止：
    每页请求 100 行，服务端不按请求的页大小渲染时按页面自己写的页大小重翻；
    带分页参数的路径换不来列表时退回不带参数的首页（服务端默认 20 行）并在
    本次登录内记住。其中 Bug 列表含已解决（待验证）的 Bug。
11. 「我创建的 Bug」（`my::contribute` 的 `openedBy`，地盘「贡献 → Bug」）与
    「我的」列表是同一套翻页与回退规则，写法与总数记在单独的键上；会话失效、
    取消、超限不回退。应用里 Bug 的「关闭」按状态规则对激活、已解决都给出
    （主工作台同样如此），禅道 22.7 自己的操作栏对激活状态的 Bug 没有「关闭」，
    以禅道的校验为准。
12. 禅道待办 / 用例 / 测试单（`domain.ItemType` 的 todo / testcase / testtask）：
    状态在详情页里没有 `status-` 类名，待办按操作栏的链接、另两类按侧栏「状态」
    字段的文字推（22.7 简体中文语言包），换了界面语言就沿用列表里的状态；
    测试单、用例的操作只认详情页给出的链接（权限因组而异）；「指派给我」的
    用例按用例合并；私人事务的标记只有列表行里有。三类都没有批量操作，
    企业版的地址未实测。
13. 桌面图标（3.8.1）只在 Windows 安装版上建；卸载后保留数据目录重装，已删掉的
    图标不会自动再建（分不清是用户删的还是卸载删的）。

### 3.12 CLI 自动处理（实验，`autoflow` + `agentcli`）

发现待办后调用桌面智能体的**命令行版本**闭环处理，默认关闭。

- 开关与配置（设置页「CLI 自动处理」）：CLI（workbuddy / zcode / qoder）、
  可执行文件、模型、思考级别、上下文、审核模型、超时、审核重做次数、
  全自动项目白名单；随快照持久化（`Snapshot.CLI`）
- 参数模板可覆盖：默认 `-p {prompt} --model {model} --thinking {thinking}`，
  占位符值留空时连同前面的开关一起丢弃，不会给 CLI 传空值
- 流程（`internal/autoflow`）：分诊（simple/complex）→ 复杂事项出方案停在
  「待审方案」→ 执行 → 审核（CLI 自审，输出 approved/issues）→ 通过后写回
  （备注 + 任务完成 / Bug 解决）；审核不过按 `MaxRetries` 带意见重做
- 自动范围：只有 `AutoProjects` 里的项目跳过方案审核直接执行；其余项目
  一律等人工在「CLI 流程」页里批准
- 单并发：同一时间只跑一条；每步的提示词与输出落在
  `<数据目录>/auto/<type>-<id>/<时间戳>/`
- 「CLI 流程」里每条记录可展开「命令与输出」：按分诊 → 执行 → 重做 →
  审核列出最近一次运行的实际命令与输出（单步上限 2 万字符，超出提示到
  运行目录看完整内容）
- 「试运行 CLI」用草稿配置跑一次 2 分钟自检，显示真实命令行与输出
