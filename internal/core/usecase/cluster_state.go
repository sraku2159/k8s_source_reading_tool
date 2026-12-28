package usecase

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// clusterState は、Cluster が覚えていて、操作の途中でも待たずに読めるもの（用意したソース、起動したプロセス、設定値など）。
// 書き換えるのは、Cluster.lock を取った操作だけにする。failures、launches、unfinishedStops は RelayStates が、restartRetries は NoteRestartRetry が書き換える。どのメソッドも中で
// ロックを取り、待たせるものを呼ばずに放すので、同時に呼んでよい。newClusterState で作る。
type clusterState struct {
	// mu は、changes のほかのすべてを守る。
	mu sync.Mutex
	// sources は、コンポーネントごとに、最後に成功したビルドのソース（Cluster.Sources）。起動の順に並べる。
	sources []ComponentSource
	// selected は、コンポーネントごとに、最後に選んで用意したソース（Cluster.SelectedSources）。起動の順に並べる。
	selected []ComponentSource
	// lastStarted は、最後の起動の内容（Cluster.LastStarted）。
	lastStarted LastStart
	// builds は、コンポーネントごとに最後に成功したビルド。同じビルドを省くのに使う。
	builds map[domain.ComponentName]finishedBuild
	// settings は、コンポーネントごとに、sources のビルドに使った設定値。ないものはデフォルトの設定にする。ほかのコンポーネントの
	// ビルドに失敗した Start の設定値は入れない（動いているのは前のビルドなので）。
	settings map[domain.ComponentName]domain.Settings
	// started は、コンポーネントごとに、Cluster が最後に起動して、そのあと止めていないプロセス。
	started map[domain.ComponentName]startedProcess
	// launched は、コンポーネントごとに、Cluster が最後に起動したプロセスのビルド。sources と settings は、次のビルドに成功すると、
	// 前のプロセスを止める前に新しくなるので、プロセスのソースと設定値はこちらで引く。started と違い、止めても残す（止められなかった
	// プロセスのソースも分かるように）。
	launched map[domain.ComponentName]launchedBuild
	// processes は、コンポーネントごとに、いまの sources と settings のビルドを起動したプロセスのうち、最後のもの。止めても残し、
	// ソースを変えると消す。起動し直したバイナリが sources のものかを確かめるのと、LastStart に残すのに使う。
	processes map[domain.ComponentName]domain.Process
	// failures は、コンポーネントごとの、起動し直していないプロセスの失敗。
	failures map[domain.ComponentName]ProcessFailure
	// restartRetries は、コンポーネントごとの、自分で終わったあとの起動し直しを、もう一度試す時刻（Cluster.NoteRestartRetry）。
	restartRetries map[domain.ComponentName]time.Time
	// launches は、コンポーネントごとの、受け取った変化から分かる最後の起動。
	launches map[domain.ComponentName]launch
	// unfinishedStops は、コンポーネントごとの、プロセスを止め終えられない理由。止めている途中でなければ、ない。
	unfinishedStops map[domain.ComponentName]string
	// fits は、コンポーネントごとの、最後の起動で引数を合わせた結果。
	fits map[domain.ComponentName]launchFit
	// notRestored は、バックエンドを起動し直したあとに読み戻せなかったもの（Cluster.NotRestored）。
	notRestored []RestoreProblem

	// changes は、targets が返すものが変わりうることを知らせる。受信側がすぐ targets を読み直せるよう、mu を放してから使う。
	changes notifier
}

// startedProcess は、Cluster が起動して、そのあと止めていないプロセス。
type startedProcess struct {
	process domain.Process
	// restartFailed は、自分で終わったあとの起動し直しに失敗したか。もう起動し直しを試したので、process が終わっていることは分かって
	// いる。アタッチできないので targets には入れないが、利用者が止めたものとは違い、起動し直しをまた試してよい（isStarted）。
	restartFailed bool
}

