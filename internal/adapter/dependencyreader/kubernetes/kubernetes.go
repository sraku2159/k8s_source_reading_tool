// Package kubernetes は port.DependencyReader の実装。Kubernetes のソースコードの build/dependencies.yaml から
// 依存のバージョンを読む。このファイルがない v1.15 以前では、etcd のバージョンを hack/lib/etcd.sh から読む。どのファイルを
// どう読むかは、デフォルトの定義（dependencies.yaml）に書く（docs/decisions/0036-dynamic-capabilities.md の「外部注入」、#829）。
//
// build/dependencies.yaml は、同じ名前の依存に、バージョンを書いた行（version）と、そのバージョンを参照する場所（refPaths）が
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
	"regexp"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は登録の名前。ソースの定義の domain.DependencyRule.Reader に書く。
const Name = "kubernetes"

// Reader は port.DependencyReader の実装。New で作る。
type Reader struct {
	files func() []File
}

var _ port.DependencyReader = Reader{}

// New は、読むたびに files の返すファイルを順に読む Reader を返す。組み込みの読み方なら Files を、外の定義で置き換えられる
// ようにするなら、いまの定義を返す関数（definitions.CurrentWhole）を渡す。
func New(files func() []File) Reader { return Reader{files: files} }

// Read は port.DependencyReader を満たす。
func (r Reader) Read(_ context.Context, dir, name string) (domain.DependencyVersion, error) {
	if !filepath.IsAbs(dir) {
		return domain.DependencyVersion{}, fmt.Errorf("kubernetes dependency reader: directory %q: %w", dir, domain.ErrInvalidPath)
	}
	return r.ReadFiles(func(path string) ([]byte, error) {
		return os.ReadFile(filepath.Join(dir, filepath.FromSlash(path)))
	}, name)
}

// ReadFiles は、Read と同じく name のバージョンを、read で読んだファイル（依存元のソースコードの中の / 区切りのパス）から読む。
// ディレクトリに取り出していないソースコードを読むのに使う。read は、ないファイルには fs.ErrNotExist か domain.ErrNotFound を
// 包んだエラーを返す。
func (r Reader) ReadFiles(read func(path string) ([]byte, error), name string) (domain.DependencyVersion, error) {
	files := r.files()
	paths := make([]string, 0, len(files))
	for _, f := range files {
		paths = append(paths, f.Path)
		b, err := read(f.Path)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, domain.ErrNotFound) {
			continue
		}
		if err != nil {
			return domain.DependencyVersion{}, fmt.Errorf("kubernetes dependency reader: %w", err)
		}
		if version, line, ok := f.find(string(b), name); ok {
			return domain.DependencyVersion{Name: name, Version: version, File: f.Path, Line: line}, nil
		}
	}
	return domain.DependencyVersion{}, fmt.Errorf("kubernetes dependency reader: %q in %s: %w", name, strings.Join(paths, " or "), domain.ErrNotFound)
}

// findLine は、中身 content の行のうち pattern に最初に当たる行の、かっこの中のバージョンと行（1から数える）を返す。
func findLine(content string, pattern *regexp.Regexp) (version string, line int, ok bool) {
	for i, l := range strings.Split(content, "\n") {
		if m := pattern.FindStringSubmatch(l); m != nil {
			return m[1], i + 1, true
		}
	}
	return "", 0, false
}

// findItem は、build/dependencies.yaml の中身 content の「- name: <name>」の項目で、その項目の直下の version の値と行（1から数える）を返す。
// refPaths の中などの深い位置の version は読まない。
func findItem(content, name string) (version string, line int, ok bool) {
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
