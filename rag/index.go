package rag

import (
	"context"
	"fmt"
	"sort"

	"github.com/richardwooding/bm25"
)

const MinVectorScore = 0.2

type Index struct {
	Docs       []Document
	Tokens     [][]string
	Embeddings [][]float64
}

func BuildIndex(ctx context.Context, client *Client, docs []Document) *Index {
	idx := &Index{
		Docs:       docs,
		Tokens:     make([][]string, len(docs)),
		Embeddings: make([][]float64, len(docs)),
	}
	for i := range docs {
		idx.Tokens[i] = Tokenize(docs[i].Content)
	}
	if client == nil || len(docs) == 0 {
		return idx
	}

	texts := make([]string, len(docs))
	for i := range docs {
		texts[i] = docs[i].Content
	}

	embedded := 0
	for start := 0; start < len(texts); start += embeddingBatchSize {
		end := min(start+embeddingBatchSize, len(texts))
		vectors, err := client.GetEmbeddings(ctx, texts[start:end])
		if err != nil {
			fmt.Printf("[RAG] 第 %d-%d 篇文档向量计算失败，本次仅可进行 BM25 检索: %v\n", start+1, end, err)
			continue
		}
		for i := range vectors {
			if len(vectors[i]) == 0 {
				continue
			}
			idx.Embeddings[start+i] = vectors[i]
			embedded++
		}
	}

	fmt.Printf("[RAG] 向量索引构建完成: %d/%d 篇文档\n", embedded, len(docs))
	return idx
}

func (idx *Index) EmbeddingCount() int {
	count := 0
	for _, embedding := range idx.Embeddings {
		if len(embedding) > 0 {
			count++
		}
	}
	return count
}

func (idx *Index) BM25Search(query string) []Result {
	terms := Tokenize(query)
	if len(terms) == 0 || len(idx.Docs) == 0 {
		return nil
	}

	stats := make([]bm25.DocStats, len(idx.Docs))
	for i := range idx.Docs {
		stats[i] = bm25.StatsForTokens(idx.Tokens[i], terms)
	}
	scorer := bm25.NewScorer(terms, stats, bm25.DefaultK1, bm25.DefaultB)

	var results []Result
	for i := range idx.Docs {
		score := scorer.Score(stats[i])
		if score > 0 {
			results = append(results, Result{Doc: idx.Docs[i], Score: score})
		}
	}
	sortResults(results)
	return results
}

func (idx *Index) VectorSearch(queryVec []float64) []Result {
	if len(queryVec) == 0 {
		return nil
	}

	var results []Result
	for i := range idx.Docs {
		embedding := idx.Embeddings[i]
		if len(embedding) == 0 {
			continue
		}
		score := CosineSimilarity(queryVec, embedding)
		if score < MinVectorScore {
			continue
		}
		results = append(results, Result{Doc: idx.Docs[i], Score: score})
	}
	sortResults(results)
	return results
}

func sortResults(results []Result) {
	sort.Slice(results, func(i, j int) bool {
		return results[i].Score > results[j].Score
	})
	for i := range results {
		results[i].Rank = i + 1
	}
}
