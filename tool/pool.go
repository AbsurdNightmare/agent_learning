package tool

import (
	"learning/rag"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var SearchTool *searchDocsTool

func BuildToolPool(
	mcpSession *mcp.ClientSession,
	mcpTools []*mcp.Tool,
	searchClient *rag.Client,
	index *rag.Index,
) map[string]Tool {
	SearchTool = NewSearchDocsTool(searchClient, index)

	pool := map[string]Tool{
		"get_server_metrics": NewSystemMetricsTool(),
		"search_docs":        SearchTool,
		"safe_execute_code":  NewSafeExecuteTool(),
	}

	for _, mt := range mcpTools {
		t := &MCPTool{Session: mcpSession, McpObj: mt}
		pool[t.Info().Name] = t
	}
	return pool
}