// launchedBuild は、起動したプロセスのビルドの、ソースと設定値。
type launchedBuild struct {
	source   domain.PreparedSource
	settings domain.Settings
}

// finishedBuild は、成功したビルド。
type finishedBuild struct {
	// id は計画の ID（domain.BuildPlan.ID）。
	id       domain.BuildID
	source   domain.BuildSource
	settings domain.Settings
	// at は、ビルドを終えた時刻（domain.BuildStatus.Time）。バックエンドを起動し直したあとに、最後のビルドがこれかを確かめるのに
	// 使う。読めなかったらゼロ値。
	at time.Time
}

// newClusterState は、最後の起動の内容が last で、ほかは何も覚えていない clusterState を返す。
func newClusterState(last LastStart) *clusterState {
	return &clusterState{
		lastStarted:     last.clone(),
		builds:          map[domain.ComponentName]finishedBuild{},
		settings:        map[domain.ComponentName]domain.Settings{},
		started:         map[domain.ComponentName]startedProcess{},
		launched:        map[domain.ComponentName]launchedBuild{},
		processes:       map[domain.ComponentName]domain.Process{},
		failures:        map[domain.ComponentName]ProcessFailure{},
		restartRetries:  map[domain.ComponentName]time.Time{},
		unfinishedStops: map[domain.ComponentName]string{},
		launches:        map[domain.ComponentName]launch{},
		fits:            map[domain.ComponentName]launchFit{},
	}
}

func (s *clusterState) allSources() []ComponentSource {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneSources(s.sources)
}

// setAllSources は、ソースの一覧を list に、設定値を settings に置き換えて、知らせる（notify）。すべてのコンポーネントのソースが分かるので、読み戻せ
// なかったものはなくなる。
func (s *clusterState) setAllSources(list []ComponentSource, settings map[domain.ComponentName]domain.Settings) {
	defer s.notify()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sources = cloneSources(list)
	for name, v := range settings {
		s.settings[name] = cloneSettings(v)
	}
	clear(s.processes)
	s.notRestored = nil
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

// setSource は、最後に成功したビルドのソースと、最後に選んだソースの、name の行を ps にし、設定値を settings にする。
// targets が返すものは変わらない（動いているプロセスは、前のソースから起動したもの）。
func (s *clusterState) setSource(name domain.ComponentName, ps domain.PreparedSource, settings domain.Settings) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settings[name] = cloneSettings(settings)
	delete(s.processes, name)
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

// rememberLastStart は、渡し方 launch と、いまのソース、設定値、プロセスを、最後の起動の内容にして返す。読み戻せなかった
// コンポーネントは、前の内容を引き継ぐ（変えた設定値と、読み戻せなかった原因を、次にバックエンドを起動し直したときも失わないように）。
func (s *clusterState) rememberLastStart(launch domain.LaunchMode) LastStart {
	s.mu.Lock()
	defer s.mu.Unlock()
	last := LastStart{Sources: s.sources, Launch: launch, Components: map[domain.ComponentName]StartedComponent{}}
	if len(s.notRestored) > 0 {
		last = s.lastStarted.clone()
		last.Launch = launch
		for i, v := range last.Sources {
			if ps, ok := sourceOf(s.sources, v.Component); ok {
				last.Sources[i].Source = ps
			}
		}
	}
	for _, v := range s.sources {
		last.Components[v.Component] = StartedComponent{
			Settings: s.settings[v.Component],
			Process:  s.processes[v.Component],
			Build:    s.recordedBuild(v.Component, v.Source.Build),
		}
	}
	s.lastStarted = last.clone()
	return last.clone()
}

// restore は、読み戻した内容 last を、ソース、設定値、起動したプロセスにして、知らせる（notify）。running は、いま動いている
// コンポーネント。
func (s *clusterState) restore(last LastStart, running map[domain.ComponentName]bool) {
	defer s.notify()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sources, s.selected = cloneSources(last.Sources), cloneSources(last.Sources)
	for name, c := range last.Components {
		s.settings[name] = cloneSettings(c.Settings)
	}
	for _, v := range last.Sources {
		p := last.Components[v.Component].Process
		if p == (domain.Process{}) {
			continue
		}
		s.processes[v.Component] = p
		if running[v.Component] {
			s.started[v.Component] = startedProcess{process: p}
			s.launched[v.Component] = launchedBuild{source: v.Source, settings: cloneSettings(last.Components[v.Component].Settings)}
		}
	}
}

func (s *clusterState) problems() []RestoreProblem {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.notRestored)
}

