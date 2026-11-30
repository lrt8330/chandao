# ZCode 桌面端深度集成：精确项目 + 新会话 + 注入

日期：2026-11-30　状态：已实现并真机验证（手动模式）

## 源码依据（ZCode 桌面端 app.asar 主进程 bundle）

| 能力 | 实现事实 |
|---|---|
| 打开指定项目 | `kn(argv)` 解析 `--open-workspace <路径>`；`zcode://workspace/open?path=<urlencoded>` 同理（`isWorkspaceOpenUrl`） |
| 单实例转发 | `second-instance` 事件读取 argv/deepLink，交给 `handleOpenWorkspacePath` / `handleDeepLink`——已在运行的窗口会切换/打开目标工作区，不重复开进程 |
| 新建会话 | 界面无 deep link/CLI 参数；`Ctrl+N` 是应用级快捷键（侧栏「新建任务 Ctrl+N」），焦点在内嵌 webview 时会被吞掉 |
| 输入框 | Chromium 可访问性树暴露 Edit（名称=占位文案「向 ZCode 提问，使用 @ 添加上下文…」）|
| CLI | `zcode app-server`（stdio 协议）与 `-p --cwd --surface desktop` 只服务无头/终端场景，不提供桌面建会话接口 |

## 采用方案（agentdispatch ZCode 分支）

1. **精确定位项目**：`ResolveWorkdir`（设置里的「项目 → 代码路径」映射，或
   `项目对照表.json`）得到本地代码目录；执行
   `ZCode.exe --open-workspace <目录>`（单实例转发）——按路径而非名字匹配，
   项目名与目录名不一致也没关系。
2. **新建会话**：UIA 枚举可访问性树 → 按名称聚焦侧栏「任务列表」（重试至
   1.2s×10，覆盖工作区切换过渡）→ 发送 `Ctrl+N`。这一步是实测必需：
   直接发 Ctrl+N 会落在 webview 里被忽略。
3. **聚焦输入框**：按占位文案（`向 ZCode 提问` / `Ask ZCode`）在 Edit 元素
   上 SetFocus；找不到再退回首个可编辑控件。
4. **注入与校验**：剪贴板写入 prompt → `Ctrl+V` → 读**焦点元素**的文本
   校验；为空则重聚焦再粘一次；仍为空按失败降级（prompt 留剪贴板，不谎报成功）。
5. **发送（自动模式）**：按设置发 Enter / Ctrl+Enter；手动模式停在输入框。

## 关键技术点（踩坑记录）

- UI Automation `get_Length` 必须传传出参数（曾把 HRESULT 当长度，恒 0 元素）。
- Chromium 的按钮常无 InvokePattern：按名称命中后需 `SetFocus` + Enter/Space；
  但名称子串会命中聊天正文——匹配采用「完全相同 > 短前缀(+24 字节)」，
  长文本一律忽略。
- `--open-workspace` 后工作区有切换动画：聚焦/读元素都要轮询重试。
- 校验必须读**焦点元素**而非「第一个 Edit」——根 textarea 的值是 file://
  地址，会假阳性。
- 进程已在运行时不重复启动：`--open-workspace` 交给单实例转发即可。

## 边界与回退

- ZCode 尚未运行时启动带参数进程；已运行时转发；两者都走同一注入流程。
- UIA 不可用（非 Windows 或权限受限）时退回 `Ctrl+N` + 首个可编辑控件，
  并在事件流记录「未能聚焦侧栏/输入框」，最终以校验结果决定成败。
- Qoder 等客户端保持原路径（窗口查找 + 坐标点击 + 粘贴）。
