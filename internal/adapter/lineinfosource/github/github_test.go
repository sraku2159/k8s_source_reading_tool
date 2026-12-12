package github_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/lineinfosource/github"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

const (
	testToken  = "ghp_kaidokuTestTokenDoNotLeak"
	testCommit = "0123456789abcdef0123456789abcdef01234567"
	testFile   = "pkg/controller/deployment/sync.go"
)

var testSource = domain.ResolvedSource{Commit: testCommit, RemoteURL: "https://github.com/kubernetes/kubernetes"}

// prNode は偽のサーバーが返す associatedPullRequests の1件。
type prNode struct {
	Number   int     `json:"number"`
	Title    string  `json:"title"`
	URL      string  `json:"url"`
	State    string  `json:"state"`
	MergedAt *string `json:"mergedAt"`
	Body     string  `json:"body"`
}

type rangeData struct {
	Start, End int
	OID        string
	PRs        []prNode
}

// fakeGitHub は GitHub の GraphQL API の偽のサーバー。blame と enhancements の issue の題名に答える。
type fakeGitHub struct {
	mu       sync.Mutex
	ranges   []rangeData
	keps     map[int]string
	status   int
	errors   []map[string]string // blame の問い合わせに付けるエラー
	noObject bool
	requests []request
}

type request struct {
	Auth      string
	Query     string
	Variables map[string]any
}

func newFakeGitHub(t *testing.T) (*fakeGitHub, *httptest.Server) {
	t.Helper()
	f := &fakeGitHub{keps: map[int]string{}}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *fakeGitHub) serve(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Query     string
		Variables map[string]any
	}
	if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&req) != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, request{Auth: r.Header.Get("Authorization"), Query: req.Query, Variables: req.Variables})
	if f.status != 0 {
		w.WriteHeader(f.status)
		_, _ = w.Write([]byte(`{"message":"Bad credentials"}`))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if strings.Contains(req.Query, "blame(") {
		_ = json.NewEncoder(w).Encode(f.blameResponse())
		return
	}
	// KEP の題名: 別名 k<番号> ごとに issue を返す。ない番号は null と NOT_FOUND のエラー。
	repo := map[string]any{}
	var errs []map[string]string
	for _, field := range strings.Split(req.Query, "issue(number: ")[1:] {
		var n int
		if _, err := fmt.Sscan(field, &n); err != nil {
			continue
		}
		alias := "k" + strconv.Itoa(n)
		if title, ok := f.keps[n]; ok {
			repo[alias] = map[string]string{"title": title}
		} else {
			repo[alias] = nil
			errs = append(errs, map[string]string{"type": "NOT_FOUND", "message": "Could not resolve to an Issue with the number of " + strconv.Itoa(n) + "."})
		}
	}
	resp := map[string]any{"data": map[string]any{"repository": repo}}
	if errs != nil {
		resp["errors"] = errs
	}
	_ = json.NewEncoder(w).Encode(resp)
}

func (f *fakeGitHub) blameResponse() map[string]any {
	if f.errors != nil {
		return map[string]any{"data": map[string]any{"repository": nil}, "errors": f.errors}
	}
	if f.noObject {
		return map[string]any{"data": map[string]any{"repository": map[string]any{"object": nil}}}
	}
	var ranges []any
	for _, r := range f.ranges {
		nodes := r.PRs
		if nodes == nil {
			nodes = []prNode{}
		}
		ranges = append(ranges, map[string]any{
			"startingLine": r.Start, "endingLine": r.End,
			"commit": map[string]any{"oid": r.OID, "associatedPullRequests": map[string]any{"nodes": nodes}},
		})
	}
	return map[string]any{"data": map[string]any{"repository": map[string]any{"object": map[string]any{
		"blame": map[string]any{"ranges": ranges},
	}}}}
}

func merged(at string) *string { return &at }

const prBody = `**What type of PR is this?**
/kind feature

<!--
Template text that mentions https://github.com/kubernetes/enhancements/issues/9999 must be ignored.
-->

#### Additional documentation e.g., KEPs (Kubernetes Enhancement Proposals), usage docs, etc.:

` + "```docs" + `
- [KEP]: https://github.com/kubernetes/enhancements/tree/master/keps/sig-apps/3017-pod-healthy-policy-for-pdb
- [Tracking]: https://github.com/kubernetes/enhancements/issues/3017
- Also see kep.k8s.io/4222
` + "```"

