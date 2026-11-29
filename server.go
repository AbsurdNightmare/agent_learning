package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"learning/agent"
	"learning/config"
	"learning/llm"
	"learning/rag"
	"learning/tool"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const maxUploadBytes = 30 << 20

var toolPool map[string]tool.Tool

func toolsForNode(nodeID string) []tool.Tool {
	for _, n := range config.Workflow.Nodes {
		if n.ID != nodeID {
			continue
		}
		var selected []tool.Tool
		for _, name := range n.Tools {
			if t, ok := toolPool[name]; ok {
				selected = append(selected, t)
			} else {
				fmt.Printf("[警告] 节点 %s 配置了不存在的工具: %s\n", n.ID, name)
			}
		}
		return selected
	}
	return nil
}

type modelConfigRequest struct {
	PrimaryURL    string `json:"primary_url"`
	PrimaryKey    string `json:"primary_key"`
	PrimaryModel  string `json:"primary_model"`
	FallbackURL   string `json:"fallback_url"`
	FallbackKey   string `json:"fallback_key"`
	FallbackModel string `json:"fallback_model"`
}

func (c modelConfigRequest) client() *llm.Client {
	if c.PrimaryKey == "" {
		fmt.Println("[Server] 使用系统默认模型配置")
		return config.LLMClient
	}

	fmt.Println("[Server] 使用用户自定义模型配置")
	return llm.NewClient(llm.Config{
		PrimaryModel: llm.ModelConfig{
			URL:   c.PrimaryURL,
			Key:   c.PrimaryKey,
			Model: c.PrimaryModel,
		},
		FallbackModel: llm.ModelConfig{
			URL:   c.FallbackURL,
			Key:   c.FallbackKey,
			Model: c.FallbackModel,
		},
		Timeout:    0,
		MaxRetries: 3,
		MCPPath:    config.LLMClient.GetMCPPath(),
	})
}

func handleUpload(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Upload-Token")

	if r.Method == http.MethodOptions {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "仅支持 POST 上传", http.StatusMethodNotAllowed)
		return
	}
	if token := os.Getenv("UPLOAD_TOKEN"); token != "" && !validUploadToken(r, token) {
		http.Error(w, "未授权", http.StatusUnauthorized)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		http.Error(w, "文件过大或格式错误", http.StatusBadRequest)
		return
	}
	defer r.MultipartForm.RemoveAll()

	file, handler, err := r.FormFile("file")
	if err != nil {
		http.Error(w, "获取文件失败", http.StatusBadRequest)
		return
	}
	defer file.Close()

	name := sanitizeFilename(handler.Filename)
	if name == "" {
		http.Error(w, "文件名不合法", http.StatusBadRequest)
		return
	}
	if !rag.IsSupportedDocument(name) {
		http.Error(w, "仅支持 .md 或 .txt 文档", http.StatusBadRequest)
		return
	}

	dir := rag.DocsDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		http.Error(w, "创建文档目录失败", http.StatusInternalServerError)
		return
	}

	tmp, err := os.CreateTemp(dir, ".upload-*.tmp")
	if err != nil {
		http.Error(w, "保存文件失败", http.StatusInternalServerError)
		return
	}
	tmpName := tmp.Name()
	renamed := false
	defer func() {
		if !renamed {
			os.Remove(tmpName)
		}
	}()

	written, copyErr := io.Copy(tmp, file)
	if copyErr != nil {
		tmp.Close()
		http.Error(w, "写入文件失败", http.StatusInternalServerError)
		return
	}
	if written == 0 {
		tmp.Close()
		http.Error(w, "文件内容为空", http.StatusBadRequest)
		return
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		http.Error(w, "写入文件失败", http.StatusInternalServerError)
		return
	}
	if err := tmp.Close(); err != nil {
		http.Error(w, "写入文件失败", http.StatusInternalServerError)
		return
	}

	finalPath := filepath.Join(dir, name)
	if err := os.Rename(tmpName, finalPath); err != nil {
		http.Error(w, "保存文件失败", http.StatusInternalServerError)
		return
	}
	renamed = true

	newCorpus, err := rag.LoadCorpus()
	if err != nil {
		http.Error(w, "热更新知识库失败: "+err.Error(), http.StatusInternalServerError)
		return
	}
	index := rag.BuildIndex(r.Context(), config.SearchClient, newCorpus)
	config.SetCorpus(newCorpus, index)
	if tool.SearchTool != nil {
		tool.SearchTool.UpdateIndex(index)
	}

	rel := filepath.ToSlash(name)
	found := false
	for _, doc := range newCorpus {
		if doc.Name == rel {
			found = true
			break
		}
	}
	if !found {
		http.Error(w, "文件已保存，但未能加入知识库，请检查 DOCS_PATH 配置", http.StatusInternalServerError)
		return
	}

	fmt.Printf("✅ 文档上传成功: %s，知识库已更新（%d 篇文档）\n", name, len(newCorpus))
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, "上传成功，知识库已更新（共 %d 篇文档，%d 篇已生成向量）", len(newCorpus), index.EmbeddingCount())
}

