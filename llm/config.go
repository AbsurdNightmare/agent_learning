package llm

import (
	"errors"
	"os"
	"time"

	"github.com/joho/godotenv"
)

type ModelConfig struct {
	URL   string
	Model string
	Key   string
}

type Config struct {
	PrimaryModel  ModelConfig
	FallbackModel ModelConfig

	Timeout    time.Duration
	MaxRetries int
	MCPPath    string
}

func NewConfig(primaryModel, fallbackModel ModelConfig, mcpPath string) Config {
	return Config{
		PrimaryModel:  primaryModel,
		FallbackModel: fallbackModel,
		Timeout:       0,
		MaxRetries:    10,
		MCPPath:       mcpPath,
	}
}

func LoadConfig() (Config, error) {
	_ = godotenv.Load()
	primaryModel := ModelConfig{
		os.Getenv("PRIMARY_URL"),
		os.Getenv("PRIMARY_MODEL"),
		os.Getenv("PRIMARY_KEY"),
	}
	fallbackModel := ModelConfig{
		os.Getenv("FALLBACK_URL"),
		os.Getenv("FALLBACK_MODEL"),
		os.Getenv("FALLBACK_KEY"),
	}
	config := NewConfig(
		primaryModel,
		fallbackModel,
		os.Getenv("MCP_PATH"),
	)
	return config, config.Validate()
}

func (c Config) Validate() error {
	if c.PrimaryModel.Model == "" {
		return errors.New("缺少 PRIMARY_MODEL 配置")
	}
	if c.FallbackModel.Model == "" {
		return errors.New("缺少 FALLBACK_MODEL 配置")
	}
	if c.MCPPath == "" {
		return errors.New("缺少 MCP_PATH 配置")
	}
	return nil
}
