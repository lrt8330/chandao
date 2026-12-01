package application

import "testing"

func TestCLISettingsValidate(t *testing.T) {
	cases := []struct {
		name    string
		cli     CLISettings
		wantErr bool
	}{
		{name: "未配置", cli: CLISettings{}},
		{name: "合法", cli: CLISettings{Client: "zcode", TimeoutMinutes: 30, MaxRetries: 2}},
		{name: "未知 CLI", cli: CLISettings{Client: "cursor"}, wantErr: true},
		{name: "超时越界", cli: CLISettings{Client: "zcode", TimeoutMinutes: 300}, wantErr: true},
		{name: "重做次数越界", cli: CLISettings{Client: "zcode", MaxRetries: 9}, wantErr: true},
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

func TestCLISettingsAutoProject(t *testing.T) {
	cli := CLISettings{AutoProjects: []string{" 智慧停车云平台 ", "数智通道机"}}
	if !cli.AutoProject("智慧停车云平台") || !cli.AutoProject("数智通道机") {
		t.Fatal("configured project should be automatic")
	}
	if cli.AutoProject("其他项目") || cli.AutoProject("") {
		t.Fatal("other projects must not be automatic")
	}
}

func TestCLISettingsNormalizedDefaults(t *testing.T) {
	normalized := CLISettings{}.Normalized()
	if normalized.TimeoutMinutes != 30 || normalized.MaxRetries != 2 {
		t.Fatalf("defaults = %+v", normalized)
	}
	kept := CLISettings{TimeoutMinutes: 45, MaxRetries: 1}.Normalized()
	if kept.TimeoutMinutes != 45 || kept.MaxRetries != 1 {
		t.Fatalf("kept = %+v", kept)
	}
}
