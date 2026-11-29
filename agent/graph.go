package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"learning/config"
	"learning/llm"
	"learning/tool"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
)

type Node struct {
	ID      string
	Session *AgentSession
}

type Graph struct {
	ID          string
	Nodes       map[string]*Node
	Transitions map[string][]string
	CurrentNode string
}

type GraphSnapshot struct {
	GraphID     string                   `json:"graph_id"`
	CurrentNode string                   `json:"current_node"`
	NodeStores  map[string]*SessionStore `json:"node_stores"`
	Transitions map[string][]string      `json:"transitions"`
}

func NewGraph(graphID string, nodes []*Node, transitions map[string][]string) *Graph {
	g := &Graph{
		ID:          graphID,
		Nodes:       make(map[string]*Node),
		Transitions: transitions,
		CurrentNode: nodes[0].ID,
	}
	for _, n := range nodes {
		g.Nodes[n.ID] = n
	}
	return g
}

func RestoreGraph(ctx context.Context, graphID string, client *llm.Client, toolsFor func(nodeID string) []tool.Tool) (*Graph, error) {
	snapshot, err := LoadSnapshot(ctx, graphID)
	if err != nil {
		return nil, fmt.Errorf("加载图快照失败: %v", err)
	}

	g := &Graph{
		ID:          snapshot.GraphID,
		CurrentNode: snapshot.CurrentNode,
		Nodes:       make(map[string]*Node),
		Transitions: snapshot.Transitions,
	}

	for nodeID, store := range snapshot.NodeStores {
		session := NewAgentSession(client, toolsFor(nodeID), store, "", nodeID)
		g.Nodes[nodeID] = &Node{
			ID:      nodeID,
			Session: session,
		}
	}
	return g, nil
}

func (g *Graph) Run(ctx context.Context, initialInput string, eventChan chan<- llm.AgentEvent) error {
	tracer := otel.Tracer("AgentGraph")
	ctx, rootSpan := tracer.Start(ctx, "Graph-"+g.ID)
	defer rootSpan.End()

	rootSpan.SetAttributes(attribute.String("graph.id", g.ID))

	node := g.Nodes[g.CurrentNode]

	eventChan <- llm.AgentEvent{Type: "content", Content: "\n🏃 开始执行节点: " + node.ID}
	err := node.Session.Run(ctx, initialInput, eventChan)

	if err != nil {
		if errors.Is(err, ErrInterrupted) {
			eventChan <- llm.AgentEvent{Type: "interrupted", Content: "节点 " + node.ID + " 挂起，等待恢复"}
			g.saveSnapshot(ctx)
			return nil
		}
		return err
	}

	return g.goNextNode(ctx, node, eventChan)
}

func (g *Graph) ResumeGraph(ctx context.Context, decision string, eventChan chan<- llm.AgentEvent) error {
	var pendingNode *Node
	for _, n := range g.Nodes {
		if n.Session.Store.CurrentState == StatePendingApproval {
			pendingNode = n
			break
		}
	}

	if pendingNode == nil {
		return fmt.Errorf("没有找到处于等待审批状态的节点")
	}

	eventChan <- llm.AgentEvent{Type: "content", Content: "\n🔄 正在恢复节点: " + pendingNode.ID}

	err := pendingNode.Session.Resume(ctx, decision, eventChan)
	if err != nil {
		if errors.Is(err, ErrInterrupted) {
			eventChan <- llm.AgentEvent{Type: "interrupted", Content: "节点 " + pendingNode.ID + " 再次挂起"}
			g.saveSnapshot(ctx)
			return nil
		}
		return err
	}

	return g.goNextNode(ctx, pendingNode, eventChan)
}

func (g *Graph) goNextNode(ctx context.Context, currentNode *Node, eventChan chan<- llm.AgentEvent) error {
	var nextNodeIDs []string

	if currentNode.ID == "Router" {
		msgs := currentNode.Session.Store.Messages
		lastContent := ""
		if len(msgs) > 0 {
			lastContent = msgs[len(msgs)-1].Content
		}

		if strings.Contains(lastContent, "[SIMPLE]") {
			nextNodeIDs = []string{"Reporter"}
			eventChan <- llm.AgentEvent{Type: "thinking", Node: "Router", Content: "识别为简单任务，直接回复"}
		} else {
			nextNodeIDs = []string{"MetricAgent", "DocAgent"}
			eventChan <- llm.AgentEvent{Type: "thinking", Node: "Router", Content: "识别为故障排查任务，开启监控与文档双路并发"}
		}
	} else {
		nextNodeIDs = g.Transitions[currentNode.ID]
	}

	if len(nextNodeIDs) == 0 || (len(nextNodeIDs) == 1 && nextNodeIDs[0] == "") {
		eventChan <- llm.AgentEvent{Type: "done", Content: "✅ 整个图执行完毕"}
		config.Rdb.Del(ctx, "graph:"+g.ID)
		return nil
	}

	return g.executeNodes(ctx, currentNode, nextNodeIDs, eventChan)
}

