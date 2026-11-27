package main

import (
	"context"
	"fmt"
	"learning/config"
	"log"
	"net/http"

	"github.com/prometheus/client_golang/prometheus/promhttp"
)

func initApp() error {
	var err error
	err = config.InitLLM()
	if err != nil {
		return fmt.Errorf("[错误] LLM 配置错误: %w", err)
	}

	err = config.InitRedis()
	if err != nil {
		return fmt.Errorf("[错误] redis 配置错误: %w", err)
	}

	err = config.InitTracerProvider()
	if err != nil {
		return fmt.Errorf("[错误] tracer 配置错误: %w", err)
	}

	err = config.InitSearch()
	if err != nil {
		return fmt.Errorf("[错误] embedding 配置错误: %w", err)
	}

	err = config.InitMCP()
	if err != nil {
		return fmt.Errorf("[错误] mcp 配置错误: %w", err)
	}

	return nil
}

func main() {
	err := initApp()
	if err != nil {
		fmt.Println(err)
	}

	defer config.Rdb.Close()
	defer config.TracerProvider.Shutdown(context.Background())

	http.Handle("/metrics", promhttp.Handler())
	http.HandleFunc("/api/chat", handleChat)
	http.HandleFunc("/api/resume", handleResume)
	http.HandleFunc("/api/history", handleHistory)

	fmt.Println("[配置] 前端 启动成功，端口 8888")
	log.Fatal(http.ListenAndServe(":8888", nil))
}
