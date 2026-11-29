package config

import (
	"context"
	"fmt"
	"os/exec"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var McpSession *mcp.ClientSession
var McpTools []*mcp.Tool

func InitMCP() error {
	cmd := exec.Command(LLMClient.GetMCPPath())
	transport := &mcp.CommandTransport{Command: cmd}

	ctx := context.Background()
	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "my-agent-client", Version: "1.0.0"}, nil)
	session, err := mcpClient.Connect(ctx, transport, nil)
	if err != nil {
		return err
	}
	McpSession = session

	res, err := session.ListTools(ctx, &mcp.ListToolsParams{})
	if err != nil {
		return err
	}
	McpTools = res.Tools

	fmt.Println("[配置] MCP 配置成功")
	return nil
}