func (s *clusterState) setNotRestored(problems []RestoreProblem) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.notRestored = slices.Clone(problems)
}

// build は、name の最後に成功したビルドを返す。まだなければ false。
func (s *clusterState) build(name domain.ComponentName) (finishedBuild, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.builds[name]
	return b, ok
}

func (s *clusterState) setBuild(name domain.ComponentName, b finishedBuild) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.builds[name] = b
}

// recordedBuild は、name の最後のビルドが、いまの sources と settings のものなら、その記録を返す。ほかのコンポーネントのビルドに
// 失敗した Start のビルドは、sources と違うソースのものなので、ゼロ値を返す。mu を持って呼ぶ。
func (s *clusterState) recordedBuild(name domain.ComponentName, src domain.BuildSource) RecordedBuild {
	b, ok := s.builds[name]
	if !ok || b.source.Resolved.Commit != src.Resolved.Commit || b.source.Edit != src.Edit || !sameSettings(b.settings, s.settings[name]) {
		return RecordedBuild{}
	}
	return RecordedBuild{ID: b.id, At: b.at}
}

// componentSettings は、name に最後にビルドに使った設定値を返す。なければ空の設定値。
func (s *clusterState) componentSettings(name domain.ComponentName) domain.Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneSettings(s.settings[name])
}

// process は、name のいまのビルドを最後に起動したプロセスを返す。まだ起動していなければ false。
func (s *clusterState) process(name domain.ComponentName) (domain.Process, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.processes[name]
	return p, ok
}

// targets は、起動して止めていないプロセスを、そのプロセスを起動したソースの参照先と組にして、起動の順に返す。sources とは組にしない
// （次のビルドに成功してから前のプロセスを止め終わるまで、違うソースの行で追跡してしまうため）。起動し直しに失敗したものは入れない
// （終わったプロセスにはアタッチできず、ほかのコンポーネントの記録も始められなくなるため）。
func (s *clusterState) targets() []Target {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Target
	for _, v := range s.sources {
		if p, ok := s.started[v.Component]; ok && !p.restartFailed {
			src := s.launched[v.Component].source.Build
			out = append(out, Target{Process: p.process, Source: src.Resolved, Edit: src.Edit})
		}
	}
	return out
}

// setStarted は、name のプロセス p を追跡の対象に入れ、そのソースと設定値を覚える。通知（notify）は送らない。呼び出し側が、
// ClusterConfig.BeforeRun のあとに送るため。
func (s *clusterState) setStarted(name domain.ComponentName, p domain.Process) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.started[name] = startedProcess{process: p}
	s.processes[name] = p
	delete(s.restartRetries, name)
	if ps, ok := sourceOf(s.sources, name); ok {
		s.launched[name] = launchedBuild{source: ps, settings: cloneSettings(s.settings[name])}
	}
}

// clearStarted は、name のプロセスを追跡の対象から外して、知らせる（notify）。
func (s *clusterState) clearStarted(name domain.ComponentName) {
	defer s.notify()
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.started, name)
	delete(s.restartRetries, name)
}

// setRestartFailed は、自分で終わった name の起動し直しに失敗したことを覚え、追跡の対象から外して、知らせる（notify）。起動し直しの
// 途中で clearStarted を呼んでいたら、何もしない。
func (s *clusterState) setRestartFailed(name domain.ComponentName) {
	defer s.notify()
	s.mu.Lock()
	defer s.mu.Unlock()
	if p, ok := s.started[name]; ok {
		p.restartFailed = true
		s.started[name] = p
	}
}

