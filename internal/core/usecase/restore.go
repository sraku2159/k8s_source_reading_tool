package usecase

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// このファイルは、バックエンドだけを起動し直したときに、最後の起動の記録（LastStart）から Cluster が覚えていたことを読み戻す
// （#993、docs/decisions/0018-box-restart.md の 2026-12-24 の追記）。コンポーネントは別のコンテナで動き続けているので、読み戻さ
// ないと、画面は「起動中」なのに、ビルドし直しも記録もできない。

// LastStart は、最後の起動と、そのあとのビルドし直しの内容。ゼロ値は、まだ一度も起動していないこと。
type LastStart struct {
	// Sources は、ビルドに成功したソース。起動の順。
	Sources []ComponentSource
	// Launch は、起動の引数の渡し方。
	Launch domain.LaunchMode
	// Components は、コンポーネントごとの、Sources のほかに読み戻すもの。#993 より前のバックエンドが残した記録には何もない。
	Components map[domain.ComponentName]StartedComponent
}

// StartedComponent は、コンポーネント1つの、最後のビルドの設定値と、起動したプロセス。
type StartedComponent struct {
	Settings domain.Settings
	// Process は、Sources のソースと Settings から起動したプロセスのうち、最後のもの。止まっていることもある。まだ起動して
	// いなければゼロ値。
	Process domain.Process
	// Build は、Sources のソースと Settings のビルド。最後のビルドが違うものなら（ほかのコンポーネントのビルドに失敗した Start の
	// あとなど）、ゼロ値。この項目がない古い記録でもゼロ値。
	Build RecordedBuild
}

// RecordedBuild は、成功したビルドを、バックエンドを起動し直したあとにも見分けるためのもの。
type RecordedBuild struct {
	// ID は計画の ID（domain.BuildPlan.ID）。作業ツリーのビルドなら空。
	ID domain.BuildID
	// At は、ビルドを終えた時刻（domain.BuildStatus.Time）。
	At time.Time
}

func (l LastStart) clone() LastStart {
	out := LastStart{Sources: cloneSources(l.Sources), Launch: l.Launch, Components: maps.Clone(l.Components)}
	for name, c := range out.Components {
		c.Settings = cloneSettings(c.Settings)
		out.Components[name] = c
	}
	return out
}

// RestoreCause は、最後の起動の記録から読み戻せなかった原因の種類。
type RestoreCause string

const (
	// RestoreUnreadable は、記録のファイルを読めなかったこと。
	RestoreUnreadable RestoreCause = "unreadable"
	// RestoreOldRecord は、古いバックエンドが残した記録で、書き換え、設定値、プロセスが書かれていないこと。
	RestoreOldRecord RestoreCause = "old-record"
	// RestoreNoRecord は、そのコンポーネントが記録にないこと（定義に足したばかりなど）。
	RestoreNoRecord RestoreCause = "no-record"
	// RestoreSource は、ビルドに使ったソースが手元にないか、記録からたどれないこと。
	RestoreSource RestoreCause = "source"
	// RestoreState は、コンポーネントの状態を聞けなかったこと。
	RestoreState RestoreCause = "state"
	// RestoreChanging は、起動か停止の途中だったこと。
	RestoreChanging RestoreCause = "changing"
	// RestoreOtherProcess は、動いているプロセスが、記録にあるものと違うこと。
	RestoreOtherProcess RestoreCause = "other-process"
)

// RestoreProblem は、読み戻せなかったコンポーネントと、その理由。クラスタを起動し直すとなくなる。
type RestoreProblem struct {
	// Component は、読み戻せなかったコンポーネント。RestoreUnreadable では空（何も読み戻していない）。
	Component domain.ComponentName
	Cause     RestoreCause
	// Detail は、元のエラーの文。なければ空。
	Detail string
}

// NotRestoredError は、problems に name を読み戻せなかったことがあれば、その理由と直し方を domain.ErrNotReady で包んで返す。
// なければ nil。
func NotRestoredError(problems []RestoreProblem, name domain.ComponentName) error {
	for _, p := range problems {
		if p.Component == name || p.Component == "" {
			return fmt.Errorf("the last start was not restored after the backend restarted, so start the cluster again (%s: %s): %w", p.Cause, p.Detail, domain.ErrNotReady)
		}
	}
	return nil
}

// restoreError は、コンポーネントを読み戻せなかった理由。
type restoreError struct {
	cause RestoreCause
	err   error
}

func (e *restoreError) Error() string { return fmt.Sprintf("%s: %v", e.cause, e.err) }

func (e *restoreError) problem(name domain.ComponentName) RestoreProblem {
	return RestoreProblem{Component: name, Cause: e.cause, Detail: e.err.Error()}
}

