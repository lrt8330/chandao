package main

import (
	"context"
	"fmt"
	"os"

	"chandao/zentaotray/internal/mcpserver"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// isMCPMode 识别 --mcp：以 stdio MCP 服务运行（供桌面端智能体直连），
// 不启动 NSGo 界面。
func isMCPMode() bool {
	for _, arg := range os.Args[1:] {
		if arg == "--mcp" {
			return true
		}
	}
	return false
}

// runMCPMode 读取同一数据目录的本地 API 发现文件，提供三个工具。
func runMCPMode() {
	dir, err := mcpserver.DataDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	server := mcpserver.New(dir)
	if err := server.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		fmt.Fprintln(os.Stderr, "MCP 服务退出:", err)
		os.Exit(1)
	}
}
