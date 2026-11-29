package rag

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

const (
	embeddingBatchSize = 32
	embeddingTimeout   = 30 * time.Second
	rrfK               = 60.0
)

type Client struct {
	config Config
	http   *http.Client
}

func NewClient(config Config) *Client {
	return &Client{
		config: config,
		http: &http.Client{
			Timeout: embeddingTimeout,
		},
	}
}

func (c *Client) send(ctx context.Context, input []string) (*http.Response, error) {
	payload, err := json.Marshal(EmbeddingRequest{
		Model: c.config.Model,
		Input: input,
	})
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.config.URL, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.config.APIKey)

	res, err := c.http.Do(req)
	if err == nil {
		return res, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	fmt.Printf("网络错误: %v\n", err)
	return nil, errors.New("网络请求失败")
}

func (c *Client) GetEmbeddings(ctx context.Context, inputs []string) ([][]float64, error) {
	if len(inputs) == 0 {
		return nil, nil
	}

	embeddings := make([][]float64, 0, len(inputs))
	for start := 0; start < len(inputs); start += embeddingBatchSize {
		end := min(start+embeddingBatchSize, len(inputs))
		batch, err := c.getEmbeddingsBatch(ctx, inputs[start:end])
		if err != nil {
			return nil, err
		}
		embeddings = append(embeddings, batch...)
	}
	return embeddings, nil
}

func (c *Client) getEmbeddingsBatch(ctx context.Context, inputs []string) ([][]float64, error) {
	res, err := c.send(ctx, inputs)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		content, _ := io.ReadAll(res.Body)
		return nil, fmt.Errorf("API报错，状态码: %d, 内容: %s", res.StatusCode, content)
	}

	body, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, err
	}

	var embed EmbeddingResponse
	if err := json.Unmarshal(body, &embed); err != nil {
		fmt.Println("解析Embedding失败:", err)
		return nil, err
	}

	if len(embed.Data) != len(inputs) {
		return nil, fmt.Errorf("API 返回向量数量不匹配: 期望 %d, 实际 %d", len(inputs), len(embed.Data))
	}

	vectors := make([][]float64, len(embed.Data))
	for i := range embed.Data {
		vectors[i] = embed.Data[i].Embedding
	}
	return vectors, nil
}

func (c *Client) GetEmbedding(ctx context.Context, input []string) ([]float64, error) {
	vectors, err := c.GetEmbeddings(ctx, input)
	if err != nil {
		return nil, err
	}
	if len(vectors) == 0 {
		return nil, errors.New("API返回的 data 数组为空")
	}
	return vectors[0], nil
}

func (c *Client) HybridSearchIndex(ctx context.Context, query string, idx *Index) ([]Result, error) {
	if idx == nil || len(idx.Docs) == 0 {
		return nil, nil
	}

	bm25Results := idx.BM25Search(query)

	var vectorResults []Result
	queryVec, err := c.GetEmbedding(ctx, []string{query})
	if err != nil {
		fmt.Printf("[RAG] 查询向量获取失败，本次仅使用 BM25 检索: %v\n", err)
	} else {
		vectorResults = idx.VectorSearch(queryVec)
	}

	if len(bm25Results) == 0 && len(vectorResults) == 0 {
		return nil, nil
	}

	scores := make(map[string]float64)
	docMap := make(map[string]Document)
	add := func(results []Result) {
		for _, res := range results {
			scores[res.Doc.Name] += 1.0 / (rrfK + float64(res.Rank))
			docMap[res.Doc.Name] = res.Doc
		}
	}
	add(bm25Results)
	add(vectorResults)

	finalResults := make([]Result, 0, len(scores))
	for name, score := range scores {
		finalResults = append(finalResults, Result{
			Doc:   docMap[name],
			Score: score,
		})
	}
	sortResults(finalResults)
	return finalResults, nil
}
