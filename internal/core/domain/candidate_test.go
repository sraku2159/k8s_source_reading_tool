package domain_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// storageFacts は、kube-apiserver の --help から集めた事実の例（v1.5.0 の「Options: 'etcd2' (default), 'etcd3'」）。
func storageFacts() domain.Facts {
	var f domain.Facts
	f.Set("flag:--storage-backend", "The storage backend for persistence. Options: 'etcd2' (default), 'etcd3'.")
	f.Set("go:version", "go1.7.4")
	f.SetAbsent("file:server/go.mod")
	f.SetUnknown("api:coordination.k8s.io/v1", "the cluster is not running")
	return f
}

func TestSelectCandidate(t *testing.T) {
	cands := []domain.Candidate[string]{
		{ID: "etcd3-default", When: []domain.Condition{{Fact: "flag:--storage-backend", Op: domain.OpMatches, Value: `'etcd3' \(default\)`}}, Value: ""},
		{ID: "etcd3-added", When: []domain.Condition{{Fact: "flag:--storage-backend", Op: domain.OpContains, Value: "'etcd3'"}}, Value: "--storage-backend=etcd3"},
		{ID: "etcd2-only", When: []domain.Condition{{Fact: "flag:--storage-backend", Op: domain.OpAbsent}}, Value: "etcd2"},
	}
	if err := domain.ValidateCandidates(cands); err != nil {
		t.Fatal(err)
	}
	s := domain.SelectCandidate(cands, storageFacts())
	if s.Chosen == nil || s.Chosen.ID != "etcd3-added" {
		t.Fatalf("Chosen = %+v, want etcd3-added", s.Chosen)
	}
	if s.Reason() != "" {
		t.Errorf("Reason = %q, want empty", s.Reason())
	}

	var old domain.Facts
	old.SetAbsent("flag:--storage-backend")
	if s := domain.SelectCandidate(cands, old); s.Chosen == nil || s.Chosen.ID != "etcd2-only" {
		t.Errorf("Chosen = %+v, want etcd2-only", s.Chosen)
	}
}

func TestSelectCandidateWithoutMatchReportsTheNearest(t *testing.T) {
	cands := []domain.Candidate[int]{
		{ID: "lease", When: []domain.Condition{
			{Fact: "flag-default:--leader-elect-resource-lock", Op: domain.OpEquals, Value: "leases"},
			{Fact: "api:coordination.k8s.io/v1", Op: domain.OpPresent},
		}},
		{ID: "module", When: []domain.Condition{{Fact: "file:server/go.mod", Op: domain.OpPresent}}},
	}
	f := storageFacts()
	f.Set("flag-default:--leader-elect-resource-lock", "leases")
	s := domain.SelectCandidate(cands, f)
	if s.Chosen != nil {
		t.Fatalf("Chosen = %+v, want nil", s.Chosen)
	}
	if s.Nearest == nil || s.Nearest.ID != "lease" {
		t.Fatalf("Nearest = %+v, want lease (one missing condition, written first)", s.Nearest)
	}
	if len(s.Missing) != 1 || s.Missing[0].State != domain.FactUnknown {
		t.Fatalf("Missing = %+v, want the unknown API", s.Missing)
	}
	for _, want := range []string{`"lease"`, "api:coordination.k8s.io/v1 could not be checked: the cluster is not running"} {
		if !strings.Contains(s.Reason(), want) {
			t.Errorf("Reason = %q, want it to contain %q", s.Reason(), want)
		}
	}
	if s := domain.SelectCandidate[int](nil, f); s.Chosen != nil || s.Nearest != nil || s.Reason() != "" {
		t.Errorf("SelectCandidate(nil) = %+v, want nothing", s)
	}
}

func TestSelectCandidateWithoutConditions(t *testing.T) {
	cands := []domain.Candidate[string]{{ID: "default", Value: "x"}}
	if s := domain.SelectCandidate(cands, domain.Facts{}); s.Chosen == nil || s.Chosen.Value != "x" {
		t.Errorf("Chosen = %+v, want default", s.Chosen)
	}
}

