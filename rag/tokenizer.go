package rag

import (
	"sync"

	"github.com/yanyiwu/gojieba"
)

var (
	jiebaOnce sync.Once
	jiebaMu   sync.Mutex
	jiebaInst *gojieba.Jieba
)

func Tokenize(text string) []string {
	if len(text) == 0 {
		return nil
	}

	jiebaOnce.Do(func() {
		jiebaInst = gojieba.NewJieba()
	})

	jiebaMu.Lock()
	tokens := jiebaInst.Cut(text, true)
	jiebaMu.Unlock()
	return tokens
}
