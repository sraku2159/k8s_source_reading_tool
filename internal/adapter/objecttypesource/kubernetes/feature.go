package kubernetes

import "github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"

// FeatureCandidates は、コンポーネント name にオブジェクトを送る候補を返す。送る先は target だけで、
// ほかのコンポーネントには関係のない機能にする。送信のページのテンプレートと項目の説明は OpenAPI の文書から作るので
// （openapi.go）、読める文書の形ごとに候補を分ける。
func FeatureCandidates(name, target domain.ComponentName) domain.FeatureCandidates {
	if name != target {
		return domain.FeatureCandidates{Feature: domain.FeatureSubmit, NotApplicable: true}
	}
	present := func(k domain.FactKey) domain.Condition { return domain.Condition{Fact: k, Op: domain.OpPresent} }
	discovery := present(domain.NewFactKey(domain.FactAPI, "v1"))
	const kinds = "動いているクラスタの discovery で、送れるオブジェクトの種類を調べます。"
	return domain.FeatureCandidates{Feature: domain.FeatureSubmit, Candidates: []domain.Candidate[domain.FeatureUse]{
		{ID: "openapi-v3", When: []domain.Condition{discovery, present(domain.NewFactKey(domain.FactOpenAPI, "v3"))},
			Value: domain.FeatureUse{Description: kinds + "テンプレートと項目の説明は /openapi/v3 から作り、なければ /openapi/v2 から作ります。"}},
		{ID: "openapi-v2", When: []domain.Condition{discovery, present(domain.NewFactKey(domain.FactOpenAPI, "v2"))},
			Value: domain.FeatureUse{Description: kinds + "このクラスタには /openapi/v3 がないので、テンプレートと項目の説明は /openapi/v2 から作ります。"}},
		{ID: "swagger-json", When: []domain.Condition{discovery, present(domain.NewFactKey(domain.FactOpenAPI, "swagger.json"))},
			Value: domain.FeatureUse{Description: kinds + "このクラスタには /openapi/v3 も /openapi/v2 もないので、テンプレートと項目の説明は /swagger.json から作ります。"}},
	}}
}
