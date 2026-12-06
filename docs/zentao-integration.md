# 禅道集成指南

本文记录 chandao 与禅道服务器的集成方式、验证状态与排障方法，供后续
维护与实机校验使用。适用禅道 22.7（其余版本未验证，老版走 legacy 解析
分支，夹具见 `testdata/*_legacy.html`）。

## 数据同步（只读，按需分页）

### 端点

禅道 22.7 的任务分页示例：

```
GET api.php/v1/tasks?search=1&assignedTo=<账号>&page=N&limit=M&order=id_desc
```

在该 22.7 实例中，Bug/需求分页使用网页指派列表，因为对应的 API 必须按产品查询，且
`assignedTo` 参数不会过滤产品内数据。企业版必须走**伪静态路径**，参数按**位置**
传递（顺序与 `my::{task|bug|story}` 的形参一致，路径里不认 `key=value`）：

```
GET my-{task|bug|story}-assignedTo-0-{id_desc|lastEditedDate_desc}-{recTotal}-{recPerPage}-{pageID}.html
GET my-{task|bug|story}-assignedTo-{id_desc|lastEditedDate_desc}-{recTotal}-{recPerPage}-{pageID}.html   # 没有 $param 形参的服务端
```

- 两种写法客户端都会试（`client.go` 的 `assignedPathStyle`）：对不上的那种会把 `0`
  送进排序字段，服务端出错后输出空页或残页，解析报结构错误后换另一种；哪种能用
  按类别记住。只有「结构错误」才换写法，行数不足、分页未完是正常页面的信号
- **不要**写成 `my-bug-type=assignedTo-…`：禅道会把整个 `type=assignedTo` 当成
  browseType，Bug/任务接口遇到无效的浏览类型直接返回空列表（界面显示 0 条且不
  报错），需求接口则不加指派人过滤（等于列出全部需求）。2026-12-05 实机复现并
  修正：修正前工作台「指派 Bug 0」（禅道里指派给本人的有 16 个）、「指派需求
  2280」（实际指派给本人的只有 1 条，与概览卡「我的研发需求 1」对不上）

开源版/标准版走 query 形式（参数含义相同）：

```
GET index.php?m=my&f={task|bug|story}&browseType=assignedTo&param=0&orderBy={id_desc|lastEditedDate_desc}&recTotal=0&recPerPage=M&pageID=N
```

- 企业版**不能**用 query 形式（`index.php?m=my&f=story&…&recPerPage=100`）：
  服务端会丢掉 `recPerPage` 退回自己的 20 行/页，而页面 metadata 写的也是 20，
  解析层按请求的 100 判定整页就会报 `expected 100 rows, got 20`，整轮全量抓取失败
  （2026-12-01 实机复现并修正：需求列表 2273 条、100 行/页 → 23 页）。伪静态路径里的
  `recTotal` 用缓存值即可，未知时填 0 与填真实总数返回的行完全一致
- 后台每轮只取三类最近 10 条（`lastEditedDate_desc`）和 `recTotal`
- 前台翻页时才取对应页；混合列表按 Bug、需求、任务顺序合并，只请求与
  当前页相交的类型页
- 已浏览页面缓存在内存中；后台发现变化或总数变化时清缓存
- `recTotal` 是指派记录总数，包含已解决/已关闭事项；禅道网页端无法轻量
  排除 `resolved/done/cancel`，因此界面明确显示「指派记录」
- 分页判定优先用页面自己的 `data-page`/`data-rec-total`/`data-rec-per-page`：
  伪静态 URL 里没有 query，请求越界时服务端还会把页码夹到最后一页（实测请求第
  32 页返回第 23 页），只看 query 会永远判不出「已抓完」而一直翻到上限
- 全量抓取按 `recPerPage=100` 翻页；若某类列表页仍不按请求渲染整页，解析器报出的
  实际行数会被当作服务端页大小，从头按该步长重翻（少于 10 行视为页面异常，直接报错）
- 任一类抓取或解析失败，整轮刷新失败并保留上一基线

### 项目维度：只能本地过滤

「我的地盘」列表页没有项目/产品条件可加：只有 `type=assignedTo`（指派给我）和
`type=reviewBy`（待我评审）两个浏览方式，附加 `?productID=` 等参数被服务端忽略
（2026-12-01 实测：加与不加返回完全相同的 100 行）。需求列表的「项目」列实际是
**所属产品**，因此项目概览与项目筛选都基于全量结果在本地聚合。

### 策略与预算（application/controller.go、zentao/gateway.go）

| 场景 | 行为 | 请求量 |
|---|---|---|
| 登录能力探测 | 各类分别尝试账号列表和排序参数，直接列表取 2 条样本 | 随候选端点、产品目录和动作路由而变 |
| 日常后台轮询 | 每类最近 10 条 + 总数 | 3 个列表请求 |
| 混合列表第 N 页 | 取三类总数，再取相交类型页 | 3 + 至多 6 个请求 |
| 单类型筛选 | 只取该类型当前页 | 1 个请求 |
| 项目/搜索筛选（按页模式） | 首次拉全量未完成指派，之后本地筛选、翻页 | 首次 = 每类 `ceil(recTotal/100)` 个请求（本实例需求 2273 条 → 23 个），之后 0 |
| 重复访问已缓存页 | 直接返回内存缓存 | 0 个请求 |

无变化且总数不变时每 10 轮写盘一次；普通失败退避 1 分钟，资源限额失败
退避 5 分钟。轮询间隔默认 60 秒，可调 30–300 秒。本地缓存仍设 2 万条
上限，但正常使用只保存最近变化和用户实际浏览过的页面。

搜索和项目概览需要跨页口径：按页模式下本地只有当前页，所以选中项目或
输入搜索词时按需调用 `Controller.FetchAllAssigned`（等价于一次全量抓取，
只含未完成事项，通常几页请求），结果缓存到 `WorkbenchData.AllItems` 后
在本地筛选与分页；项目概览打开时同样先拉全量再统计。缓存由轮询变化增量
维护（新增/状态变化更新、完结移除），手动刷新、切换账号或重新登录时作废。
全量拉取失败则回退为「仅筛选当前页」，状态行明确说明，不自动重试。

### 解析

`parse.go` 支持现代 dtable JSON 与老版 `<table>`。按页读取使用
`ParseAssigned*WithFinished` 保留全部状态；`AssignedPageTotal` 单独读取
`recTotal`，避免为了拿总数而解析完整快照。需求页项目名退回 `c-plan`，
再退 `c-product`。

## 指派数据的通道选择

建立网页登录会话后换取 REST token，分别探测任务、Bug 和需求。每类独立尝试账号过滤或 `/my/` 端点，任务还支持 22.7 的 `search=1`。探测结果按登录会话保存。

- 工作台分页、总数和最近变化使用能提供账号过滤、排序和分页总数的接口。读取时再次核对指派人、排序及当前页条数；响应异常时只重读该类网页。
- 全量和增量扫描可使用没有分页总数的已验证列表。仅提供按产品查询的 Bug 或需求 API 时，在扫描预算内分产品读取并过滤指派人，日常轮询和翻页仍走网页。
- 同一类两条读取通道都失败时，本轮返回错误，控制器保留上次成功基线。后续读取仍会使用已验证的 API。
- 「我的工作」、概览统计和完整详情采用各自的网页口径。写操作继续独立判断路由。
- 「我的」页的 Bug 列表保留已解决的 Bug：它们被指回创建者验证，禅道把它们计入
  「待处理」数量，列表条数才和概览卡对得上。列表行里没有现成项目名（只有产品/
  项目编号）时先写「产品 #12」占位，网关再用 API 的产品/项目目录换成真实名称。
- 「我的」页的三类列表按页读到 `recTotal` 为止（「我的工作」轮询也用它）。
  路由是 `my::work($mode, $browseType, $param, $orderBy, $recTotal, $recPerPage,
  $pageID)`：企业版写成 `my-work-{mode}-assignedTo-0-id_desc-{recTotal}-{recPerPage}-
  {pageID}.html`（两种写法都试，按类别记住能解析出列表的那一种），普通版按名字
  走查询串。每页请求 100 行；服务端仍按自己的页大小渲染时按页面写的
  `recPerPage` 重翻。带参数的路径换不来列表时退回不带参数的首页（20 行），
  并在本次登录内记住，不再多发请求。只读首页时，第 21 条起看不到，新增一条
  还会把首页末尾那条挤到下一页，被轮询当成「已离开」。
