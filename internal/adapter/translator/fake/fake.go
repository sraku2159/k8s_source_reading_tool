// Package fake は port.Translator のフェイク実装。辞書にある文は辞書の訳を返し、ない文は "[言語] " を前に付けて返す。
package fake

import (
	"context"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Translator は port.Translator のフェイク実装。
type Translator struct {
	// Dictionary は訳す先の言語ごとの、元の文から訳への対応。
	Dictionary map[domain.Language]map[string]string
}

var _ port.Translator = Translator{}

// Translate は port.Translator を満たす。
func (t Translator) Translate(_ context.Context, text string, from, to domain.Language) (domain.Translation, error) {
	tr := domain.Translation{Source: text, Text: text, From: from, To: to}
	if text == "" || from == to {
		return tr, nil
	}
	if v, ok := t.Dictionary[to][text]; ok {
		tr.Text = v
	} else {
		tr.Text = "[" + string(to) + "] " + text
	}
	return tr, nil
}
