package domain_test

import (
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func use(id string, nonDefault []string, wants []domain.Condition, when ...domain.Condition) domain.Candidate[domain.FeatureUse] {
	return domain.Candidate[domain.FeatureUse]{ID: id, When: when, Value: domain.FeatureUse{Description: "use " + id, NonDefault: nonDefault, Wants: wants}}
}

func present(k domain.FactKey) domain.Condition {
	return domain.Condition{Fact: k, Op: domain.OpPresent}
}

func TestFeatureCandidatesDecide(t *testing.T) {
	facts := func(set func(*domain.Facts)) domain.Facts {
		var f domain.Facts
		set(&f)
		return f
	}
	goIs := func(v string) func(*domain.Facts) {
		return func(f *domain.Facts) { f.Set(domain.FactGoVersion, v) }
	}
	delve := []domain.Candidate[domain.FeatureUse]{
		use("new", nil, nil, domain.Condition{Fact: domain.FactGoVersion, Op: domain.OpGoAtLeast, Value: "1.25"}),
		use("old", nil, nil, domain.Condition{Fact: domain.FactGoVersion, Op: domain.OpGoAtLeast, Value: "1.20"}, domain.Condition{Fact: domain.FactGoVersion, Op: domain.OpGoBelow, Value: "1.25"}),
	}
	for name, tc := range map[string]struct {
		in      domain.FeatureCandidates
		facts   domain.Facts
		state   domain.FeatureState
		id      string
		missing []domain.FactKey
	}{
		"the first candidate that fits":         {domain.FeatureCandidates{Candidates: delve}, facts(goIs("go1.22.1")), domain.FeatureUsable, "old", nil},
		"too old, so the oldest is the nearest": {domain.FeatureCandidates{Candidates: delve}, facts(goIs("go1.9")), domain.FeatureUnusable, "old", []domain.FactKey{domain.FactGoVersion}},
		"not checked":                           {domain.FeatureCandidates{Candidates: delve}, domain.Facts{}, domain.FeatureUndetermined, "new", []domain.FactKey{domain.FactGoVersion}},
		"unknown": {domain.FeatureCandidates{Candidates: delve}, facts(func(f *domain.Facts) { f.SetUnknown(domain.FactGoVersion, "not built") }),
			domain.FeatureUndetermined, "new", []domain.FactKey{domain.FactGoVersion}},
		"non-default settings": {domain.FeatureCandidates{Candidates: []domain.Candidate[domain.FeatureUse]{use("etcd3", []string{"--storage-backend=etcd3"}, nil)}},
			domain.Facts{}, domain.FeatureUsableNonDefault, "etcd3", nil},
		"a want that does not hold": {domain.FeatureCandidates{Candidates: []domain.Candidate[domain.FeatureUse]{
			use("probes", nil, []domain.Condition{{Fact: domain.FactProbesUnplaced, Op: domain.OpAbsent}}, present(domain.FactProbesPlaced))}},
			facts(func(f *domain.Facts) { f.Set(domain.FactProbesPlaced, "a"); f.Set(domain.FactProbesUnplaced, "b c") }),
			domain.FeatureUsable, "probes", []domain.FactKey{domain.FactProbesUnplaced}},
		// 1つの候補は確かに外れ、もう1つは分からないなら、まだ分からない。理由は分からないほうの候補から出す。
		"one candidate is ruled out, another is unknown": {domain.FeatureCandidates{Candidates: []domain.Candidate[domain.FeatureUse]{
			use("server", nil, nil, present("file:server/go.mod")), use("api", nil, nil, present("api:v1"), present("api:v2"))}},
			facts(func(f *domain.Facts) { f.SetAbsent("file:server/go.mod"); f.SetUnknown("api:v1", "down") }),
			domain.FeatureUndetermined, "api", []domain.FactKey{"api:v1", "api:v2"}},
		// 前の候補の事実を調べられなければ、あとの候補が成り立っても、どちらを使うか決まらない。
		"an earlier candidate is unknown": {domain.FeatureCandidates{Candidates: []domain.Candidate[domain.FeatureUse]{
			use("workspace", nil, nil, present("file:go.work")), use("other", nil, nil)}},
			facts(func(f *domain.Facts) { f.SetUnknown("file:go.work", "permission denied") }),
			domain.FeatureUndetermined, "workspace", []domain.FactKey{"file:go.work"}},
		// 非推奨の起動オプションは --help に出ないので、ないだけでは使えないとしない。
		"a flag missing from --help": {domain.FeatureCandidates{Candidates: []domain.Candidate[domain.FeatureUse]{use("args", nil, nil, present("flag:--port"))}},
			facts(func(f *domain.Facts) { f.SetAbsent("flag:--port") }), domain.FeatureUndetermined, "args", []domain.FactKey{"flag:--port"}},
		"no candidates":  {domain.FeatureCandidates{}, domain.Facts{}, domain.FeatureUndetermined, "", nil},
		"not applicable": {domain.FeatureCandidates{NotApplicable: true, Candidates: delve}, domain.Facts{}, domain.FeatureNotApplicable, "", nil},
	} {
		t.Run(name, func(t *testing.T) {
			tc.in.Feature = domain.FeatureDelve
			got := tc.in.Decide(tc.facts)
			var missing []domain.FactKey
			for _, m := range got.Missing {
				missing = append(missing, m.Condition.Fact)
			}
			if got.Feature != domain.FeatureDelve || got.State != tc.state || got.Candidate != tc.id || !slices.Equal(missing, tc.missing) {
				t.Errorf("Decide = %s %s %q missing %q, want %s %q missing %q", got.Feature, got.State, got.Candidate, missing, tc.state, tc.id, tc.missing)
			}
			if tc.id != "" && got.Use.Description != "use "+tc.id {
				t.Errorf("Use = %+v, want the one of %q", got.Use, tc.id)
			}
		})
	}
}

func TestFeatureCandidatesFactKeys(t *testing.T) {
	c := domain.FeatureCandidates{Candidates: []domain.Candidate[domain.FeatureUse]{
		use("a", nil, []domain.Condition{present("file:b"), present("file:a")}, present("file:a")),
	}}
	if got, want := c.FactKeys(), []domain.FactKey{"file:a", "file:b"}; !slices.Equal(got, want) {
		t.Errorf("FactKeys = %q, want %q", got, want)
	}
}
