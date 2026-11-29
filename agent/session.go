package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"learning/config"
	"learning/llm"
	"learning/monitoring"
	"learning/tool"
	"os"
	"strconv"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
)

const maxSteps = 10

var ErrInterrupted = errors.New("agent interrupted for approval")

type AgentState string

const (
	StateRunning         AgentState = "RUNNING"
	StatePendingApproval AgentState = "PENDING_APPROVAL"
	StateApproved        AgentState = "APPROVED"
	StateResumed         AgentState = "RESUMED"
	StateRejected        AgentState = "REJECTED"
	StateTerminated      AgentState = "TERMINATED"
)

type AgentSession struct {
	NodeID           string
	client           *llm.Client
	tools            map[string]tool.Tool
	schemas          []any
	maxContextTokens int

	Store *SessionStore
}

func NewAgentSession(client *llm.Client, tools []tool.Tool, store *SessionStore, customSystemPrompt string, nodeID string) *AgentSession {
	maxTokens, _ := strconv.Atoi(os.Getenv("MAX_CONTEXT_TOKENS"))

	a := &AgentSession{
		NodeID:           nodeID,
		client:           client,
		tools:            make(map[string]tool.Tool),
		schemas:          tool.Schemas(tools),
		maxContextTokens: maxTokens,
		Store:            store,
	}

	for _, t := range tools {
		a.tools[t.Info().Name] = t
	}
	if len(a.Store.Messages) == 0 {
		prompt := systemPrompt
		if customSystemPrompt != "" {
			prompt = customSystemPrompt
		}
		a.Store.Messages = append(a.Store.Messages, llm.Message{Role: "system", Content: prompt})
	}
	return a
}

func (a *AgentSession) loop(ctx context.Context, eventChan chan<- llm.AgentEvent) error {
	tracer := otel.Tracer("AgentSession")
	ctx, sessionSpan := tracer.Start(ctx, "Node-"+a.Store.RunID)
	defer sessionSpan.End()

	sessionSpan.SetAttributes(attribute.String("agent.run_id", a.Store.RunID))

	for range maxSteps {
		a.Store.Messages = a.CompressHistory(a.Store.Messages)

		eventChan <- llm.AgentEvent{Type: "thinking", Content: "开始请求模型...", Node: a.NodeID}

		llmCtx, llmSpan := tracer.Start(ctx, "LLM-Chat")

		startTime := time.Now()

		reply, err := a.client.Chat(llmCtx, a.Store.Messages, a.schemas, func(delta llm.Delta) {
			if a.NodeID == "Router" {
				fmt.Print(delta.Content)
				return
			}

			if delta.ReasoningContent != "" {
				eventChan <- llm.AgentEvent{Type: "thinking", Content: delta.ReasoningContent, Node: a.NodeID}
			}
			if delta.Content != "" {
				eventChan <- llm.AgentEvent{Type: "content", Content: delta.Content, Node: a.NodeID}
			}
		})

		duration := time.Since(startTime).Seconds()
		monitoring.LLMRequestDuration.WithLabelValues(a.NodeID).Observe(duration)

		if err != nil {
			llmSpan.End()
			if errors.Is(err, context.DeadlineExceeded) {
				return errors.New("Agent 任务请求超时，强制终止！")
			}
			monitoring.LLMRequestTotal.WithLabelValues(a.NodeID, "error").Inc()
			return err
		}

		monitoring.LLMRequestTotal.WithLabelValues(a.NodeID, "success").Inc()

		llmSpan.SetAttributes(attribute.String("gen_ai.system", "deepseek"))
		llmSpan.SetAttributes(attribute.String("gen_ai.request.model", "deepseek-chat"))


		if reply.Usage != nil {
			llmSpan.SetAttributes(
				attribute.Int("gen_ai.usage.input_tokens", reply.Usage.PromptTokens),
				attribute.Int("gen_ai.usage.output_tokens", reply.Usage.CompletionTokens),
				attribute.Int("gen_ai.usage.total_tokens", reply.Usage.TotalTokens),
			)

			a.Store.TotalTokens += reply.Usage.TotalTokens
			monitoring.LLMTokenUsageTotal.WithLabelValues(a.NodeID, "input").Add(float64(reply.Usage.PromptTokens))
			monitoring.LLMTokenUsageTotal.WithLabelValues(a.NodeID, "output").Add(float64(reply.Usage.CompletionTokens))
		}

		llmSpan.End()

		a.Store.Messages = append(a.Store.Messages, reply)

		if len(reply.ToolCalls) == 0 {
			eventChan <- llm.AgentEvent{Type: "done", Content: "本轮任务结束", Node: a.NodeID}
			return nil
		}

		if ctx.Err() != nil {
			return errors.New("任务超时，终止执行工具！")
		}

		for _, call := range reply.ToolCalls {
			eventChan <- llm.AgentEvent{Type: "tool_call", Content: "调用工具: " + call.Function.Name, Node: a.NodeID}

			result, err := a.execute(ctx, call, a.Store.Messages, eventChan)
			if err != nil {
				if errors.Is(err, ErrInterrupted) {
					eventChan <- llm.AgentEvent{Type: "interrupted", Content: "触发审批，等待恢复", Node: a.NodeID}
					return ErrInterrupted
				}

				result = fmt.Sprintf("工具执行失败: %v\n", err)
			}

			eventChan <- llm.AgentEvent{Type: "tool_result", Content: result, Node: a.NodeID}
			a.Store.Messages = append(a.Store.Messages, llm.Message{
				Role:       "tool",
				Content:    result,
				ToolCallID: call.ID,
			})
		}
	}

	return errors.New("超出最大重试限制，强制终止")
}

