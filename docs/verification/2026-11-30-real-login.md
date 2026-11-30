# 真实登录与运行验收

日期：2026-11-30（UTC+08:00）

## 结论

应用已能使用真实账号登录企业版禅道，并完成只读数据同步。工作台显示 2273 条指派需求，任务 0、Bug 0；该总数与禅道页面 `data-rec-total="2273"` 一致。

## 修复链路

1. 登录挑战接口：`index.php?m=user&f=refreshRandom` 返回登录跳转页，已改为 `user-refreshRandom.html`。
2. 登录提交接口：`index.php?m=user&f=login` 返回 HTML，已改为优先 `user-login.html`，仅在非 JSON 时回退旧端点。
3. 企业版列表路由：`index.php?m=my...` 返回首页壳，企业版改为 `my-task-type=assignedTo.html`、`my-bug-type=assignedTo.html`、`my-story-type=assignedTo.html`。
4. 空状态：识别“暂时没有任务/Bug”页面，返回空列表而不是结构错误。
5. 需求列：企业版需求表没有项目列，项目回退“所属产品 → 所属计划”；需求允许没有更新时间。
6. 版本配置：新增自动识别、普通版、企业版三档，并持久化到 `edition.txt`。

相关提交：

- `38a83bd` login endpoint with legacy fallback
- `4c6a537` standard/enterprise protocols
- `be8f5f3` edition persistence and settings
- `58ddb16` enterprise story product/plan columns

## 真实运行结果

| 项目 | 结果 |
| --- | --- |
| 登录 | 成功，日志 `登录成功` |
| 数据通道 | 网页抓取 |
| 指派总数 | 2273 |
| 指派任务 | 0 |
| 指派需求 | 2273 |
| 指派 Bug | 0 |
| 禅道总数对账 | `recTotal=2273`，一致 |
| 需求详情 | 编号 2341，项目与状态正常显示 |
| 版本设置 | 自动识别 / 普通版 / 企业版可见 |
| 浏览器跳转 | 已调用默认浏览器打开事项 URL；未登录的浏览器会话会落到禅道登录页 |
| 关闭窗口 | 进程保持运行，窗口隐藏 |
| 二次启动 | 单实例唤回已有窗口，数据保持 |

## 安全

- 验收文档不记录账号、密码、Cookie 或令牌。
- 未修改任何禅道事项。
- 真实抓取页仅保存在系统临时目录，用于结构核对，不进入仓库。

## 尚未覆盖

- 新任务/状态变化时的右下角通知，需要真实数据发生变化后再观察。
- 普通版实例未在本机实机验证，仅通过自动化测试覆盖。
- 未登录浏览器中的“在禅道打开”会进入登录页，需要浏览器自身已有禅道会话才能直达详情。
