package domain_test

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestValidateCatalog(t *testing.T) {
	cases := []struct {
		name string
		defs []domain.ComponentDefinition
		ok   bool
	}{
		{"valid", []domain.ComponentDefinition{
			{Name: "etcd"},
			{Name: "kube-apiserver", DependsOn: []domain.ComponentName{"etcd"}, Connections: []domain.Connection{{To: "etcd"}}},
		}, true},
		{"empty name", []domain.ComponentDefinition{{Name: ""}}, false},
		{"duplicated", []domain.ComponentDefinition{{Name: "a"}, {Name: "a"}}, false},
		{"undefined dependency", []domain.ComponentDefinition{{Name: "a", DependsOn: []domain.ComponentName{"b"}}}, false},
		{"undefined connection", []domain.ComponentDefinition{{Name: "a", Connections: []domain.Connection{{To: "b"}}}}, false},
		{"ready fallback URLs", []domain.ComponentDefinition{{Name: "a", ReadyURL: "http://127.0.0.1/livez", ReadyFallbackURLs: []string{"http://127.0.0.1/healthz"}}}, true},
		{"ready fallback URLs without a ready URL", []domain.ComponentDefinition{{Name: "a", ReadyFallbackURLs: []string{"http://127.0.0.1/healthz"}}}, false},
		{"cycle", []domain.ComponentDefinition{
			{Name: "a", DependsOn: []domain.ComponentName{"b"}},
			{Name: "b", DependsOn: []domain.ComponentName{"a"}},
		}, false},
		{"connections may form a cycle", []domain.ComponentDefinition{
			{Name: "a", Connections: []domain.Connection{{To: "b"}}},
			{Name: "b", Connections: []domain.Connection{{To: "a"}}},
		}, true},
		{"leader election", []domain.ComponentDefinition{{Name: "a", LeaderElection: &domain.LeaderElection{
			Lease: domain.LeaseRef{Namespace: "kube-system", Name: "a"}, LostLog: "leaderelection lost",
		}}}, true},
		{"leader election without a lease name", []domain.ComponentDefinition{{Name: "a", LeaderElection: &domain.LeaderElection{
			Lease: domain.LeaseRef{Namespace: "kube-system"}, LostLog: "leaderelection lost",
		}}}, false},
		{"leader election without a lease namespace", []domain.ComponentDefinition{{Name: "a", LeaderElection: &domain.LeaderElection{
			Lease: domain.LeaseRef{Name: "a"}, LostLog: "leaderelection lost",
		}}}, false},
		{"leader election without the lost log", []domain.ComponentDefinition{{Name: "a", LeaderElection: &domain.LeaderElection{
			Lease: domain.LeaseRef{Namespace: "kube-system", Name: "a"},
		}}}, false},
		{"long pause flags", []domain.ComponentDefinition{{Name: "a", LeaderElection: &domain.LeaderElection{
			Lease: domain.LeaseRef{Namespace: "kube-system", Name: "a"}, LostLog: "leaderelection lost",
			LongPauseFlags: map[string]string{"leader-elect-lease-duration": "3600s"},
		}}}, true},
		{"long pause flag with dashes", []domain.ComponentDefinition{{Name: "a", LeaderElection: &domain.LeaderElection{
			Lease: domain.LeaseRef{Namespace: "kube-system", Name: "a"}, LostLog: "leaderelection lost",
			LongPauseFlags: map[string]string{"--leader-elect-lease-duration": "3600s"},
		}}}, false},
		{"long pause flag without a value", []domain.ComponentDefinition{{Name: "a", LeaderElection: &domain.LeaderElection{
			Lease: domain.LeaseRef{Namespace: "kube-system", Name: "a"}, LostLog: "leaderelection lost",
			LongPauseFlags: map[string]string{"leader-elect-lease-duration": ""},
		}}}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := domain.ValidateCatalog(c.defs)
			if (err == nil) != c.ok {
				t.Errorf("ValidateCatalog = %v, want ok=%v", err, c.ok)
			}
		})
	}
}