// Restore は、前のバックエンドが残した記録（ClusterConfig.LastStarted）から、最後のビルドのソース、設定値、動いているプロセスを
// 読み戻す。バックエンドが始まったとき、操作を受け付ける前に1回呼ぶ。もう起動していれば何もしない。プロセスは起動も停止もしない。
//
// 動いているコンポーネントは、エージェントが答えるプロセスが、記録にあるものと同じときだけ読み戻す。違えば、どのソースから
// 起動したかが分からず、違うソースの行で追跡してしまうため。読み戻せなかったものは NotRestored で返す。
//
// 読み戻したプロセスは Targets に入り、WatchTargets で知らせる。Targets を見て動くもの（KeepNodes など）は、次に見たときから
// 動き出す。
//
// エージェントが時間内に答えなければ、そのコンポーネントを読み戻せなかったことにする。エラーを返すのは、コンポーネントの定義を
// 読めないときだけ。
func (c *Cluster) Restore(ctx context.Context) error {
	unlock, err := c.lock(ctx)
	if err != nil {
		return err
	}
	defer unlock()

	if c.lastStartedErr != nil {
		c.state.setNotRestored([]RestoreProblem{{Cause: RestoreUnreadable, Detail: c.lastStartedErr.Error()}})
		return nil
	}
	last := c.state.lastStart()
	if c.built != nil || len(last.Sources) == 0 {
		return nil
	}
	order, defs, _, err := c.definitions(ctx)
	if err != nil {
		return fmt.Errorf("restore the last start: %w", err)
	}
	built := preparedSources{}
	var problems []RestoreProblem
	running := map[domain.ComponentName]bool{}
	restored := LastStart{Launch: last.Launch, Components: map[domain.ComponentName]StartedComponent{}}
	for _, name := range order {
		ps, alive, failed := c.restoreComponent(ctx, defs[name], last)
		if failed != nil {
			problems = append(problems, failed.problem(name))
			// 次の起動で、変えた設定値が知らせずにデフォルトに戻らないように、設定値だけは読み戻す。
			if saved, ok := last.Components[name]; ok {
				restored.Components[name] = StartedComponent{Settings: saved.Settings}
			}
			continue
		}
		built = built.adding(defs[name], withoutEdit(ps))
		restored.Sources = append(restored.Sources, ComponentSource{Component: name, Source: ps})
		restored.Components[name] = last.Components[name]
		running[name] = alive
		c.restoreBuild(ctx, name, ps.Build, last.Components[name])
	}
	if len(restored.Sources) > 0 {
		c.built = &built
		c.launchMode = last.Launch
	}
	c.state.restore(restored, running)
	c.state.setNotRestored(problems)
	return nil
}

// NotRestored は、最後の Restore で読み戻せなかったものを、起動の順に返す。Start がすべてのビルドに成功すると空になる。
// 操作の途中でも待たずに答える。
func (c *Cluster) NotRestored() []RestoreProblem { return c.state.problems() }

// restoreTimeout は、1つのコンポーネントを読み戻すときに、エージェントの答えを待つ時間。答えないエージェントがあっても、
// ほかのコンポーネントを読み戻せるように、コンポーネントごとに数える。
const restoreTimeout = 5 * time.Second

// restoreComponent は、def のコンポーネントを記録 last から読み戻せるかを確かめ、ソースと、いま動いているかを返す。
func (c *Cluster) restoreComponent(ctx context.Context, def domain.ComponentDefinition, last LastStart) (ps domain.PreparedSource, running bool, failed *restoreError) {
	ctx, cancel := context.WithTimeout(ctx, restoreTimeout)
	defer cancel()
	fail := func(cause RestoreCause, err error) (domain.PreparedSource, bool, *restoreError) {
		return domain.PreparedSource{}, false, &restoreError{cause: cause, err: err}
	}
	saved, ok := sourceOf(last.Sources, def.Name)
	if !ok {
		return fail(RestoreNoRecord, fmt.Errorf("%s is not in the record", def.Name))
	}
	started, ok := last.Components[def.Name]
	if !ok {
		return fail(RestoreOldRecord, fmt.Errorf("%s is not fully recorded", def.Name))
	}
	ps, err := c.restoreSource(def, saved)
	if err != nil {
		return fail(RestoreSource, err)
	}
	state, err := c.processes.State(ctx, def.Name)
	if err != nil {
		return fail(RestoreState, err)
	}
	switch state {
	case domain.StateInitializing, domain.StateShuttingDown:
		return fail(RestoreChanging, fmt.Errorf("%s was %s", def.Name, state))
	case domain.StateRunning:
		if err := c.checkRunning(ctx, def.Name, started.Process); err != nil {
			return fail(RestoreOtherProcess, err)
		}
		return ps, true, nil
	default:
		return ps, false, nil
	}
}

