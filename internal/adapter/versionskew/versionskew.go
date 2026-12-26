// Package versionskew は、コンポーネントのバージョンの組み合わせの公式の範囲（domain.SkewPolicy）の組み込みの定義を、同梱のファイル
// （versionskew.yaml）で持つ（docs/decisions/0036-dynamic-capabilities.md の「skew の通知」、#841）。
package versionskew

import (
	_ "embed"
	"fmt"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/catalogpb"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	catalogv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/catalog/v1"
)

// builtinYAML は、組み込みの定義（api/catalog/v1/versionskew.proto の VersionSkewCatalog を YAML で書いたもの）。
//
//go:embed versionskew.yaml
var builtinYAML []byte

// Kind は、範囲を外から置き換えるときの決まり（docs/decisions/0036-dynamic-capabilities.md の「外部注入」）。外のファイルは、
// 組み込みの範囲をまるごと置き換える。
func Kind() definitions.Kind[domain.SkewPolicy] {
	return definitions.Whole("version-skew", Builtin, Load)
}

// Builtin は、組み込みの範囲（versionskew.yaml）を返す。呼ぶたびに新しい値を返す。組み込みの定義が読めないのはプログラムの
// エラーなので（テストで確かめる）、そのときは panic する。
func Builtin() domain.SkewPolicy {
	p, err := Load(builtinYAML)
	if err != nil {
		panic(fmt.Sprintf("built-in version skew policy (versionskew.yaml): %v", err))
	}
	return p
}

// Load は、VersionSkewCatalog を YAML か JSON（protojson）で書いたファイルの中身を、範囲に直す。知らない項目と、
// domain.SkewPolicy の Validate を通らないものはエラーにする。
func Load(b []byte) (domain.SkewPolicy, error) {
	var c catalogv1.VersionSkewCatalog
	if err := catalogpb.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("version skew: %w", err)
	}
	policy := make(domain.SkewPolicy, 0, len(c.GetRules()))
	for i, r := range c.GetRules() {
		rule := domain.SkewRule{Component: domain.ComponentName(r.GetComponent()), Reference: domain.ComponentName(r.GetReference())}
		for j, l := range r.GetLimits() {
			limit, err := loadLimit(l)
			if err != nil {
				return nil, fmt.Errorf("version skew: rules[%d]: limits[%d]: %w", i, j, err)
			}
			rule.Limits = append(rule.Limits, limit)
		}
		policy = append(policy, rule)
	}
	if err := policy.Validate(); err != nil {
		return nil, fmt.Errorf("version skew: %w", err)
	}
	return policy, nil
}

func loadLimit(l *catalogv1.VersionSkewLimit) (domain.SkewLimit, error) {
	limit := domain.SkewLimit{MaxNewer: int(l.GetMaxNewer()), MaxOlder: int(l.GetMaxOlder())}
	if l.GetBelow() == "" {
		return limit, nil
	}
	below, err := domain.ParseKubeVersion(l.GetBelow())
	if err != nil {
		return domain.SkewLimit{}, fmt.Errorf("below: %w", err)
	}
	limit.Below = below
	return limit, nil
}
