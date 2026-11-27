package main

import (
	"context"
	"encoding/json"
	"fmt"
	"learning/agent"
	"learning/config"
	"learning/model"
	"learning/tool"
	"net/http"
	"time"
)

func handleChat(w http.ResponseWriter, r *http.Request) {
	setupSSE(w, r)
	if r.Method == http.MethodOptions {
		return
	}

	var req struct {
		Query string `json:"query"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	graphID := fmt.Sprintf("graph-%d", time.Now().UnixNano())

	coderStore := &agent.SessionStore{
		RunID:        fmt.Sprintf("coder-%d", time.Now().UnixNano()),
		CurrentState: agent.StateRunning,
	}
	opsStore := &agent.SessionStore{
		RunID:        fmt.Sprintf("ops-%d", time.Now().UnixNano()),
		CurrentState: agent.StateRunning,
	}
	ragStore := &agent.SessionStore{
		RunID:        fmt.Sprintf("rag-%d", time.Now().UnixNano()),
		CurrentState: agent.StateRunning,
	}
	reviewerStore := &agent.SessionStore{
		RunID:        fmt.Sprintf("reviewer-%d", time.Now().UnixNano()),
		CurrentState: agent.StateRunning,
	}

	reviewerPrompt := `你是一个高级审查员。请结合前面各个并行节点的执行结果，给用户一个完整的最终答复。`
	coderPrompt := `你是一个高级开发工程师。请根据用户需求执行操作（如删除文件）。不要长篇大论，直接调用工具完成任务。`
	opsPrompt := `你是一个服务器状态查询员，请调用工具查询指定的服务器状态。`
	ragPrompt := `你是一个文档查询员，会从文档里面查询和问题有关的文件解决问题。`

	opsTool := []tool.Tool{tool.NewGetServerStatusTool()}
	ragTool := []tool.Tool{tool.NewSearchDocsTool(config.SearchClient, config.Corpus)}

	coderNode := &agent.Node{
		ID:      "Coder",
		Session: agent.NewAgentSession(config.LLMClient, config.Tools, coderStore, coderPrompt, "Coder"),
	}
	opsNode := &agent.Node{
		ID:      "OpsAgent",
		Session: agent.NewAgentSession(config.LLMClient, opsTool, opsStore, opsPrompt, "OpsAgent"),
	}
	ragNode := &agent.Node{
		ID:      "RagAgent",
		Session: agent.NewAgentSession(config.LLMClient, ragTool, ragStore, ragPrompt, "RagAgent"),
	}
	reviewerNode := &agent.Node{
		ID:      "Reviewer",
		Session: agent.NewAgentSession(config.LLMClient, []tool.Tool{}, reviewerStore, reviewerPrompt, "Reviewer"),
	}

	g := agent.NewGraph(
		graphID,
		[]*agent.Node{coderNode, opsNode, ragNode, reviewerNode},
		map[string][]string{
			"Coder":    {"OpsAgent", "RagAgent"},
			"FanIn":    {"Reviewer"},
			"Reviewer": {},
		},
	)

	eventChan := make(chan model.AgentEvent)

	ctx, cancel := context.WithTimeout(r.Context(), time.Minute*3)
	defer cancel()

	go func() {
		eventChan <- model.AgentEvent{
			Type:    "init",
			Content: graphID,
		}
		err := g.Run(ctx, req.Query, eventChan)
		if err != nil {
			eventChan <- model.AgentEvent{Type: "error", Content: err.Error()}
		}
		close(eventChan)
	}()

	streamEvents(w, eventChan)
}

func handleResume(w http.ResponseWriter, r *http.Request) {
	setupSSE(w, r)
	if r.Method == http.MethodOptions {
		return
	}

	var req struct {
		Decision string `json:"decision"`
		RunID    string `json:"run_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), time.Minute*3)
	defer cancel()

	lockKey := "lock:Resume:" + req.RunID
	success, err := config.Rdb.SetNX(ctx, lockKey, "locked", time.Second*10).Result()
	if err != nil || !success {
		http.Error(w, "操作过于频繁，请勿重复提交", http.StatusTooManyRequests)
		return
	}
	defer config.Rdb.Del(ctx, lockKey)

	g, err := agent.RestoreGraph(ctx, req.RunID, config.LLMClient, config.Tools)
	if err != nil {
		http.Error(w, "找不到该任务的图快照", http.StatusNotFound)
		return
	}

	eventChan := make(chan model.AgentEvent)
	go func() {
		err := g.ResumeGraph(ctx, req.Decision, eventChan)
		if err != nil {
			eventChan <- model.AgentEvent{Type: "error", Content: err.Error()}
		}
		close(eventChan)
	}()
	streamEvents(w, eventChan)
}

func handleHistory(w http.ResponseWriter, r *http.Request) {
	setupSSE(w, r)
	if r.Method == http.MethodOptions {
		return
	}

	ctx := context.Background()
	results, err := config.Rdb.LRange(ctx, agent.AuditKey, 0, 99).Result()

	var logs []agent.AuditLog
	if err == nil {
		for _, val := range results {
			var log agent.AuditLog
			if err := json.Unmarshal([]byte(val), &log); err == nil {
				logs = append(logs, log)
			}
		}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(logs)
}

func setupSSE(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
	w.Header().Set("Access-Control-Allow-Methods", "POST, GET, OPTIONS")
}

func streamEvents(w http.ResponseWriter, ch <-chan model.AgentEvent) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		return
	}

	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case evt, ok := <-ch:
			if !ok {
				return
			}
			data, _ := json.Marshal(evt)
			fmt.Fprintf(w, "data: %s\n\n", data)
			flusher.Flush()
		case <-ticker.C:
			fmt.Fprintf(w, "data: ping\n\n")
			flusher.Flush()
		}
	}
}