func sanitizeFilename(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	if name == "." || name == ".." {
		return ""
	}
	return name
}

func validUploadToken(r *http.Request, token string) bool {
	got := r.Header.Get("X-Upload-Token")
	if got == "" {
		got = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(token)) == 1
}

func handleClearHistory(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "POST, DELETE, OPTIONS")
	if r.Method == http.MethodOptions {
		return
	}
	if r.Method != http.MethodPost && r.Method != http.MethodDelete {
		http.Error(w, "仅支持 POST / DELETE", http.StatusMethodNotAllowed)
		return
	}

	err := config.Rdb.Del(r.Context(), agent.AuditKey).Err()
	if err != nil {
		http.Error(w, "清空失败", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
	w.Write([]byte("已清空"))
}

func handleChat(w http.ResponseWriter, r *http.Request) {
	setupSSE(w, r)
	if r.Method == http.MethodOptions {
		return
	}

	var req struct {
		Query  string             `json:"query"`
		Config modelConfigRequest `json:"config"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	requestClient := req.Config.client()

	graphID := fmt.Sprintf("graph-%d", time.Now().UnixNano())

	var nodes []*agent.Node
	for _, n := range config.Workflow.Nodes {
		store := &agent.SessionStore{
			RunID:        fmt.Sprintf("%s-%d", n.ID, time.Now().UnixNano()),
			CurrentState: agent.StateRunning,
		}

		session := agent.NewAgentSession(requestClient, toolsForNode(n.ID), store, n.Prompt, n.ID)
		nodes = append(nodes, &agent.Node{ID: n.ID, Session: session})
	}

	g := agent.NewGraph(graphID, nodes, config.Workflow.Transitions)

	eventChan := make(chan llm.AgentEvent, 32)

	ctx, cancel := context.WithTimeout(r.Context(), time.Minute*3)
	defer cancel()

	go func() {
		eventChan <- llm.AgentEvent{
			Type:    "init",
			Content: graphID,
		}
		err := g.Run(ctx, req.Query, eventChan)
		if err != nil {
			eventChan <- llm.AgentEvent{Type: "error", Content: err.Error()}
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
		Decision string             `json:"decision"`
		RunID    string             `json:"run_id"`
		Config   modelConfigRequest `json:"config"`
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

	g, err := agent.RestoreGraph(ctx, req.RunID, req.Config.client(), toolsForNode)
	if err != nil {
		http.Error(w, "找不到该任务的图快照", http.StatusNotFound)
		return
	}

	eventChan := make(chan llm.AgentEvent, 32)
	go func() {
		err := g.ResumeGraph(ctx, req.Decision, eventChan)
		if err != nil {
			eventChan <- llm.AgentEvent{Type: "error", Content: err.Error()}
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
	if err != nil {
		http.Error(w, "读取历史记录失败", http.StatusInternalServerError)
		return
	}

	var logs []agent.AuditLog
	for _, val := range results {
		var log agent.AuditLog
		if err := json.Unmarshal([]byte(val), &log); err == nil {
			logs = append(logs, log)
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

func streamEvents(w http.ResponseWriter, ch <-chan llm.AgentEvent) {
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