- 「待我评审」是 `my::story` 的 `reviewBy` 浏览方式，形参表与指派列表相同：
  `my-story-reviewBy-0-id_desc-{recTotal}-{recPerPage}-{pageID}.html`（两种写法
  分别试）或 `index.php?m=my&f=story&browseType=reviewBy&…`，用需求的列表
  解析器，写法与总数记在单独的键上。**尚未实机验证**：列表的表格与列、评审
  表单（`story-review-{需求}-{来源}-{需求类型}.html`）都要先抓真实页面核对；
  解析失败时页面给出重试，应用日志里是「待我评审列表读取失败」。
- 「我创建的 Bug」是 `my::contribute` 的 Bug 模式，浏览方式 `openedBy`（禅道地盘
  「贡献 → Bug」，含已解决、已关闭的），形参表与 `my::work` 相同：
  `index.php?m=my&f=contribute&mode=bug&browseType=openedBy&param=0&orderBy=id_desc&recTotal=0&recPerPage=100&pageID={页码}`
  （企业版写成 `my-contribute-bug-openedBy-0-id_desc-{recTotal}-{recPerPage}-
  {pageID}.html`，两种写法都试），复用「我的 Bug」的列表解析器，写法与总数记在
  单独的键上（`createdBugStyleKey`）。翻页、回退首页与「我的」列表同一套规则；
  2026-12-06 在本地普通版 22.7 上只读核对过（见「「我创建的 Bug」」一节）。
- API 说某类首页为空、网页复核又失败时，通道仍按 API 的空结果继续轮询，复核失败的
  原因写入应用日志（`API 报告 bug 首页为空，网页复核失败: …`）。
- API 动作路由不存在或不是 POST-only → 只有该动作改用网页表单；明确拒绝
  （`result=fail` 或 4xx）不会二次提交
- token 过期（401/403）自动续期一次并重放；网络中断的写操作标记为
  「结果未知」，提示先刷新核实
- API 请求使用独立 HTTP 会话，不污染网页登录 Cookie

## 事项操作（写）

### 实现方式（zentao/actions.go）

等效于在禅道页面上打开操作弹窗直接点「确定」：

1. `GET` 操作页：企业版 `{type}-{method}-{id}.html`，普通版
   `index.php?m={type}&f={method}&{type}ID={id}`；详情页里读到了该操作的
   链接时改用链接（见下）
2. 解析表单：隐藏域（token 等）、输入框/下拉选中值/文本域的**页面预填值**
   全部回填（工时、解决方案等保持禅道默认）
3. `POST` 表单 action 地址，`overrides` 覆盖同名字段（界面表单里用户改过的
   字段）
4. 响应是登录页即视为会话失效；JSON `result=success` 才算成功，
   `result=fail` 或带错误提示的表单页算明确拒绝；其余响应标记为
   「结果未知」，提示先刷新核实，绝不自动重试写操作

对象与方法走白名单，取自禅道 22.7 各模块 `config.php` 的
`actions->view`（`zentao/actions.go` 的 `actionMethods`）：

| 对象 | 方法 |
|---|---|
| 任务 | assignTo / start / recordWorkhour / restart / pause / finish / activate / close / cancel / edit / confirmStoryChange |
| Bug | confirm / assignTo / resolve / close / activate / edit |
| 需求 | change / submitReview / review / assignTo / close / activate / edit / recall |
| 禅道待办 | assignTo / edit（开始 / 完成 / 激活 / 关闭是请求即执行的，见下） |
| 测试单 | start / block / close / activate / edit |
| 用例 | review / edit |

方法名原样拼进地址：指派是 `assignTo`、记录工时是 `recordWorkhour`、暂停后的
继续是 `restart`。任务与 Bug 没有 `transfer`，旧版的 `assign` /
`recordEstimate` 也不在 22.7 里。编号的参数名只有两处例外：用例是 `caseID`，
测试单的**操作**是 `taskID`（详情页却是 `testtaskID`）；其余都是「对象名 +
ID」。Controller 在会话过期时自动重登录并重试一次。

`confirmStoryChange` 与 `recall` 是**请求即执行**的链接操作，没有表单页，见
「请求即执行的链接操作」。禅道待办没有删除：详情页工具条上的 `delete` 不在
白名单里。

### 操作链接取自详情页（zentao/detail.go、actions.go）

企业版伪静态按**位置**传参，有些操作的地址不只「对象-方法-ID」：

- 任务指派是 `task-assignTo-{执行}-{任务}.html`
- 需求的评审是 `story-review-{需求}-{来源}-{需求类型}.html`，关闭、指派、
  编辑、激活、提交评审也都带 `storyType`

执行编号、需求类型只有服务端知道，按规则硬拼会指到别的对象上。所以读详情
页时顺手把页面里该事项自己的操作链接读出来（`ItemDetail.ActionLinks`，
方法名 → 相对实例根的路径）：链接可能写在 `href` / `data-url` 属性或页面
脚本的 JSON 里，按地址形态匹配，不依赖操作栏的 DOM 结构。读表单和提交都
用这条链接；链接与「对象 + 方法 + 编号」对不上时拒绝，不退回猜的地址。
需求与 Bug 的操作编号在第一个参数上，任务指派在最后一个参数上。

读不到链接的操作按状态规则给按钮；任务指派的地址拼不出默认值，只在读到了
链接时才出现（`ErrActionLinkRequired`）。

### 按状态可用的操作（ui/item_actions.go）

状态规则取自 22.7 各模块的 `isClickable`；详情页读到了操作链接时，链接里
有的操作一并开放（如取决于「是否已确认」的 Bug「确认」）。

| 对象 | 状态 | 按钮 |
|---|---|---|
| 任务 | wait | 开始 / 记录工时 / 完成 / 取消 / 编辑 |
| 任务 | doing | 记录工时 / 暂停 / 完成 / 取消 / 编辑 |
| 任务 | pause | 记录工时 / 继续（restart）/ 完成 / 取消 / 编辑 |
| 任务 | done / cancel | 记录工时 / 激活 / 关闭 / 编辑 |
| 任务 | closed | 记录工时 / 激活 / 编辑 |
| 任务 | 有指派链接 | 指派 |
| 任务 | 有确认需求变更链接 | 确认需求变更（点了直接执行，见下） |
| Bug | active | 指派 / 解决 / 关闭 / 编辑 |
| Bug | resolved | 指派 / 关闭 / 激活 / 编辑 |
| Bug | closed | 激活 |
| Bug | 有确认链接 | 确认 |
| 需求 | draft / changing | 提交评审 / 指派 / 关闭 / 编辑 |
| 需求 | reviewing | 评审 / 指派 / 关闭 / 编辑 |
| 需求 | active | 变更 / 指派 / 关闭 / 编辑 |
| 需求 | closed | 激活 |
| 需求 | 有撤销链接（评审中 / 变更中） | 撤销评审（点了直接执行，见下） |
| 禅道待办 | wait | 开始 / 完成 / 编辑（开始、完成点了直接执行） |
| 禅道待办 | doing | 完成 / 编辑 |
| 禅道待办 | done / closed | 激活（已完成的另有「关闭」，都点了直接执行） |
| 禅道待办 | wait / doing 且不是私人事务 | 指派（页面上没有指派的链接，按已知的地址读表单） |
| 测试单 | wait | 开始 / 编辑（只在详情页读到了链接时给，见下） |
| 测试单 | wait / doing | 阻塞 |
| 测试单 | blocked / done | 激活 |
| 测试单 | 不是 done | 关闭 |
| 用例 | 待评审（wait）且读到了评审链接 | 评审 |
| 用例 | 任意 | 编辑 |

禅道待办、测试单、用例的操作规则同样取自 22.7 各模块的 `isClickable`，但有
两点不同，见「禅道待办 / 用例 / 测试单」一节：禅道待办的开始 / 完成 / 激活 /
关闭是请求即执行的；测试单、用例的按钮**只在详情页读到了链接时**才出现。

