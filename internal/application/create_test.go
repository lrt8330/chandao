package application_test

import (
	"context"
	"errors"
	"testing"

	"chandao/zentaotray/internal/application"
	"chandao/zentaotray/internal/domain"
)

// fakeCreateGateway 是支持新建的网关：三个调用各按预设的错误序列回应，并记下
// 新建时的参数。
type fakeCreateGateway struct {
	*fakeGateway
	scopes      []domain.CreateScope
	scopeErrs   []error
	createdID   string
	createErrs  []error
	createCalls int
	lastKind    domain.ItemType
	lastScope   string
	lastCtx     domain.CreateContext
	lastFields  map[string][]string
	lastFiles   []domain.UploadFile
	lastSubmit  string
}

// next 取出预设的下一个错误（nil 表示这次调用成功）。
func (g *fakeCreateGateway) next(errs *[]error) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(*errs) > 0 {
		err := (*errs)[0]
		*errs = (*errs)[1:]
		return err
	}
	return nil
}

func (g *fakeCreateGateway) FetchCreateScopes(_ context.Context, itemType domain.ItemType) ([]domain.CreateScope, error) {
	if err := g.next(&g.scopeErrs); err != nil {
		return nil, err
	}
	return g.scopes, nil
}

func (g *fakeCreateGateway) FetchCreateForm(_ context.Context, _ domain.ItemType, scopeID string, _ domain.CreateContext) (domain.ActionForm, error) {
	return domain.ActionForm{Action: domain.ActionCreate, Fields: []domain.ActionField{{Name: "execution", Value: scopeID}}}, nil
}

func (g *fakeCreateGateway) CreateItem(_ context.Context, itemType domain.ItemType, scopeID string, createCtx domain.CreateContext, fields map[string][]string, files []domain.UploadFile, submit string) (string, error) {
	g.mu.Lock()
	g.createCalls++
	g.lastKind, g.lastScope, g.lastCtx, g.lastFields, g.lastFiles, g.lastSubmit = itemType, scopeID, createCtx, fields, files, submit
	g.mu.Unlock()
	if err := g.next(&g.createErrs); err != nil {
		return "", err
	}
	return g.createdID, nil
}

func newCreateController(t *testing.T, gateway application.ZentaoGateway) *application.Controller {
	t.Helper()
	snapshot := application.DefaultSnapshot()
	snapshot.Initialized = true
	controller, err := application.NewController(context.Background(), gateway, &fakeStore{snapshot: snapshot}, &fakeNotifier{})
	if err != nil {
		t.Fatalf("NewController: %v", err)
	}
	return controller
}

// 新建没有基线要复核：参数原样交给网关，返回新事项的编号；读范围清单与新建页
// 表单是只读的。
func TestControllerCreateItem(t *testing.T) {
	gateway := &fakeCreateGateway{
		fakeGateway: &fakeGateway{},
		scopes:      []domain.CreateScope{{ID: "3", Label: "企业网站第一期"}},
		createdID:   "33",
	}
	controller := newCreateController(t, gateway)
	ctx := context.Background()
	scopes, err := controller.FetchCreateScopes(ctx, domain.ItemTask)
	if err != nil || len(scopes) != 1 || scopes[0].ID != "3" {
		t.Fatalf("FetchCreateScopes = %#v, %v", scopes, err)
	}
	form, err := controller.FetchCreateForm(ctx, domain.ItemTask, "3", domain.CreateContext{})
	if err != nil || form.Action != domain.ActionCreate || form.Fields[0].Value != "3" {
		t.Fatalf("FetchCreateForm = %#v, %v", form, err)
	}
	fields := map[string][]string{"name": {"新任务"}, "desc": {"第一行\n第二行"}}
	files := []domain.UploadFile{{Name: "截图.png", Content: []byte("png")}}
	id, err := controller.CreateItem(ctx, domain.ItemTask, "3", domain.CreateContext{}, fields, files, "")
	if err != nil {
		t.Fatalf("CreateItem: %v", err)
	}
	if id != "33" || gateway.createCalls != 1 || gateway.lastKind != domain.ItemTask || gateway.lastScope != "3" ||
		gateway.lastFields["name"][0] != "新任务" || len(gateway.lastFiles) != 1 || gateway.lastSubmit != "" {
		t.Fatalf("create = %q, calls %d, last %#v", id, gateway.createCalls, gateway.lastFields)
	}
	// 「存为草稿」是点中的提交按钮，原样带给网关。
	if _, err := controller.CreateItem(ctx, domain.ItemStory, "4", domain.CreateContext{}, nil, nil, "draft"); err != nil || gateway.lastSubmit != "draft" || gateway.lastScope != "4" {
		t.Fatalf("draft create: %v, submit %q", err, gateway.lastSubmit)
	}
	// 转化（Bug 转需求）的来路原样带给网关：禅道按它预填，并在保存后关闭那条 Bug。
	fromBug := domain.CreateContext{FromBug: "312132", Branch: "0"}
	if _, err := controller.CreateItem(ctx, domain.ItemStory, "4", fromBug, nil, nil, ""); err != nil || gateway.lastCtx != fromBug {
		t.Fatalf("convert create: %v, ctx %#v", err, gateway.lastCtx)
	}
	if _, err := controller.FetchCreateForm(ctx, domain.ItemTask, "3", domain.CreateContext{FromBug: "312132"}); err != nil || form.Action != domain.ActionCreate {
		t.Fatalf("convert form: %v", err)
	}
}

