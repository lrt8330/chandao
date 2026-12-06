// localapi 客户端：MCP 子进程用发现文件里的一次性 token 访问本机 API。
package localapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"chandao/zentaotray/internal/domain"
)

// Client 访问 GUI 进程的本地 API。
type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

// ClientFromDir 读取数据目录的发现文件构造客户端。
func ClientFromDir(dir string) (*Client, error) {
	data, err := os.ReadFile(filepath.Join(dir, EndpointFile))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, errors.New("禅道助手未运行：请先启动应用（本机 API 未就绪）")
		}
		return nil, fmt.Errorf("读取本地 API 配置失败: %w", err)
	}
	var endpoint Endpoint
	if err := json.Unmarshal(data, &endpoint); err != nil || endpoint.URL == "" || endpoint.Token == "" {
		return nil, errors.New("本地 API 配置无效：请重启禅道助手")
	}
	return &Client{
		BaseURL: endpoint.URL,
		Token:   endpoint.Token,
		HTTP:    &http.Client{Timeout: 60 * time.Second},
	}, nil
}

func (c *Client) post(ctx context.Context, path string, body any, out any) error {
	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+path, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+c.Token)
	response, err := c.HTTP.Do(request)
	if err != nil {
		return fmt.Errorf("连接禅道助手失败: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		var message bytes.Buffer
		_, _ = message.ReadFrom(response.Body)
		text := message.String()
		if len(text) > 300 {
			text = text[:300]
		}
		return fmt.Errorf("禅道助手返回错误（%d）：%s", response.StatusCode, text)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(response.Body).Decode(out)
}

// Items 返回指派事项（itemType/project 为空不过滤）。
func (c *Client) Items(ctx context.Context, itemType, project string) ([]domain.Item, error) {
	var items []domain.Item
	err := c.post(ctx, "/api/items", itemsRequest{Type: itemType, Project: project}, &items)
	return items, err
}

// Detail 读取完整详情（任务、需求、Bug、禅道待办、用例、测试单）。
func (c *Client) Detail(ctx context.Context, itemType domain.ItemType, id string) (domain.ItemDetail, error) {
	var detail domain.ItemDetail
	err := c.post(ctx, "/api/item", itemRequest{Type: string(itemType), ID: id}, &detail)
	return detail, err
}

// Report 把结论登记为运行记录，返回 runID。
func (c *Client) Report(ctx context.Context, itemType domain.ItemType, id, analysis, completion, result string) (string, error) {
	var response struct {
		RunID string `json:"runId"`
	}
	err := c.post(ctx, "/api/report", reportRequest{Type: string(itemType), ID: id, Analysis: analysis, Completion: completion, Result: result}, &response)
	return response.RunID, err
}

// MyList 现读「我的」页的一张地盘列表；scope 留空用这类事项的默认范围。
func (c *Client) MyList(ctx context.Context, itemType, scope string) (MyListResponse, error) {
	var response MyListResponse
	err := c.post(ctx, "/api/my-list", myListRequest{Type: itemType, Scope: scope}, &response)
	return response, err
}