func (a *AgentSession) Run(ctx context.Context, input string, eventChan chan<- llm.AgentEvent) error {
	a.Store.Messages = append(a.Store.Messages, llm.Message{Role: "user", Content: input})
	return a.loop(ctx, eventChan)
}

func (a *AgentSession) execute(ctx context.Context, call llm.ToolCall, messages []llm.Message, eventChan chan<- llm.AgentEvent) (string, error) {
	t, exists := a.tools[call.Function.Name]
	if !exists {
		return "", fmt.Errorf("不存在的工具: %s", call.Function.Name)
	}

	if t.Info().RequireApproval {
		fmt.Println("[需要审批]: 检测到高危操作，挂起等待审批！")

		a.Store.CurrentState = StatePendingApproval
		a.Store.PendingToolCall = call
		a.Store.StepID++

		if err := SaveSession(ctx, a.Store); err != nil {
			return "", err
		}

		err := WriteAudit(AuditLog{
			RunID:    a.Store.RunID,
			Action:   "interrupted",
			ToolName: call.Function.Name,
			Args:     call.Function.Arguments,
		})
		if err != nil {
			return "", err
		}

		eventChan <- llm.AgentEvent{
			Type:    "interrupted",
			Content: "检测到高危操作，需人工介入",
			Data: map[string]string{
				"tool": t.Info().Name,
				"args": call.Function.Arguments,
			},
			Node: a.NodeID,
		}

		a.Store.CurrentState = StatePendingApproval
		return "", ErrInterrupted
	}

	fmt.Printf("[执行工具] %s，参数: %s\n", call.Function.Name, call.Function.Arguments)
	return t.Execute(ctx, call.Function.Arguments)
}