func TestCleanRepoPath(t *testing.T) {
	valid := map[string]string{
		"pkg/a.go":          "pkg/a.go",
		"./pkg/a.go":        "pkg/a.go",
		"pkg/../cmd/a.go":   "cmd/a.go",
		"staging//src/x.go": "staging/src/x.go",
	}
	for in, want := range valid {
		got, err := domain.CleanRepoPath(in)
		if err != nil || got != want {
			t.Errorf("CleanRepoPath(%q) = (%q, %v), want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", ".", "..", "/etc/passwd", "../a", "a/../../b", `a\..\b`, "a\x00b"} {
		if _, err := domain.CleanRepoPath(in); !errors.Is(err, domain.ErrInvalidPath) {
			t.Errorf("CleanRepoPath(%q) error = %v, want ErrInvalidPath", in, err)
		}
	}
}

func TestCleanRepoDir(t *testing.T) {
	valid := map[string]string{
		"":          "",
		".":         "",
		"./":        "",
		"cmd/..":    "",
		"cmd":       "cmd",
		"./cmd/":    "cmd",
		"cmd//kube": "cmd/kube",
	}
	for in, want := range valid {
		got, err := domain.CleanRepoDir(in)
		if err != nil || got != want {
			t.Errorf("CleanRepoDir(%q) = (%q, %v), want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"..", "/", "/etc", "../a", "a/../../b", `a\..`, "\x00"} {
		if _, err := domain.CleanRepoDir(in); !errors.Is(err, domain.ErrInvalidPath) {
			t.Errorf("CleanRepoDir(%q) error = %v, want ErrInvalidPath", in, err)
		}
	}
}

func TestTraceValidate(t *testing.T) {
	steps := []domain.Step{{ID: "a"}, {ID: "b"}}
	key := domain.CorrelationKey{Kind: domain.KeyAuditID, Value: "x"}
	cases := []struct {
		name   string
		result *domain.TraceResult
		ok     bool
	}{
		{"in progress", nil, true},
		{"valid", &domain.TraceResult{
			Links:        []domain.Link{{From: "a", To: "b", Basis: []domain.CorrelationKey{key}}},
			Merges:       []domain.MergeGroup{{Steps: []domain.StepID{"a", "b"}, Key: key}},
			Uncorrelated: []domain.StepID{"b"},
		}, true},
		{"link without basis", &domain.TraceResult{Links: []domain.Link{{From: "a", To: "b"}}}, false},
		{"link to unknown step", &domain.TraceResult{Links: []domain.Link{{From: "a", To: "z", Basis: []domain.CorrelationKey{key}}}}, false},
		{"merge of one step", &domain.TraceResult{Merges: []domain.MergeGroup{{Steps: []domain.StepID{"a"}, Key: key}}}, false},
		{"merge of unknown step", &domain.TraceResult{Merges: []domain.MergeGroup{{Steps: []domain.StepID{"a", "z"}, Key: key}}}, false},
		{"unknown uncorrelated step", &domain.TraceResult{Uncorrelated: []domain.StepID{"z"}}, false},
		// 0016: 関係しないステップは保存したまま記す。鎖の切れた関係するステップは、関連付けがあっても Uncorrelated に入る。
		{"unrelated step", &domain.TraceResult{
			Links:        []domain.Link{{From: "a", To: "b", Basis: []domain.CorrelationKey{key}}},
			Uncorrelated: []domain.StepID{"b"},
			Unrelated:    []domain.StepID{"a"},
		}, true},
		{"unknown unrelated step", &domain.TraceResult{Unrelated: []domain.StepID{"z"}}, false},
		{"both uncorrelated and unrelated", &domain.TraceResult{Uncorrelated: []domain.StepID{"a"}, Unrelated: []domain.StepID{"a"}}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := domain.Trace{Steps: steps, Result: c.result}.Validate()
			if (err == nil) != c.ok {
				t.Errorf("Validate = %v, want ok=%v", err, c.ok)
			}
		})
	}
}

func TestTraceValidateLosses(t *testing.T) {
	steps := []domain.Step{{ID: "a"}, {ID: "b"}}
	accesses := []domain.TraceAccess{{ID: "x"}}
	losses := []domain.TraceLoss{{ID: "lost", Lost: domain.LostEvents{Component: "kcm", Count: 3}}}
	key := domain.CorrelationKey{Kind: domain.KeyAuditID, Value: "x"}
	basis := []domain.CorrelationKey{key}
	cases := []struct {
		name     string
		accesses []domain.TraceAccess
		losses   []domain.TraceLoss
		result   *domain.TraceResult
		ok       bool
	}{
		{"lost events stay out of the result", nil, losses, &domain.TraceResult{
			Links: []domain.Link{{From: "a", To: "b", Basis: basis}},
		}, true},
		{"link to lost events", nil, losses, &domain.TraceResult{Links: []domain.Link{{From: "a", To: "lost", Basis: basis}}}, false},
		{"merge of lost events", nil, losses, &domain.TraceResult{Merges: []domain.MergeGroup{{Steps: []domain.StepID{"a", "lost"}, Key: key}}}, false},
		{"lost events are uncorrelated", nil, losses, &domain.TraceResult{Uncorrelated: []domain.StepID{"lost"}}, false},
		{"lost events are unrelated", nil, losses, &domain.TraceResult{Unrelated: []domain.StepID{"lost"}}, false},
		{"lost events share an ID with a step", nil, []domain.TraceLoss{{ID: "a"}}, &domain.TraceResult{}, false},
		{"lost events share an ID with an access", accesses, []domain.TraceLoss{{ID: "x"}}, &domain.TraceResult{}, false},
		{"lost events share an ID with each other", nil, append(slices.Clone(losses), losses...), &domain.TraceResult{}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := domain.Trace{Steps: steps, Accesses: c.accesses, Losses: c.losses, Result: c.result}.Validate()
			if (err == nil) != c.ok {
				t.Errorf("Validate = %v, want ok=%v", err, c.ok)
			}
		})
	}
}

func TestTraceFilterAndSummary(t *testing.T) {
	start := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	tr := domain.Trace{
		ID: "t1",
		Header: domain.TraceHeader{
			Object:    domain.SubmittedObject{GVK: domain.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"}},
			Source:    domain.ResolvedSource{Commit: "abc"},
			Sources:   map[domain.ComponentName]domain.ResolvedSource{"kube-apiserver": {Commit: "abc"}, "kube-scheduler": {Commit: "older"}},
			Edits:     map[domain.ComponentName]domain.EditVersionID{"kube-scheduler": "v1"},
			StartedAt: start,
		},
		Steps:  []domain.Step{{ID: "a"}},
		Result: &domain.TraceResult{FinishedAt: start.Add(time.Second)},
	}
	s := tr.Summarize()
	want := domain.TraceSummary{ID: "t1", Object: tr.Header.Object, Commit: "abc", StartedAt: start, FinishedAt: start.Add(time.Second), StepCount: 1, Finished: true,
		Commits: map[domain.ComponentName]string{"kube-apiserver": "abc", "kube-scheduler": "older"},
		Edits:   map[domain.ComponentName]domain.EditVersionID{"kube-scheduler": "v1"}}
	if !reflect.DeepEqual(s, want) {
		t.Errorf("Summarize = %+v, want %+v", s, want)
	}
	// 要約の Edits は見出しと別の map にし、書き換えても見出しに響かない。
	s.Edits["kube-scheduler"] = "v2"
	if tr.Header.Edits["kube-scheduler"] != "v1" {
		t.Errorf("Summarize shares Edits with the header")
	}
	cases := []struct {
		f    domain.TraceFilter
		want bool
	}{
		{domain.TraceFilter{}, true},
		{domain.TraceFilter{Kind: "Deployment"}, true},
		{domain.TraceFilter{Kind: "Pod"}, false},
		{domain.TraceFilter{Commit: "abc"}, true},
		{domain.TraceFilter{Commit: "older"}, true},
		{domain.TraceFilter{Commit: "def"}, false},
		{domain.TraceFilter{Since: start}, true},
		{domain.TraceFilter{Since: start.Add(time.Nanosecond)}, false},
	}
	for _, c := range cases {
		if got := c.f.Matches(s); got != c.want {
			t.Errorf("%+v.Matches = %v, want %v", c.f, got, c.want)
		}
	}
}

func TestTraceRepetitions(t *testing.T) {
	sync := func(id domain.StepID, key string) domain.Step {
		return domain.Step{
			ID: id, Component: "kube-controller-manager", Probe: "sync",
			Keys: []domain.CorrelationKey{{Kind: domain.KeyGoroutine, Value: "7"}, {Kind: domain.KeyWorkqueueKey, Value: key}},
		}
	}
	schedule := func(id domain.StepID, key string) domain.Step {
		return domain.Step{ID: id, Component: "kube-scheduler", Probe: "schedule-one", Keys: []domain.CorrelationKey{{Kind: domain.KeyWorkqueueKey, Value: key}}}
	}
	put := func(id domain.StepID) domain.Step {
		return domain.Step{ID: id, Component: "etcd", Probe: "put", Keys: []domain.CorrelationKey{{Kind: domain.KeyResourceVersion, Value: string(id)}}}
	}
	cases := []struct {
		name  string
		steps []domain.Step
		want  []domain.Repetition
	}{
		{"no steps", nil, nil},
		{"each point once", []domain.Step{sync("a", "default/web"), put("b")}, nil},
		{
			"same point and key, in recorded order",
			[]domain.Step{
				sync("a", "default/web"),
				schedule("b", "default/web-1"),
				sync("c", "default/web"),
				schedule("d", "default/web-1"),
				sync("e", "default/web"),
			},
			[]domain.Repetition{
				{Component: "kube-controller-manager", Probe: "sync", Key: "default/web", Steps: []domain.StepID{"a", "c", "e"}},
				{Component: "kube-scheduler", Probe: "schedule-one", Key: "default/web-1", Steps: []domain.StepID{"b", "d"}},
			},
		},
		// replicas: 3 の Deployment では、kube-scheduler が Pod ごとに1回ずつ通る。別の対象の処理は繰り返しではない。
		{"same point with other keys is not a repetition", []domain.Step{schedule("a", "default/web-1"), schedule("b", "default/web-2"), schedule("c", "default/web-3")}, nil},
		{"steps without a workqueue key are not counted", []domain.Step{put("a"), put("b"), put("c")}, nil},
		{"same probe in another component is another point", []domain.Step{sync("a", "k"), {ID: "b", Component: "kube-scheduler", Probe: "sync", Keys: []domain.CorrelationKey{{Kind: domain.KeyWorkqueueKey, Value: "k"}}}}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := domain.Trace{Steps: c.steps}.Repetitions()
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestStepKey(t *testing.T) {
	s := domain.Step{Keys: []domain.CorrelationKey{{Kind: domain.KeyUID, Value: "u"}, {Kind: domain.KeyWorkqueueKey, Value: "a"}, {Kind: domain.KeyWorkqueueKey, Value: "b"}}}
	if v, ok := s.Key(domain.KeyWorkqueueKey); !ok || v != "a" {
		t.Errorf("Key(workqueue) = %q, %v, want the first one", v, ok)
	}
	if _, ok := s.Key(domain.KeyAuditID); ok {
		t.Error("Key(audit-id) found a missing key")
	}
}

func TestAPIVersion(t *testing.T) {
	if got := (domain.GroupVersionKind{Version: "v1", Kind: "Pod"}).APIVersion(); got != "v1" {
		t.Errorf("core APIVersion = %q", got)
	}
	if got := (domain.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"}).APIVersion(); got != "apps/v1" {
		t.Errorf("apps APIVersion = %q", got)
	}
}

func TestFeatureStageValid(t *testing.T) {
	for _, s := range []domain.FeatureStage{domain.StageAlpha, domain.StageBeta, domain.StageGA, domain.StageDeprecated} {
		if !s.Valid() {
			t.Errorf("%q is not valid", s)
		}
	}
	if domain.FeatureStage("stable").Valid() {
		t.Error(`"stable" is valid`)
	}
}

func TestStartOrder(t *testing.T) {
	defs := []domain.ComponentDefinition{
		{Name: "kube-scheduler", DependsOn: []domain.ComponentName{"kube-apiserver"}},
		{Name: "kube-apiserver", DependsOn: []domain.ComponentName{"etcd"}},
		{Name: "kube-controller-manager", DependsOn: []domain.ComponentName{"kube-apiserver"}},
		{Name: "etcd"},
	}
	got, err := domain.StartOrder(defs)
	if err != nil {
		t.Fatalf("StartOrder: %v", err)
	}
	// 依存する先が前に来て、依存のない同士は定義の順に並ぶ。
	want := []domain.ComponentName{"etcd", "kube-apiserver", "kube-scheduler", "kube-controller-manager"}
	if !slices.Equal(got, want) {
		t.Errorf("StartOrder = %v, want %v", got, want)
	}

	cycle := []domain.ComponentDefinition{
		{Name: "a", DependsOn: []domain.ComponentName{"b"}},
		{Name: "b", DependsOn: []domain.ComponentName{"a"}},
	}
	if _, err := domain.StartOrder(cycle); err == nil {
		t.Error("StartOrder accepted a dependency cycle")
	}
}

func TestDisplayState(t *testing.T) {
	building := domain.BuildStatus{Phase: domain.BuildRunning}
	succeeded := domain.BuildStatus{Phase: domain.BuildSucceeded}
	failed := domain.BuildStatus{Phase: domain.BuildFailed, Reason: "compile error"}
	restartedAfterFailure := domain.BuildStatus{Phase: domain.BuildFailed, Reason: "compile error", StartedAfter: true}
	cases := []struct {
		name  string
		state domain.ComponentState
		build domain.BuildStatus
		want  domain.ComponentState
	}{
		{"never built", domain.StateStopped, domain.BuildStatus{Phase: domain.BuildNone}, domain.StateStopped},
		{"building a stopped component", domain.StateBuilding, building, domain.StateBuilding},
		{"building a running component", domain.StateRunning, building, domain.StateBuilding},
		{"running after a successful build", domain.StateRunning, succeeded, domain.StateRunning},
		{"restarting after a successful build", domain.StateShuttingDown, succeeded, domain.StateShuttingDown},
		{"initializing", domain.StateInitializing, succeeded, domain.StateInitializing},
		{"build of a running component failed", domain.StateRunning, failed, domain.StateFailed},
		{"build of a stopped component failed", domain.StateFailed, failed, domain.StateFailed},
		{"shutting down after the failure", domain.StateShuttingDown, failed, domain.StateShuttingDown},
		{"stopped after the failure", domain.StateStopped, failed, domain.StateFailed},
		{"initializing with the previous build after the failure", domain.StateInitializing, restartedAfterFailure, domain.StateInitializing},
		{"restarted with the previous build after the failure", domain.StateRunning, restartedAfterFailure, domain.StateRunning},
		{"building while shutting down", domain.StateShuttingDown, building, domain.StateBuilding},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := domain.DisplayState(c.state, c.build); got != c.want {
				t.Errorf("DisplayState(%q, %+v) = %q, want %q", c.state, c.build, got, c.want)
			}
		})
	}
}

func TestCompareGoVersions(t *testing.T) {
	// https://go.dev/doc/toolchain の「Go versions」の例の順。
	ordered := [][]string{
		{"1.20rc1", "1.20rc2", "1.20", "1.20.1"},
		{"1.21", "1.21rc1", "1.21rc2", "1.21.0", "1.21.1", "1.21.2"},
		{"1.21.9", "1.22"},
		{"1.22beta1", "1.22rc1"},
	}
	for _, seq := range ordered {
		for i := 0; i+1 < len(seq); i++ {
			if got := domain.CompareGoVersions(seq[i], seq[i+1]); got >= 0 {
				t.Errorf("CompareGoVersions(%q, %q) = %d, want negative", seq[i], seq[i+1], got)
			}
			if got := domain.CompareGoVersions(seq[i+1], seq[i]); got <= 0 {
				t.Errorf("CompareGoVersions(%q, %q) = %d, want positive", seq[i+1], seq[i], got)
			}
		}
	}
	if got := domain.CompareGoVersions("1.26.2", "1.26.2"); got != 0 {
		t.Errorf("CompareGoVersions of equal versions = %d", got)
	}
}

func TestReadGoVersion(t *testing.T) {
	goMod := "module k8s.io/kubernetes\n\ngo 1.26.0\n"
	cases := []struct {
		name        string
		goVersion   string
		goMod       string
		want        string
		shouldError bool
	}{
		{name: ".go-version wins", goVersion: "1.26.2\n", goMod: goMod, want: "1.26.2"},
		{name: "go.mod go line", goMod: goMod, want: "1.26.0"},
		{name: "go.mod toolchain line", goMod: goMod + "\ntoolchain go1.26.3\n", want: "1.26.3"},
		{name: "toolchain with a suffix", goMod: goMod + "toolchain go1.26.3-custom\n", want: "1.26.3"},
		{name: "toolchain default falls back to go", goMod: goMod + "toolchain default\n", want: "1.26.0"},
		{name: "newer go line wins over older toolchain", goMod: "go 1.26.1\ntoolchain go1.26.0\n", want: "1.26.1"},
		{name: "release wins over language version", goMod: "go 1.26\ntoolchain go1.26rc1\n", want: "1.26rc1"},
		{name: "trailing comments", goMod: "go 1.25.0 // minimum\ntoolchain go1.26.2 // preferred\n", want: "1.26.2"},
		{name: "commented out line", goMod: "go 1.25.0\n// toolchain go1.27.0\n", want: "1.25.0"},
		{name: "release candidate", goVersion: "1.27rc1", want: "1.27rc1"},
		{name: "empty .go-version falls back to go.mod", goVersion: " \n", goMod: goMod, want: "1.26.0"},
		{name: "go.mod without a go line", goVersion: "", goMod: "module x\n", shouldError: true},
		{name: "nothing", goMod: "module x\n", shouldError: true},
		{name: "toolchain without go prefix", goMod: "go 1.26.0\ntoolchain 1.26.3\n", shouldError: true},
		{name: "option injection", goVersion: "--help", shouldError: true},
		{name: "spaces", goVersion: "1.26 && rm", shouldError: true},
		{name: "unknown suffix", goVersion: "1.26alpha1", shouldError: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			files := map[string]string{}
			if c.goVersion != "" {
				files[".go-version"] = c.goVersion
			}
			if c.goMod != "" {
				files["go.mod"] = c.goMod
			}
			got, err := domain.ReadGoVersion(readFiles(files, nil))
			if c.shouldError {
				if err == nil {
					t.Errorf("ReadGoVersion = %q, want an error", got)
				}
				return
			}
			if err != nil || got != c.want {
				t.Errorf("ReadGoVersion = %q, %v, want %q", got, err, c.want)
			}
		})
	}
}

// .go-version がない Kubernetes（v1.26.0 など）は、ビルドに使うイメージのタグ（build/build-image/cross/VERSION）から読む。タグは、書いたバージョンの
// https://github.com/kubernetes/kubernetes/blob/<バージョン>/build/build-image/cross/VERSION のもの。
func TestReadGoVersionFromCrossImage(t *testing.T) {
	const cross = "build/build-image/cross/VERSION"
	cases := []struct {
		name  string
		files map[string]string
		want  string // 空なら誤り。
	}{
		{"v1.23.0", map[string]string{cross: "v1.23.0-go1.17.3-bullseye.0\n", "go.mod": "go 1.16\n"}, "1.17.3"},
		{"v1.24.0-beta.0", map[string]string{cross: "v1.24.0-go1.18rc1-bullseye.0\n", "go.mod": "go 1.16\n"}, "1.18rc1"},
		{"v1.25.0", map[string]string{cross: "v1.25.0-go1.19-bullseye.0\n", "go.mod": "go 1.19\n"}, "1.19"},
		{"v1.22.0", map[string]string{cross: "v1.16.6-1\n", "go.mod": "go 1.16\n"}, "1.16.6"},
		{"first release has no .0", map[string]string{cross: "v1.15.0-1\n", "go.mod": "go 1.15\n"}, "1.15"},
		{"release candidate", map[string]string{cross: "v1.15.0-rc.1-1\n", "go.mod": "go 1.13\n"}, "1.15rc1"},
		{"v1.18 patch", map[string]string{cross: "v1.13.15-1\n", "go.mod": "go 1.13\n"}, "1.13.15"},
		{"legacy image", map[string]string{cross: "v1.15.15-legacy-1\n", "go.mod": "go 1.15\n"}, "1.15.15"},
		{"no go.mod", map[string]string{cross: "v1.12.1-2\n"}, "1.12.1"},
		{".go-version wins", map[string]string{".go-version": "1.26.6\n", cross: "v1.37.0-go1.26.5-bullseye.0\n"}, "1.26.6"},
		{"empty tag falls back to go.mod", map[string]string{cross: "\n", "go.mod": "go 1.16\n"}, "1.16"},
		{"no version in the tag", map[string]string{cross: "latest\n", "go.mod": "go 1.16\n"}, ""},
		{"option injection", map[string]string{cross: "v1.23.0-go--help\n"}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := domain.ReadGoVersion(readFiles(c.files, nil))
			if c.want == "" {
				if err == nil {
					t.Errorf("ReadGoVersion = %q, want an error", got)
				}
				return
			}
			if err != nil || got != c.want {
				t.Errorf("ReadGoVersion = %q, %v, want %q", got, err, c.want)
			}
		})
	}
}

// readFiles は、files の中身を返し、ないパスには fs.ErrNotExist を、errs にあるパスにはその誤りを返す read を作る。
func readFiles(files map[string]string, errs map[string]error) func(string) ([]byte, error) {
	return func(name string) ([]byte, error) {
		if err, ok := errs[name]; ok {
			return nil, err
		}
		b, ok := files[name]
		if !ok {
			return nil, fmt.Errorf("open %s: %w", name, fs.ErrNotExist)
		}
		return []byte(b), nil
	}
}

func TestReadGoVersionReadError(t *testing.T) {
	broken := errors.New("permission denied")
	// .go-version を読めないときは、go.mod にバージョンがあっても誤りにする（ないファイルとは見分ける）。
	_, err := domain.ReadGoVersion(readFiles(map[string]string{"go.mod": "go 1.26.0\n"}, map[string]error{".go-version": broken}))
	if !errors.Is(err, broken) {
		t.Errorf("got %v, want an error wrapping %v", err, broken)
	}
}

// etcd 3.5 以前は build がファイル（ビルドのスクリプト）なので、build/build-image/cross/VERSION を読むと ENOTDIR になる。
// ないファイルと同じに飛ばして、go.mod を読む（https://github.com/etcd-io/etcd/blob/v3.5.4/build）。
func TestReadGoVersionWhenBuildIsAFile(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{"build": "#!/usr/bin/env bash\n", "go.mod": "module go.etcd.io/etcd/v3\n\ngo 1.16\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := domain.ReadGoVersion(func(name string) ([]byte, error) {
		return os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
	})
	if err != nil || got != "1.16" {
		t.Errorf("ReadGoVersion = %q, %v, want 1.16", got, err)
	}
}

func TestReadGoVersionNoFiles(t *testing.T) {
	_, err := domain.ReadGoVersion(readFiles(nil, nil))
	if err == nil || !strings.Contains(err.Error(), ".go-version or build/build-image/cross/VERSION or go.mod") {
		t.Errorf("got %v, want an error naming every file", err)
	}
}

func TestSourceOrderPutsDependencyFirst(t *testing.T) {
	follow := func(from domain.SourceName) *domain.DependencyRule {
		return &domain.DependencyRule{From: from, Reader: "r", Name: "n", Location: "https://example.com/repo"}
	}
	sources := []domain.SourceDefinition{
		{Name: "etcd", Follow: follow("kubernetes")},
		{Name: "kubernetes"},
		{Name: "standalone", Default: domain.SourceSpec{Location: "https://example.com/standalone", Ref: "main"}},
	}
	got, err := domain.SourceOrder(sources)
	if err != nil {
		t.Fatal(err)
	}
	if want := []domain.SourceName{"kubernetes", "etcd", "standalone"}; !slices.Equal(got, want) {
		t.Errorf("domain.SourceOrder = %v, want %v", got, want)
	}

	for name, bad := range map[string][]domain.SourceDefinition{
		"empty name":      {{Name: ""}},
		"path in name":    {{Name: "a/b"}},
		"dot name":        {{Name: ".."}},
		"duplicate":       {{Name: "a"}, {Name: "a"}},
		"undefined from":  {{Name: "a", Follow: follow("missing")}},
		"cycle":           {{Name: "a", Follow: follow("b")}, {Name: "b", Follow: follow("a")}},
		"self":            {{Name: "a", Follow: follow("a")}},
		"incomplete rule": {{Name: "k"}, {Name: "a", Follow: &domain.DependencyRule{From: "k"}}},
		"default and follow": {{Name: "k"}, {Name: "a", Follow: follow("k"),
			Default: domain.SourceSpec{Location: "https://example.com/a", Ref: "main"}}},
	} {
		if _, err := domain.SourceOrder(bad); err == nil {
			t.Errorf("domain.SourceOrder accepted %s: %+v", name, bad)
		}
	}
}

func TestValidateSourcesChecksComponents(t *testing.T) {
	sources := []domain.SourceDefinition{{Name: "kubernetes"}}
	ok := []domain.ComponentDefinition{{Name: "kube-apiserver", Source: "kubernetes", Builder: "make"}}
	if err := domain.ValidateSources(sources, ok); err != nil {
		t.Errorf("domain.ValidateSources rejected a valid catalog: %v", err)
	}
	for name, defs := range map[string][]domain.ComponentDefinition{
		"undefined source": {{Name: "etcd", Source: "etcd", Builder: "etcd"}},
		"no source":        {{Name: "etcd", Builder: "etcd"}},
		"no builder":       {{Name: "kube-apiserver", Source: "kubernetes"}},
	} {
		if err := domain.ValidateSources(sources, defs); err == nil {
			t.Errorf("domain.ValidateSources accepted a component with %s", name)
		}
	}
}

func TestDependencyRuleSpec(t *testing.T) {
	r := domain.DependencyRule{Location: "https://github.com/etcd-io/etcd", RefPrefix: "v"}
	if got, want := r.Spec("3.6.8"), (domain.SourceSpec{Location: "https://github.com/etcd-io/etcd", Ref: "v3.6.8"}); got != want {
		t.Errorf("Spec = %+v, want %+v", got, want)
	}
}

func TestBuildPlanSameBuild(t *testing.T) {
	base := domain.BuildPlan{
		Source: domain.BuildSource{
			Resolved:  domain.ResolvedSource{Commit: "e368e368"},
			Dir:       "/work/source/etcd/e368e368",
			GoVersion: "1.24.13",
		},
		Target:  "server",
		Command: domain.Command{Args: []string{"mise", "exec", "go@1.24.13", "--", "make", "build"}, Dir: "/work/source/etcd/e368e368"},
		Binary:  "/work/source/etcd/e368e368/bin/etcd",
	}
	if !base.SameBuild(base) {
		t.Error("a plan is not the same build as itself")
	}
	for name, change := range map[string]func(*domain.BuildPlan){
		"commit":     func(p *domain.BuildPlan) { p.Source.Resolved.Commit = "e369e369" },
		"go version": func(p *domain.BuildPlan) { p.Source.GoVersion = "1.25.4" },
		"edit":       func(p *domain.BuildPlan) { p.Source.Edit = "abc" },
		"target":     func(p *domain.BuildPlan) { p.Target = "etcdutl" },
		"args":       func(p *domain.BuildPlan) { p.Command.Args = []string{"go", "build"} },
		"env":        func(p *domain.BuildPlan) { p.Command.Env = []string{"GOFLAGS=-mod=mod"} },
		"binary":     func(p *domain.BuildPlan) { p.Binary = "/work/source/etcd/e368e368/bin/etcd2" },
		"work tree":  func(p *domain.BuildPlan) { p.Source.Resolved.WorkTree = "/home/me/etcd" },
		"no commit":  func(p *domain.BuildPlan) { p.Source.Resolved.Commit = "" },
	} {
		other := base
		other.Command.Args = slices.Clone(base.Command.Args)
		change(&other)
		if base.SameBuild(other) && other.SameBuild(base) {
			t.Errorf("plans that differ in %s are the same build", name)
		}
	}
}

func TestBuildSourceOverlayFlag(t *testing.T) {
	for name, c := range map[string]struct {
		src  domain.BuildSource
		want string
		err  error
	}{
		"no edit":          {domain.BuildSource{}, "", nil},
		"edit":             {domain.BuildSource{Edit: "abc", Overlay: "/work/edits/abc/overlay.json"}, "-overlay=/work/edits/abc/overlay.json", nil},
		"relative overlay": {domain.BuildSource{Edit: "abc", Overlay: "edits/overlay.json"}, "", domain.ErrInvalidPath},
		"space":            {domain.BuildSource{Edit: "abc", Overlay: "/work/my edits/overlay.json"}, "", domain.ErrInvalidPath},
		"edit only":        {domain.BuildSource{Edit: "abc"}, "", domain.ErrInvalidArgument},
		"overlay only":     {domain.BuildSource{Overlay: "/work/edits/abc/overlay.json"}, "", domain.ErrInvalidArgument},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := c.src.OverlayFlag()
			if got != c.want || !errors.Is(err, c.err) {
				t.Errorf("OverlayFlag = %q, %v, want %q, %v", got, err, c.want, c.err)
			}
		})
	}
}