点操作先读禅道操作页的字段，在原生表单里改完再提交（读不到表单时可按页面
默认值执行）。提交时用最新数据复核事项状态，状态已变化则关闭表单、不提交
过期操作。请求执行期间同一事项的按钮禁用，避免重复提交；成功后列表与详情
自动刷新，错误回显在表单与操作行。

需求的撤回（`recall`）与任务的确认需求变更（`confirmStoryChange`）没有表单
页，地址一被请求就执行，接入方式见「请求即执行的链接操作」。需求的评审只应
在当前账号是评审人时可用，这个条件取自详情页的操作栏：读不到链接时按状态
给出，点了会被禅道拒绝。

### 按编号打开不在列表里的事项（runtime.go、ui/open_reference.go）

搜索框写的是精确编号（`bug:108`；只看某一类时也可以写 `#108`），而已加载
的列表里没有它（在别的页、已完结、不是指派给我的）时，空状态里出现
「直接打开 Bug #108」。点它按编号读详情页，不经过列表：

- 详情页头部读出标题（`.entity-title-text`）、状态码（侧栏「基本信息」里
  `status-<状态码>` 的类名，与列表页同一套写法）和地址，拼成一条事项交给
  工作台，与消息弹窗点开的事项走同一条路（`FocusItem`）。头部读不到时标题
  退回页面 `<title>`，再没有就用「类型 #编号」。正文里关联记录（如子任务
  表格）的状态排在侧栏前面，所以先在侧栏里找。
- 这条事项登记进控制器（`Controller.PinItem`）：读详情、做操作前按登记的
  状态复核，与列表里的事项、待我评审的需求同样处理；每次重读详情（含操作
  之后）都用页面上的状态更新登记，操作按钮随之变化。切换账号、地址或版本
  时清空。
- 事项不存在或没有权限时，22.7 的 `view()` 不渲染页面，只回一段 JSON 提示
  （`{"result":"success","load":{"alert":…}}` 或 `{"result":"fail",…}`），
  报 `ErrItemNotFound`，界面提示「禅道没有给出这条事项的详情…」，不混进
  「页面解析失败」；原因显示在按钮下面。
- 以上已在本地普通版 22.7 上实机核对：从空状态按编号打开列表外的任务 / Bug /
  需求，标题、状态与操作按钮都对；不存在的编号给出上述提示。需求有未确认的
  变更时（`URChanged`）状态类名是 `status-changed`，这里把它也记作需求的一种
  状态。
- 禅道待办、用例、测试单也能按编号打开（`todo:5`、`testcase:5`、
  `testtask:2`）：它们的详情页没有 `status-<状态码>` 的类名，状态改从操作
  链接（待办）或侧栏「基本信息」里带「状态」的字段认，见「禅道待办 / 用例 /
  测试单」。

## 新建与转化（写）

以下结论都来自本地 Docker 普通版 22.7 的实机核对（只打测试实例）；企业版的
写法照禅道 `createLink` 的规则拼，**没有在企业版实例上实测**。

### 新建任务 / 需求 / Bug（zentao/create.go、ui/item_create.go）

- **范围清单**：任务是「所有执行」（`execution::all`，只留「建任务」没被禁用
  的执行，名字带所属项目），需求与 Bug 是产品列表（`product::all`，不含已
  关闭）。每页 100 行、读到不满一页为止；行在 dtable 配置的 `data` 里，只有
  行数组本身是严格 JSON。
- **新建页**：`index.php?m=task&f=create&executionID=N`、
  `index.php?m={bug|story}&f=create&productID=N`；企业版
  `task-create-N.html`。表单与操作页同一套解析，范围字段（执行 / 产品）只读。
- **提交带 JSON 视图类型**：禅道的视图变量是 `t`，查询串加 `&t=json`（伪静态
  把后缀换成 `.json`）。JSON 视图下三类都回
  `{"result":"success","id":新编号}`；普通视图里 Bug 只回跳转地址。响应里读
  不到编号、到跳转的列表里按标题也找不到时报 `ErrCreatedIDUnknown`：事项多
  半已经建了，界面提示到禅道里确认，不自动重试。
- **需求**：评审人必填，「存为草稿」也一样（这个实例强制评审，新建页没有
  可见的「不需要评审」）。提交的状态照页面脚本复现（`submitStatus`）：「保存」
  选了评审人且没勾「不需要评审」→ reviewing，否则 active；「存为草稿」→ draft。
  页面还带一个隐藏的 `needNotReview=0`，不算勾选。
- **只在页面上起作用的勾选**不进表单：`isShowAllModule`、`after`、`allBuilds`、
  `allUsers`、`copyButton`、`showAllModule`（`skipActionFieldName`）。
- **富文本编辑器**（`zen-editor`）：内容在 `initial-content` 属性里，页面脚本
  在提交时才写进表单控件。提交用的原始表单要把它收进来（
  `collectFormFields`），否则只改别的字段提交会把描述清空——实机踩过：复制
  出来的任务描述是空的。给界面的是转成多行文字的版本（`editorText`）；界面
  里没改动的富文本不重发，由通道按页面里的 HTML 原样提交，排版与图片才留
  得住；改过的纯文字由 `commentHTML` 转成 HTML。
- **禅道不让在这个范围里新建**（执行里禁了建任务等）时回一段
  `{"load":{"alert":…}}`，按明确拒绝处理，界面显示禅道的原话。

### 转化：带着已有事项打开新建页（domain.CreateContext、zentao/create.go）

禅道 22.7 开源版没有 `toStory` / `toTask` 方法，详情里的「转研发需求 / 转任务
/ 复制」都是带参数的新建页；参数按 `create` 方法的形参**位置**给全（普通版按
位置绑定，Bug 编号在任务新建方法里排第 7 个，前面一个都不能省）：

| 入口 | 新建页（普通版） | 保存后 |
|---|---|---|
| 需求建任务 | `task&f=create&executionID=E&storyID=S&moduleID=0&taskID=0&todoID=0&cardPosition=&bugID=0` | 任务关联这条需求 |
| Bug 转任务 | 同上，`storyID=0&…&bugID=B`；名称、指派给、相关需求从 Bug 预填 | 任务的 fromBug、Bug 的 toTask 指向新任务，Bug 历史记「转为任务」 |
| Bug 转需求 | `story&f=create&productID=P&branch=B&moduleID=0&storyID=0&objectID=0&bugID=B&planID=0&todoID=0&extra=&storyType=story`；标题、描述预填，来源为 bug | 需求记 fromBug，**Bug 自动关闭**（关闭原因「转为需求」） |
| 复制任务 / 需求 | 同上的新建页，带 `taskID=T` / `storyID=S` | 新事项带原标题、描述、工时、关联需求 |
| 复制 Bug | `bug&f=create&productID=P&branch=B&extras=bugID%3DB%2CprojectID%3D0%2CexecutionID%3D0%2CallBuilds%3Don` | 新 Bug 带原标题、重现步骤 |

- **提交地址**：22.7 的新建页表单 action 自己带全这些参数，就用它；不带时
  提交回带全参数的新建页地址（`createSubmitTarget`），否则禅道不知道是从哪条
  Bug 转来的——需求建出来了，Bug 却不会关闭。
- **范围取自详情**（`ItemDetail.Scope`）：任务详情里指向执行详情页的链接、
  需求 / Bug 详情里指向产品详情页的链接（认的是链接指向的对象，不看字段名，
  界面语言变了也不受影响）；Bug 的分支取页面脚本里的 `const branchID = N;`。
  读不到时对应的入口不给。
- **入口规则**（`ui/item_convert.go`）：Bug 转需求只对激活的 Bug
  （`bug::isClickable` 的 toStory），需求建任务只对激活的需求（`createtask`
  的规则），复制不限状态。转需求、复制建在原产品 / 执行下，不选范围直接进
  表单；转任务、建任务要用户选执行。提交前复核来路事项没变（如 Bug 已被
  解决就不能再转需求）。入口只在待办列表和按编号打开的详情里接了，「待我
  评审」「我的」两页的操作栏暂不提供转化。
- **需求拆分**（subdivide）是企业版功能，开源版 22.7 没有，不接入。

### 请求即执行的链接操作（zentao/convert.go、ui/item_actions.go）