func (a *AgentSession) Resume(ctx context.Context, decision string, eventChan chan<- llm.AgentEvent) error {
	ss, err := LoadSession(ctx, a.Store.RunID)
	if err != nil {
		return fmt.Errorf("没有找到需要恢复的任务: %v", err)
	}

	if ss.CurrentState != StatePendingApproval {
		return fmt.Errorf("当前没有等待审核的任务")
	}

	a.Store.Messages = ss.Messages
	call := ss.PendingToolCall

	var result string
	if decision == "n" {
		err = WriteAudit(AuditLog{
			RunID:    ss.RunID,
			Action:   "rejected",
			ToolName: call.Function.Name,
		})
		if err != nil {
			return err
		}

		fmt.Println("[用户选择]: 用户拒绝了操作")
		a.Store.CurrentState = StateRejected
		result = "用户拒绝了此危险操作，请勿重试"
		a.Store.CurrentState = StateTerminated
	} else if decision == "y" {
		err = WriteAudit(AuditLog{
			RunID:    ss.RunID,
			Action:   "approved",
			ToolName: call.Function.Name,
			Args:     call.Function.Arguments,
		})
		if err != nil {
			return err
		}

		fmt.Println("[用户选择]: 用户批准了操作")
		a.Store.CurrentState = StateApproved

		acquired, lockErr := tryAcquireExecutionLock(ctx, ss.RunID, ss.StepID)
		if lockErr != nil {
			return fmt.Errorf("获取执行锁失败: %w", lockErr)
		}
		if !acquired {
			fmt.Println("检测到该步骤已执行过，触发幂等保护，直接跳过！")
			result = "该工具已在此前成功执行"
		} else {
			t, ok := a.tools[call.Function.Name]
			if !ok {
				return fmt.Errorf("恢复时找不到工具: %s", call.Function.Name)
			}
			result, err = t.Execute(ctx, call.Function.Arguments)
			if err != nil {
				result = fmt.Sprintf("工具执行失败: %v", err)
				config.Rdb.Del(ctx, fmt.Sprintf("exec:%s:%d", ss.RunID, ss.StepID))
			}
		}

		a.Store.CurrentState = StateResumed
	} else if newArgs, ok := strings.CutPrefix(decision, "modify "); ok {
		if !json.Valid([]byte(newArgs)) {
			return fmt.Errorf("您修改的参数不是合法的 JSON 格式")
		}

		err = WriteAudit(AuditLog{
			RunID:    ss.RunID,
			Action:   "modified",
			ToolName: call.Function.Name,
			Args:     newArgs,
		})
		if err != nil {
			return err
		}

		fmt.Println("[用户选择]: 修改参数为:", newArgs)
		a.Store.CurrentState = StateApproved

		call.Function.Arguments = newArgs

		acquired, lockErr := tryAcquireExecutionLock(ctx, ss.RunID, ss.StepID)
		if lockErr != nil {
			return fmt.Errorf("获取执行锁失败: %w", lockErr)
		}
		if !acquired {
			result = "该工具已在此前成功执行"
		} else {
			t, ok := a.tools[call.Function.Name]
			if !ok {
				return fmt.Errorf("恢复时找不到工具: %s", call.Function.Name)
			}
			result, err = t.Execute(ctx, call.Function.Arguments)
			if err != nil {
				result = fmt.Sprintf("工具执行失败: %v", err)
				config.Rdb.Del(ctx, fmt.Sprintf("exec:%s:%d", ss.RunID, ss.StepID))
			}
			result = fmt.Sprintf("用户在审批时已将当前参数修改成 %s\n %s", newArgs, result)
		}

		a.Store.CurrentState = StateResumed
	} else {
		return fmt.Errorf("未知的指令，请输入 y 或 n")
	}

	a.Store.Messages = append(a.Store.Messages, llm.Message{
		Role:       "tool",
		Content:    result,
		ToolCallID: call.ID,
	})

	a.Store.CurrentState = StateRunning
	return a.loop(ctx, eventChan)
}

func (a *AgentSession) CompressHistory(messages []llm.Message) []llm.Message {
	if a.maxContextTokens <= 0 {
		// MAX_CONTEXT_TOKENS is unset/invalid: do not compress on every
		// loop iteration just because the budget reads as zero.
		return messages
	}

	historyLen := 0
	for _, m := range messages {
		historyLen += (len(m.Content) + len(m.ReasoningContent)) / 3
	}

	if historyLen < a.maxContextTokens {
		return messages
	}

	fmt.Println("[上下文]: 上下文超出窗口大小，自动开启上下文压缩...")

	var compressed []llm.Message
	compressed = append(compressed, messages[0])
	if len(messages) > 1 && messages[1].Role == "user" {
		compressed = append(compressed, messages[1])
	}

	compressed = append(compressed, llm.Message{
		Role:    "user",
		Content: "为节省上下文，中间的执行历史已被压缩裁剪，请基于最新的工具结果和用户初始任务作答",
	})

	startIndex := max(len(messages)-6, 2)

	for startIndex < len(messages) && messages[startIndex].Role == "tool" {
		startIndex--
	}

	compressed = append(compressed, messages[startIndex:]...)
	fmt.Println("[上下文]: 上下文压缩完毕，继续执行")
	return compressed
}

func tryAcquireExecutionLock(ctx context.Context, runID string, stepID int) (bool, error) {
	key := fmt.Sprintf("exec:%s:%d", runID, stepID)
	success, err := config.Rdb.SetNX(ctx, key, "executed", 1*time.Hour).Result()
	if err != nil {
		fmt.Println("[错误] Redis 操作失败:", err)
		return false, err
	}
	return success, nil
}
