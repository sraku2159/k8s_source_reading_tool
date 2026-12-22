package kubernetes

import (
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 一覧に出す候補は、ビルドの計画と同じ変数を選ぶ。
func TestBuildCandidatesMatchPlan(t *testing.T) {
	cands := BuildCandidates()
	if err := domain.ValidateCandidates(cands); err != nil {
		t.Fatal(err)
	}
	scripts := []string{"no known way"}
	for _, v := range debugVariants {
		scripts = append(scripts, "x\n"+v.marker+"\ny")
	}
	for _, script := range scripts {
		var f domain.Facts
		f.Set("file:hack/lib/golang.sh", script)
		sel := domain.SelectCandidate(cands, f)
		vars, ok := debugVars(script)
		if ok != (sel.Chosen != nil) {
			t.Errorf("%q: chosen = %v, but debugVars found = %v", script, sel.Chosen, ok)
			continue
		}
		for _, v := range vars {
			if !strings.Contains(sel.Chosen.ID, "'"+v+"'") {
				t.Errorf("%q: chosen %q, want it to name %q", script, sel.Chosen.ID, v)
			}
		}
	}
}
