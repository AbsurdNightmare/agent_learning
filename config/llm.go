package config

import (
	"fmt"
	"learning/llm"
)

var LLMClient *llm.Client

func InitLLM() error {
	llmConfig, err := llm.LoadConfig()
	if err != nil {
		return err
	}
	LLMClient = llm.NewClient(llmConfig)
	fmt.Println("[配置] LLM 配置成功")
	return nil
}
