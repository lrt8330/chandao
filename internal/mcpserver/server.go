// Package mcpserver 是「禅道助手 --mcp」子进程的 MCP stdio 服务：桌面端
// 智能体通过它读取指派事项、「我的」页的地盘列表、事项详情并回报结论；数据
// 经本机 API 转给正在运行的 GUI 进程，不直接持有任何禅道凭据。
package mcpserver

import (
	"context"
	"errors"
	"strings"

	"chandao/zentaotray/internal/domain"
	"chandao/zentaotray/internal/infrastructure/appdir"
	"chandao/zentaotray/internal/infrastructure/localapi"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// DataDir 返回 GUI 进程使用的数据目录（Windows 下为 AppData\Roaming）。
func DataDir() (string, error) {
	return appdir.DataDir()
}

// typeHelp 是各工具的类型参数说明：六类事项。
const typeHelp = "事项类型：task（任务）/ bug（Bug）/ story（需求）/ todo（禅道待办）/ testcase（用例）/ testtask（测试单）"

// New 构造带四个工具的 MCP 服务端。
func New(dir string) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{
		Name:        "zentao-assistant",
		Title:       "禅道助手",
		Description: "读取禅道指派事项与「我的」地盘列表，把处理结论登记回禅道助手",
		Version:     "0.2.1",
	}, nil)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "zentao_list_assigned",
		Description: "列出当前账号在禅道的指派事项（任务/需求/Bug，应用快照里已有的），可按类型或项目过滤",
	}, listAssignedTool(dir))
	mcp.AddTool(server, &mcp.Tool{
		Name:        "zentao_list_my_items",
		Description: "现读禅道「地盘 → 我的」里某一类事项的某一份：我创建的任务、需要我确认的 Bug、未完成的禅道待办、指派给我的用例、我参与的测试单等。范围留空用默认范围（任务/需求/Bug 是指派给我，禅道待办是未完成）",
	}, listMyItemsTool(dir))
	mcp.AddTool(server, &mcp.Tool{
		Name:        "zentao_get_item",
		Description: "读取一条禅道事项的完整详情（正文、侧栏、历史、附件清单）",
	}, getItemTool(dir))
	mcp.AddTool(server, &mcp.Tool{
		Name:        "zentao_report_result",
		Description: "把处理结论登记回禅道助手（记录为智能体运行结果，可在应用内写回禅道备注）",
	}, reportTool(dir))
	return server
}

type listInput struct {
	Type    string `json:"type,omitempty" jsonschema:"事项类型：task / bug / story；留空表示全部"`
	Project string `json:"project,omitempty" jsonschema:"按项目名过滤；留空表示全部"`
}

type listOutput struct {
	Count int        `json:"count"`
	Items []itemView `json:"items"`
}

type itemView struct {
	Type     string `json:"type"`
	ID       string `json:"id"`
	Title    string `json:"title"`
	Project  string `json:"project"`
	Status   string `json:"status"`
	Updated  string `json:"updatedAt,omitempty"`
	URL      string `json:"url,omitempty"`
	Deadline string `json:"deadline,omitempty"`
	Pri      int    `json:"pri,omitempty"`
	// Private 标出私人事务的禅道待办（禅道里只有本人看得到名字）。
	Private bool `json:"private,omitempty"`
}

func itemViewOf(item domain.Item) itemView {
	return itemView{
		Type: string(item.Type), ID: item.ID, Title: item.Title,
		Project: item.Project, Status: item.Status, Updated: item.UpdatedAt, URL: item.URL,
		Deadline: item.Deadline, Pri: item.Pri, Private: item.Private,
	}
}

func listAssignedTool(dir string) mcp.ToolHandlerFor[listInput, listOutput] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, input listInput) (*mcp.CallToolResult, listOutput, error) {
		client, err := localapi.ClientFromDir(dir)
		if err != nil {
			return nil, listOutput{}, err
		}
		itemType := strings.ToLower(strings.TrimSpace(input.Type))
		switch itemType {
		case "", "task", "bug", "story":
		default:
			return nil, listOutput{}, errors.New("type 只能是 task / bug / story")
		}
		items, err := client.Items(ctx, itemType, strings.TrimSpace(input.Project))
		if err != nil {
			return nil, listOutput{}, err
		}
		views := make([]itemView, 0, len(items))
		for _, item := range items {
			views = append(views, itemViewOf(item))
		}
		return nil, listOutput{Count: len(views), Items: views}, nil
	}
}

type listMyInput struct {
	Type  string `json:"type" jsonschema:"事项类型：task（任务）/ bug（Bug）/ story（需求）/ todo（禅道待办）/ testcase（用例）/ testtask（测试单）"`
	Scope string `json:"scope,omitempty" jsonschema:"范围，留空用默认范围。task / bug / story：assignedTo 指派给我、openedBy 我创建的、assignedBy 我指派的、finishedBy 我完成的、resolvedBy 我解决的、closedBy 我关闭的、reviewedBy 我评审过、myInvolved 我参与的、canceledBy 我取消的（bug 另有 unconfirmed 需要我确认）；todo：undone 未完成、all 指派给我、today 今日、thisWeek 本周、thisMonth 本月、future 待定；testcase：assigntome 指派给我、openedbyme 我创建的；testtask：wait 我参与的、done 已测测试单"`
}

type listMyOutput struct {
	Type  string     `json:"type"`
	Scope string     `json:"scope"`
	Label string     `json:"label"`
	Count int        `json:"count"`
	Items []itemView `json:"items"`
}

