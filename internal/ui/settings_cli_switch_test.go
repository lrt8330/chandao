package ui

import (
	"testing"

	"chandao/zentaotray/internal/application"
)

// 切换 CLI 类型时 cli-hints 会重建（core.Dynamic），后面的输入框不能因此串值：
// 可执行文件框必须始终只反映 ExePath。
func TestSettingsCLIExeKeepsValueAfterClientSwitch(t *testing.T) {
	app := startWorkbench(t, WorkbenchProps{
		Data: WorkbenchData{
			BaseURL: settingsTestBaseURL, Connected: true, PollSeconds: 60,
			NotificationsEnabled: true, PopupSeconds: 8,
			CLI: application.CLISettings{
				Enabled:        true,
				Client:         "zcode",
				ExePath:        "",
				Model:          "Deepseek-V4.1-Flash",
				TimeoutMinutes: 30,
			},
		},
	})

	app.Press("id:open-settings")
	app.Press("id:cli-client-workbuddy")
	app.Settle()

	if got := app.Find("id:cli-exe").Text; got != "" {
		t.Fatalf("切换 CLI 后 cli-exe 显示 %q，应为空", got)
	}
	if got := app.Find("id:cli-model").Text; got != "Deepseek-V4.1-Flash" {
		t.Fatalf("切换 CLI 后 cli-model 显示 %q，应为 Deepseek-V4.1-Flash", got)
	}
}
