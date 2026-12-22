// Package kubernetes は port.DependencyReader の実装。Kubernetes のソースコードの build/dependencies.yaml から
// 依存のバージョンを読む。このファイルがない v1.15 以前では、etcd のバージョンを hack/lib/etcd.sh から読む（files）。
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
	"regexp"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は登録の名前。ソースの定義の domain.DependencyRule.Reader に書く。
const Name = "kubernetes"

// dependencyFile は、依存の情報のファイルと、その読み方。
type dependencyFile struct {
	// path は、依存元のソースコードのディレクトリからの相対パス（/ 区切り）。
	path string
	// find は、中身 content から name のバージョンと、それを書いた行（1から数える）を返す。
	find func(content, name string) (version string, line int, ok bool)
}

// files は、依存の情報のファイルを、読む順に並べた表。最初に name のバージョンが見つかったファイルを使う。
// 参照先の書き方が増えたら、ここに1行足す（docs/decisions/0035-version-differences.md）。
var files = []dependencyFile{
	// v1.16 以降。
	{path: "build/dependencies.yaml", find: findItem},
	// v1.15 以前。etcd だけを書く
	// （https://github.com/kubernetes/kubernetes/blob/v1.15.0/hack/lib/etcd.sh?plain=1#L19）。
	{path: "hack/lib/etcd.sh", find: findEtcdDefault},
}

// Reader は port.DependencyReader の実装。files のファイルを順に読む。
type Reader struct{}

var _ port.DependencyReader = Reader{}

// Read は port.DependencyReader を満たす。
func (Reader) Read(_ context.Context, dir, name string) (domain.DependencyVersion, error) {
	if !filepath.IsAbs(dir) {
		return domain.DependencyVersion{}, fmt.Errorf("kubernetes dependency reader: directory %q: %w", dir, domain.ErrInvalidPath)
	}
	paths := make([]string, 0, len(files))
	for _, f := range files {
		paths = append(paths, f.path)
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(f.path)))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return domain.DependencyVersion{}, fmt.Errorf("kubernetes dependency reader: %w", err)
		}
		if version, line, ok := f.find(string(b), name); ok {
			return domain.DependencyVersion{Name: name, Version: version, File: f.path, Line: line}, nil
		}
	}
	return domain.DependencyVersion{}, fmt.Errorf("kubernetes dependency reader: %q in %s: %w", name, strings.Join(paths, " or "), domain.ErrNotFound)
}

// etcdDefault は、hack/lib/etcd.sh の「ETCD_VERSION=${ETCD_VERSION:-3.3.10}」の行。デフォルトのバージョンを取り出す。
var etcdDefault = regexp.MustCompile(`^ETCD_VERSION=\$\{ETCD_VERSION:-([0-9][0-9A-Za-z.-]*)\}`)

// findEtcdDefault は、hack/lib/etcd.sh の中身 content から、etcd のデフォルトのバージョンと行を返す。name が etcd でなければ
// 見つからないとする。
func findEtcdDefault(content, name string) (version string, line int, ok bool) {
	if name != "etcd" {
		return "", 0, false
	}
	for i, l := range strings.Split(content, "\n") {
		if m := etcdDefault.FindStringSubmatch(l); m != nil {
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
