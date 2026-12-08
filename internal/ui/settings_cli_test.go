package ui

import (
	"testing"

	"chandao/zentaotray/internal/application"
)

// 设置页的 CLI 区域里，「可执行文件」框只该显示 ExePath。曾经出现过模型名
// 出现在可执行文件框里（而 ExePath 其实是空的），把两列输入串在了一起。
func TestSettingsCLIExeShowsOnlyExePath(t *testing.T) {
	app := startWorkbench(t, WorkbenchProps{
		Data: WorkbenchData{
			BaseURL: settingsTestBaseURL, Connected: true, PollSeconds: 60,
			NotificationsEnabled: true, PopupSeconds: 8,
			CLI: application.CLISettings{
				Enabled:        true,
				Client:         "workbuddy",
				ExePath:        "",
				Model:          "Deepseek-V4.1-Flash",
				TimeoutMinutes: 30,
			},
		},
	})

	app.Press("id:open-settings")
	app.Find("id:cli-exe")
	app.Find("id:cli-model")

	if got := app.Find("id:cli-exe").Text; got != "" {
		t.Fatalf("cli-exe 显示 %q，应为空（ExePath 为空，应显示占位提示）", got)
	}
	if got := app.Find("id:cli-model").Text; got != "Deepseek-V4.1-Flash" {
		t.Fatalf("cli-model 显示 %q，应为 Deepseek-V4.1-Flash", got)
	}
}