`task::confirmStoryChange(taskID)` 与
`story::recall(storyID, from, confirm, storyType)` 没有表单页，地址一被 GET
就写入：

- **不能当表单读**：`FetchActionForm` / `fetchActionPage` 对这些方法（含下面
  禅道待办的四个）直接报 `ErrActionExecutesOnOpen`；`Service.runItemAction` 先把
  它们分流到 `runDirectAction`。界面上点了先弹确认框，确认后把详情页给的链接
  交给运行时。
- **只读模式**在任何请求之前拒绝；通道层 `readAllowed` 也把
  `f=confirmStoryChange` 的 GET、`confirm=yes` 的 GET，以及禅道待办的
  `m=todo&f=start|finish|activate|close`（伪静态 `todo-<方法>-<编号>.html`）的
  GET 当写——任务、需求的同名方法是表单页，打开不写。
- **链接**：只在详情页给出了这条事项自己的链接时才提供（子任务表里的行操作
  模板带 `{id}` 占位，对不上编号，不收）。撤销评审的链接带 `confirm=no`
  （禅道只回一段确认脚本、不执行），执行前换成 `confirm=yes`；没有链接时按
  形参补 `from=view&confirm=yes&storyType=story`；伪静态地址改第 4 段。
- **按 AJAX 请求**（`X-Requested-With: XMLHttpRequest`，与页面上
  `ajax-submit` 的链接一样）：禅道只对 AJAX 请求回 JSON，普通 GET 只回一个
  光秃秃的 `success`——实机踩过：撤销评审已经执行了，应用却报「结果未知」。
  `actionResult` 另认这个 `success`。
- **效果**（22.7 源码）：撤销评审 → 评审中回到草稿（此前变更过的回到变更
  中）；撤销变更 → 内容回退到变更前的版本、回到激活；确认需求变更 → 任务记下
  需求的最新版本，详情里的「确认」消失。
- **用户需求**（需求类型 requirement）的链接走 `requirement` 模块，原样保留
  （`actionModule`）。
- **关联的需求变更后**，任务详情的状态格显示的是 `status-changed`（「需求已
  变更」），页面上没有任务自己的状态：这时 `detail.Status` 为空，应用按「页面
  上没有的保留原值」沿用列表里的状态（`runtime.withDetailFacts`），确认之后
  重读详情就恢复正常。
- **禅道待办的 start / finish / activate / close**（`todo::`）同理：没有 POST
  分支，地址一被 GET 就执行（实机：未开始 → 进行中 → 已完成 → 已关闭，激活把
  已完成 / 已关闭的拉回未开始），只对 AJAX 请求回 JSON
  （`{"result":"success","message":"保存成功","closeModal":true,"load":…}`）。
  状态不对时禅道**也回 success 但什么都不改**（例如对已完成的待办请求「开始」），
  所以这四个入口只在详情页给出了这条待办自己的链接时才有，不按状态硬拼。

### 批量操作：多选后一次提交（domain/batch.go、zentao/batch.go、ui/batch_actions.go）

指派列表里点「批量」进入多选模式：行首出现勾选框，表头第一格是全选，表头下面
多出一条批量栏。禅道列表页的批量栏对这些操作是直接提交，没有表单页。以下
来自 22.7 源码与本地普通版 22.7 的实测（写入只打测试实例）；企业版的伪静态
路由**未实测**。

- **请求**：`POST index.php?m=<对象>&f=<方法>&<地址参数>`，编号清单放 POST
  字段 `taskIdList[]` / `bugIdList[]` / `storyIdList[]`（大小写照禅道的写法），
  参数按各方法的形参顺序拼在地址上；企业版是「对象-方法-参数….html」。带
  AJAX 头（禅道只对 AJAX 请求回 JSON）。

  | 对象 | 操作（方法名） | 地址参数 | 禅道的规则 |
  |---|---|---|---|
  | 任务 | 指派（`batchAssignTo`） | `executionID=0&assignedTo=<账号>` | `executionID` 只用来拼回跳地址；跳过已关闭的与未完成的多人任务 |
  | 任务 | 关闭（`batchClose`） | `confirm=yes` | 禅道页面先以 `confirm=no` 问一次（列出未完成的）；应用里在对话框确认过，直接 `yes`，**未完成的也关闭** |
  | 任务 | 取消（`batchCancel`） | — | 只取消未完成的 |
  | Bug | 指派（`batchAssignTo`） | `assignedTo=<base64>&productID=0&type=product` | 跳过已关闭的 |
  | Bug | 确认（`batchConfirm`） | — | 指派给自己；已确认的跳过 |
  | Bug | 解决（`batchResolve`） | `resolution=<方案>`；`fixed` 再带 `resolvedBuild=<版本>` | 只处理激活且解决方案不是「已解决」的；解决后指派给创建人；跳过的会报告 |
  | Bug | 关闭（`batchClose`） | — | 只关已解决的；没解决的会报告 |
  | 需求 | 指派（`batchAssignTo`） | `storyType=story&assignedTo=<账号>` | 已关闭的悄悄跳过 |
  | 需求 | 评审（`batchReview`） | `result=<pass|clarify|reject>`；拒绝再带 `reason=<done|postponed|willnotdo|cancel|bydesign>`；末尾 `storyType=story` | 只评审「评审中」的（其余悄悄跳过）；不是当前版本评审人的跳过；版本 > 1 的不能拒绝 |

- **参数的选项**取自勾选的第一条事项的**单条**表单（`loadBatchForm`：任务的
  指派地址带着执行编号，先不带链接读，要链接时从详情里取）：指派给 =
  `assignedTo`；解决方案 = 单条「解决」表单 `resolution` 里批量给得出的六种
  （「重复 Bug」「转为需求」还要别的字段，不列）；解决版本 = `resolvedBuild`
  （只有一个选项时直接选上）；评审结果 = `pass / clarify / reject`（单条表单里
  的「撤销变更」批量接口没有）；拒绝原因单条表单里没有，用固定的一张表。
- **「跳过了一部分」的答复写法不统一**，通道层都归成 `zentao.ErrBatchSkipped`
  （原话用 `BatchSkipDetail` 取）——能处理的已经处理了，不是整批没接受：
  - 批量解决：`{"result":"fail","message":"Bug #N 已解决或已关闭，不再修改。"}`
  - 批量关闭 Bug：`{"result":"success","load":{"confirm":"Bug N 不是已解决状态，不能关闭，将自动忽略。",…}}`
  - 批量评审：`{"result":"success","load":false,"callback":"zui.Modal.alert({…, message: '\"#N\"为已变更的需求，无法评审为拒绝，本次操作已被过滤。'}).then(…)"}`（文字从脚本里取）
  - 批量指派需求的控制器里有 `ignoreMessage` 这个分支，但 22.7 的模型层对已
    关闭的直接跳过，实测走不到；通道层认它。
  - `fail` 且只有 `callback`（确认脚本，如任务批量关闭的 `confirm=no`）：按
    明确拒绝处理，不算跳过。
- **提交前复核**：一次只能是一种对象（禅道的批量接口按对象分开）；逐条按
  基线复核状态，有任何一条对不上就整批不提交，并把对不上的全报出来
  （`application.BatchStaleError`）。「其它」范围的记录与「本轮变化」里已离开
  待办的终态事项不在基线里，不给勾（进「其它」自动退出多选）。会话失效时
  重新登录后再提交一次；只读模式在发请求之前拒绝，工具栏上也没有「批量」。
- **界面收尾**：全部处理了 → 清掉勾选并提示；跳过了一部分 → 关掉对话框、
  转述禅道的原话，勾选留着（跳过的那些按刷新后的状态可以接着处理）；别的
  失败留在对话框里说明原因。
- **效果备忘**（22.7）：批量评审「有待明确」把没变更过的需求退回草稿、变更过
  的（`changedBy` 有值）退回变更中；「拒绝」关闭需求，关闭原因为所选原因。
- **不接入**（禅道要先出一张表单页，用单条操作）：需求的批量关闭 / 批量送审、
  Bug 的批量激活；批量编辑、批量新建、批量改模块。入口只在指派列表里，「待我
  评审」「我的」两页暂不提供批量。