func TestProbePoint(t *testing.T) {
	cases := []struct {
		name  string
		probe domain.Probe
		point domain.ProbePoint
		ok    bool
	}{
		{"entry", domain.Probe{}, domain.ProbeEntry, true},
		{"line", domain.Probe{File: "pkg/a/a.go", Line: 10}, domain.ProbeLine, true},
		{"return", domain.Probe{Return: true}, domain.ProbeReturn, true},
		{"line and return", domain.Probe{File: "pkg/a/a.go", Line: 10, Return: true}, domain.ProbeLine, false},
		{"file without line", domain.Probe{File: "pkg/a/a.go"}, domain.ProbeLine, false},
		{"line without file", domain.Probe{Line: 10}, domain.ProbeLine, false},
		{"negative line", domain.Probe{File: "pkg/a/a.go", Line: -1}, domain.ProbeLine, false},
		{"absolute file", domain.Probe{File: "/src/pkg/a/a.go", Line: 10}, domain.ProbeLine, false},
		{"unclean file", domain.Probe{File: "pkg/../pkg/a/a.go", Line: 10}, domain.ProbeLine, false},
		{"file outside", domain.Probe{File: "../a.go", Line: 10}, domain.ProbeLine, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := c.probe.ValidatePoint()
			if (err == nil) != c.ok {
				t.Fatalf("ValidatePoint() = %v, want ok %v", err, c.ok)
			}
			if err != nil && !errors.Is(err, domain.ErrInvalidArgument) {
				t.Errorf("ValidatePoint() = %v, want ErrInvalidArgument", err)
			}
			if c.ok && c.probe.Point() != c.point {
				t.Errorf("Point() = %q, want %q", c.probe.Point(), c.point)
			}
		})
	}
}