// scopeHelp 按类型列出可用的范围名与显示名，用在出错的时候。
func scopeHelp(kind domain.ItemType) string {
	parts := make([]string, 0, 4)
	for _, scope := range domain.MyListScopes(kind) {
		parts = append(parts, scope.ID+" "+scope.Label)
	}
	return strings.Join(parts, "、")
}

func listMyItemsTool(dir string) mcp.ToolHandlerFor[listMyInput, listMyOutput] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, input listMyInput) (*mcp.CallToolResult, listMyOutput, error) {
		kind, err := normalizeType(input.Type)
		if err != nil {
			return nil, listMyOutput{}, err
		}
		scope := strings.TrimSpace(input.Scope)
		if scope != "" {
			// 范围的名字要拼进禅道的地址，只认清单里有的。
			if _, ok := domain.MyListScopeOf(kind, scope); !ok {
				return nil, listMyOutput{}, errors.New("scope 只能是：" + scopeHelp(kind))
			}
		}
		client, err := localapi.ClientFromDir(dir)
		if err != nil {
			return nil, listMyOutput{}, err
		}
		list, err := client.MyList(ctx, string(kind), scope)
		if err != nil {
			return nil, listMyOutput{}, err
		}
		views := make([]itemView, 0, len(list.Items))
		for _, item := range list.Items {
			views = append(views, itemViewOf(item))
		}
		return nil, listMyOutput{Type: list.Type, Scope: list.Scope, Label: list.Label, Count: list.Count, Items: views}, nil
	}
}

type getInput struct {
	Type string `json:"type" jsonschema:"事项类型：task（任务）/ bug（Bug）/ story（需求）/ todo（禅道待办）/ testcase（用例）/ testtask（测试单）"`
	ID   string `json:"id" jsonschema:"事项编号"`
}

type getOutput struct {
	Type        string                    `json:"type"`
	ID          string                    `json:"id"`
	Main        string                    `json:"main"`
	Side        string                    `json:"side,omitempty"`
	History     []string                  `json:"history,omitempty"`
	Attachments []domain.DetailAttachment `json:"attachments,omitempty"`
}

func getItemTool(dir string) mcp.ToolHandlerFor[getInput, getOutput] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, input getInput) (*mcp.CallToolResult, getOutput, error) {
		itemType, err := normalizeType(input.Type)
		if err != nil {
			return nil, getOutput{}, err
		}
		if strings.TrimSpace(input.ID) == "" {
			return nil, getOutput{}, errors.New("id 不能为空")
		}
		client, err := localapi.ClientFromDir(dir)
		if err != nil {
			return nil, getOutput{}, err
		}
		detail, err := client.Detail(ctx, itemType, strings.TrimSpace(input.ID))
		if err != nil {
			return nil, getOutput{}, err
		}
		return nil, getOutput{
			Type: string(itemType), ID: strings.TrimSpace(input.ID),
			Main: detail.Main, Side: detail.Side, History: detail.History, Attachments: detail.Attachments,
		}, nil
	}
}

type reportInput struct {
	Type       string `json:"type" jsonschema:"事项类型：task（任务）/ bug（Bug）/ story（需求）/ todo（禅道待办）/ testcase（用例）/ testtask（测试单）"`
	ID         string `json:"id" jsonschema:"事项编号"`
	Analysis   string `json:"analysis" jsonschema:"问题分析与根因"`
	Completion string `json:"completion" jsonschema:"完成程度：完全解决 / 部分解决 / 无法解决"`
	Result     string `json:"result,omitempty" jsonschema:"完整回报文本（建议以「## 问题分析」开头）"`
}

type reportOutput struct {
	RunID   string `json:"runId"`
	Message string `json:"message"`
}

func reportTool(dir string) mcp.ToolHandlerFor[reportInput, reportOutput] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, input reportInput) (*mcp.CallToolResult, reportOutput, error) {
		itemType, err := normalizeType(input.Type)
		if err != nil {
			return nil, reportOutput{}, err
		}
		if strings.TrimSpace(input.ID) == "" {
			return nil, reportOutput{}, errors.New("id 不能为空")
		}
		if strings.TrimSpace(input.Analysis) == "" && strings.TrimSpace(input.Result) == "" {
			return nil, reportOutput{}, errors.New("analysis 与 result 至少提供一个")
		}
		completion := strings.TrimSpace(input.Completion)
		switch completion {
		case "", "完全解决", "部分解决", "无法解决":
		default:
			return nil, reportOutput{}, errors.New("completion 只能是 完全解决 / 部分解决 / 无法解决")
		}
		client, err := localapi.ClientFromDir(dir)
		if err != nil {
			return nil, reportOutput{}, err
		}
		runID, err := client.Report(ctx, itemType, strings.TrimSpace(input.ID), input.Analysis, completion, input.Result)
		if err != nil {
			return nil, reportOutput{}, err
		}
		return nil, reportOutput{
			RunID:   runID,
			Message: "已登记到禅道助手运行记录；可在应用「智能体」里查看并写回禅道备注。",
		}, nil
	}
}

// normalizeType 认识应用支持的六类事项。
func normalizeType(raw string) (domain.ItemType, error) {
	kind := domain.ItemType(strings.ToLower(strings.TrimSpace(raw)))
	if !kind.Known() {
		return "", errors.New("type " + typeHelp)
	}
	return kind, nil
}
