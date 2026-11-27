package config

import (
	"fmt"
	"learning/search"
)

var SearchClient *search.Client
var Corpus []search.Document

func InitSearch() error {
	embedConfig, err := search.LoadConfig()
	if err != nil {
		return err
	}
	SearchClient = search.NewClient(embedConfig)
	fmt.Println("[配置] Embedding 连接成功")

	Corpus, err = search.LoadCorpus()
	if err != nil {
		return err
	}
	fmt.Println("[配置] 文档库 加载成功")
	return nil
}
