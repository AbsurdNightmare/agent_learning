package main

import (
	"context"
	"fmt"
	"learning/config"
	"learning/tool"
	"log"
	"net/http"

	"github.com/prometheus/client_golang/prometheus/promhttp"
)

func initApp() error {
	var err error
	if err = config.InitLLM(); err != nil {
		return fmt.Errorf("[错误] LLM 配置错误: %w", err)
	}
	if err = config.InitRedis(); err != nil {
		return fmt.Errorf("[错误] redis 配置错误: %w", err)
	}
	if err = config.InitTracerProvider(); err != nil {
		return fmt.Errorf("[错误] tracer 配置错误: %w", err)
	}
	if err = config.InitSearch(); err != nil {
		return fmt.Errorf("[错误] embedding 配置错误: %w", err)
	}
	if err = config.InitMCP(); err != nil {
		return fmt.Errorf("[错误] mcp 配置错误: %w", err)
	}
	if err = config.InitWorkflow(); err != nil {
		return fmt.Errorf("[错误] workflow 配置错误: %w", err)
	}

	toolPool = tool.BuildToolPool(config.McpSession, config.McpTools, config.SearchClient, config.GetCorpusIndex())
	return nil
}

func main() {
	if err := initApp(); err != nil {
		log.Fatalf("[启动失败] %v", err)
	}
	defer config.Rdb.Close()
	defer config.TracerProvider.Shutdown(context.Background())

	http.Handle("/metrics", promhttp.Handler())
	http.HandleFunc("/api/chat", handleChat)
	http.HandleFunc("/api/resume", handleResume)
	http.HandleFunc("/api/history", handleHistory)
	http.HandleFunc("/api/upload", handleUpload)
	http.HandleFunc("/api/history/clear", handleClearHistory)

	fmt.Println("[配置] 前端 启动成功，端口 8888")
	if err := http.ListenAndServe(":8888", nil); err != nil {
		log.Printf("[退出] %v", err)
	}
}
