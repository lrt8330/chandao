//go:build windows

package agentdispatch

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	_ "modernc.org/sqlite"
)

// createQoderSession 用 UI Automation 触发侧栏的「在 <工作区> 中新建任务」。
// Qoder 桌面端没有开放打开目录或新建会话的命令行/深链，只能走它的
// 无障碍树；工作区不存在时返回错误，由调用方降级提示。
func createQoderSession(hwnd uintptr, workspace string) error {
	workspace = strings.TrimSpace(workspace)
	if workspace == "" {
		return fmt.Errorf("没有定位到 Qoder 工作区")
	}
	script := qoderSessionScript
	path := filepath.Join(os.TempDir(), fmt.Sprintf("chandao-qoder-%d.ps1", time.Now().UnixNano()))
	// PowerShell 5.1 按 BOM 识别 UTF-8，避免中文工作区名乱码。
	if err := os.WriteFile(path, append([]byte{0xEF, 0xBB, 0xBF}, []byte(script)...), 0o600); err != nil {
		return fmt.Errorf("写入 UIA 脚本失败: %w", err)
	}
	defer os.Remove(path)

	cmd := exec.Command("powershell.exe",
		"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-File", path,
		"-Hwnd", strconv.FormatUint(uint64(hwnd), 10),
		"-Workspace", workspace)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.CombinedOutput()
	if err != nil {
		detail := strings.TrimSpace(string(out))
		if detail == "" {
			detail = err.Error()
		}
		return fmt.Errorf("Qoder 工作区 %q 新建会话失败：%s", workspace, detail)
	}
	return nil
}

const qoderSessionScript = `param([long]$Hwnd, [string]$Workspace)
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName UIAutomationClient
Add-Type -AssemblyName UIAutomationTypes
$win = [System.Windows.Automation.AutomationElement]::FromHandle([IntPtr]$Hwnd)
if (-not $win) { Write-Output 'window not found'; exit 3 }
$target = "在 $Workspace 中新建任务"
$cond = New-Object System.Windows.Automation.PropertyCondition([System.Windows.Automation.AutomationElement]::NameProperty, $target)
$btn = $win.FindFirst([System.Windows.Automation.TreeScope]::Descendants, $cond)
if (-not $btn) {
  # 工作区可能折叠：先展开再试一次。
  $expandName = "展开工作目录 $Workspace"
  $expandCond = New-Object System.Windows.Automation.PropertyCondition([System.Windows.Automation.AutomationElement]::NameProperty, $expandName)
  $expand = $win.FindFirst([System.Windows.Automation.TreeScope]::Descendants, $expandCond)
  if ($expand) {
    try { $expand.GetCurrentPattern([System.Windows.Automation.InvokePattern]::Pattern).Invoke() } catch {}
    Start-Sleep -Milliseconds 300
    $btn = $win.FindFirst([System.Windows.Automation.TreeScope]::Descendants, $cond)
  }
}
if (-not $btn) { Write-Output "workspace not found: $Workspace"; exit 2 }
$btn.GetCurrentPattern([System.Windows.Automation.InvokePattern]::Pattern).Invoke()
Write-Output 'invoked'
exit 0
`

// prepareQoderSession 解析工作区名并触发「新建任务」；返回命中的工作区名。
func prepareQoderSession(hwnd uintptr, workdir string) (string, error) {
	name := qoderWorkspaceForPath(workdir)
	if name == "" {
		return "", fmt.Errorf("Qoder 里没有根目录为 %s 的工作区，请先在 Qoder 左侧「新建工作区」把该目录加进去", workdir)
	}
	if err := createQoderSession(hwnd, name); err != nil {
		return "", err
	}
	return name, nil
}
