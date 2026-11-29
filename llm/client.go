package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

const retryInterval = 3 * time.Second

type Client struct {
	config Config
	http   *http.Client
}

func NewClient(config Config) *Client {
	return &Client{
		config: config,
		http: &http.Client{
			Timeout: config.Timeout,
		},
	}
}

func (c *Client) GetMCPPath() string {
	return c.config.MCPPath
}

func (c *Client) Chat(ctx context.Context, messages []Message, tools []any, onDelta func(Delta)) (Message, error) {
	targetModel, fallbackModel := c.routeModel(tools)

	fmt.Printf("\n[Gateway-Router] 选定模型: %s (URL: %s)\n", targetModel.Model, targetModel.URL)
	res, err := c.sendWithRetry(ctx, targetModel, messages, tools)

	needFallback := err != nil || res.StatusCode != http.StatusOK

	if needFallback && fallbackModel.Model != "" {
		if err != nil {
			fmt.Printf("[Gateway] %s 请求失败 (%v)，触发级联降级...\n", targetModel.Model, err)
		} else {
			fmt.Printf("[Gateway] %s 返回异常状态码 (%d)，触发级联降级...\n", targetModel.Model, res.StatusCode)
			res.Body.Close()
		}

		fmt.Printf("🔄 [Gateway] 降级并请求备用模型: %s\n", fallbackModel.Model)
		res, err = c.sendWithRetry(ctx, fallbackModel, messages, tools)

		if err != nil {
			return Message{}, fmt.Errorf("主备模型均请求失败: %v", err)
		}
	}

	if err != nil {
		return Message{}, fmt.Errorf("模型请求失败: %w", err)
	}

	if res.StatusCode != http.StatusOK {
		return Message{}, fmt.Errorf("API报错，状态码: %d", res.StatusCode)
	}

	defer res.Body.Close()

	msg, err := readStream(res.Body, onDelta)
	if err != nil {
		return msg, fmt.Errorf("流式解析失败: %v", err)
	}

	if msg.Content == "" && len(msg.ToolCalls) == 0 && ctx.Err() == nil {
		fmt.Println("[Gateway] 模型返回了空内容")
	}

	return msg, nil
}

func (c *Client) sendWithRetry(ctx context.Context, cfg ModelConfig, messages []Message, tools []any) (*http.Response, error) {
	payload, err := json.Marshal(Request{
		Model:    cfg.Model,
		Messages: messages,
		Tools:    tools,
		Stream:   true,
		StreamOptions: &StreamOptions{
			IncludeUsage: true,
		},
	})
	if err != nil {
		return nil, err
	}

	for range c.config.MaxRetries {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.URL, bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+cfg.Key)

		res, err := c.http.Do(req)
		if err == nil {
			return res, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}

		fmt.Printf("网络错误: %v，正在重试\n", err)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(retryInterval):
		}
	}

	return nil, errors.New("网络请求失败，超出最大重试次数")
}

func (c *Client) routeModel(tools []any) (ModelConfig, ModelConfig) {
	if len(tools) > 0 {
		fmt.Println("[Router] 检测到工具依赖，直接路由至主模型")
		return c.config.PrimaryModel, c.config.FallbackModel
	}

	fmt.Println("[Router] 检测到纯文本对话，优先路由至小模型降本")
	return c.config.FallbackModel, c.config.PrimaryModel
}

func readStream(body io.Reader, onDelta func(Delta)) (Message, error) {
	scanner := bufio.NewScanner(body)

	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	toolCallMap := make(map[int]*ToolCall)
	var fullContent string
	var fullReasoningContent string
	var finalUsage *Usage

	for scanner.Scan() {
		line := scanner.Text()
		if line == "" || !strings.HasPrefix(line, "data:") {
			continue
		}

		dataStr := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if dataStr == "[DONE]" {
			break
		}

		var chunk StreamChunk
		if err := json.Unmarshal([]byte(dataStr), &chunk); err != nil {
			fmt.Println("解析单行失败:", err)
			continue
		}

		if chunk.Usage != nil {
			finalUsage = chunk.Usage
		}
		if len(chunk.Choices) == 0 {
			continue
		}

		delta := chunk.Choices[0].Delta
		if onDelta != nil {
			onDelta(delta)
		}

		fullContent += delta.Content
		fullReasoningContent += delta.ReasoningContent

		for _, t := range delta.ToolCalls {
			call, exists := toolCallMap[t.Index]
			if !exists {
				call = &ToolCall{Type: "function"}
				toolCallMap[t.Index] = call
			}
			if t.ID != "" {
				call.ID = t.ID
			}
			if t.Type != "" {
				call.Type = t.Type
			}
			if t.Function.Name != "" {
				call.Function.Name = t.Function.Name
			}
			call.Function.Arguments += t.Function.Arguments
		}
	}

	if err := scanner.Err(); err != nil {
		return Message{}, err
	}

	indexes := make([]int, 0, len(toolCallMap))
	for index := range toolCallMap {
		indexes = append(indexes, index)
	}
	sort.Ints(indexes)

	finalToolCalls := make([]ToolCall, 0, len(indexes))
	for _, index := range indexes {
		finalToolCalls = append(finalToolCalls, *toolCallMap[index])
	}

	return Message{
		Role:             "assistant",
		Content:          fullContent,
		ReasoningContent: fullReasoningContent,
		ToolCalls:        finalToolCalls,
		Usage:            finalUsage,
	}, nil
}
