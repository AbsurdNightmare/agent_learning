package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
)

type systemMetricsTool struct{}

func NewSystemMetricsTool() *systemMetricsTool {
	return &systemMetricsTool{}
}

type getServerStatusToolParam struct {
	IP string `json:"ip"`
}

func (st *systemMetricsTool) Info() ToolInfo {
	return ToolInfo{
		Name:        "get_server_metrics",
		Description: "获取服务器的实时运行指标（CPU、内存、磁盘使用率）。当用户报告服务器故障或报警时，请调用此工具排查。",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"ip": map[string]string{"type": "string", "description": "服务器IP地址"},
			},
			"required": []string{"ip"},
		},
		RequireApproval: false,
	}
}

func (st *systemMetricsTool) Execute(ctx context.Context, argumentsJSON string) (string, error) {
	p := getServerStatusToolParam{}
	err := json.Unmarshal([]byte(argumentsJSON), &p)
	if err != nil {
		return "", err
	}

	cpuUsage := rand.Intn(30) + 70
	memUsage := rand.Intn(20) + 80

	return fmt.Sprintf("服务器 %s 运行指标：\n- CPU 使用率: %d%% (异常偏高)\n- 内存使用率: %d%%\n- 磁盘状态: /tmp 目录占用 98%%", p.IP, cpuUsage, memUsage), nil
}
