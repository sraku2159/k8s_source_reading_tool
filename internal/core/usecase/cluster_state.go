package usecase

import (
	"context"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// clusterState は、Cluster が覚えていて、操作の途中でも待たずに読めるもの（用意したソース、起動したプロセス、設定値など）。
// 書き換えるのは、Cluster.lock を取った操作だけにする。failures だけは、RelayStates が書き換える。どのメソッドも中で
// ロックを取り、待たせるものを呼ばずに放すので、同時に呼んでよい。newClusterState で作る。
type clusterState struct {
	// mu は、watchers のほかのすべてを守る。
	mu sync.Mutex
	// sources は、コンポーネントごとに、最後に成功したビルドのソース（Cluster.Sources）。起動の順に並べる。
	sources []ComponentSource
	// selected は、コンポーネントごとに、最後に選んで用意したソース（Cluster.SelectedSources）。起動の順に並べる。
	selected []ComponentSource
	// lastStarted は、最後の起動の内容（Cluster.LastStarted）。
	lastStarted LastStart
	// plans は、コンポーネントごとに最後に成功したビルドの計画。同じ計画のビルドを省くのに使う。
	plans map[domain.ComponentName]domain.BuildPlan
	// settings は、コンポーネントごとに最後にビルドに使った設定値。ないものはデフォルトの設定にする。
	settings map[domain.ComponentName]domain.Settings
	// started は、コンポーネントごとに、Cluster が最後に起動して、そのあと止めていないプロセス。targets が返す。
	started map[domain.ComponentName]domain.Process
	// launched は、コンポーネントごとに、Cluster が最後に起動したプロセスのソース。started と違い、止めても残す（止められ
	// なかったプロセスのソースも分かるように）。
	launched map[domain.ComponentName]domain.PreparedSource
	// failures は、コンポーネントごとの、起動し直していないプロセスの失敗。
	failures map[domain.ComponentName]ProcessFailure
	// fits は、コンポーネントごとの、最後の起動で引数を合わせた結果。
	fits map[domain.ComponentName]launchFit

	// watchMu は watchers を守る。mu と一緒には取らない。
	watchMu  sync.Mutex
	watchers map[chan struct{}]struct{}
}

// newClusterState は、最後の起動の内容が last で、ほかは何も覚えていない clusterState を返す。
func newClusterState(last LastStart) *clusterState {
	return &clusterState{
		lastStarted: last.clone(),
		plans:       map[domain.ComponentName]domain.BuildPlan{},
		settings:    map[domain.ComponentName]domain.Settings{},
		started:     map[domain.ComponentName]domain.Process{},
		launched:    map[domain.ComponentName]domain.PreparedSource{},
		failures:    map[domain.ComponentName]ProcessFailure{},
		fits:        map[domain.ComponentName]launchFit{},
		watchers:    map[chan struct{}]struct{}{},
	}
}

func (s *clusterState) allSources() []ComponentSource {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneSources(s.sources)
}

// setAllSources は、ソースの一覧を list に置き換えて、知らせる（notify）。
func (s *clusterState) setAllSources(list []ComponentSource) {
	defer s.notify()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sources = cloneSources(list)
}

func (s *clusterState) selectedSources() []ComponentSource {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneSources(s.selected)
}

func (s *clusterState) setSelectedSources(list []ComponentSource) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.selected = cloneSources(list)
}

// source は、最後に成功したビルドのソースのうち、name のものを返す。なければ false。
func (s *clusterState) source(name domain.ComponentName) (domain.PreparedSource, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return sourceOf(s.sources, name)
}

// edit は、name の最後に成功したビルドに重ねた書き換えのバージョンを返す。ビルドがないか、重ねていなければ空。
func (s *clusterState) edit(name domain.ComponentName) domain.EditVersionID {
	ps, _ := s.source(name)
	return ps.Build.Edit
}

// setSource は、最後に成功したビルドのソースと、最後に選んだソースの、name の行を ps にする。
// targets が返すソースも変わるが、知らせは送らない。呼び出し側がこのあと再起動するときに、clearStarted が送るため。
func (s *clusterState) setSource(name domain.ComponentName, ps domain.PreparedSource) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, list := range [][]ComponentSource{s.sources, s.selected} {
		for i := range list {
			if list[i].Component == name {
				list[i].Source = ps
			}
		}
	}
}

func (s *clusterState) lastStart() LastStart {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastStarted.clone()
}

func (s *clusterState) setLastStart(last LastStart) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastStarted = last.clone()
}

