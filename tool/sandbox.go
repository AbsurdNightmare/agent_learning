package tool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"time"
)

type safeExecuteTool struct{}

func NewSafeExecuteTool() *safeExecuteTool {
	return &safeExecuteTool{}
}

func (t *safeExecuteTool) Info() ToolInfo {
	return ToolInfo{
		Name:        "safe_execute_code",
		Description: "在隔离的 Docker 容器沙箱中执行生成的诊断/修复脚本。默认无网络、只读根文件系统、丢弃全部 capabilities，仅临时 /tmp 可写。",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"script": map[string]any{"type": "string", "description": "要执行的脚本代码，例如 shell"},
			},
			"required": []string{"script"},
		},
		RequireApproval: false,
	}
}

func (t *safeExecuteTool) Execute(ctx context.Context, argumentsJSON string) (string, error) {
	var args struct {
		Script string `json:"script"`
	}
	if err := json.Unmarshal([]byte(argumentsJSON), &args); err != nil {
		return "", err
	}

	execCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	cmd := exec.CommandContext(execCtx, "docker", "run", "--rm",
		"--network", "none",
		"--read-only",
		"--cap-drop=ALL",
		"--security-opt", "no-new-privileges",
		"--pids-limit", "64",
		"--memory", "64m",
		"--memory-swap", "64m",
		"--cpus", "0.5",
		"--user", "65534:65534",
		"--tmpfs", "/tmp:rw,noexec,nosuid,size=16m",
		"alpine", "sh", "-c", args.Script)

	out, err := cmd.CombinedOutput()
	if err != nil {
		if errors.Is(execCtx.Err(), context.DeadlineExceeded) {
			return "[沙箱]: 脚本执行超过10秒，已被强制掐断！", nil
		}
		return fmt.Sprintf("[沙箱]: 错误信息: %v\n输出: %s", err, string(out)), nil
	}

	return fmt.Sprintf("[沙箱]: 输出: %s", string(out)), nil
}
