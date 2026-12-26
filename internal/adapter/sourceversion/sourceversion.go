// Package sourceversion は、参照先のビルドに使う Go のバージョン（domain.GoVersionRules）と、Kubernetes のバージョン
// （domain.KubeVersionRules）の読み方の組み込みの定義を、同梱のファイル（goversion.yaml、kubeversion.yaml）で持つ
// （docs/decisions/0036-dynamic-capabilities.md の「外部注入」、#829）。
package sourceversion

import (
	_ "embed"
	"fmt"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/catalogpb"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	catalogv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/catalog/v1"
)

// goVersionYAML は、組み込みの定義（api/catalog/v1/goversion.proto の GoVersionCatalog を YAML で書いたもの）。
//
//go:embed goversion.yaml
var goVersionYAML []byte

// kubeVersionYAML は、組み込みの定義（api/catalog/v1/kubeversion.proto の KubeVersionCatalog を YAML で書いたもの）。
//
//go:embed kubeversion.yaml
var kubeVersionYAML []byte

// GoVersionKind は、Go のバージョンの読み方を外から置き換えるときの決まり（docs/decisions/0036-dynamic-capabilities.md の
// 「外部注入」）。外のファイルは、組み込みの読み方をまるごと置き換える。
func GoVersionKind() definitions.Kind[domain.GoVersionRules] {
	return definitions.Whole("go-version", GoVersionRules, LoadGoVersionRules)
}

// KubeVersionKind は、Kubernetes のバージョンの読み方を外から置き換えるときの決まり。
func KubeVersionKind() definitions.Kind[domain.KubeVersionRules] {
	return definitions.Whole("kubernetes-version", KubeVersionRules, LoadKubeVersionRules)
}

// GoVersionRules は、Go のバージョンの組み込みの決め方（goversion.yaml）を返す。呼ぶたびに新しい値を返す。
func GoVersionRules() domain.GoVersionRules {
	return builtin("goversion.yaml", goVersionYAML, LoadGoVersionRules)
}

// KubeVersionRules は、Kubernetes のバージョンの組み込みの読み方（kubeversion.yaml）を返す。呼ぶたびに新しい値を返す。
func KubeVersionRules() domain.KubeVersionRules {
	return builtin("kubeversion.yaml", kubeVersionYAML, LoadKubeVersionRules)
}

// builtin は、組み込みの定義 name の中身 b を load で読む。組み込みの定義が読めないのはプログラムのバグなので（テストで
// 確かめる）、そのときは panic する。
func builtin[T any](name string, b []byte, load func([]byte) (T, error)) T {
	v, err := load(b)
	if err != nil {
		panic(fmt.Sprintf("built-in definition (%s): %v", name, err))
	}
	return v
}

// LoadGoVersionRules は、GoVersionCatalog を YAML か JSON（protojson）で書いたファイルの中身を、読み方に直す。知らない項目と、
// domain.GoVersionRules の Validate を通らないものはエラーにする。
func LoadGoVersionRules(b []byte) (domain.GoVersionRules, error) {
	var c catalogv1.GoVersionCatalog
	if err := catalogpb.Unmarshal(b, &c); err != nil {
		return domain.GoVersionRules{}, fmt.Errorf("go version: %w", err)
	}
	var rules domain.GoVersionRules
	for _, f := range c.GetFiles() {
		rules.Files = append(rules.Files, domain.GoVersionFile{Path: f.GetPath(), Format: domain.GoVersionFormat(f.GetFormat())})
	}
	for _, r := range c.GetReplacements() {
		rules.Replacements = append(rules.Replacements, domain.GoReplacement{Before: r.GetBefore(), Use: r.GetUse(), Reason: r.GetReason()})
	}
	if err := rules.Validate(); err != nil {
		return domain.GoVersionRules{}, fmt.Errorf("go version: %w", err)
	}
	return rules, nil
}

// LoadKubeVersionRules は、KubeVersionCatalog を YAML か JSON（protojson）で書いたファイルの中身を、読み方に直す。知らない
// 項目と、domain.KubeVersionRules の Validate を通らないものはエラーにする。
func LoadKubeVersionRules(b []byte) (domain.KubeVersionRules, error) {
	var c catalogv1.KubeVersionCatalog
	if err := catalogpb.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("kubernetes version: %w", err)
	}
	rules := make(domain.KubeVersionRules, 0, len(c.GetRules()))
	for i, r := range c.GetRules() {
		pattern, err := catalogpb.Pattern(r.GetPattern())
		if err != nil {
			return nil, fmt.Errorf("kubernetes version: rules[%d] %q: %w", i, r.GetName(), err)
		}
		rules = append(rules, domain.KubeVersionRule{
			Name: r.GetName(), Reader: domain.KubeVersionReader(r.GetReader()), Path: r.GetPath(), Pattern: pattern,
		})
	}
	if err := rules.Validate(); err != nil {
		return nil, fmt.Errorf("kubernetes version: %w", err)
	}
	return rules, nil
}