## 禅道待办 / 用例 / 测试单（写）

「我的」页的三个页签（ui/my_dashboard.go）：列表都在地盘，详情、操作、备注走
和任务 / Bug / 需求同一条路。以下结论来自禅道 22.7 源码与本地普通版 22.7 的
实机核对（写入只打测试实例，见文末「2026-12-06 增补」）；企业版的伪静态写法
按 `createLink` 的规则拼，**未实测**。开源版 22.7 没有工单 / 反馈，这两类没有
接入。界面上叫「禅道待办」，是为了和应用自己的待办（指派列表）区分。

### 列表（domain/mylist.go、zentao/client.go、parse.go）

| 页签 | 范围 | 地址（普通版） |
|---|---|---|
| 禅道待办 | 未完成（默认）/ 指派给我 / 今日 / 本周 / 本月 / 待定 | `my&f=todo&browseType=<undone\|all\|today\|thisWeek\|thisMonth\|future>&userID=0&status=<undone\|all>` |
| 用例 | 指派给我 / 我创建的 | `my&f=work&mode=testcase&browseType=assigntome`、`my&f=contribute&mode=testcase&browseType=openedbyme` |
| 测试单 | 我参与的 / 已测测试单 | `my&f=work&mode=testtask&browseType=wait`、`my&f=contribute&mode=testtask&browseType=done` |

- 都是 dtable 列表，复用 `parseAssigned`，按页读到总数为止；企业版
  `my-todo-…` / `my-work-testcase-…` 按位置拼。
- 禅道待办：`userID=0` 是当前账号；未完成用 `status=undone`，其余 `status=all`
  （今日 / 本周 / 本月里有已完成的和已关闭的；「指派给我」禅道在服务端只留未
  关闭的）。待办不属于任何项目，项目名固定写「禅道待办」，行里的日期当作截止
  日期。
- 用例的行里只有产品编号：项目名先用占位「产品 #N」，由网关换成产品名字。
  **「指派给我」的用例一行是一次测试执行**（用例关联进测试单、指派给某人执行；
  测试单已关闭的不算），同一条用例关联进几张测试单就有几行：按用例编号合并成
  一条，留页面顺序里的第一行（事项按编号认）。其它列表里编号重复照常报错。
- 测试单：「我参与的」是负责人或参与人的未关闭测试单，「已测测试单」是已关闭
  的。行里的状态是页面文字，状态码在 `rawStatus`；计划完成日当作截止日期。
- 用例「指派给我」、测试单「我参与的」在待处理里，其余在贡献里。读完记为
  控制器的基线（`SetListBaseline("my:"+key, items)`），详情里的操作按它复核。
- 三个页签一直显示（有没有数据、有没有权限都要点了才知道）。列表读不出来时
  页签里给出重试；界面文案是按错误类别给的固定文案，具体原因在应用日志的
  「我的列表读取失败 列表=…」一行里。

### 详情页（zentao/detail.go、detail_sections.go）

- 待办、测试单的页面没有 `.detail-main`，正文在 `.section-list`（描述、附件）；
  用例有 `.detail-main`。侧栏「基本信息」：待办与测试单是 `table.table-data` 的
  「标签 → 值」，用例是 `.datalist-item` 字段。页面里隐藏的弹窗（`.modal`）、
  下拉菜单、底部工具条 `.float-toolbar` 都不算正文。
- **状态**：这三类没有 `status-<状态码>` 的类名，按顺序认——
  1. 待办看操作栏的链接：有「开始」是未开始、有「完成」是进行中、有「关闭」是
     已完成、只剩「激活」是已关闭；
  2. 侧栏里标签以「状态」结尾的字段（状态、当前状态、用例状态）的文字，对照
     22.7 简体中文语言包的 statusList；
  3. 都认不出就留空，界面沿用列表里的状态。实例换了界面语言时走 3。
- 用例详情里的归属取「所属产品」，Bug 转用例建出来的用例里能找到指向那条 Bug
  的链接。
- 备注走通用的 `action::comment`（这三类详情页里没有内嵌的备注表单），弹窗地址
  里的编号参数按对象定（用例 `caseID`、测试单 `testtaskID`）。

### 操作（zentao/actions.go、ui/item_actions.go）

| 对象 | 操作 | 形式 | 禅道的规则（isClickable） |
|---|---|---|---|
| 禅道待办 | 开始 start | 请求即执行 | 未开始，且不是周期待办 |
| 禅道待办 | 完成 finish | 请求即执行 | 未完成，且不是周期待办 |
| 禅道待办 | 关闭 close | 请求即执行 | 已完成 |
| 禅道待办 | 激活 activate | 请求即执行 | 已完成 / 已关闭 → 回到未开始 |
| 禅道待办 | 指派 assignTo | 表单 | 未完成且不是私人事务。**页面上没有指派的链接**，按 `todo&f=assignTo&todoID=N` 读 |
| 禅道待办 | 编辑 edit | 表单 | — |
| 测试单 | 开始 / 阻塞 / 关闭 / 激活 / 编辑 | 表单，地址里是 `taskID=` | 开始：未开始；阻塞：未开始 / 进行中；激活：被阻塞 / 已关闭；关闭：不是已关闭 |
| 用例 | 评审 review | 表单，地址里是 `caseID=` | 实例开了「用例需要评审」且用例是待评审。「继续完善」后仍是待评审，「确认通过」→ 正常，评审入口消失 |
| 用例 | 编辑 edit | 表单 | 权限因组而异 |

- 禅道待办的四个请求即执行操作与「撤销评审」同一套（先确认 → 按 AJAX 请求
  详情页给的链接），入口**只在详情页给出了这条待办自己的链接时**才有：状态不
  对时禅道也回成功，却什么都不改。周期待办在禅道的规则里不可点，页面也就不给
  链接，到禅道里处理。
- 测试单、用例的操作是表单页，解析与提交和任务的指派同一套；但**按钮只在
  详情页读到了链接时才给**，不按状态兜底——地址虽然拼得出，权限却因组而异
  （实测：DEV 组有测试单的开始 / 阻塞 / 关闭 / 激活和编辑，PO 组只有编辑；
  用例的编辑 PO 组没有）。没有权限时详情页的操作栏是空的。
- 指派待办后被指派的人看「未完成」里有它，我这边两张列表里都没有；指回自己
  就回来。
- 「私人事务」的标记只有地盘列表的行里带（`private`，`Item.Private`）：界面
  据此不给「指派」，自己的私人事务照样能开始、完成、编辑。按编号打开的待办
  读不到这个标记，「指派」仍按状态给。
- 这三类不接入批量操作（页签里没有多选），也不接入禅道待办的删除。

### 新建与转化（domain/create.go、zentao/create.go、ui/item_create.go、ui/item_convert.go）

- **新建禅道待办不用选范围**：`todo&f=create&date=today&from=todo`（企业版
  `todo-create-today-todo.html`），新建对话框直接是表单，说明文字「记在你的
  禅道待办里，不属于任何产品或执行」。通道在提交前替禅道的页面脚本补两处：
  `type` 留空按 `custom`（自定义，否则名称不是必填、待办没有类型）；日期是
  `today` 或没填换成当天。勾上「日期待定」（`switchDate`）时不填日期也能建，
  禅道把日期记成 2030-01-01，进地盘的「待定」。
- **新建用例先选产品**：`testcase::create(productID, branch, moduleID, from,
  param, storyID, extras)`。实例开了「用例需要评审」时新建页多一个默认勾上的
  「需要评审」，勾着建的用例是待评审。
- **Bug 转用例**：`testcase&f=create&productID=P&branch=B&moduleID=0&from=bug&
  bugID=B&storyID=0`（Bug 编号是第 5 个形参；企业版
  `testcase-create-P-B-0-bug-B-0.html`）。标题从 Bug 预填；Bug 详情里禅道不按
  状态限制这个入口，所以应用里只要求产品已知。
- **不接入**：测试单的新建（要先选产品、执行、构建，级联的选择器现在没有）；
  用例的步骤（页面上的步骤控件不是表单字段，表单里只说明「保存后到禅道里
  补」）。

## 「我的」概览（地盘页，zentao/dashboard.go）

