# 禅道助手（chandao）

NSGo 原生 Go 桌面应用：按需分页查看指派给我的禅道任务、需求与 Bug，
后台轻量轮询最近变化、变化弹窗提醒、报表查询，并可直接在应用内完成
禅道生命周期操作，无需打开浏览器。

## 功能

- **指派记录**：任务 / 需求 / Bug 按项目分组，默认每页 10 条，可选
  20/50/100 条；翻页时才拉取，已浏览页面缓存复用。列表就是服务器当前页，
  轮询只并入本轮变化，手动刷新后重新取当前页
- **其它**：本机留存的、已不在当前指派里的记录（历史需求、已关闭的 Bug 等）
  单独成一类，在导航栏「工作台」组里打开；本地分页、类型筛选、搜索照常可用，
  不再混进「指派记录」的列表
- **左右布局**（对齐「工作助手」的界面风格）：左侧导航栏分「工作台 / 项目 /
  处理 / 系统」四组，带计数，「设置」固定在底部；「项目」分组只列出在
  「选择显示的项目」面板里勾选的项目（顺序同项目概览，勾选结果随账号保存在
  本机），没勾选的项目去「项目概览」里找。右侧内容区依次是深松色
  标题卡（右端是一幅动效插画：任务 / 需求 / Bug 卡片从头像后面飞进「我的
  待办」托盘；窗口窄于 900 时收起，系统开了「减弱动效」时是静止画面）、
  搜索框与「立即刷新」、类型筛选胶囊与「列表 / 分栏」切换、列表卡
  和状态栏。窗口宽度不小于 1100 时列表与详情左右分栏（分隔条可拖动），也
  可切回列表视图让详情走弹窗；窄窗口自动收起导航栏
- **本地搜索与项目概览**：`#108` 精确匹配编号，`bug:108` 只匹配该 Bug。
  写的是精确编号而已加载的列表里没有时（在别的页、已完结、不是指派给我
  的），空状态里可直接按编号打开，详情与操作照常可用。按页模式下选中
  项目或输入搜索词会按需拉取全部未完成指派（只读，一次几页），筛选与翻页
  都在全量集上本地完成，不再只看已加载的那一页；拉取失败时回退为当前页
  筛选并在状态行说明。
- **AI 导出**：事项详情点「导出」打开独立窗口，只导出标题与正文（正文里的
  图片转为绝对 URL），一键复制；导出内容不携带禅道会话参数。
- **禅道操作**（方法与可点规则取自禅道 22.7）：任务 开始/继续/暂停/完成/
  取消/激活/关闭/记录工时/指派/编辑；Bug 确认/指派/解决/关闭/激活/编辑；
  需求 提交评审/评审/变更/指派/关闭/激活/编辑。点击操作会读取禅道操作页的
  字段（解决方案、解决版本、指派给、备注、工时等），在原生表单里改完再
  提交，未改动的字段保持页面默认值；地址优先用详情页操作栏里的链接（禅道
  按权限与状态生成）。不在列表里的事项（消息弹窗点开的、按编号打开的、
  待我评审的、「我的」各张列表里的）同样可以操作
- **新建、转化与批量**：新建任务 / 需求 / Bug / 禅道待办 / 用例；Bug 转需求 /
  转任务 / 转用例，需求建任务，复制任务 / 需求 / Bug；指派列表里多选后批量
  指派 / 关闭 / 取消（任务）、指派 / 确认 / 解决 / 关闭（Bug）、指派 / 评审
  （需求），禅道跳过的原样转述
- **统一导航**：左侧导航栏点谁，右侧内容区就显示谁。「全部指派 / 本轮变化 /
  其它 / 项目」是指派列表的不同范围；「待我评审」「我的」「报表」「智能体」
  「处理流程」「通知」「日志」各是一页，不再弹独立窗口（只剩「设置」和项目
  两个面板还是弹窗）；切走再回来，列表的筛选和选中都还在
- **待我评审**：列出等我评审的需求，选中后在详情里直接评审，评审完自动移出
  列表
