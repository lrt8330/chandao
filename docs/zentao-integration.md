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
| 任务 | assignTo / start / recordWorkhour / restart / pause / finish / activate / close / cancel / edit |
| Bug | confirm / assignTo / resolve / close / activate / edit |
| 需求 | change / submitReview / review / assignTo / close / activate / edit |

方法名原样拼进地址：指派是 `assignTo`、记录工时是 `recordWorkhour`、暂停后的
继续是 `restart`。任务与 Bug 没有 `transfer`，旧版的 `assign` /
`recordEstimate` 也不在 22.7 里。Controller 在会话过期时自动重登录并重试一次。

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
| Bug | active | 指派 / 解决 / 关闭 / 编辑 |
| Bug | resolved | 指派 / 关闭 / 激活 / 编辑 |
| Bug | closed | 激活 |
| Bug | 有确认链接 | 确认 |
| 需求 | draft / changing | 提交评审 / 指派 / 关闭 / 编辑 |
| 需求 | reviewing | 评审 / 指派 / 关闭 / 编辑 |
| 需求 | active | 变更 / 指派 / 关闭 / 编辑 |
| 需求 | closed | 激活 |

点操作先读禅道操作页的字段，在原生表单里改完再提交（读不到表单时可按页面
默认值执行）。提交时用最新数据复核事项状态，状态已变化则关闭表单、不提交
过期操作。请求执行期间同一事项的按钮禁用，避免重复提交；成功后列表与详情
自动刷新，错误回显在表单与操作行。

需求的撤回（recall）与任务的确认需求变更（confirmStoryChange）不是表单，
是带确认框的 ajax 请求，没有接入。需求的评审只应在当前账号是评审人时可用，
这个条件取自详情页的操作栏：读不到链接时按状态给出，点了会被禅道拒绝。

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

**尚未实机验证**：头部与侧栏的类名取自 22.7 源码（`lib/zin/wg/detail`、
`entitytitle`、`statusLabel` 与各 `*BasicInfo` 部件），需用 zentaoctl 抓一条
真实详情页核对。需求有未确认的变更时（`URChanged`）状态类名是
`status-changed`，这里把它也记作需求的一种状态。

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

### 2026-12-05 增补（分支 feat/zentao-action-coverage，尚未实机验证）

以下能力都按禅道 22.7 源码（`easysoft/zentaopms` master）实现、用合成夹具
做单元测试，没有在真实实例上跑过。建议在**测试用**的任务 / Bug / 需求上逐项
验证，顺序如下：

1. **操作按钮与地址**（普通版与企业版各一遍）：任务的 指派 / 开始 / 记录
   工时 / 暂停 / 继续 / 完成 / 取消 / 激活 / 关闭，Bug 的 确认 / 指派 /
   解决 / 关闭 / 激活，需求的 提交评审 / 评审 / 指派 / 关闭 / 激活 / 变更；
   重点看企业版的 `task-assignTo-{执行}-{任务}.html`、
   `story-review-{需求}-{来源}-{类型}.html` 是否按详情页链接提交
2. **普通版「我的」页**：`index.php?m=my&f=work&mode=…` 路由下三类列表
   是否都能读出，并且按页读到 `recTotal`（超过 20 条时最后一页不丢）
3. **待我评审**：`my-story-reviewBy-0-id_desc-{recTotal}-{recPerPage}-{pageID}.html`
   列表能否解析；评审表单字段与提交
4. **按编号打开**：搜索框输入 `bug:编号` 从空状态打开，核对详情头的标题、
   状态与操作按钮；输入不存在的编号应提示「禅道没有给出这条事项的详情」
5. **备注**：提交一条多行、带 `**粗体**` 与列表的备注，在禅道里应分段显示
   而不是折成一行；再提交一条只带附件的备注，附件应出现在历史记录里
6. 用 `zentaoctl` 抓一条真实的任务 / Bug / 需求详情页与一条待我评审列表，
   核对 `.entity-title-text`、侧栏 `status-<状态码>` 与 `files[]` 的实际标记

回归命令：`go test ./...`、`go vet ./...`、`go test -race ./internal/...`。

### 2026-12-06 增补

- 「我的」概览在普通版 22.7 上解析失败：原因与修法见「「我的」概览」一节。
  三类列表在本地普通版 22.7 上已只读核对能读出（任务 1 / Bug 5 / 需求 1），
  超过一页（20 条）时的翻页仍未实测
- 「我的」页新增页签「我创建的 Bug」（地盘「贡献 → Bug」）：列表与详情页
  操作栏链接已在本地普通版 22.7 上只读核对，见「「我创建的 Bug」」一节；
  应用内的提交仍待在**测试用**的 Bug 上验证（解决一条已激活的、再关闭或
  激活一条已解决的，核对列表里的状态跟着变）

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
- **UI 自动化测试/截图时窗口「表面」频繁失效**：加载动画期间界面逐帧
  重绘所致，等加载结束再操作，属预期现象。

## 相关代码索引

| 层 | 文件 |
|---|---|
| HTTP 客户端（登录/翻页/操作表单） | `internal/infrastructure/zentao/client.go`、`actions.go` |
| 解析器 | `internal/infrastructure/zentao/parse.go` |
| 轻量轮询、按需分页与页面缓存 | `internal/infrastructure/zentao/gateway.go`、`internal/application/controller.go` |
| 评论回写与备注附件 | `internal/infrastructure/zentao/comment.go`、`comment_html.go`、`internal/ui/item_comment.go`、`runtime.go`（addItemComment / writeBackComment） |
| 附件下载 | `internal/infrastructure/zentao/comment.go`（DownloadAttachment）、`internal/infrastructure/agentdispatch/attachments.go` |
| 操作目录与确认弹窗 | `internal/ui/item_actions.go` |
| 完整详情导出与独立窗体 | `internal/infrastructure/zentao/detail.go`、`internal/ui/item_export.go` |
| 待我评审页 | `internal/ui/review_panel.go`、`runtime.go`（loadReviewItems） |
| 智能体 / CLI 流程 / 通知 / 日志页 | `internal/ui/agent_runs_page.go`、`cli_flows_page.go`、`history_page.go`、`logs_page.go`、`runtime.go`（writeBackComment / loadLogs） |
| 按编号打开 | `internal/ui/open_reference.go`、`runtime.go`（openItemByID）、`internal/infrastructure/zentao/detail.go`（头部与状态） |
| 「我的」概览 | `internal/infrastructure/zentao/dashboard.go`、`service.go`（FetchMyDashboard）、`client.go`（dashboardPaths） |
| 「我创建的 Bug」页签 | `internal/ui/my_dashboard.go`、`runtime.go`（loadCreatedBugs）、`service.go`（FetchCreatedBugs）、`client.go`（createdBugPageCandidates）、`internal/application/controller.go`（SetCreatedBaseline） |
| MCP 本机 API | `internal/infrastructure/localapi/`、`internal/mcpserver/`、`mcp_mode.go` |
| 桌面智能体调度 | `internal/infrastructure/agentdispatch/`、`projects/` |
| 夹具 | `testdata/` |
| 实机校验工具 | `cmd/zentaoctl/` |