`Gateway.FetchMyDashboard` 等效于在浏览器里打开「地盘」页：

1. 取地盘页。地址按版本选：企业版 `my`（伪静态），普通版/开源版
   `index.php?m=my&f=index`——这两个版本没有 `my` 这条路由，裸写拿到的是站点
   首页（标题「首页 - 禅道」），解析器报「my welcome block missing」。只认带
   欢迎总览或区块配置的页面
2. 页面里直接有欢迎总览（旧版内嵌结构）就按原样解析
3. 22 起页面只有一份区块配置：`<div id="dashboard" zui-create-dashboard="{…}">`
   （`block::dashboard` 渲染，`my::index` 只是 `fetch('block','dashboard',
   'dashboard=my')`）。配置里混着 `onClickMenu:handleClickBlockMenu` 这样的函数
   引用，不是严格的 JSON，按键名截取 `blocks` 数组，再按每项的 `fetch`
   （`index.php?m=block&f=printBlock&id={区块编号}&params={base64}`）取区块；
   区块编号属于账号，只能从页面里读
   - 欢迎总览（`module=welcome`）：日期、问候语，「指派给我」一栏的数字靠链接
     里的 `f=work&mode=` 认类别（账号没有 `my::work` 权限时没有链接，按说明
     文字认），「待我评审」一栏不算
   - 未完成的项目列表（`module=project`、`code=project`）：表格由浏览器渲染，
     列定义（含状态对照）、行数据与账号姓名对照都在 `zui-create-dtable` 属性里
4. 三个数量以三类列表的实际条数为准：22 的欢迎总览里数字取自度量库
   （`count_of_assigned_task_in_user` 等），实例没跑定时任务时全是 0

区块在禅道里被隐藏或删掉时对应内容为空，不算错误；区块在却解析不了照常报
解析失败。地址不在 BaseURL 目录下的区块不请求。

2026-12-06 在本地普通版 22.7 上只读核对：概览读到日期、问候语，数量与列表
一致（任务 1 / Bug 5 / 需求 1），项目列表 1 行。企业版的 `my` 地址与旧版内嵌
结构仍按夹具实现，未实机验证。

「我的」页的页签：任务、研发需求、Bug、我创建的 Bug，加上禅道待办、用例、
测试单（列表见「禅道待办 / 用例 / 测试单」）。页签选对象类型，页签下的「范围」
选看哪一份；能新建的类型页签旁有「新建 + 类型」，建完原位重读列表。禅道待办、
用例、测试单三个页签的详情里可以直接做禅道操作、写备注。

## 「我创建的 Bug」（地盘「贡献 → Bug」，ui/my_dashboard.go）

「我的」页的页签之一，读禅道「地盘 → 贡献 → Bug」——我创建的 Bug，含已解决、
已关闭的（`Gateway.FetchCreatedBugs`）：

1. 地址是 `my::contribute($mode, $browseType, $param, $orderBy, $recTotal,
   $recPerPage, $pageID)` 的 Bug 模式：普通版/开源版按名字走查询串
   `index.php?m=my&f=contribute&mode=bug&browseType=openedBy&param=0&orderBy=id_desc&recTotal=0&recPerPage=100&pageID={页码}`；
   企业版按位置写成 `my-contribute-bug-openedBy-0-id_desc-{recTotal}-{recPerPage}-{pageID}.html`
   （另一种写法没有 `$param` 位，两种都试，记住能解析出列表的那一种）
2. 复用「我的 Bug」的列表解析器（`ParseMyWorkBugs`），按页读到 `recTotal` 为止；
   带分页参数的路径换不来列表时退回不带参数的首页
   （`index.php?m=my&f=contribute&mode=bug` / `my-contribute-bug.html`）并在本次
   登录内记住；会话失效、取消、超限不回退。解析失败会再试一次首页，两条路径
   都解析不了才报解析失败
3. 这份列表不在指派基线里：`runtime.loadCreatedBugs` 把结果交给
   `Controller.SetCreatedBaseline`，读详情、做操作前按它复核状态；复核顺序是
   指派基线 → 按编号打开的事项 → 待我评审 → 我创建的 Bug，两边都有的事项以
   轮询刷新的指派基线为准
4. 界面上这一页签的详情复用主工作台的详情弹窗与操作控制器：操作按钮按状态
   规则与详情页操作栏的链接给出（激活：指派 / 解决 / 关闭 / 编辑，已解决：指派 /
   关闭 / 激活 / 编辑；其中激活状态的「关闭」来自状态规则，禅道的操作栏里没有，
   以禅道的校验为准），操作页链接与提交走主工作台同一套回调，操作复核的基线
   就是这份列表。操作或备注成功后详情重新拉取，列表原位重读，选中的那条换成
   最新状态；其余三个页签的详情仍是只读的那一份
5. 解析失败时页签里给出重试，应用日志里是「我创建的 Bug 列表读取失败」

2026-12-06 在本地普通版 22.7 上只读核对：带分页参数的地址一次请求读出 5 条
（1 激活、4 已解决），项目名齐全，再读一次仍是 1 个请求（没有回退到首页）；
详情页操作栏的链接读得到（激活 → `assignTo` / `edit` / `resolve`，已解决 →
`activate` / `assignTo` / `close` / `edit`）。企业版的伪静态写法按夹具实现，未实机
验证；应用内提交没有在真实实例上执行过。

## 评论回写（智能体结论 → 禅道备注）

`zentao/comment.go` 等效于在详情页填写评论后点保存，供「智能体」运行记录
把 result.md 写回事项，以及详情里的「备注」：

1. `GET index.php?m={task|bug|story}&f=view&{type}ID={id}` 抓详情页
2. 定位 action 含 `f=comment`（或包含 `comment` 文本域）的表单，收集隐藏域
   与页面预填值
3. `POST` 表单，`comment` 字段用回报全文覆盖
4. 返回登录页视为会话失效（Controller 自动重登录并重试一次）；其他错误
   按写操作错误分类

入口：导航栏「智能体」页标题行的「写回禅道备注」，以及详情里的
「备注」（可带附件）。当前实现写回**最近一次调度**的 result.md；评论不校验
事项状态，完结事项也可备注；文字与附件都为空拒绝提交。评论始终走网页
表单，API 模式下网页会话在登录时已同时建立。

### 文字按 HTML 写入（zentao/comment_html.go）

22.7 的备注字段 `actioncomment` 是 **editor**（`module/action/config/
form.php`，`control => 'editor'`），服务端取值 `$this->post->comment` 覆盖
过去（`action::comment`）。原样提交纯文本会被当成 HTML：换行折成一行、
尖括号被吃掉。所以文字先经 `commentHTML` 转换——

- 先整体转义，再按空行分段，段内换行写成 `<br>`
- 识别少量 Markdown：`**粗体**`、`` `代码` ``、围栏代码块、`- ` / `1. `
  列表、`#` 标题（压成一行加粗）、`[文字](地址)` 与裸链接
- 表单是老的纯文本域（名为 `comment` 的文本域）时不转换，照旧提交原文

### 备注附件（multipart）

同一个备注表单里带 `files[]`（`fileSelector()`，字段名取自
`lib/zin/wg/fileselector`），所以附件不需要额外的上传接口：

- `Client.SubmitActionWithFiles`：字段与普通提交相同，改用 multipart，
  每个附件一个 `files[]` 文件段；没有附件时仍是表单编码
- 只有附件没有文字也能提交：禅道把文件名当备注内容（`action::comment`）
- 上限在本地先拦：单个 ≤ 20 MB、一条备注 ≤ 10 个、合计 ≤ 50 MB
  （`domain.MaxCommentAttachment*`；禅道自己的 `upload_max_filesize`、
  `max_file_uploads` 可能更小，超了禅道会拒绝整条备注）
- 控制器 `AddCommentWithFiles`：附件非空时要求网关实现
  `CommentFilesGateway`，否则返回 `ErrCommentFilesUnsupported`
- 界面（`ui/item_comment.go`）：「添加附件」走系统文件选择框
  （`core.PickFiles`），已选的列在备注框里、可单独移除；文件内容在运行时
  的后台协程里读取（`readUploadFiles`），不占界面线程

操作表单（解决、完成等）里的附件没有接入，只有备注支持附件。

