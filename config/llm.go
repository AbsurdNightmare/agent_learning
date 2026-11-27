package config

import (
	"fmt"
	"learning/model"
)

var LLMClient *model.Client

func InitLLM() error {
	llmConfig, err := model.LoadConfig()
	if err != nil {
		return err
	}
	LLMClient = model.NewClient(llmConfig)
	fmt.Println("[配置] LLM 配置成功")
	return nil
}
