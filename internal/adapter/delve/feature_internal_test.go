package delve

import (
	"fmt"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 一覧に出す候補は、バイナリを追うときと同じ Delve を選ぶ。
func TestFeatureCandidatesMatchDelveFor(t *testing.T) {
	def := Builtin()
	cands := def.FeatureCandidates()
	if err := domain.ValidateCandidates(cands); err != nil {
		t.Fatal(err)
	}
	for minor := 6; minor <= 30; minor++ {
		for _, form := range []string{"go1.%d", "go1.%d.3", "go1.%drc1", "go1.%d.3 X:nodwarf5"} {
			goVersion := fmt.Sprintf(form, minor)
			var f domain.Facts
			f.Set(domain.FactGoVersion, goVersion)
			var got string
			if sel := domain.SelectCandidate(cands, f); sel.Chosen != nil {
				got = sel.Chosen.ID
			}
			if want, _ := def.VersionFor(goVersion); got != want {
				t.Errorf("%s: candidate %q, want %q", goVersion, got, want)
			}
		}
	}
}
