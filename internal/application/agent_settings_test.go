package application_test

import (
	"reflect"
	"context"
	"errors"
	"testing"

	"chandao/zentaotray/internal/application"
)

// UpdateAgentSettings 校验并持久化智能体配置；未配置（Client 空）时放行。
func TestUpdateAgentSettingsValidatesAndPersists(t *testing.T) {
	controller := newTestController(t, &fakeGateway{}, &fakeStore{snapshot: application.DefaultSnapshot()}, &fakeNotifier{})

	if err := controller.UpdateAgentSettings(context.Background(), application.AgentSettings{Client: "other", TimeoutMinutes: 30}); !errors.Is(err, application.ErrInvalidSettings) {
		t.Fatalf("invalid client error = %v", err)
	}
	if err := controller.UpdateAgentSettings(context.Background(), application.AgentSettings{Client: "zcode", TimeoutMinutes: 0}); !errors.Is(err, application.ErrInvalidSettings) {
		t.Fatalf("invalid timeout error = %v", err)
	}
	agent := application.AgentSettings{ProjectsDir: "D:/projects", Client: "qoder", ExePath: "Qoder.exe", TimeoutMinutes: 30, SendEnter: true}
	if err := controller.UpdateAgentSettings(context.Background(), application.AgentSettings{Client: "zcode", Mode: "auto", SendKey: "space", TimeoutMinutes: 30}); !errors.Is(err, application.ErrInvalidSettings) {
		t.Fatalf("invalid send key error = %v", err)
	}
	if err := controller.UpdateAgentSettings(context.Background(), application.AgentSettings{Client: "zcode", Mode: "other", TimeoutMinutes: 30}); !errors.Is(err, application.ErrInvalidSettings) {
		t.Fatalf("invalid mode error = %v", err)
	}
	if err := controller.UpdateAgentSettings(context.Background(), agent); err != nil {
		t.Fatalf("UpdateAgentSettings: %v", err)
	}
	if got := controller.CurrentSnapshot().Agent; !reflect.DeepEqual(got, agent) {
		t.Fatalf("snapshot agent = %+v, want %+v", got, agent)
	}
}
