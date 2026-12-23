package kubernetes_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objecttypesource/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 送信は、discovery と、テンプレートと項目の説明を作る OpenAPI の文書があるときだけ「使える」にする。文書は v3 を先に使う。
func TestFeatureCandidates(t *testing.T) {
	c := kubernetes.FeatureCandidates("kube-apiserver", "kube-apiserver")
	for name, tc := range map[string]struct {
		present, absent []domain.FactKey
		candidate       string
		state           domain.FeatureState
	}{
		"v1.36":            {[]domain.FactKey{"api:v1", "openapi:v3", "openapi:v2"}, nil, "openapi-v3", domain.FeatureUsable},
		"v1.20":            {[]domain.FactKey{"api:v1", "openapi:v2"}, []domain.FactKey{"openapi:v3"}, "openapi-v2", domain.FeatureUsable},
		"v1.9":             {[]domain.FactKey{"api:v1", "openapi:swagger.json"}, []domain.FactKey{"openapi:v3", "openapi:v2"}, "swagger-json", domain.FeatureUsable},
		"no document":      {[]domain.FactKey{"api:v1"}, []domain.FactKey{"openapi:v3", "openapi:v2", "openapi:swagger.json"}, "openapi-v3", domain.FeatureUnusable},
		"no discovery":     {[]domain.FactKey{"openapi:v2"}, []domain.FactKey{"api:v1", "openapi:v3", "openapi:swagger.json"}, "openapi-v2", domain.FeatureUnusable},
		"nothing was read": {nil, nil, "openapi-v3", domain.FeatureUndetermined},
	} {
		t.Run(name, func(t *testing.T) {
			var facts domain.Facts
			for _, k := range tc.present {
				facts.Set(k, "")
			}
			for _, k := range tc.absent {
				facts.SetAbsent(k)
			}
			if got := c.Decide(facts); got.State != tc.state || got.Candidate != tc.candidate {
				t.Errorf("Decide = %s with %q (missing %v), want %s with %q", got.State, got.Candidate, got.Missing, tc.state, tc.candidate)
			}
		})
	}
}