func TestNearestInComponent(t *testing.T) {
	at := func(sec int64, c domain.ComponentName, p domain.ProbeID) domain.Observation {
		return domain.ObservedEvent(domain.Event{Component: c, Probe: p, Time: time.Unix(sec, 0)})
	}
	access := func(sec int64, c domain.ComponentName) domain.Observation {
		return domain.ObservedAccess(domain.Access{Component: c, Time: time.Unix(sec, 0)})
	}
	events := []domain.Observation{
		at(1, "kcm", "add"),     // 0
		at(3, "kcm", "sync"),    // 1
		at(2, "kcm", "sync"),    // 2: 並びでは後でも、時刻が近い
		at(2, "kcm", "other"),   // 3: 別の観測する箇所は別に絞る
		at(5, "apiserver", "r"), // 4
		at(6, "apiserver", "r"), // 5
		access(4, "kcm"),        // 6: アクセスはアクセスどうしで絞る
		access(3, "kcm"),        // 7
	}
	basis := []domain.CorrelationKey{{Kind: "k", Value: "v"}}
	links := []domain.ObservationLink{
		{From: 0, To: 1, Basis: basis},
		{From: 0, To: 2, Basis: basis},
		{From: 0, To: 3, Basis: basis},
		{From: 0, To: 4, Basis: basis}, // コンポーネントをまたぐものはすべて残す
		{From: 0, To: 5, Basis: basis},
		{From: 0, To: 6, Basis: basis},
		{From: 0, To: 7, Basis: basis},
		{From: 0, To: 9, Basis: basis}, // 範囲の外は捨てる
	}
	var got [][2]int
	for _, l := range domain.NearestInComponent(events, links) {
		got = append(got, [2]int{l.From, l.To})
	}
	want := [][2]int{{0, 2}, {0, 3}, {0, 4}, {0, 5}, {0, 7}}
	if !slices.Equal(got, want) {
		t.Errorf("NearestInComponent = %v, want %v", got, want)
	}
}