func TestConditionCheck(t *testing.T) {
	f := storageFacts()
	for _, tc := range []struct {
		cond  domain.Condition
		holds bool
		state domain.FactState
	}{
		{domain.Condition{Fact: "go:version", Op: domain.OpPresent}, true, domain.FactPresent},
		{domain.Condition{Fact: "go:version", Op: domain.OpEquals, Value: "go1.7.4"}, true, domain.FactPresent},
		{domain.Condition{Fact: "go:version", Op: domain.OpGoAtLeast, Value: "go1.7"}, true, domain.FactPresent},
		{domain.Condition{Fact: "go:version", Op: domain.OpGoAtLeast, Value: "go1.17"}, false, domain.FactPresent},
		{domain.Condition{Fact: "go:version", Op: domain.OpGoBelow, Value: "go1.17"}, true, domain.FactPresent},
		{domain.Condition{Fact: "file:server/go.mod", Op: domain.OpAbsent}, true, domain.FactAbsent},
		{domain.Condition{Fact: "file:server/go.mod", Op: domain.OpPresent}, false, domain.FactAbsent},
		// 調べていない事実と分からない事実は、「ない」とはみなさない。
		{domain.Condition{Fact: "file:go.mod", Op: domain.OpAbsent}, false, domain.FactNotChecked},
		{domain.Condition{Fact: "api:coordination.k8s.io/v1", Op: domain.OpAbsent}, false, domain.FactUnknown},
	} {
		r := tc.cond.Check(f)
		if r.Holds != tc.holds || r.State != tc.state {
			t.Errorf("%s: Holds, State = %v, %v, want %v, %v", tc.cond, r.Holds, r.State, tc.holds, tc.state)
		}
		if (r.Reason() == "") != tc.holds {
			t.Errorf("%s: Reason = %q", tc.cond, r.Reason())
		}
	}
}

func TestFactsSetReplacesTheState(t *testing.T) {
	var f domain.Facts
	f.SetUnknown("file:go.mod", "could not read")
	f.Set("file:go.mod", "")
	if r := (domain.Condition{Fact: "file:go.mod", Op: domain.OpPresent}).Check(f); !r.Holds {
		t.Errorf("Check after Set = %+v, want present", r)
	}
	f.SetAbsent("file:go.mod")
	if _, ok := f.Get("file:go.mod"); ok {
		t.Error("Get after SetAbsent returned ok")
	}
}

func TestValidateCandidates(t *testing.T) {
	ok := domain.Condition{Fact: "go:version", Op: domain.OpPresent}
	valid := []domain.Candidate[int]{{ID: "a", When: []domain.Condition{ok, {Fact: "go:version", Op: domain.OpGoAtLeast, Value: "go1.17"}, {Fact: "go:version", Op: domain.OpGoBelow, Value: "1.21"}}}}
	if err := domain.ValidateCandidates(valid); err != nil {
		t.Errorf("ValidateCandidates(valid) = %v", err)
	}
	for _, tc := range []struct {
		name  string
		cands []domain.Candidate[int]
	}{
		{"no ID", []domain.Candidate[int]{{When: []domain.Condition{ok}}}},
		{"duplicate ID", []domain.Candidate[int]{{ID: "a"}, {ID: "a"}}},
		{"no fact", []domain.Candidate[int]{{ID: "a", When: []domain.Condition{{Op: domain.OpPresent}}}}},
		{"unknown operator", []domain.Candidate[int]{{ID: "a", When: []domain.Condition{{Fact: "x", Op: "newer"}}}}},
		{"value on present", []domain.Candidate[int]{{ID: "a", When: []domain.Condition{{Fact: "x", Op: domain.OpPresent, Value: "y"}}}}},
		{"bad pattern", []domain.Candidate[int]{{ID: "a", When: []domain.Condition{{Fact: "x", Op: domain.OpMatches, Value: "("}}}}},
		{"long pattern", []domain.Candidate[int]{{ID: "a", When: []domain.Condition{{Fact: "x", Op: domain.OpMatches, Value: strings.Repeat("a", 513)}}}}},
		{"bad Go version", []domain.Candidate[int]{{ID: "a", When: []domain.Condition{{Fact: "x", Op: domain.OpGoAtLeast, Value: "1.x"}}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := domain.ValidateCandidates(tc.cands); !errors.Is(err, domain.ErrInvalidArgument) {
				t.Errorf("ValidateCandidates = %v, want ErrInvalidArgument", err)
			}
		})
	}
}

// ファイルの中身は、理由の文に出さない。
func TestReasonOmitsFileContents(t *testing.T) {
	var f domain.Facts
	f.Set("file:hack/lib/golang.sh", "#!/usr/bin/env bash\n")
	got := domain.Condition{Fact: "file:hack/lib/golang.sh", Op: domain.OpContains, Value: "DBG"}.Check(f).Reason()
	if want := `needs file:hack/lib/golang.sh contains "DBG", but it does not hold for file:hack/lib/golang.sh`; got != want {
		t.Errorf("Reason = %q, want %q", got, want)
	}
}