**尚未实机验证**：HTML 转换与附件上传都按 22.7 源码实现、用合成夹具
测试，需要在真实实例上各提交一条（多行文字 + 一个附件）核对显示效果。

## 完整详情导出（AI 分析）

事项详情中的「导出」会打开独立 NSGo 窗体，并通过网页会话读取：

```
GET index.php?m={task|bug|story}&f=view&{type}ID={id}
```

`zentao/detail.go` 提取 `.detail-main` 正文、`.detail-side` 字段和
`zui-create-historyPanel` 中的历史/附件配置。**导出文本只取标题 + `.detail-main`
正文**（含「任务描述 / 研发需求描述 / 验收标准」等分段）：编号、项目、状态、
侧栏字段、历史与附件清单对 AI 没有增量信息，不再导出，避免把正文淹没。
详情弹窗里的字段、历史、图片和附件仍照常展示。

图片相对地址会基于详情页转为绝对地址；附件统一使用
`index.php?m=file&f=download&fileID=<id>`，并移除 `zentaosid` 等会话参数，
避免把登录会话复制给外部 AI。附件链接仍需在已登录禅道的浏览器中打开。

### 附件下载（桌面智能体调度）

`Service.DownloadAttachment` 带网页会话下载同源附件，单文件上限由调用方
传入（调度为 20 MiB）。`agentdispatch/attachments.go` 只处理详情页里的
同源 URL，最多 10 个，逐个下载到 run 目录，单个失败记事件不中断，全部
失败才报错。导出窗口本身仍只提供附件清单与下载 URL，不落盘。

### ✅ 验证状态（2026-11-29 本地禅道 22.7 实机）

- 任务 API 真分页：`limit=1` 返回总数和 1 条数据，实测约 1.2 KB；`limit=100`
  返回全量时约 20.3 KB。第二页可独立获取。
- Bug/需求直接按账号查询返回 400；带产品参数时 `assignedTo` 被忽略。某产品
  需求共 7 条、指派给我 0 条，过滤后总数仍为 7，因此这两类固定走网页指派页。
- 网页每类只取 1 条即可拿到 `recTotal`；最近更新 10 条能识别真实新增和状态
  变化。SQL 日志实测列表数据查询均为 `LIMIT 10 OFFSET ...`，没有全表翻页。
- 安装版实机：状态栏「API + 网页」，混合第 1 页显示 10 条，第 2 页显示
  第 11–18 条；任务筛选显示共 16 条，切换每页 20 条后显示第 1–16 条。
- 完整导出实机：独立窗口只显示标题与正文；复制后剪贴板为「# 标题 + 正文」，
  不含字段、历史、附件清单，也不含 `zentaosid`。
- API 请求使用独立 HTTP 会话，不污染网页登录 Cookie。
- 22.7 的动作端点返回 200 但不执行动作，因此动作探测只认 405；写操作按动作
  回退网页表单。测试 Bug `312124`、`312125` 解决成功，测试任务 `9` 暂停成功。

### 2026-11-30 增补能力

- 评论回写（`zentao/comment.go`）、附件下载（`DownloadAttachment`）、
  `--mcp` 直连（`internal/localapi` + `internal/mcpserver`）已实现，并有
  单元测试覆盖。
- 以下实机项尚未复测，上线前应补：评论提交成功/会话过期重登、附件下载
  大小与权限、MCP 三工具端到端、智能体运行记录写回备注。
- 回归命令：`go test ./...`；解析结构相关改动先跑 `zentaoctl`。

### 2026-12-05 增补（分支 feat/zentao-action-coverage）

以下能力按禅道 22.7 源码（`easysoft/zentaopms` master）实现，并已在**本地
普通版 22.7** 上实机走通（写入只打测试实例；验证记录见「2026-12-06 增补」）。
**企业版未实测**：伪静态地址按禅道 `createLink` 的规则拼，上线前应在企业版
实例上把各操作的地址（如 `task-assignTo-{执行}-{任务}.html`、
`story-review-{需求}-{来源}-{类型}.html`、`task-batchAssignTo-0-{账号}.html`）
逐个核对。

1. **操作按钮与地址**：任务的 指派 / 开始 / 记录工时 / 暂停 / 继续 / 完成 /
   取消 / 激活 / 关闭，Bug 的 确认 / 指派 / 解决 / 关闭 / 激活，需求的 提交
   评审 / 评审 / 指派 / 关闭 / 激活 / 变更（见「按状态可用的操作」）
2. **「我的」页**：普通版 `index.php?m=my&f=work&mode=…` 路由下的各张地盘
   列表与按页读取（见「「我的」概览」）
3. **待我评审**：`my-story-reviewBy-…` 列表解析、评审表单字段与提交
4. **按编号打开**：见「按编号打开不在列表里的事项」
5. **备注与详情页**：多行备注、操作带附件、修改自己刚写的备注；详情页的
   标题、状态、分组字段、关联记录与历史
6. **新建、转化、批量操作**：见「新建与转化（写）」

回归命令：`go test ./...`、`go vet ./...`、`go test -race ./internal/...`。

### 2026-12-06 增补

- 「我的」概览在普通版 22.7 上解析失败：原因与修法见「「我的」概览」一节。
  三类列表在本地普通版 22.7 上已读出并做过操作，「我的任务」超过一页（20 条）
  时的翻页已实测；Bug、需求的测试数据不足一页，这两类超过一页时未实测
- 「我的」页各张地盘列表：每张都读得出来并记为控制器的基线；从「我创建的
  任务」里的详情编辑一条、在「需要我确认的 Bug」里确认一条别的账号报来的
  Bug（确认后离开这张列表）已在本地普通版 22.7 上实测，见「「我的」概览」
- 「我的」页页签「我创建的 Bug」（地盘「贡献 → Bug」）：列表与详情页操作栏
  链接已在本地普通版 22.7 上只读核对，见「「我创建的 Bug」」一节；应用内从
  这个页签的详情里提交操作仍待在**测试用**的 Bug 上验证
- 新建与转化已在本地普通版 22.7 上实机走通（写入只打测试实例）：新建任务 /
  Bug / 需求（保存 → 评审中、存为草稿 → 草稿）、需求建任务、Bug 转任务 /
  转需求（Bug 自动关闭）、复制任务 / 需求 / Bug、撤销评审、撤销变更、确认
  研发需求变动、只读模式拦截，见「新建与转化（写）」。企业版未实测。
- 批量操作已在本地普通版 22.7 上实机走通（写入只打测试实例）：上表 9 个接口
  各提交一次并重读详情核对，「跳过了一部分」的三种答复写法、提交前复核
  （状态对不上、混了类型、没选事项、缺参数）、只读拦截都验过，见「批量
  操作」。企业版未实测。
- 禅道待办 / 用例 / 测试单已在本地普通版 22.7 上实机走通（写入只打测试实例，
  见「禅道待办 / 用例 / 测试单」）：
  - 十张地盘列表全部读出；「指派给我的用例」用真实的测试执行核对过——实机中
    发现同一条用例关联进两张测试单时编号重复、整张列表解析失败，已改成按
    用例合并
  - 禅道待办：新建 → 开始 → 指派给别人 → 指回自己 → 编辑 → 备注 → 完成 →
    关闭 → 激活，每步重读详情、核对操作栏与它在哪几张列表里；日期待定的
    待办；私人事务（列表行带标记，操作栏有开始 / 完成 / 编辑）；从列表里
    打开详情；只读拦截
  - 用例：直接新建、Bug 转用例（详情里有指向 Bug 的链接）；评审（「继续
    完善」后仍是待评审、「确认通过」后正常）与编辑——测试实例默认不需要
    评审、产品经理组也没有用例编辑权限，这两项是在实例里临时打开「用例需要
    评审」、加上编辑权限后验的，验完已改回并重新登录确认
  - 测试单：阻塞 → 激活 → 关闭 → 激活，以有权限的 chandao_test 运行（开始
    只在它未开始时验过一次）；关闭后进「已测测试单」、再激活后离开
  - **没有实测的**：企业版的伪静态地址；周期待办（只按禅道的规则实现，页面
    不给链接时应用也就不给按钮）；用例的步骤不能在应用里填

## 实机校验（zentaoctl）

