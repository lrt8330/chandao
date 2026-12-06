package application

import "testing"

func TestCLISettingsValidate(t *testing.T) {
	cases := []struct {
		name    string
		cli     CLISettings
		wantErr bool
	}{
		{name: "未配置", cli: CLISettings{}},
		{name: "ZCode", cli: CLISettings{Client: "zcode", TimeoutMinutes: 30}},
		{name: "WorkBuddy 国内版", cli: CLISettings{Client: "workbuddy"}},
		{name: "WorkBuddy 国际版", cli: CLISettings{Client: "workbuddy-ai"}},
		{name: "Qoder", cli: CLISettings{Client: "qoder"}},
		{name: "未知 CLI", cli: CLISettings{Client: "cursor"}, wantErr: true},
		// 国内版一直叫 workbuddy，没有另起的名字。
		{name: "不存在的国内版写法", cli: CLISettings{Client: "workbuddy-cn"}, wantErr: true},
		{name: "超时越界", cli: CLISettings{Client: "zcode", TimeoutMinutes: 300}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.cli.Validate()
			if tc.wantErr && err == nil {
				t.Fatal("want error")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestCLISettingsNormalizedDefaults(t *testing.T) {
	if normalized := (CLISettings{}).Normalized(); normalized.TimeoutMinutes != 30 {
		t.Fatalf("defaults = %+v", normalized)
	}
	if kept := (CLISettings{TimeoutMinutes: 45}).Normalized(); kept.TimeoutMinutes != 45 {
		t.Fatalf("kept = %+v", kept)
	}
}
