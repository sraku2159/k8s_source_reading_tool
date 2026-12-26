// Package catalogpb は、定義のファイル（api/catalog/v1）の共通の部品を、domain の型に直す。種類ごとの定義の読み手
// （componentcatalog、sourcecatalog など）が使う。
package catalogpb

import (
	"fmt"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	catalogv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/catalog/v1"
)

// Conditions は、候補の条件（api/catalog/v1/candidate.proto の Condition）を domain.Condition に直す。形の正しくない
// 条件（知らない比べ方、長すぎる正規表現など）は、何番目の条件かと一緒にエラーにする。空なら nil を返す。
func Conditions(ps []*catalogv1.Condition) ([]domain.Condition, error) {
	if len(ps) == 0 {
		return nil, nil
	}
	out := make([]domain.Condition, len(ps))
	for i, p := range ps {
		c := domain.Condition{Fact: domain.FactKey(p.GetFact()), Op: domain.ConditionOp(p.GetOp()), Value: p.GetValue()}
		if err := c.Validate(); err != nil {
			return nil, fmt.Errorf("conditions[%d]: %w", i, err)
		}
		out[i] = c
	}
	return out, nil
}
