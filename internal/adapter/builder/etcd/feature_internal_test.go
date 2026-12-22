package etcd

import (
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 一覧に出す候補は、buildScript が見るファイルを、同じ順に見る。
func TestBuildCandidatesMatchBuildScript(t *testing.T) {
	cands := BuildCandidates()
	if err := domain.ValidateCandidates(cands); err != nil {
		t.Fatal(err)
	}
	rest := buildScript
	for _, c := range cands {
		_, file := c.When[0].Fact.Split()
		_, after, ok := strings.Cut(rest, "if [ -f "+file+" ]")
		if !ok {
			t.Fatalf("buildScript does not check %s in the order of the candidates", file)
		}
		rest = after
	}
	if strings.Contains(rest, "[ -f ") {
		t.Error("buildScript checks more files than the candidates")
	}
}