- **我的**：地盘概览（日期、问候、三类数量与未完成的项目），加上任务、研发
  需求、Bug、我创建的 Bug、禅道待办、用例、测试单与项目。任务 / 需求 / Bug 按
  范围切换（指派给我、我创建的、需要我确认的 Bug……），禅道待办有 未完成 /
  今日 / 本周 / 本月 / 待定，点开后在详情里直接做禅道操作、写备注、新建与转化
- **备注**：详情里直接写备注，文字按 HTML 写入禅道（换行保留，支持粗体、
  代码、列表、链接），可带附件（单个 ≤ 20 MB、一条最多 10 个）
- **数据通道**：任务、需求和 Bug 独立探测 REST API。指派分页和轮询优先使用能返回当前账号记录与总数的接口，缺少能力或读取失败的类别使用网页。
- **轻量轮询**：默认 60 秒（30~300 可调），后台只取三类最近 10 条和
  总数，不周期性全量拉取
- **消息弹窗**：检出的变化逐条或摘要弹窗，点击直接打开该事项详情
  （事项不在当前列表页也能打开）；托盘可开关
  （关闭只静音弹窗，变化仍写入本地历史与报表）
- **通知历史**：本地 SQLite 持久保留变化记录（启动时自动裁剪到最近
  1 万条），在导航栏「通知」里回查最近 100 条，可一键已读
- **报表**：指派总量演变折线、按天变化统计、事件明细查询
  （范围/类型/关键字）、任务/Bug 构成占比
- **桌面智能体调度**：项目目录支持对照表（项目根路径下的
  `项目对照表.json`，仓库默认 `projects/项目对照表.json`，禅道项目名 →
  任意本地目录）优先、同名目录智能匹配兜底；详情页一键把「项目上下文 + 事项标题与
  正文 + 禅道链接」注入 ZCode / Qoder 客户端窗口；结果经 result.md / 回传 API / 剪贴板导入
  记录到 runs 目录（设计见 docs/plans/2026-11-29-agent-dispatch.md）
- **处理流程**：事项详情点「生成修复 / 实现方案」，工具先只读地梳理出带证据的
  方案，你批准后才在本地代码目录里执行；改了什么、验证过没过由工具自己取
  证据，最后由你决定写不写回禅道（默认关闭，见下文「处理流程」）
- **MCP 直连**：`禅道助手.exe --mcp` 以 stdio MCP 服务启动，桌面端智能体
  （ZCode/Qoder 等）可直接调用工具读指派事项、「我的」地盘列表、详情并回报
  结论，无需窗口注入
- **应用内更新**：托盘菜单「检查更新…」，有新版本时提示更新；发布件每天在
  后台看一次 GitHub 最新发布
- **桌面图标**：安装后桌面有「禅道助手」图标。安装程序静默安装时不建，应用
  第一次启动时补上；手动删掉后不再自动出现
- **运行基础**：托盘常驻、开机启动（默认开启）、单实例聚焦、应用日志、
  命令面板 `Ctrl+K`、`Ctrl+R` 立即刷新

## 文档索引

| 文档 | 内容 |
|---|---|
| [README.md](README.md) | 功能概览、构建运行、配置与数据目录 |
| [docs/features.md](docs/features.md) | 面向开发的功能清单、模块地图、调用链、测试地图与已知边界 |
| [docs/zentao-integration.md](docs/zentao-integration.md) | 禅道同步端点、写操作、评论回写、详情导出与实机校验 |
| [docs/plans/2026-11-29-agent-dispatch.md](docs/plans/2026-11-29-agent-dispatch.md) | 桌面智能体调度：项目目录、注入、结果回收、安全边界 |
| [docs/plans/2026-12-06-agent-flow-design.md](docs/plans/2026-12-06-agent-flow-design.md) | 处理流程：梳理、方案确认、执行、验证、人工写回；分期与实施记录 |
| [projects/README.md](projects/README.md) | 智能体项目目录契约、对照表与模板 |
| [docs/plans/2026-11-27-zentao-tray-design.md](docs/plans/2026-11-27-zentao-tray-design.md) | 第一版托盘助手设计（历史范围） |
| [docs/plans/2026-11-27-zentao-tray.md](docs/plans/2026-11-27-zentao-tray.md) | 第一版实施计划（已完成） |
| [docs/verification/2026-11-27-build.md](docs/verification/2026-11-27-build.md) | 2026-11-27 Windows 构建与交付校验记录 |
| [docs/verification/2026-12-02-item-actions.md](docs/verification/2026-12-02-item-actions.md) | 2026-12-02 事项操作与 CLI 流程详情实机验证 |

