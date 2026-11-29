package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"learning/rag"
	"strings"
	"sync/atomic"
)

const topK = 3
const maxChars = 3000

type searchDocsTool struct {
	client *rag.Client
	index  atomic.Pointer[rag.Index]
}

func NewSearchDocsTool(client *rag.Client, index *rag.Index) *searchDocsTool {
	t := &searchDocsTool{client: client}
	t.UpdateIndex(index)
	return t
}

func (s *searchDocsTool) UpdateIndex(index *rag.Index) {
	s.index.Store(index)
}

type searchDocsToolParam struct {
	Query string `json:"query"`
}

func (st *searchDocsTool) Info() ToolInfo {
	return ToolInfo{
		Name:        "search_docs",
		Description: "当需要查找技术文档、代码说明或内部资料时使用此工具。输入查询关键词或问题，返回最相关的文档片段。",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{
					"type":        "string",
					"description": "要检索的关键词或自然语言问题",
				},
			},
			"required": []string{"query"},
		},
		RequireApproval: false,
	}
}

func (st *searchDocsTool) Execute(ctx context.Context, argumentsJSON string) (string, error) {
	p := searchDocsToolParam{}
	if err := json.Unmarshal([]byte(argumentsJSON), &p); err != nil {
		return "", err
	}

	index := st.index.Load()
	if index == nil || len(index.Docs) == 0 {
		return "知识库当前为空，请先上传文档。", nil
	}

	results, err := st.client.HybridSearchIndex(ctx, p.Query, index)
	if err != nil {
		return "", err
	}
	if len(results) == 0 {
		return "知识库中没有找到与查询相关的内容。", nil
	}

	var sb strings.Builder
	sb.WriteString("为你找到以下相关参考文档：\n\n")

	limit := min(len(results), topK)
	for i := range limit {
		sb.WriteString(fmt.Sprintf("【文档来源：%s】\n", results[i].Doc.Name))
		sb.WriteString(truncateContent(results[i].Doc.Content))
		sb.WriteString("\n\n")
	}

	return sb.String(), nil
}

func truncateContent(content string) string {
	runes := []rune(content)
	if len(runes) <= maxChars {
		return content
	}

	paragraphs := strings.Split(content, "\n\n")

	var builder strings.Builder
	length := 0
	for _, para := range paragraphs {
		paraLen := len([]rune(para))
		separatorLen := 0
		if builder.Len() > 0 {
			separatorLen = 2
		}
		if length+separatorLen+paraLen > maxChars {
			break
		}
		if separatorLen > 0 {
			builder.WriteString("\n\n")
			length += separatorLen
		}
		builder.WriteString(para)
		length += paraLen
	}

	if builder.Len() == 0 {
		return string(runes[:maxChars]) + "...(内容已截断)"
	}
	return builder.String() + "\n\n...(内容已截断)"
}
