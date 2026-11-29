package config

import (
	"context"
	"fmt"
	"learning/rag"
	"sync"
	"time"
)

var (
	SearchClient *rag.Client
	Corpus       []rag.Document
	CorpusIndex  *rag.Index

	corpusMu sync.RWMutex
)

func InitSearch() error {
	embedConfig, err := rag.LoadConfig()
	if err != nil {
		return err
	}
	SearchClient = rag.NewClient(embedConfig)
	fmt.Println("[配置] Embedding 连接成功")

	Corpus, err = rag.LoadCorpus()
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	CorpusIndex = rag.BuildIndex(ctx, SearchClient, Corpus)
	fmt.Printf("[配置] 文档库 加载成功: %d 篇文档，%d 篇已生成向量\n", len(Corpus), CorpusIndex.EmbeddingCount())
	return nil
}

func SetCorpus(docs []rag.Document, index *rag.Index) {
	corpusMu.Lock()
	Corpus = docs
	CorpusIndex = index
	corpusMu.Unlock()
}

func GetCorpusIndex() *rag.Index {
	corpusMu.RLock()
	defer corpusMu.RUnlock()
	return CorpusIndex
}
