package usecase

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// TestClusterStateNotifies は、setAllSources と clearStarted が追跡の対象の変化を知らせ、setStarted は知らせない（BeforeRun の
// あとに送るため）ことを確かめる。
func TestClusterStateNotifies(t *testing.T) {
	const name = domain.ComponentName("kube-apiserver")
	s := newClusterState(LastStart{})
	changed := s.watch(t.Context())
	for _, step := range []struct {
		name     string
		change   func()
		notified bool
		targets  int
	}{
		{"setAllSources", func() { s.setAllSources([]ComponentSource{{Component: name}}, nil) }, true, 0},
		{"setStarted", func() { s.setStarted(name, domain.Process{Component: name, PID: 1}) }, false, 1},
		{"notify", s.notify, true, 1},
		{"clearStarted", func() { s.clearStarted(name) }, true, 0},
	} {
		step.change()
		select {
		case <-changed:
			if !step.notified {
				t.Errorf("%s notified the watchers, want no notification", step.name)
			}
		default:
			if step.notified {
				t.Errorf("%s did not notify the watchers", step.name)
			}
		}
		if got := len(s.targets()); got != step.targets {
			t.Errorf("after %s: got %d targets, want %d", step.name, got, step.targets)
		}
	}
}

// TestClusterStateKeepsItsOwnSources は、渡した一覧や返した一覧を呼び出し側が書き換えても、覚えているものが変わらないことを
// 確かめる。
func TestClusterStateKeepsItsOwnSources(t *testing.T) {
	const name = domain.ComponentName("etcd")
	list := []ComponentSource{{Component: name, Source: domain.PreparedSource{Name: "etcd"}}}
	s := newClusterState(LastStart{Sources: list})
	s.setAllSources(list, nil)
	s.setSelectedSources(list)
	list[0].Source.Name = "changed"
	for what, read := range map[string]func() []ComponentSource{
		"allSources":      s.allSources,
		"selectedSources": s.selectedSources,
		"lastStart":       func() []ComponentSource { return s.lastStart().Sources },
	} {
		read()[0].Source.Name = "changed"
		if got := read()[0].Source.Name; got != "etcd" {
			t.Errorf("%s: got source %q, want %q", what, got, "etcd")
		}
	}
}

// ソースと設定値を変えて起動し直すときも、ビルドし直したときも、前のプロセスを止めるまでは、追跡の対象のソースと設定値は前のプロセスを
// 起動したときのもの。新しいソースと組にすると違う行で追跡し、新しい設定値を使うとトレースの見出しがステップと合わなくなる。
func TestTargetsKeepTheBuildTheProcessWasLaunchedFrom(t *testing.T) {
	const name = domain.ComponentName("etcd")
	built := func(commit string, edit domain.EditVersionID) domain.PreparedSource {
		return domain.PreparedSource{Name: "etcd", Build: domain.BuildSource{Resolved: domain.ResolvedSource{Commit: commit}, Edit: edit}}
	}
	list := func(src domain.PreparedSource) []ComponentSource {
		return []ComponentSource{{Component: name, Source: src}}
	}
	verbosity := func(v string) domain.Settings { return domain.Settings{Flags: map[string]string{"v": v}} }
	of := func(settings domain.Settings) map[domain.ComponentName]domain.Settings {
		return map[domain.ComponentName]domain.Settings{name: settings}
	}
	for _, tt := range []struct {
		name  string
		build func(*clusterState, domain.PreparedSource, domain.Settings)
	}{
		{"start another version", func(s *clusterState, src domain.PreparedSource, settings domain.Settings) {
			s.setAllSources(list(src), of(settings))
		}},
		{"rebuild", func(s *clusterState, src domain.PreparedSource, settings domain.Settings) {
			s.setSource(name, src, settings)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newClusterState(LastStart{})
			s.setAllSources(list(built("old", "edit-1")), of(verbosity("2")))
			old := domain.Process{Component: name, PID: 1}
			s.setStarted(name, old)
			check := func(when string, want Target, settings domain.Settings) {
				t.Helper()
				if got := s.launchedSettings(name); !sameSettings(got, settings) {
					t.Errorf("settings %s = %+v, want %+v", when, got, settings)
				}
				if got := s.targets(); len(got) != 1 || got[0] != want {
					t.Errorf("targets %s = %+v, want %+v", when, got, want)
				}
			}
			check("after the first launch", Target{Process: old, Source: domain.ResolvedSource{Commit: "old"}, Edit: "edit-1"}, verbosity("2"))
			tt.build(s, built("new", "edit-2"), verbosity("4"))
			check("after the build of the new source", Target{Process: old, Source: domain.ResolvedSource{Commit: "old"}, Edit: "edit-1"}, verbosity("2"))
			p := domain.Process{Component: name, PID: 2}
			s.setStarted(name, p)
			check("after the second launch", Target{Process: p, Source: domain.ResolvedSource{Commit: "new"}, Edit: "edit-2"}, verbosity("4"))
		})
	}
}
