package docsformat

import (
	"fmt"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// FeatureCandidates は、公式ドキュメントの読み方 docs（ブランチは表の書き方のまま出す）で docs を探す候補を返す。
func FeatureCandidates(docs domain.DocsFormat) domain.FeatureCandidates {
	layouts := make([]string, len(docs.Layouts))
	for i, l := range docs.Layouts {
		layouts[i] = fmt.Sprintf("%s（%s の書き方）", l.PagesDir, l.Syntax)
	}
	return domain.FeatureCandidates{Feature: domain.FeatureUsage, Candidates: []domain.Candidate[domain.FeatureUse]{{
		ID:   "website",
		When: []domain.Condition{{Fact: domain.FactKubeVersion, Op: domain.OpPresent}},
		Value: domain.FeatureUse{Description: "公式ドキュメントのブランチ " + strings.Join(docs.Branches, "、") + " を順に探します。ページは " +
			strings.Join(layouts, "、") + "の順に探し、先に見つかったほうを読みます。"},
	}}}
}
