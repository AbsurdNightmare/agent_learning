package rag

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

var supportedDocumentExts = map[string]bool{
	".md":  true,
	".txt": true,
}

func DocsDir() string {
	dir := strings.TrimSpace(os.Getenv("DOCS_PATH"))
	if dir == "" {
		dir = "docs"
	}
	return dir
}

func IsSupportedDocument(name string) bool {
	return supportedDocumentExts[strings.ToLower(filepath.Ext(name))]
}

func LoadCorpus() ([]Document, error) {
	dir := DocsDir()

	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		if err != nil && !os.IsNotExist(err) {
			return nil, fmt.Errorf("检查文档目录 %s 失败: %w", dir, err)
		}
		fmt.Printf("[RAG] 文档目录 %s 不存在，知识库为空\n", dir)
		return nil, nil
	}

	var corpus []Document
	err = filepath.Walk(dir, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if info.IsDir() || !IsSupportedDocument(info.Name()) {
			return nil
		}

		content, readErr := os.ReadFile(path)
		if readErr != nil {
			return fmt.Errorf("读取文档 %s 失败: %w", path, readErr)
		}

		rel, relErr := filepath.Rel(dir, path)
		if relErr != nil {
			rel = info.Name()
		}

		corpus = append(corpus, Document{
			Name:    filepath.ToSlash(rel),
			Content: string(content),
		})
		return nil
	})
	if err != nil {
		return nil, err
	}

	sort.Slice(corpus, func(i, j int) bool {
		return corpus[i].Name < corpus[j].Name
	})
	return corpus, nil
}
