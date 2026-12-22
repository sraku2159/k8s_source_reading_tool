package etcd

import "github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"

// BuildCandidates は、使える機能の一覧に出す、デバッグ用のビルドの候補を返す。条件は Plan が使う Layouts と同じ。
func (d Definition) BuildCandidates() []domain.Candidate[domain.FeatureUse] {
	out := make([]domain.Candidate[domain.FeatureUse], len(d.Layouts))
	for i, l := range d.Layouts {
		dir := "リポジトリの直下"
		if l.Value.Dir != "" {
			dir = l.Value.Dir + "/"
		}
		out[i] = domain.Candidate[domain.FeatureUse]{ID: l.ID, When: l.When, Value: domain.FeatureUse{
			Description: dir + " のモジュールを go build でビルドします。",
		}}
	}
	return out
}
