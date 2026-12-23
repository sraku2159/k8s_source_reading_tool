package process_test

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/process"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// TestReadyCandidates は、--secure-port のないバージョンでも、別のポートの予備の URL があれば準備を確かめられるとすることと、
// 起動オプションを調べられなければ、どちらとも決めないことを確かめる。
func TestReadyCandidates(t *testing.T) {
	const ready, plain = "https://127.0.0.1:10257/healthz", "http://127.0.0.1:10252/healthz"
	def := domain.ComponentDefinition{Name: "kube-controller-manager", Args: []string{"--secure-port=10257"}, ReadyURL: ready}
	facts := func(set func(*domain.Facts)) domain.Facts {
		var f domain.Facts
		f.Set(domain.FactGoVersion, "go1.8.7")
		set(&f)
		return f
	}
	has := facts(func(f *domain.Facts) { f.Set("flag:--secure-port", "") })
	lacks := facts(func(f *domain.Facts) { f.SetAbsent("flag:--secure-port") })
	unknown := facts(func(f *domain.Facts) { f.SetUnknown("flag:--secure-port", "the binary does not run") })
	for name, c := range map[string]struct {
		fallbacks []string
		facts     domain.Facts
		want      string
	}{
		"new version":                    {[]string{plain}, has, "http-get"},
		"old version":                    {[]string{plain}, lacks, "http-get-other-port"},
		"old version, only another path": {[]string{"https://127.0.0.1:10257/livez"}, lacks, ""},
		"unreadable help":                {[]string{plain}, unknown, ""},
	} {
		t.Run(name, func(t *testing.T) {
			d := def
			d.ReadyFallbackURLs = c.fallbacks
			got := ""
			if s := domain.SelectCandidate(process.ReadyCandidates(d).Candidates, c.facts); s.Chosen != nil {
				got = s.Chosen.ID
			}
			if got != c.want {
				t.Errorf("chose %q, want %q", got, c.want)
			}
		})
	}
}
