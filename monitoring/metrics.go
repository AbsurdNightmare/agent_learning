package monitoring

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	LLMRequestTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "agent_llm_request_total",
			Help: "Total number of LLM requests",
		},
		[]string{"node_id", "status"},
	)

	LLMTokenUsageTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "agent_llm_token_usage_total",
			Help: "Total tokens used by LLM",
		},
		[]string{"node_id", "token_type"},
	)

	LLMRequestDuration = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "agent_llm_request_duration_seconds",
			Help:    "LLM request latency in seconds",
			Buckets: []float64{0.5, 1, 2, 5, 10, 30},
		},
		[]string{"node_id"},
	)
)
