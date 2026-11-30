// Package mcpserver 是「禅道助手 --mcp」子进程的 MCP stdio 服务：桌面端
// 智能体通过它读取指派事项、详情并回报结论；数据经本机 API 转给正在
// 运行的 GUI 进程，不直接持有任何禅道凭据。
package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"chandao/zentaotray/internal/domain"
	"chandao/zentaotray/internal/infrastructure/localapi"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// AppDirName 与 nsgo.yaml 的应用 ID 一致：MCP 子进程按同一路径找到
// 本机 API 发现文件。
const AppDirName = "dev.chandao.zentaotray"

// DataDir 返回 GUI 进程使用的数据目录（Windows 下为 AppData\Roaming）。
func DataDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("定位数据目录失败: %w", err)
	}
	return filepath.Join(base, AppDirName), nil
}

// New 构造带三个工具的 MCP 服务端。
func New(dir string) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{
		Name:        "zentao-assistant",
		Title:       "禅道助手",
		Description: "读取禅道指派事项并把处理结论登记回禅道助手",
		Version:     "0.1.0",
	}, nil)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "zentao_list_assigned",
		Description: "列出当前账号在禅道的指派事项（任务/需求/Bug），可按类型或项目过滤",
	}, listAssignedTool(dir))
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
	Type    string `json:"type"`
	ID      string `json:"id"`
	Title   string `json:"title"`
	Project string `json:"project"`
	Status  string `json:"status"`
	Updated string `json:"updatedAt,omitempty"`
	URL     string `json:"url,omitempty"`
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
			views = append(views, itemView{
				Type: string(item.Type), ID: item.ID, Title: item.Title,
				Project: item.Project, Status: item.Status, Updated: item.UpdatedAt, URL: item.URL,
			})
		}
		return nil, listOutput{Count: len(views), Items: views}, nil
	}
}

type getInput struct {
	Type string `json:"type" jsonschema:"事项类型：task / bug / story"`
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
	Type       string `json:"type" jsonschema:"事项类型：task / bug / story"`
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

func normalizeType(raw string) (domain.ItemType, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "task":
		return domain.ItemTask, nil
	case "bug":
		return domain.ItemBug, nil
	case "story":
		return domain.ItemStory, nil
	default:
		return "", errors.New("type 只能是 task / bug / story")
	}
}