func TestDetailedFunctionValidate(t *testing.T) {
	ok := domain.DetailedFunction{Component: "kube-controller-manager", Function: "pkg.f"}
	if err := ok.Validate(); err != nil {
		t.Errorf("Validate(%+v) = %v", ok, err)
	}
	for _, f := range []domain.DetailedFunction{
		{Function: "pkg.f"},
		{Component: "kube-controller-manager"},
		{Component: "kube-controller-manager", Function: "pkg.f", Limit: -1},
		{Component: "kube-controller-manager", Function: "pkg.f", Limit: domain.MaxCaptureLimit + 1},
	} {
		if err := f.Validate(); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("Validate(%+v) = %v, want ErrInvalidArgument", f, err)
		}
	}
	if ok.Key() != (domain.DetailedFunctionKey{Component: ok.Component, Function: ok.Function}) {
		t.Errorf("Key() = %+v", ok.Key())
	}
}

// スナップショットを取る回数は、0 ならデフォルトの 3、1 から MaxCaptureLimit まではその数。
func TestDetailedFunctionCaptureLimit(t *testing.T) {
	f := domain.DetailedFunction{Component: "kube-controller-manager", Function: "pkg.f"}
	if got := f.CaptureLimit(); got != domain.DefaultCaptureLimit {
		t.Errorf("CaptureLimit with no limit = %d, want %d", got, domain.DefaultCaptureLimit)
	}
	for _, n := range []int{1, domain.MaxCaptureLimit} {
		f.Limit = n
		if err := f.Validate(); err != nil {
			t.Errorf("Validate with limit %d: %v", n, err)
		}
		if got := f.CaptureLimit(); got != n {
			t.Errorf("CaptureLimit = %d, want %d", got, n)
		}
	}
}