## 构建与运行

要求 Go 1.27.3+ 与 NSGo CLI：

```sh
go test ./...                            # 回归
go test -race ./internal/...             # 竞态检查（逐包）
go run ./cmd/release -build              # 发布件：带应用内更新，产出 dist\
                                         # （等同于 go tool nsgo build，私钥见下）
go run ./cmd/release -verify dist/releases   # 发布前核对 appcast 的哈希与签名
go tool nsgo dev                         # 开发调试（native 目标 + 热重载）
```

发布件（安装包、`.sha256`、`appcast-windows_x64.xml`）在 `dist/releases`，
连同 `docs/releases/<版本>.md` 写的更新说明一起发到
[GitHub Releases](https://github.com/lrt8330/chandao/releases)（标签 `v<版本>`），
应用从那里检查更新。安装包用 `nsgo.yaml` 里 `updates.key` 对应的私钥签名，
私钥保存在 Windows 凭据管理器（`go run ./cmd/release -init` 生成，目标名
`dev.chandao.zentaotray/updates-key`），构建时由 `cmd/release` 放进子进程的环境
变量 `NSGO_UPDATES_KEY`；别的系统或 CI 直接设置这个环境变量。打包更新功能要
用到的 WinSparkle 第一次构建时从 GitHub 下载（校验 SHA-256 后缓存在
`%LOCALAPPDATA%\nsgo\downloads`）。发布流程见 docs/features.md 3.13。

安装版日常使用的位置在 `%LOCALAPPDATA%\Programs\禅道助手\`（即
`%USERPROFILE%\AppData\Local\Programs\禅道助手\`；`%USERPROFILE%` 会解析为当前
Windows 用户的个人目录，因此不同用户各自安装），**改代码后两个位置都要更新**（详见 docs/zentao-integration.md
排障一节）：

```sh
cp dist/禅道助手-0.2.1-windows_x64/禅道助手.exe \
   dist/禅道助手-0.2.1-windows_x64/WinSparkle.dll \
   "$LOCALAPPDATA/Programs/禅道助手/"
```

## 首次使用

1. 启动后填写禅道服务地址与账号密码。默认地址 `http://192.168.2.225/biz/`，
   也可用环境变量 `ZENTAO_BASE_URL` 覆盖；设置里改地址会写入数据目录
   `server.txt` 并退出当前登录。
2. 登录凭据按「服务器 + 账号」隔离保存到系统凭据管理器，不落盘；快照与
   通知历史同样按账号分目录，换账号不会看到上一账号的数据。升级后首次
   启动需要重新登录一次。
3. 在「设置」中调整轮询间隔（30–300 秒）、消息弹窗保留时间（0–60 秒，
   填 0 表示不自动消失、需手动关闭）、
   开机启动与桌面智能体参数。

## 桌面智能体调度

在「设置 → 桌面智能体」填写项目根路径、客户端（zcode / qoder）、exe 路径、
窗口标题关键字、超时（1–240 分钟）、调度模式与发送键。详情页点「交给桌面
智能体」后：

1. 根据事项所属项目定位 `<项目根路径>/<项目名>/`（或该根路径下
   `项目对照表.json` 里显式映射的目录）；
2. 组装 `prompt.md`——只含事项的标题、正文、禅道链接（有附件时附本地目录）
   和回报要求；附件（同源、最多 10 个、单文件 ≤20 MiB）下载到
   `runs/<type>-<id>/<时间戳>/attachments/`（`task:108` → `task-108`）；
3. 启动/聚焦客户端窗口并粘贴提示词；手动模式下不发送，自动模式按设置的
   发送键发送；
4. 通过 result.md、回传 API 或剪贴板导入任一通道回收结论，记录到 run 目录。

目录契约、对照表与提示词约定见 [projects/README.md](projects/README.md) 和
[docs/plans/2026-11-29-agent-dispatch.md](docs/plans/2026-11-29-agent-dispatch.md)。

## 处理流程

把一条未完结的 Bug、任务或需求在工具里做完，全程由人把关，默认关闭。设计、
分期与实施记录见
[docs/plans/2026-12-06-agent-flow-design.md](docs/plans/2026-12-06-agent-flow-design.md)。

1. **启用**：设置里打开「处理流程」，选 CLI（WorkBuddy 国内版、WorkBuddy AI
   国际版、ZCode、Qoder）；可执行文件留空就用 PATH 里的那个；「模型」填 CLI
   认的模型 id（ZCode 是 `provider/model`，以 ZCode 自己列出的为准），留空用
   CLI 的默认模型。WorkBuddy 两个版本用的是同一条 `codebuddy` 命令
   （`npm install -g @tencent-ai/codebuddy-code`），靠环境变量
   `CODEBUDDY_INTERNET_ENVIRONMENT` 区分（国内版 `internal`、国际版
   `external`），工具调用时自己带上；两个版本要各自登录一次，设置页里写着
   怎么办。先点「试运行 CLI」确认能通；
2. **给项目配一份** `处理配置.json`，放在「设置 → 桌面智能体」里项目根路径下的
   `<项目名>/`（项目名以禅道里的为准；在 `项目对照表.json` 里映射过的项目放
   映射到的目录）：

   ```json
   {
     "repo": "D:/work/demo",
     "verify": "go test ./...",
     "verifyTimeoutMinutes": 20,
     "protectedPaths": ["migrations/", "config/"],
     "model": ""
   }
   ```

   `repo` 和 `verify` 必填；`model` 只给这个项目用。同目录的 `项目说明.md`、
   `Agent指引.md` 每次调用 CLI 都会带上（各最多 16 KB，写代码里看不出来的
   业务术语、业务规则和踩过的坑）；放不下的业务细节按主题拆到 `业务/`
   子目录，一个主题一份 `.md`，文件开头写标题和一行「> 什么时候读它」，
   工具把它们列成索引，CLI 按需去读；
3. 在事项详情点「生成修复方案」（Bug）或「生成实现方案」（任务、需求）。流程
   依次是 梳理（只读）→ **方案待确认** → 基线验证 → 执行 → 整体验证 →
   **结果待确认** → **写回待定**。加粗的三步等你操作：导航栏「处理流程」上的
   数字是等你的条数，也会发桌面通知；这一页的按钮（批准 / 继续 / 接受 / 写回）
   固定在右栏底部，报告再长也不用滚动去找；
4. 写回由你决定：备注会预填好，改完再提交；要改状态就点过去，用详情页原有的
   操作表单。最后点「完成并归档」结束这条流程，记录留档可查。工具不提交、
   不推送、不建分支。

执行直接改你工作目录里的文件，期间请不要在同一个目录里手工改代码。只读
实例上不能发起，也不能写回。每条流程的记录在数据目录 `flow/` 下，页面上可以
打开目录，看每一步的提示词、命令、输出和差异。

## MCP 直连

GUI 运行时会在 `127.0.0.1` 随机端口启动本机 API，并把地址与随机 token
写入数据目录 `localapi.json`。`--mcp` 子进程读取该文件，向智能体提供四个
工具（不持有禅道凭据）：

| 工具 | 作用 |
|---|---|
| `zentao_list_assigned` | 列出指派事项，可按 `type`（task/bug/story）或 `project` 过滤 |
| `zentao_list_my_items` | 现读「我的」地盘列表：按 `type` + `scope` 读某一类事项的某一份（我创建的任务、需要我确认的 Bug、未完成的禅道待办……） |
| `zentao_get_item` | 读取完整详情（正文、侧栏、历史、附件清单） |
| `zentao_report_result` | 把结论登记为运行记录（来源 mcp），可在应用内查看并写回禅道备注 |

客户端配置示例：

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

`command` 需写成绝对路径（JSON 不展开 `%LOCALAPPDATA%`），按本机用户名替换
`<用户名>` 即可。

GUI 未运行或未登录时工具会返回明确错误；`localapi.json` 随 GUI 退出删除。

## 数据目录

Windows 下为 `%APPDATA%\dev.chandao.zentaotray\`（NSGo `cx.DataDir()`）：

| 路径 | 内容 |
|---|---|
| `server.txt` | 当前禅道服务地址 |
| `profiles/<实例地址哈希>/<账号哈希>/state.json` | 该账号的本地快照与设置 |
| `profiles/<实例地址哈希>/<账号哈希>/notify.db` | 该账号的通知历史与报表数据 |
| `runs/<type>-<id>/<时间戳>/` | 智能体运行记录：`prompt.md`、`events.jsonl`、`status.json`、`result.md`、`attachments/` |
| `flow/<type>-<id>/<时间戳>/` | 处理流程记录：`flow.json`、`timeline.jsonl`、事项快照与附件、`plan/`、每一步的提示词 / 命令 / 输出 / 差异（`steps/`）、验证输出（`verify/`）、写回记录 |
| `logs/app.log`（及 `.1`） | 应用日志，2 MiB 轮转一代 |
| `localapi.json` | MCP 子进程发现文件，GUI 退出时删除 |
| `app.lock` / `show.signal` | 单实例锁的持有者 PID（仅供排障）与二次启动聚焦信号 |
| `autostart.optout` | 用户明确关闭过开机启动的标记 |
| `desktop-shortcut.created` | 桌面图标建过的标记（图标被删后不再自动建） |

## 代码结构

```
app.go / runtime.go / runtime_flow.go / profile.go / mcp_mode.go   窗口装配、会话运行时、处理流程接入、账号隔离、--mcp 入口
internal/domain/               事项与变化模型
internal/application/          控制器：轮询、增量/对账、操作、详情、设置
internal/infrastructure/zentao/          禅道客户端与解析、REST API 适配、通道网关
internal/infrastructure/agentdispatch/   桌面智能体调度（项目目录、prompt、注入、回传、runs）
internal/infrastructure/agentflow/       处理流程（状态机、记录、机械校验、验证、写回记录）
internal/infrastructure/agentcli/        调用桌面智能体的命令行（WorkBuddy 国内版 / 国际版、zcode、qoder）
internal/infrastructure/gitrepo/         代码仓库的快照与差异（不动暂存区和工作目录）
internal/infrastructure/localapi/        GUI 本机 HTTP API（MCP 子进程通道）
internal/mcpserver/                      --mcp stdio MCP 服务（四个工具）
internal/infrastructure/notifyhistory/   SQLite 通知历史与报表快照
internal/infrastructure/storage/         state.json 快照仓库
internal/infrastructure/security/        凭据管理器适配
internal/infrastructure/applock/         单实例锁
internal/infrastructure/applog/          应用日志
internal/infrastructure/desktopshortcut/ 安装版的桌面图标（Windows）
internal/ui/                   工作台、详情、待我评审 / 我的 / 报表 / 智能体 / 处理流程 / 通知 / 日志页面、弹窗、命令面板、设置
cmd/zentaoctl/                 禅道实机校验工具
projects/                      智能体项目目录（模板 / 对照表 / 各项目上下文）
testdata/                      页面夹具（live/ 为实机抓取，不入库）
```

## 禅道集成

同步端点、预算、操作实现与**实机校验流程**见
[docs/zentao-integration.md](docs/zentao-integration.md)。

网络恢复后建议先跑一次实机校验（确认需求列表与操作表单的页面结构假设）：

```sh
go run ./cmd/zentaoctl -base http://192.168.2.225/biz/ -account 账号 -password 密码
```

## 安全与隐私

- 密码只存系统凭据管理器，不写入源码、状态文件或日志。
- 导出内容移除 `zentaosid` 等会话参数，不把登录会话复制给外部 AI。
- MCP 子进程不持有禅道凭据；本机 API 只绑 `127.0.0.1`，token 每次启动随机生成。
- 智能体的「建议操作」只是建议，写回禅道必须由用户在确认框中执行。
