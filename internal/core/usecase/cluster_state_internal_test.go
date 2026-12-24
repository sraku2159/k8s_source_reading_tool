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