// isStarted は、name のプロセスを Cluster が起動して、そのあと止めていないかを返す。プロセスが自分で終わっていても、その起動し直しに
// 失敗していても true。
func (s *clusterState) isStarted(name domain.ComponentName) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.started[name]
	return ok
}

// launchedSources は、names のコンポーネントを最後に起動したソースを、names の順に返す。known が false なら、起動したことを
// 覚えていないコンポーネントがある。
func (s *clusterState) launchedSources(names []domain.ComponentName) (sources []ComponentSource, known bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	known = true
	for _, name := range names {
		if b, ok := s.launched[name]; ok {
			sources = append(sources, ComponentSource{Component: name, Source: b.source})
		} else {
			known = false
		}
	}
	return cloneSources(sources), known
}

// launchedSettings は、name を最後に起動したビルドの設定値を返す。起動していなければ空の設定値。
func (s *clusterState) launchedSettings(name domain.ComponentName) domain.Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneSettings(s.launched[name].settings)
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

// recordFailure は、変化 change を受けたあとの失敗（nextFailure）を、失敗したプロセスの起動を始めた時刻と一緒に覚え、それを返す。プロセスが失敗していなければ、覚えていた
// 失敗を消して nil を返す。
func (s *clusterState) recordFailure(change domain.StateChange) *ProcessFailure {
	s.mu.Lock()
	defer s.mu.Unlock()
	var prev *ProcessFailure
	if f, ok := s.failures[change.Component]; ok {
		prev = &f
	}
	s.launches[change.Component] = nextLaunch(s.launches[change.Component], change)
	next := nextFailure(prev, change)
	if next == nil {
		delete(s.failures, change.Component)
		return nil
	}
	next.StartedAt = s.launches[change.Component].At
	s.failures[change.Component] = *next
	return next
}

// restartRetry は、name の起動し直しをもう一度試す時刻を返す。試さなければゼロ値。もう過ぎた時刻のこともある。
func (s *clusterState) restartRetry(name domain.ComponentName) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.restartRetries[name]
}

// setRestartRetry は、name の起動し直しをもう一度試す時刻を at にする。そのあいだに利用者が止めたか、ビルドし直しているなら、もう
// 試さないので、何もしない。
func (s *clusterState) setRestartRetry(name domain.ComponentName, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.started[name]; ok {
		s.restartRetries[name] = at
	}
}

// unfinishedStop は、name のプロセスを止め終えられない理由を返す。なければ空。
func (s *clusterState) unfinishedStop(name domain.ComponentName) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.unfinishedStops[name]
}

// recordUnfinishedStop は、変化 change を受けたあとの、プロセスを止め終えられない理由（nextUnfinishedStop）を覚え、それを返す。
func (s *clusterState) recordUnfinishedStop(change domain.StateChange) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := nextUnfinishedStop(s.unfinishedStops[change.Component], change)
	if next == "" {
		delete(s.unfinishedStops, change.Component)
	} else {
		s.unfinishedStops[change.Component] = next
	}
	return next
}

// watch は、targets が返すものが変わりうるときに知らせるチャネルを返す（Cluster.WatchTargets）。
func (s *clusterState) watch(ctx context.Context) <-chan struct{} { return s.changes.watch(ctx) }

// notify は、watch のすべての受信側に知らせる。mu を放してから呼ぶ。
func (s *clusterState) notify() { s.changes.notify() }

// sourceOf は、list から name のソースを返す。なければ false。
func sourceOf(list []ComponentSource, name domain.ComponentName) (domain.PreparedSource, bool) {
	for _, v := range list {
		if v.Component == name {
			return v.Source, true
		}
	}
	return domain.PreparedSource{}, false
}
