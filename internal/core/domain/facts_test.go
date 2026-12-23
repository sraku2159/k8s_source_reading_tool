package domain_test

import (
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestFactKeySplit(t *testing.T) {
	for _, tc := range []struct {
		key     domain.FactKey
		kind    domain.FactKind
		subject string
	}{
		{domain.FactGoVersion, domain.FactGo, "version"},
		{domain.NewFactKey(domain.FactFlag, "--storage-backend"), domain.FactFlag, "--storage-backend"},
		{"dwarf-field:runtime.g#parentGoid", domain.FactDWARFField, "runtime.g#parentGoid"},
		{"api:", domain.FactAPI, ""},
		{"api", domain.FactAPI, ""},
		{"", "", ""},
	} {
		if kind, subject := tc.key.Split(); kind != tc.kind || subject != tc.subject {
			t.Errorf("%q.Split() = %q, %q, want %q, %q", tc.key, kind, subject, tc.kind, tc.subject)
		}
	}
}

func TestCandidateFactKeys(t *testing.T) {
	cands := []domain.Candidate[int]{
		{ID: "a", When: []domain.Condition{{Fact: "go:version", Op: domain.OpPresent}, {Fact: "api:v1", Op: domain.OpPresent}}},
		{ID: "b", When: []domain.Condition{{Fact: "api:v1", Op: domain.OpAbsent}, {Fact: "flag:--port", Op: domain.OpPresent}}},
		{ID: "c"},
	}
	if got, want := domain.CandidateFactKeys(cands), []domain.FactKey{"go:version", "api:v1", "flag:--port"}; !slices.Equal(got, want) {
		t.Errorf("CandidateFactKeys = %q, want %q", got, want)
	}
	if got := domain.CandidateFactKeys[int](nil); len(got) != 0 {
		t.Errorf("CandidateFactKeys(nil) = %q, want nothing", got)
	}
}

func TestFactsMerge(t *testing.T) {
	var a, b domain.Facts
	a.Set("flag:--port", "old")
	a.SetAbsent("api:v1")
	a.SetUnknownError("go:version", &domain.UnknownError{Cause: domain.UnknownNotBuilt, Err: errors.New("not built")})
	b.SetAbsent("flag:--port")
	b.Set("go:version", "go1.12.5")
	got := a.Merge(b)
	type fact struct {
		state  domain.FactState
		detail string
	}
	want := map[domain.FactKey]fact{
		"flag:--port": {domain.FactAbsent, ""},
		"api:v1":      {domain.FactAbsent, ""},
		"go:version":  {domain.FactPresent, "go1.12.5"},
	}
	have := map[domain.FactKey]fact{}
	for _, k := range got.Keys() {
		state, detail := got.State(k)
		have[k] = fact{state, detail}
	}
	if !reflect.DeepEqual(have, want) {
		t.Errorf("Merge = %v, want %v", have, want)
	}
	if v, ok := a.Get("flag:--port"); !ok || v != "old" {
		t.Errorf("Merge changed its receiver: flag:--port = %q, %v", v, ok)
	}
	if cause := a.Merge(domain.Facts{}).UnknownCause("go:version"); cause != domain.UnknownNotBuilt {
		t.Errorf("cause after Merge = %q, want %q", cause, domain.UnknownNotBuilt)
	}
	if state, reason := a.Merge(domain.Facts{}).State("go:version"); state != domain.FactUnknown || reason != "not built" {
		t.Errorf("Merge dropped the reason: %s %q", state, reason)
	}
}
