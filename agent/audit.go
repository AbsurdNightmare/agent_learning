package agent

import (
	"context"
	"encoding/json"
	"learning/config"
	"time"
)

const AuditKey = "audit_logs"

type AuditLog struct {
	Time     string `json:"time"`
	RunID    string `json:"run_id"`
	Action   string `json:"action"`
	ToolName string `json:"tool_name"`
	Args     string `json:"args,omitempty"`
}

func WriteAudit(log AuditLog) error {
	log.Time = time.Now().Format(time.RFC3339)

	data, err := json.Marshal(log)
	if err != nil {
		return err
	}

	ctx := context.Background()
	return config.Rdb.LPush(ctx, AuditKey, data).Err()
}