网络可达时在仓库根目录执行：

```sh
go run ./cmd/zentaoctl -base http://192.168.2.225/biz/ \
    -account 账号 -password 密码
```

工具会：登录 → 抓取任务/Bug/需求三个指派列表首页（企业版两种伪静态写法逐个抓，
分别存为 `my-bug.html`、`my-bug-2.html`）与「我的」页用的
`my-work-{task|bug|story}.html` → 用仓库解析器即时解析 → 存原始页面到
`testdata/live/` → 逐项报告 ✓/✗（解析失败时输出原始错误，应用界面只会显示
归类后的固定文案）。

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
- **改了代码但界面没变**：`nsgo build` 只写 `dist/`；安装版日常使用的
  位置在 `%LOCALAPPDATA%\Programs\禅道助手\`（即
  `C:\Users\<用户名>\AppData\Local\Programs\禅道助手\`），**两个位置
  都要更新**（历史坑：dist 新、安装目录旧，导致已修复的 bug「还在」）。
  校验方法：比对两个 exe 的 SHA256。
- **禅道返回 HTTP 500 / 页面结构变化**：解析器报
  `ErrUnexpectedStructure`/`ErrIncompletePage` 时先跑 `zentaoctl` 取
  真实页面对照；禅道升级后列名变化是最常见原因。
- **MCP 工具报「禅道助手未运行」**：GUI 未启动或 `localapi.json` 不存在；
  先启动应用并登录，确认数据目录里发现文件存在。GUI 退出后该文件会被删除。
- **智能体调度提示「未找到窗口」**：检查设置里的 exe 路径与窗口标题关键字，
  确认客户端已启动；失败时 prompt 已复制到剪贴板，可手动粘贴。需要无人值守
  时改用 `--mcp`。
- **写回备注失败（评论表单未找到）**：详情页没有评论表单（权限不足、
  对象不支持或页面结构变化）；先确认该事项在网页端可以评论，再对照
  `zentao/comment.go` 的选择器调整。
- **某一类一直是 0 条（或数量明显偏多）而界面不报错**：先在禅道网页端打开
  `/biz/my-work-{task|bug|story}.html`（「我的」页读的就是它）核对数量。两者对
  不上，多半是指派列表的伪静态路径写法与服务端的形参表对不上：看应用日志里有没有
  `网页复核失败` / `刷新失败`，再跑 `zentaoctl` 确认两种写法各自返回了什么。
- **「我的」页列表提示「网络连接异常或禅道暂时不可用」**：界面文案是按错误
  类别给的固定文案，禅道网页能打开时更可能是列表页解析失败，真实原因在应用
  日志的 `我的列表读取失败` 一行里。
- **附件下载失败**：仅支持详情页里的同源 URL，单文件上限 20 MiB；单个失败
  不中断，run 目录 `events.jsonl` 会记录 `attachment-error`。
- **批量操作提示「禅道没有处理全部事项」**：禅道的批量接口能处理的先处理、
  其余的跳过，提示里是禅道说明的没处理哪些（已关闭的、状态不对的、不是评审
  人的……），列表已刷新。被跳过的仍勾选着，按刷新后的状态换个操作即可。
  提示「状态已变化，这次没有提交」是提交前复核没过，一条都没提交：勾选留着，
  列表已刷新，核对后再点一次操作。
- **UI 自动化测试/截图时窗口「表面」频繁失效**：加载动画期间界面逐帧
  重绘所致，等加载结束再操作，属预期现象。
- **禅道待办 / 用例 / 测试单的详情里没有操作按钮**：这三类只按详情页给出的
  链接出按钮，当前账号没有权限时禅道的操作栏本来就是空的（如产品经理组对
  测试单只有编辑）；禅道待办的开始 / 完成对周期待办不给。用例点了「编辑」
  失败、日志里是 `action form not found`：账号没有用例的编辑权限。
- **禅道待办没有「指派」**：只对未开始 / 进行中的待办给，勾了「私人事务」的
  不给（禅道的规则）。
- **禅道待办的操作栏只有「编辑」**：多半是周期待办——禅道对周期待办不给
  开始和完成，页面上也就没有这些入口。
- **待办列表「今日 / 本周 / 本月」里有已完成的和已关闭的**：禅道这三张列表
  就是 `status=all`，按状态筛选用「未完成」。

## 相关代码索引

| 层 | 文件 |
|---|---|
| HTTP 客户端（登录/翻页/操作表单） | `internal/infrastructure/zentao/client.go`、`actions.go` |
| 解析器 | `internal/infrastructure/zentao/parse.go` |
| 轻量轮询、按需分页与页面缓存 | `internal/infrastructure/zentao/gateway.go`、`internal/application/controller.go` |
| 评论回写与备注附件 | `internal/infrastructure/zentao/comment.go`、`comment_html.go`、`internal/ui/item_comment.go`、`runtime.go`（addItemComment / writeBackComment） |
| 附件下载 | `internal/infrastructure/zentao/comment.go`（DownloadAttachment）、`internal/infrastructure/agentdispatch/attachments.go` |
| 操作目录与确认弹窗 | `internal/ui/item_actions.go` |
| 操作表单（原生表单、附件栏、日期选择器） | `internal/ui/item_actions.go`（formDialog）、`runtime.go`（loadItemActionForm / runItemAction） |
| 新建任务 / 需求 / Bug | `internal/infrastructure/zentao/create.go`、`internal/application/controller.go`（CreateItem）、`internal/ui/item_create.go`、`runtime.go`（loadCreateScopes / loadCreateForm / createItem） |
| 转化与请求即执行的链接操作 | `internal/domain/create.go`、`internal/infrastructure/zentao/convert.go`、`internal/ui/item_convert.go` |
| 批量操作 | `internal/domain/batch.go`、`internal/infrastructure/zentao/batch.go`、`internal/application/controller.go`（RunBatchAction）、`internal/ui/batch_actions.go`、`runtime_batch.go` |
| 完整详情导出与独立窗体 | `internal/infrastructure/zentao/detail.go`、`internal/ui/item_export.go` |
| 待我评审页 | `internal/ui/review_panel.go`、`runtime.go`（loadReviewItems） |
| 智能体 / 处理流程 / 通知 / 日志页 | `internal/ui/agent_runs_page.go`、`flows_page.go`（`flows_plan_panel.go`、`flows_result_panel.go`）、`history_page.go`、`logs_page.go`、`runtime.go`（writeBackComment / loadLogs） |
| 处理流程（梳理 → 方案确认 → 执行 → 验证 → 人工写回） | `internal/infrastructure/agentflow/`、`gitrepo/`、`agentcli/`、`runtime_flow.go`、`internal/ui/flows_page.go`、`internal/ui/item_detail.go`（发起入口）；项目配置 `projects/<项目名>/处理配置.json` |
| 按编号打开 | `internal/ui/open_reference.go`、`runtime.go`（openItemByID）、`internal/infrastructure/zentao/detail.go`（头部与状态） |
| 「我的」概览 | `internal/infrastructure/zentao/dashboard.go`、`service.go`（FetchMyDashboard）、`client.go`（dashboardPaths） |
| 「我创建的 Bug」页签 | `internal/ui/my_dashboard.go`、`runtime.go`（loadCreatedBugs）、`service.go`（FetchCreatedBugs）、`client.go`（createdBugPageCandidates）、`internal/application/controller.go`（SetCreatedBaseline） |
| 禅道待办 / 用例 / 测试单 | `internal/domain/create.go`、`internal/infrastructure/zentao/parse.go`（列表）、`detail.go` / `detail_sections.go`（详情与状态）、`actions.go` / `create.go`（操作、新建）、`client.go`（myListViewCandidates、readAllowed）、`internal/ui/my_dashboard.go`（页签与新建）、`internal/ui/item_actions.go` / `item_convert.go`；回归夹具在 `other_objects_test.go`（通道与界面各一份） |
| MCP 本机 API | `internal/infrastructure/localapi/`、`internal/mcpserver/`、`mcp_mode.go` |
| 桌面智能体调度 | `internal/infrastructure/agentdispatch/`、`projects/` |
| 夹具 | `testdata/` |
| 实机校验工具 | `cmd/zentaoctl/` |