// restoreBuild は、記録 saved のビルドが、いまも name の最後のビルドなら、覚え直す。次の起動で、同じバージョンをビルドし直さない
// ため。終えた時刻が違えば、記録を残したあとに別のビルドをしているので、覚えない（次の起動でビルドする）。
func (c *Cluster) restoreBuild(ctx context.Context, name domain.ComponentName, src domain.BuildSource, saved StartedComponent) {
	if saved.Build.ID == "" || saved.Build.At.IsZero() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, restoreTimeout)
	defer cancel()
	last, err := c.builds.LastBuild(ctx, name)
	if err != nil || last.Phase != domain.BuildSucceeded || !last.Time.Equal(saved.Build.At) {
		return
	}
	c.state.setBuild(name, finishedBuild{id: saved.Build.ID, source: src, settings: cloneSettings(saved.Settings), at: saved.Build.At})
}

// checkRunning は、動いている name のプロセスが want かを確かめる。StartHeld は、もう起動していれば、そのプロセスを返すだけで
// 何も始めない（port.ProcessSupervisor）。答えるのは、いま動いているプロセスを子として持つエージェントなので、コンテナを
// 作り直したあとに同じ PID が別のプロセスに付いても、間違えない。バイナリの複製のパスはビルドごとに違い、書き換えられない
// （domain.Process.BinaryPath）ので、同じパスなら、同じソースからビルドしたもの。
func (c *Cluster) checkRunning(ctx context.Context, name domain.ComponentName, want domain.Process) error {
	if want == (domain.Process{}) {
		return fmt.Errorf("the record has no process of %s", name)
	}
	got, err := c.processes.StartHeld(ctx, name)
	if err != nil {
		return err
	}
	if got == want {
		return nil
	}
	// 状態を聞いたあとに自分で終わっていると、StartHeld が新しいプロセスを始めている。何のソースかを確かめていないので止める。
	if state, err := c.processes.State(ctx, name); err == nil && state == domain.StateInitializing {
		if err := c.processes.Stop(ctx, name); err != nil {
			return fmt.Errorf("%s exited while it was checked, and the new process was not stopped: %w", name, err)
		}
	}
	return fmt.Errorf("%s runs as process %d of %s, but the record has process %d of %s", name, got.PID, got.BinaryPath, want.PID, want.BinaryPath)
}

// restoreSource は、記録のソース saved に、記録に残さないもの（取り出したディレクトリ、ビルドに使う Go、書き換えの JSON の場所）を
// 補ったものを返す。取り出したファイルが手元になければエラーを返す。
func (c *Cluster) restoreSource(def domain.ComponentDefinition, saved domain.PreparedSource) (domain.PreparedSource, error) {
	src := saved.Build.Resolved
	switch {
	case saved.Name != def.Source:
		return domain.PreparedSource{}, fmt.Errorf("%s was built from the source %q, but is now defined with %q", def.Name, saved.Name, def.Source)
	case src.Spec.Location == "":
		return domain.PreparedSource{}, fmt.Errorf("the location of the source of %s is not recorded", def.Name)
	}
	dir := src.WorkTree
	if dir == "" {
		var err error
		if dir, err = sourceDir(c.workDir, saved.Name, src.Commit); err != nil {
			return domain.PreparedSource{}, err
		}
	}
	choice, err := readGoVersion(c.preparer.goVersions(), c.preparer.readFile, dir)
	if err != nil {
		return domain.PreparedSource{}, fmt.Errorf("read the source of %s: %w", def.Name, err)
	}
	saved.Build.Dir, saved.Build.GoVersion = dir, choice.Version
	if saved.Build.Edit != "" {
		saved.Build.Overlay = c.overlayFile(saved.Build.Edit)
	}
	return saved, nil
}

// overlayFile は、書き換えたバージョン id をビルドに重ねる go build -overlay の JSON のパス。
func (c *Cluster) overlayFile(id domain.EditVersionID) string {
	return filepath.Join(c.editDir(id), "overlay.json")
}

// editDir は、書き換えたバージョン id のファイルを書き出すディレクトリ。
func (c *Cluster) editDir(id domain.EditVersionID) string {
	return filepath.Join(c.workDir, "edits", string(id))
}

// withoutEdit は、ps から、重ねた書き換えを除いたものを返す。
func withoutEdit(ps domain.PreparedSource) domain.PreparedSource {
	ps.Build.Edit, ps.Build.Overlay = "", ""
	return ps
}

// remember は、いまのソース、設定値、起動したプロセスを LastStarted が返すものにし、あれば SaveLastStarted で残す。Start の
// ビルドがすべて成功したとき、ビルドし直したとき、プロセスを起動したときに、c.running を持って呼ぶ。残せなければ、失敗を配信して続ける。
func (c *Cluster) remember(ctx context.Context) error {
	last := c.state.rememberLastStart(c.launchMode)
	if c.saveStarted == nil {
		return nil
	}
	if err := c.saveStarted(last); err != nil {
		return c.report(ctx, ProgressEvent{
			Step: StepRememberStart, Status: StatusFailed, Error: fmt.Sprintf("%s: %v", StepRememberStart, err),
		})
	}
	return nil
}