// 会话失效时重新登录再提交一次：禅道在会话失效时返回登录页，那次没有建。
// 再失效就如实返回；禅道明确拒绝（校验错误）不重试。
func TestControllerCreateRetriesOnlyOnExpiredSession(t *testing.T) {
	t.Run("重新登录后建成功", func(t *testing.T) {
		gateway := &fakeCreateGateway{
			fakeGateway: &fakeGateway{},
			createdID:   "34",
			createErrs:  []error{application.ErrSessionExpired, nil},
		}
		id, err := newCreateController(t, gateway).CreateItem(context.Background(), domain.ItemTask, "3", domain.CreateContext{}, nil, nil, "")
		// 第一次调用先登录一次，会话失效后再登录一次。
		if err != nil || id != "34" || gateway.createCalls != 2 || gateway.loginCalls != 2 {
			t.Fatalf("create = %q, %v; calls %d, logins %d", id, err, gateway.createCalls, gateway.loginCalls)
		}
	})
	t.Run("重试后仍失效", func(t *testing.T) {
		gateway := &fakeCreateGateway{
			fakeGateway: &fakeGateway{},
			createErrs:  []error{application.ErrSessionExpired, application.ErrSessionExpired, nil},
		}
		_, err := newCreateController(t, gateway).CreateItem(context.Background(), domain.ItemTask, "3", domain.CreateContext{}, nil, nil, "")
		if !errors.Is(err, application.ErrSessionExpired) || gateway.createCalls != 2 {
			t.Fatalf("err = %v, calls %d", err, gateway.createCalls)
		}
	})
	t.Run("禅道拒绝不重试", func(t *testing.T) {
		gateway := &fakeCreateGateway{
			fakeGateway: &fakeGateway{},
			createErrs:  []error{errors.New("zentao rejected the action: 『任务名称』不能为空。"), nil},
		}
		_, err := newCreateController(t, gateway).CreateItem(context.Background(), domain.ItemTask, "3", domain.CreateContext{}, map[string][]string{"name": {""}}, nil, "")
		if err == nil || gateway.createCalls != 1 || gateway.loginCalls != 1 {
			t.Fatalf("err = %v, calls %d, logins %d", err, gateway.createCalls, gateway.loginCalls)
		}
	})
	t.Run("结果未知不重试", func(t *testing.T) {
		gateway := &fakeCreateGateway{
			fakeGateway: &fakeGateway{},
			createErrs:  []error{errors.New("zentao created the item but its id is unknown")},
		}
		_, err := newCreateController(t, gateway).CreateItem(context.Background(), domain.ItemTask, "3", domain.CreateContext{}, nil, nil, "")
		if err == nil || gateway.createCalls != 1 {
			t.Fatalf("err = %v, calls %d", err, gateway.createCalls)
		}
	})
	t.Run("读范围清单也重新登录", func(t *testing.T) {
		gateway := &fakeCreateGateway{
			fakeGateway: &fakeGateway{},
			scopes:      []domain.CreateScope{{ID: "4", Label: "调度全链路测试"}},
			scopeErrs:   []error{application.ErrSessionExpired, nil},
		}
		scopes, err := newCreateController(t, gateway).FetchCreateScopes(context.Background(), domain.ItemBug)
		if err != nil || len(scopes) != 1 || gateway.loginCalls != 2 {
			t.Fatalf("scopes = %#v, %v, logins %d", scopes, err, gateway.loginCalls)
		}
	})
}

// 网关不支持新建（只有 API 通道的那些）时三个调用都拒绝，不去登录。
func TestControllerCreateNeedsGatewaySupport(t *testing.T) {
	plain := &fakeGateway{}
	controller := newCreateController(t, plain)
	ctx := context.Background()
	if _, err := controller.FetchCreateScopes(ctx, domain.ItemTask); !errors.Is(err, application.ErrCreateUnsupported) {
		t.Fatalf("scopes on a gateway without support = %v", err)
	}
	if _, err := controller.FetchCreateForm(ctx, domain.ItemTask, "3", domain.CreateContext{}); !errors.Is(err, application.ErrCreateUnsupported) {
		t.Fatalf("form on a gateway without support = %v", err)
	}
	if _, err := controller.CreateItem(ctx, domain.ItemTask, "3", domain.CreateContext{}, nil, nil, ""); !errors.Is(err, application.ErrCreateUnsupported) {
		t.Fatalf("create on a gateway without support = %v", err)
	}
	if plain.loginCalls != 0 {
		t.Fatalf("unsupported creates still logged in: %d", plain.loginCalls)
	}
}
