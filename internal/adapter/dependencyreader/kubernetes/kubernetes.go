// Package kubernetes は port.DependencyReader の実装。Kubernetes のソースコードの build/dependencies.yaml から
// 依存の版を読む。
//
// build/dependencies.yaml は、同じ名前の依存に、版を書いた行（version）と、その版を参照する場所（refPaths）が
// 並ぶ。返す行は version を書いた行。YAML 全体は解釈せず、「- name:」で始まる項目と、その項目の直下の
// version の行だけを読むので、標準ライブラリだけで足りる。
package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は登録の名前。ソースの定義の domain.DependencyRule.Reader に書く。
const Name = "kubernetes"

// File は、依存の情報のファイル（依存元のソースコードのディレクトリからの相対パス）。
const File = "build/dependencies.yaml"

// Reader は port.DependencyReader の実装。File を読む。
type Reader struct{}

var _ port.DependencyReader = Reader{}

// Read は port.DependencyReader を満たす。
func (Reader) Read(_ context.Context, dir, name string) (domain.DependencyVersion, error) {
	if !filepath.IsAbs(dir) {
		return domain.DependencyVersion{}, fmt.Errorf("kubernetes dependency reader: directory %q: %w", dir, domain.ErrInvalidPath)
	}
	b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(File)))
	if errors.Is(err, fs.ErrNotExist) {
		return domain.DependencyVersion{}, fmt.Errorf("kubernetes dependency reader: %s: %w", File, domain.ErrNotFound)
	}
	if err != nil {
		return domain.DependencyVersion{}, err
	}
	version, line, ok := find(string(b), name)
	if !ok {
		return domain.DependencyVersion{}, fmt.Errorf("kubernetes dependency reader: %q in %s: %w", name, File, domain.ErrNotFound)
	}
	return domain.DependencyVersion{Name: name, Version: version, File: File, Line: line}, nil
}

// find は、content の「- name: <name>」の項目で、その項目の直下の version の値と行（1から数える）を返す。
// refPaths の中などの深い位置の version は読まない。
func find(content, name string) (version string, line int, ok bool) {
	inItem := false
	itemIndent, keyIndent := 0, 0
	for i, l := range strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimLeft(l, " ")
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := len(l) - len(trimmed)
		if rest, isName := strings.CutPrefix(trimmed, "- name:"); isName {
			inItem = value(rest) == name
			itemIndent, keyIndent = indent, indent+2
			continue
		}
		if !inItem {
			continue
		}
		if indent <= itemIndent {
			inItem = false // 項目の外に出た。
			continue
		}
		if rest, isVersion := strings.CutPrefix(trimmed, "version:"); isVersion && indent == keyIndent {
			if v := value(rest); v != "" {
				return v, i + 1, true
			}
		}
	}
	return "", 0, false
}

// value は、「key: value」の value の部分から、前後の空白、行末の注釈、引用符を取り除く。
func value(s string) string {
	s = strings.TrimSpace(s)
	if s != "" && (s[0] == '"' || s[0] == '\'') {
		if end := strings.IndexByte(s[1:], s[0]); end >= 0 {
			return s[1 : end+1]
		}
		return s
	}
	if i := strings.Index(s, " #"); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}