func newSource(t *testing.T, srv *httptest.Server) *github.Source {
	t.Helper()
	s, err := github.New(github.Config{Token: testToken, Endpoint: srv.URL, Client: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// standardRanges は、10〜40 行目を PR #12345（KEP 3017 と 4222 を含む）が、41〜60 行目を PR のないコミットが変えた blame。
func standardRanges() []rangeData {
	return []rangeData{
		{Start: 1, End: 9, OID: "aaaa", PRs: []prNode{{Number: 100, Title: "Initial", URL: "https://github.com/kubernetes/kubernetes/pull/100", State: "MERGED", MergedAt: merged("2020-01-02T03:04:05Z")}}},
		{Start: 10, End: 40, OID: "bbbb", PRs: []prNode{
			{Number: 12345, Title: "Add the policy", URL: "https://github.com/kubernetes/kubernetes/pull/12345", State: "MERGED", MergedAt: merged("2026-01-01T00:00:00Z"), Body: prBody},
			{Number: 12340, Title: "Closed attempt", URL: "https://github.com/kubernetes/kubernetes/pull/12340", State: "CLOSED"},
			{Number: 7, Title: "Merged in a fork", URL: "https://github.com/someone/kubernetes/pull/7", State: "MERGED", MergedAt: merged("2026-01-01T00:00:00Z")},
		}},
		{Start: 41, End: 60, OID: "cccc"},
	}
}

func TestContract(t *testing.T) {
	contract.RunLineInfoSource(t, func(t *testing.T) contract.LineInfoSourceFixture {
		f, srv := newFakeGitHub(t)
		f.ranges = standardRanges()
		f.keps[3017] = "PDB unhealthy pod eviction policy"
		return contract.LineInfoSourceFixture{Source: newSource(t, srv), Resolved: testSource, File: testFile, Line: 25, WantPR: 12345}
	})
}

func TestForLineReturnsMergedPRWithKEPs(t *testing.T) {
	f, srv := newFakeGitHub(t)
	f.ranges = standardRanges()
	f.keps[3017] = "PDB unhealthy pod eviction policy"
	info, err := newSource(t, srv).ForLine(context.Background(), testSource, "./"+testFile, 40)
	if err != nil {
		t.Fatal(err)
	}
	want := domain.LineInfo{PullRequests: []domain.PullRequest{{
		Number: 12345, Title: "Add the policy", URL: "https://github.com/kubernetes/kubernetes/pull/12345",
		MergedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		KEPs: []domain.KEP{
			{Number: 3017, Title: "PDB unhealthy pod eviction policy", URL: "https://github.com/kubernetes/enhancements/issues/3017"},
			// 4222 の issue は偽のサーバーにないので、題名なしで残る。
			{Number: 4222, URL: "https://github.com/kubernetes/enhancements/issues/4222"},
		},
	}}}
	if !reflect.DeepEqual(info, want) {
		t.Errorf("ForLine = %+v\nwant %+v", info, want)
	}

	if len(f.requests) != 2 {
		t.Fatalf("requests = %d, want 2 (blame and KEP titles)", len(f.requests))
	}
	blame := f.requests[0]
	if blame.Auth != "bearer "+testToken {
		t.Errorf("Authorization = %q", blame.Auth)
	}
	for k, v := range map[string]any{"owner": "kubernetes", "repo": "kubernetes", "commit": testCommit, "path": testFile} {
		if blame.Variables[k] != v {
			t.Errorf("variable %s = %v, want %v", k, blame.Variables[k], v)
		}
	}
	if strings.Contains(f.requests[1].Query, "9999") {
		t.Error("a KEP inside an HTML comment of the PR template was looked up")
	}
}

func TestForLineWithoutPR(t *testing.T) {
	f, srv := newFakeGitHub(t)
	f.ranges = standardRanges()
	info, err := newSource(t, srv).ForLine(context.Background(), testSource, testFile, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(info.PullRequests) != 0 {
		t.Errorf("PullRequests = %+v, want none", info.PullRequests)
	}
	if len(f.requests) != 1 {
		t.Errorf("requests = %d, want only the blame (no KEP lookup)", len(f.requests))
	}
}

func TestForLineNotFound(t *testing.T) {
	cases := map[string]func(f *fakeGitHub){
		"line past the end": func(f *fakeGitHub) { f.ranges = standardRanges() },
		"no such commit":    func(f *fakeGitHub) { f.noObject = true },
		"GraphQL NOT_FOUND": func(f *fakeGitHub) {
			f.errors = []map[string]string{{"type": "NOT_FOUND", "message": "Could not resolve to a Repository"}}
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			f, srv := newFakeGitHub(t)
			setup(f)
			_, err := newSource(t, srv).ForLine(context.Background(), testSource, testFile, 61)
			if !errors.Is(err, domain.ErrNotFound) {
				t.Errorf("err = %v, want domain.ErrNotFound", err)
			}
		})
	}
}

func TestForLineInvalidArguments(t *testing.T) {
	_, srv := newFakeGitHub(t)
	s := newSource(t, srv)
	for name, c := range map[string]struct {
		src  domain.ResolvedSource
		line int
	}{
		"line zero":      {testSource, 0},
		"not GitHub":     {domain.ResolvedSource{Commit: testCommit, RemoteURL: "https://example.com/a/b"}, 1},
		"no repo":        {domain.ResolvedSource{Commit: testCommit, RemoteURL: "https://github.com/kubernetes"}, 1},
		"extra path":     {domain.ResolvedSource{Commit: testCommit, RemoteURL: "https://github.com/a/b/c"}, 1},
		"query in owner": {domain.ResolvedSource{Commit: testCommit, RemoteURL: "https://github.com/a?x/b"}, 1},
		"no commit":      {domain.ResolvedSource{RemoteURL: "https://github.com/a/b"}, 1},
	} {
		if _, err := s.ForLine(context.Background(), c.src, testFile, c.line); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("%s: err = %v, want domain.ErrInvalidArgument", name, err)
		}
	}
}

func TestRemoteURLForms(t *testing.T) {
	for _, remote := range []string{
		"https://github.com/kubernetes/kubernetes",
		"https://github.com/kubernetes/kubernetes.git",
		"https://github.com/kubernetes/kubernetes/",
		"git@github.com:kubernetes/kubernetes.git",
	} {
		f, srv := newFakeGitHub(t)
		f.ranges = standardRanges()
		src := domain.ResolvedSource{Commit: testCommit, RemoteURL: remote}
		if _, err := newSource(t, srv).ForLine(context.Background(), src, testFile, 1); err != nil {
			t.Errorf("%s: %v", remote, err)
			continue
		}
		if f.requests[0].Variables["repo"] != "kubernetes" {
			t.Errorf("%s: repo = %v", remote, f.requests[0].Variables["repo"])
		}
	}
}

func TestNoToken(t *testing.T) {
	f, srv := newFakeGitHub(t)
	s, err := github.New(github.Config{Endpoint: srv.URL, Client: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ForLine(context.Background(), testSource, testFile, 1); !errors.Is(err, github.ErrNoToken) {
		t.Errorf("err = %v, want ErrNoToken", err)
	}
	if len(f.requests) != 0 {
		t.Errorf("requests were sent without a token: %d", len(f.requests))
	}
}

// トークンが拒まれても、ほかのエラーでも、エラーの文にトークンを含めない。
func TestErrorsDoNotLeakToken(t *testing.T) {
	for name, setup := range map[string]func(f *fakeGitHub){
		"401": func(f *fakeGitHub) { f.status = http.StatusUnauthorized },
		"500": func(f *fakeGitHub) { f.status = http.StatusInternalServerError },
		"GraphQL errors": func(f *fakeGitHub) {
			f.errors = []map[string]string{{"type": "FORBIDDEN", "message": "Resource not accessible"}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f, srv := newFakeGitHub(t)
			setup(f)
			_, err := newSource(t, srv).ForLine(context.Background(), testSource, testFile, 1)
			if err == nil {
				t.Fatal("ForLine succeeded")
			}
			if errors.Is(err, domain.ErrNotFound) {
				t.Errorf("err = %v must not be ErrNotFound", err)
			}
			if strings.Contains(err.Error(), testToken) {
				t.Errorf("error leaks the token: %v", err)
			}
		})
	}
}

func TestNewRejectsBadEndpoint(t *testing.T) {
	for _, e := range []string{"ftp://example.com", "://", "https://", "http://api.github.com/graphql"} {
		if _, err := github.New(github.Config{Endpoint: e}); err == nil {
			t.Errorf("New accepted endpoint %q", e)
		}
	}
	if _, err := github.New(github.Config{}); err != nil {
		t.Errorf("New with the default endpoint: %v", err)
	}
}