func (g *Graph) executeNodes(ctx context.Context, parentNode *Node, nextNodeIDs []string, eventChan chan<- llm.AgentEvent) error {
	var input string

	if parentNode.ID == "Router" {
		msgs := parentNode.Session.Store.Messages
		for _, m := range msgs {
			if m.Role == "user" {
				input = m.Content
				break
			}
		}
		if input == "" {
			input = msgs[len(msgs)-1].Content
		}
	} else {
		msgs := parentNode.Session.Store.Messages
		if len(msgs) > 0 {
			input = msgs[len(msgs)-1].Content
		}
	}

	if len(nextNodeIDs) == 1 {
		g.CurrentNode = nextNodeIDs[0]
		nextNode := g.Nodes[g.CurrentNode]

		eventChan <- llm.AgentEvent{Type: "content", Content: "\n🏃 开始执行节点: " + nextNode.ID, Node: nextNode.ID}
		err := nextNode.Session.Run(ctx, input, eventChan)
		if err != nil {
			if errors.Is(err, ErrInterrupted) {
				eventChan <- llm.AgentEvent{Type: "interrupted", Content: "节点 " + nextNode.ID + " 挂起，等待恢复"}
				g.saveSnapshot(ctx)
				return nil
			}
			return err
		}
		return g.goNextNode(ctx, nextNode, eventChan)
	}

	eventChan <- llm.AgentEvent{Type: "content", Content: "\n🔀 开启并行分支..."}
	var wg sync.WaitGroup
	errChan := make(chan error, len(nextNodeIDs))

	for _, nextID := range nextNodeIDs {
		wg.Add(1)
		go func(nodeID string) {
			defer wg.Done()
			nextNode := g.Nodes[nodeID]
			if nextNode.Session.Store.CurrentState == StateTerminated {
				return
			}

			eventChan <- llm.AgentEvent{Type: "content", Content: "\n🏃 开始并行执行节点: " + nextNode.ID, Node: nextNode.ID}
			err := nextNode.Session.Run(ctx, input, eventChan)
			if err != nil {
				errChan <- err
			} else {
				nextNode.Session.Store.CurrentState = StateTerminated
			}
		}(nextID)
	}

	wg.Wait()
	close(errChan)

	for err := range errChan {
		if errors.Is(err, ErrInterrupted) {
			eventChan <- llm.AgentEvent{Type: "interrupted", Content: "并行分支中有节点挂起，等待恢复"}
			g.saveSnapshot(ctx)
			return nil
		}
		if err != nil {
			return err
		}
	}

	if reviewerID, ok := g.Transitions["FanIn"]; ok && len(reviewerID) > 0 {
		reviewNode := g.Nodes[reviewerID[0]]
		eventChan <- llm.AgentEvent{Type: "content", Content: "\n🏁 并行结束，汇聚到节点: " + reviewNode.ID, Node: reviewNode.ID}

		var fanInBuilder strings.Builder
		fanInBuilder.WriteString("以下是各个并行子任务执行完毕后的结果汇总，请仔细阅读并给用户一个最终的完整答复：\n\n")
		for _, nodeID := range nextNodeIDs {
			upstreamNode := g.Nodes[nodeID]
			nodeMsgs := upstreamNode.Session.Store.Messages
			var lastContent string
			for i := len(nodeMsgs) - 1; i >= 0; i-- {
				if nodeMsgs[i].Role == "assistant" && nodeMsgs[i].Content != "" {
					lastContent = nodeMsgs[i].Content
					break
				}
			}
			if lastContent != "" {
				fanInBuilder.WriteString(fmt.Sprintf("【来自 %s 节点的结果】:\n%s\n\n", nodeID, lastContent))
			}
		}

		err := reviewNode.Session.Run(ctx, fanInBuilder.String(), eventChan)
		if err != nil {
			if errors.Is(err, ErrInterrupted) {
				eventChan <- llm.AgentEvent{Type: "interrupted", Content: "节点 " + reviewNode.ID + " 挂起，等待恢复"}
				g.saveSnapshot(ctx)
				return nil
			}
			return err
		}
		return g.goNextNode(ctx, reviewNode, eventChan)
	}

	eventChan <- llm.AgentEvent{Type: "done", Content: "✅ 整个图执行完毕"}
	return nil
}

func (g *Graph) saveSnapshot(ctx context.Context) {
	nodeStores := make(map[string]*SessionStore)
	for id, n := range g.Nodes {
		nodeStores[id] = n.Session.Store
	}
	snapshot := &GraphSnapshot{
		GraphID:     g.ID,
		CurrentNode: g.CurrentNode,
		NodeStores:  nodeStores,
		Transitions: g.Transitions,
	}
	_ = SaveSnapshot(ctx, snapshot)
}

func LoadSnapshot(ctx context.Context, graphID string) (*GraphSnapshot, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	val, err := config.Rdb.Get(ctx, "graph:"+graphID).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return nil, fmt.Errorf("[错误] graph 不存在: %s", graphID)
		}
		return nil, err
	}

	var snapshot GraphSnapshot
	if err := json.Unmarshal([]byte(val), &snapshot); err != nil {
		return nil, err
	}
	return &snapshot, nil
}

func SaveSnapshot(ctx context.Context, snapshot *GraphSnapshot) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}

	content, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}

	return config.Rdb.Set(ctx, "graph:"+snapshot.GraphID, content, 24*time.Hour).Err()
}