// plan は、name の最後に成功したビルドの計画を返す。まだなければ false。
func (s *clusterState) plan(name domain.ComponentName) (domain.BuildPlan, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.plans[name]
	return p, ok
}

func (s *clusterState) setPlan(name domain.ComponentName, p domain.BuildPlan) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.plans[name] = p
}

// componentSettings は、name に最後にビルドに使った設定値を返す。なければ空の設定値。
func (s *clusterState) componentSettings(name domain.ComponentName) domain.Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneSettings(s.settings[name])
}

func (s *clusterState) setComponentSettings(name domain.ComponentName, settings domain.Settings) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settings[name] = cloneSettings(settings)
}

// targets は、起動して止めていないプロセスを、そのソースの参照先と組にして、起動の順に返す。
func (s *clusterState) targets() []Target {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Target
	for _, v := range s.sources {
		if p, ok := s.started[v.Component]; ok {
			out = append(out, Target{Process: p, Source: v.Source.Build.Resolved, Edit: v.Source.Build.Edit})
		}
	}
	return out
}

// setStarted は、name のプロセス p を追跡の対象に入れ、そのソースを覚える。知らせ（notify）は送らない。呼び出し側が、
// ClusterConfig.BeforeRun のあとに送るため。
func (s *clusterState) setStarted(name domain.ComponentName, p domain.Process) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.started[name] = p
	if ps, ok := sourceOf(s.sources, name); ok {
		s.launched[name] = ps
	}
}

// clearStarted は、name のプロセスを追跡の対象から外して、知らせる（notify）。
func (s *clusterState) clearStarted(name domain.ComponentName) {
	defer s.notify()
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.started, name)
}

// launchedSources は、names のコンポーネントを最後に起動したソースを、names の順に返す。known が false なら、起動したことを
// 覚えていないコンポーネントがある。
func (s *clusterState) launchedSources(names []domain.ComponentName) (sources []ComponentSource, known bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	known = true
	for _, name := range names {
		if ps, ok := s.launched[name]; ok {
			sources = append(sources, ComponentSource{Component: name, Source: ps})
		} else {
			known = false
		}
	}
	return cloneSources(sources), known
}

// fit は、name の最後の起動での、引数の渡し方と合わせた結果を返す。まだ起動していなければ false。
func (s *clusterState) fit(name domain.ComponentName) (launchFit, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.fits[name]
	return f, ok
}

func (s *clusterState) setFit(name domain.ComponentName, f launchFit) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fits[name] = f
}

// failure は、name の覚えている失敗を返す。なければ nil。
func (s *clusterState) failure(name domain.ComponentName) *ProcessFailure {
	s.mu.Lock()
	defer s.mu.Unlock()
	if f, ok := s.failures[name]; ok {
		return &f
	}
	return nil
}

// recordFailure は、変化 change を受けたあとの失敗（nextFailure）を覚え、それを返す。プロセスが失敗していなければ、覚えていた
// 失敗を消して nil を返す。
func (s *clusterState) recordFailure(change domain.StateChange) *ProcessFailure {
	s.mu.Lock()
	defer s.mu.Unlock()
	var prev *ProcessFailure
	if f, ok := s.failures[change.Component]; ok {
		prev = &f
	}
	next := nextFailure(prev, change)
	if next == nil {
		delete(s.failures, change.Component)
		return nil
	}
	s.failures[change.Component] = *next
	return next
}

// watch は、targets が返すものが変わりうるときに知らせるチャネルを返す（Cluster.WatchTargets）。
func (s *clusterState) watch(ctx context.Context) <-chan struct{} {
	ch := make(chan struct{}, 1)
	s.watchMu.Lock()
	s.watchers[ch] = struct{}{}
	s.watchMu.Unlock()
	go func() {
		<-ctx.Done()
		s.watchMu.Lock()
		defer s.watchMu.Unlock()
		delete(s.watchers, ch)
		close(ch)
	}()
	return ch
}

// notify は、watch のすべての受け手に知らせる。受け手がすぐ targets を読み直せるよう、mu を放してから呼ぶ。
func (s *clusterState) notify() {
	s.watchMu.Lock()
	defer s.watchMu.Unlock()
	for ch := range s.watchers {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// sourceOf は、list から name のソースを返す。なければ false。
func sourceOf(list []ComponentSource, name domain.ComponentName) (domain.PreparedSource, bool) {
	for _, v := range list {
		if v.Component == name {
			return v.Source, true
		}
	}
	return domain.PreparedSource{}, false
}
