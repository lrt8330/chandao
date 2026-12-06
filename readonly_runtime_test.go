package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"chandao/zentaotray/internal/domain"
	"chandao/zentaotray/internal/infrastructure/zentao"
	"chandao/zentaotray/internal/ui"
)

// readOnlyGateway 是支持只读开关的假网关：记下开关，只读时备注不发出去。
type readOnlyGateway struct {
	fixedGateway
	readOnly bool
	comments int
}

func (g *readOnlyGateway) SetReadOnly(readOnly bool) { g.readOnly = readOnly }

func (g *readOnlyGateway) ReadOnly() bool { return g.readOnly }

func (g *readOnlyGateway) AddComment(context.Context, domain.ItemType, string, string) error {
	if g.readOnly {
		return zentao.ErrReadOnly
	}
	g.comments++
	return nil
}

// 只读开关按禅道实例保存：同一个实例换账号登录也是只读，另一个实例不受
// 影响；新会话一建立就按它来。文件在却读不出来时按只读处理。
func TestInstanceReadOnlyIsSavedPerInstance(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	const (
		production = "http://zentao.example/biz/"
		testing    = "http://zentao.test/biz/"
	)
	if instanceReadOnly(root, production) {
		t.Fatal("an instance without a switch file is read-only")
	}
	if err := saveInstanceReadOnly(root, production, true); err != nil {
		t.Fatalf("saveInstanceReadOnly: %v", err)
	}
	if !instanceReadOnly(root, production) {
		t.Fatal("the instance is writable after the switch was turned on")
	}
	if instanceReadOnly(root, testing) {
		t.Fatal("the switch leaked into another instance")
	}

	var sessions []*accountSession
	defer func() {
		for _, session := range sessions {
			session.close()
		}
	}()
	for _, account := range []string{"alice", "bob"} {
		gateway := &readOnlyGateway{}
		session, err := openAccountSession(ctx, root, production, account, gateway, nil, nil)
		if err != nil {
			t.Fatalf("openAccountSession(%s): %v", account, err)
		}
		sessions = append(sessions, session)
		if !session.readOnly() || !gateway.readOnly {
			t.Fatalf("a new session for %s on a read-only instance is writable", account)
		}
	}
	other := &readOnlyGateway{}
	otherSession, err := openAccountSession(ctx, root, testing, "alice", other, nil, nil)
	if err != nil {
		t.Fatalf("openAccountSession(testing): %v", err)
	}
	sessions = append(sessions, otherSession)
	if other.readOnly {
		t.Fatal("a session on a writable instance came out read-only")
	}

	// 文件在但读不出来、或写的不是明确的 0：按只读处理。
	switchFile := filepath.Join(root, "profiles", mustInstanceID(t, production), zentaoReadOnlyFileName)
	for name, content := range map[string]string{"内容损坏": "yes", "空文件": ""} {
		if err := os.WriteFile(switchFile, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if !instanceReadOnly(root, production) {
			t.Fatalf("%s: the instance is writable, want read-only", name)
		}
	}
	if err := saveInstanceReadOnly(root, production, false); err != nil {
		t.Fatalf("saveInstanceReadOnly(false): %v", err)
	}
	if instanceReadOnly(root, production) {
		t.Fatal("the instance is still read-only after the switch was turned off")
	}
}

func mustInstanceID(t *testing.T, server string) string {
	t.Helper()
	id, err := instanceID(server)
	if err != nil {
		t.Fatalf("instanceID(%s): %v", server, err)
	}
	return id
}

// 切换只读：立即作用到当前会话的网关，界面数据里的开关跟着变，并按实例
// 记住；保存失败时开关与界面都不动，并把原因交回去。
func TestSetReadOnlyUpdatesSessionAndData(t *testing.T) {
	baseURL := "http://zentao.example/biz/"
	dataDir := t.TempDir()
	gateway := &readOnlyGateway{}
	app, runtime, data, _ := startBaseURLRuntime(t, ui.WorkbenchData{
		BaseURL: baseURL, Account: "alice", Connected: true, Items: testRuntimeItems(),
		PollSeconds: 60, PopupSeconds: 8, NotificationsEnabled: true,
	}, dataDir)
	// messages 在 done 之后追加：测试协程等它凑够数再读，不与界面线程抢。
	var messages []string
	done := func(message string) { messages = append(messages, message) }
	waitMessages := func(count int) {
		t.Helper()
		app.WaitUntil(5*time.Second, func() bool { return len(messages) >= count })
		if len(messages) < count {
			t.Fatalf("done was called %d times, want %d", len(messages), count)
		}
	}

	app.Post(func() {
		runtime.session = &accountSession{account: "alice", gateway: gateway}
		runtime.setReadOnly(true, done)
	})
	waitMessages(1)
	if messages[0] != "" {
		t.Fatalf("setReadOnly(true) = %q, want success", messages[0])
	}
	if !gateway.readOnly || !runtime.readOnly() || !data.Get().ReadOnly || !instanceReadOnly(dataDir, baseURL) {
		t.Fatalf("read-only did not take effect: gateway=%v runtime=%v data=%v file=%v",
			gateway.readOnly, runtime.readOnly(), data.Get().ReadOnly, instanceReadOnly(dataDir, baseURL))
	}
	if !data.Get().Connected {
		t.Fatal("turning on read-only mode marked the session disconnected")
	}

	// 数据目录写不进去：开关不动，原因交回设置页。
	blocked := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(blocked, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	app.Post(func() {
		runtime.dataDir = filepath.Join(blocked, "data")
		runtime.setReadOnly(false, done)
	})
	waitMessages(2)
	if messages[1] != readOnlySaveMessage {
		t.Fatalf("setReadOnly with an unwritable data dir = %q, want %q", messages[1], readOnlySaveMessage)
	}
	if !gateway.readOnly || !data.Get().ReadOnly {
		t.Fatal("a failed save still flipped the read-only switch")
	}

	app.Post(func() {
		runtime.dataDir = dataDir
		runtime.setReadOnly(false, done)
	})
	waitMessages(3)
	if messages[2] != "" {
		t.Fatalf("setReadOnly(false) = %q, want success", messages[2])
	}
	if gateway.readOnly || runtime.readOnly() || data.Get().ReadOnly || instanceReadOnly(dataDir, baseURL) {
		t.Fatal("the instance is still read-only after the switch was turned off")
	}
}

// 网关在只读模式下拒掉写操作时，界面收到的是只读的说明，不是「结果未知」
// 那种要人刷新核实的话。
func TestUserMessageExplainsReadOnly(t *testing.T) {
	err := fmt.Errorf("run task:28 start: %w", zentao.ErrReadOnly)
	if got := userMessage(err); got != readOnlyMessage {
		t.Fatalf("userMessage() = %q, want %q", got, readOnlyMessage)
	}
	if got := userMessage(err); got == actionUnknownMessage {
		t.Fatal("a blocked write was reported as an unknown outcome")
	}
}

// 只读模式下不起处理流程、不写回备注：说明原因，连接状态不动。
func TestReadOnlyRefusesFlowsAndWriteBack(t *testing.T) {
	baseURL := "http://zentao.example/biz/"
	gateway := &readOnlyGateway{readOnly: true}
	app, runtime, data, _ := startBaseURLRuntime(t, ui.WorkbenchData{
		BaseURL: baseURL, Account: "alice", Connected: true, Items: testRuntimeItems(),
		PollSeconds: 60, PopupSeconds: 8, NotificationsEnabled: true,
	}, t.TempDir())
	// messages 在 done 之后追加：测试协程等它凑够数再读，不与界面线程抢。
	var messages []string
	done := func(message string) { messages = append(messages, message) }
	waitMessages := func(count int) {
		t.Helper()
		app.WaitUntil(5*time.Second, func() bool { return len(messages) >= count })
		if len(messages) < count {
			t.Fatalf("done was called %d times, want %d", len(messages), count)
		}
	}
	app.Post(func() {
		runtime.session = &accountSession{account: "alice", gateway: gateway}
		runtime.writeBackComment(func(message string) { done(message) })
		runtime.startFlow(domain.Item{ID: "1", Type: domain.ItemTask, Title: "旧服务器任务", Project: "p", Status: "doing"}, done)
	})
	waitMessages(2)
	for _, message := range messages {
		if message != readOnlyMessage {
			t.Fatalf("done = %q, want %q", message, readOnlyMessage)
		}
	}
	if !data.Get().Connected {
		t.Fatal("refusing a write in read-only mode marked the session disconnected")
	}
	if gateway.comments != 0 || len(gateway.actions) != 0 || runtime.flows.busy() {
		t.Fatalf("a flow ran in read-only mode: comments=%d actions=%v", gateway.comments, gateway.actions)
	}
	if flows := data.Get().Flows; len(flows) != 0 {
		t.Fatalf("a flow record was created in read-only mode: %+v", flows)
	}
}
