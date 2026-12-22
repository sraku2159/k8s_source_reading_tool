package kubernetes

import (
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// BuildCandidates は、使える機能の一覧に出す、デバッグ用のビルドの候補を返す。条件は Plan が使う DebugVariants と同じ。
func (d Definition) BuildCandidates() []domain.Candidate[domain.FeatureUse] {
	out := make([]domain.Candidate[domain.FeatureUse], len(d.DebugVariants))
	for i, v := range d.DebugVariants {
		vars := make([]string, len(v.Value))
		for j, kv := range v.Value {
			vars[j] = "'" + kv + "'"
		}
		out[i] = domain.Candidate[domain.FeatureUse]{ID: v.ID, When: v.When, Value: domain.FeatureUse{
			Description: "make に " + strings.Join(vars, " ") + " を渡して、デバッグ情報を残します。",
		}}
	}
	return out
}
