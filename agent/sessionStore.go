package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"learning/config"
	"time"

	"learning/model"

	"github.com/redis/go-redis/v9"
)

type SessionStore struct {
	RunID           string          `json:"run_id"`
	StepID          int             `json:"step_id"`
	CurrentState    AgentState      `json:"current_state"`
	Messages        []model.Message `json:"messages"`
	PendingToolCall model.ToolCall  `json:"pending_tool_call"`
	TotalTokens     int             `json:"total_tokens"`
}

func LoadSession(ctx context.Context, runID string) (*SessionStore, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	val, err := config.Rdb.Get(ctx, "session:"+runID).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return nil, fmt.Errorf("[错误] session 不存在: %s", runID)
		}
		return nil, err
	}

	var restored SessionStore
	if err := json.Unmarshal([]byte(val), &restored); err != nil {
		return nil, err
	}
	return &restored, nil
}

func SaveSession(ctx context.Context, session *SessionStore) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}

	content, err := json.Marshal(session)
	if err != nil {
		return err
	}

	return config.Rdb.Set(ctx, "session:"+session.RunID, content, 24*time.Hour).Err()
}
