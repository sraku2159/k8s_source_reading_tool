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
		description := dir + " のモジュールを go build でビルドします。"
		if l.Value.Modules == ModulesGopath {
			description = l.Value.GopathSrc + "/ を GOPATH の src に見せて、" + dir + " のパッケージを go build でビルドします。" +
				"Go 1.9 以前では、先に、共有の Go を書き換えないように、標準ライブラリをこのソース専用の場所にビルドします。"
		}
		out[i] = domain.Candidate[domain.FeatureUse]{ID: l.ID, When: l.When, Value: domain.FeatureUse{
			Description: description,
		}}
	}
	return out
}
