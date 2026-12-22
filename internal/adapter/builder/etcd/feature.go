package etcd

import "github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"

// BuildCandidates は、使える機能の一覧に出す、デバッグ用のビルドの候補を返す。分け方は buildScript と同じにする。
func BuildCandidates() []domain.Candidate[domain.FeatureUse] {
	moduleIn := func(id, file, description string) domain.Candidate[domain.FeatureUse] {
		return domain.Candidate[domain.FeatureUse]{
			ID:    id,
			When:  []domain.Condition{{Fact: domain.NewFactKey(domain.FactFile, file), Op: domain.OpPresent}},
			Value: domain.FeatureUse{Description: description},
		}
	}
	return []domain.Candidate[domain.FeatureUse]{
		moduleIn("server-module", "server/go.mod", "server/ のモジュールを go build でビルドします。"),
		moduleIn("root-module", "go.mod", "リポジトリの直下のモジュールを go build でビルドします。"),
	}
}
