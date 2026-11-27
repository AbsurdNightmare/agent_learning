package config

import (
	"context"
	"fmt"
	"learning/tool"
	"os/exec"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var McpSession *mcp.ClientSession
var Tools []tool.Tool

func InitMCP() error {
	cmd := exec.Command(LLMClient.GetMCPPath())
	transport := &mcp.CommandTransport{Command: cmd}

	ctx := context.Background()
	var err error
	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "my-agent-client", Version: "1.0.0"}, nil)
	McpSession, err = mcpClient.Connect(ctx, transport, nil)
	if err != nil {
		return err
	}

	mcpToolsList, err := McpSession.ListTools(ctx, &mcp.ListToolsParams{})
	if err != nil {
		return err
	}

	for _, mt := range mcpToolsList.Tools {
		Tools = append(Tools, &tool.MCPTool{
			Session: McpSession,
			McpObj:  mt,
		})
	}

	fmt.Println("[配置] MCP 配置成功")
	return nil
}
