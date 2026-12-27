package usecasetest_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/laststart"
	sourceeditsfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourceedits/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// recordStarts は、最後の起動の内容を本物のファイルに残させ、そのファイルを返す。
func recordStarts(t *testing.T, h *harness) laststart.File {
	t.Helper()
	f := laststart.File(filepath.Join(t.TempDir(), "last-start.json"))
	h.config.SaveLastStarted = f.Save
	h.restartBackend()
	return f
}

// restartAndRestore は、f から読んでバックエンドを作り直し、読み戻す。
func restartAndRestore(t *testing.T, h *harness, f laststart.File) {
	t.Helper()
	h.config.LastStarted, h.config.LastStartedErr = f.Load()
	h.restartBackend()
	if err := h.cluster.Restore(testContext(t)); err != nil {
		t.Fatalf("Restore: %v", err)
	}
}

// remembered は、バックエンドを起動し直しても変わらないはずのもの。
type remembered struct {
	Sources  []usecase.ComponentSource
	Selected []usecase.ComponentSource
	Targets  []usecase.Target
	Settings map[domain.ComponentName]domain.Settings
	// Launched は、動いているプロセス（Targets）の設定値。
	Launched map[domain.ComponentName]domain.Settings
}

func rememberedBy(c *usecase.Cluster) remembered {
	out := remembered{Sources: c.Sources(), Selected: c.SelectedSources(), Targets: c.Targets(), Settings: map[domain.ComponentName]domain.Settings{}, Launched: map[domain.ComponentName]domain.Settings{}}
	keep := func(in map[domain.ComponentName]domain.Settings, name domain.ComponentName, s domain.Settings) {
		// 空と nil は区別しない。
		if len(s.Flags) > 0 || len(s.FeatureGates) > 0 {
			in[name] = s
		}
	}
	for _, name := range names() {
		keep(out.Settings, name, c.ComponentSettings(name))
	}
	for _, t := range out.Targets {
		keep(out.Launched, t.Process.Component, c.LaunchedSettings(t.Process.Component))
	}
	return out
}

func problemsOf(c *usecase.Cluster) map[domain.ComponentName]usecase.RestoreCause {
	out := map[domain.ComponentName]usecase.RestoreCause{}
	for _, p := range c.NotRestored() {
		out[p.Component] = p.Cause
	}
	return out
}

// バックエンドだけを起動し直しても、ソース、書き換え、設定値、動いているプロセスは変わらず、続けてビルドし直せる。
func TestRestoreKeepsTheRunningCluster(t *testing.T) {
	edits := &sourceeditsfake.Edits{}
	changed := domain.Settings{Flags: map[string]string{"v": "4"}, FeatureGates: map[string]bool{"A": true}}
	edit := func(ctx context.Context, t *testing.T, h *harness) {
		if _, err := h.cluster.RebuildEdited(ctx, kcm, changed, saveKCMEdit(t, edits, commit137)); err != nil {
			t.Fatal(err)
		}
	}
	pinned := pins(tag("v1.37.0"), domain.SourceSpec{})
	pinned.Components = map[domain.ComponentName]domain.SourceSpec{kcm: tag("v1.36.0")}
	for _, c := range []struct {
		name   string
		spec   domain.StartSpec
		change func(context.Context, *testing.T, *harness)
	}{
		{name: "one version", spec: domain.StartSpec{Pins: pins(tag("v1.37.0"), domain.SourceSpec{})}},
		{name: "a component of another version", spec: domain.StartSpec{Pins: pinned}},
		{name: "a working tree", spec: domain.StartSpec{}},
		{name: "rebuilt with an edit and settings", spec: domain.StartSpec{Pins: pins(tag("v1.37.0"), domain.SourceSpec{})}, change: edit},
		{name: "one component restarted", spec: domain.StartSpec{Pins: pins(tag("v1.37.0"), domain.SourceSpec{})}, change: func(ctx context.Context, t *testing.T, h *harness) {
			if err := h.runtime.Exit(kcm, 1); err != nil {
				t.Fatal(err)
			}
			if _, restarted, err := h.cluster.RestartFailed(ctx, kcm); err != nil || !restarted {
				t.Fatalf("RestartFailed = %v, %v", restarted, err)
			}
		}},
		{name: "stopped", spec: domain.StartSpec{Pins: pins(tag("v1.37.0"), domain.SourceSpec{})}, change: func(ctx context.Context, t *testing.T, h *harness) {
			if err := h.cluster.Stop(ctx); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := testContext(t)
			h := newHarness(t, upstreamDefault(), withEdits(edits))
			f := recordStarts(t, h)
			if c.spec.Pins.Sources == nil {
				c.spec.Pins = pins(domain.SourceSpec{Location: h.workTree, WorkingTree: true}, domain.SourceSpec{})
			}
			if _, err := h.cluster.Start(ctx, c.spec); err != nil {
				t.Fatal(err)
			}
			if c.change != nil {
				c.change(ctx, t, h)
			}
			want := rememberedBy(h.cluster)
			states := h.subscribe(ctx)
			restartAndRestore(t, h, f)
			if got := h.cluster.NotRestored(); len(got) != 0 {
				t.Fatalf("NotRestored = %+v, want none", got)
			}
			if got := rememberedBy(h.cluster); !reflect.DeepEqual(got, want) {
				t.Errorf("after the restart = %+v, want %+v", got, want)
			}
			if got := states.drain(); len(got) != 0 {
				t.Errorf("Restore changed the processes: %+v", got)
			}
			if _, known, err := h.cluster.RunningSources(ctx); err != nil || !known {
				t.Errorf("RunningSources known = %v, %v, want known", known, err)
			}
			// ビルドし直しは、書き換えを外した元のソースから、読み戻す前と同じに行う。
			if _, err := h.cluster.Rebuild(ctx, kcm, changed); err != nil {
				t.Errorf("Rebuild after the restart: %v", err)
			}
			if got := h.view(kcm).Build; got.Edit != "" || got.Resolved.Commit != h.sourceIn(want.Sources, kcm).Build.Resolved.Commit {
				t.Errorf("rebuilt from %+v, want the source of the last start", got)
			}
		})
	}
}

// sourceIn は、list の name のソースを返す。
func (h *harness) sourceIn(list []usecase.ComponentSource, name domain.ComponentName) domain.PreparedSource {
	h.t.Helper()
	i := slices.IndexFunc(list, func(s usecase.ComponentSource) bool { return s.Component == name })
	if i < 0 {
		h.t.Fatalf("no source for %s", name)
	}
	return list[i].Source
}

// 記録と合わないものは読み戻さず、理由を返す。ほかのコンポーネントは読み戻す。設定値は、知らせずに消えないように残す。
func TestRestoreRejectsWhatDoesNotMatch(t *testing.T) {
	changed := domain.Settings{Flags: map[string]string{"v": "4"}}
	for _, c := range []struct {
		name string
		// change は、バックエンドが止まっているあいだに起きたこと。
		change func(ctx context.Context, h *harness, last *usecase.LastStart) error
		want   usecase.RestoreCause
	}{
		{"another process runs", func(ctx context.Context, h *harness, _ *usecase.LastStart) error {
			_, err := h.runtime.Restart(ctx, kcm)
			return err
		}, usecase.RestoreOtherProcess},
		{"another binary has the same PID", func(_ context.Context, _ *harness, last *usecase.LastStart) error {
			v := last.Components[kcm]
			v.Process.BinaryPath += "-old"
			last.Components[kcm] = v
			return nil
		}, usecase.RestoreOtherProcess},
		{"the backend stopped before it recorded the process", func(_ context.Context, _ *harness, last *usecase.LastStart) error {
			v := last.Components[kcm]
			v.Process = domain.Process{}
			last.Components[kcm] = v
			return nil
		}, usecase.RestoreOtherProcess},
		{"starting", func(ctx context.Context, h *harness, _ *usecase.LastStart) error {
			if err := h.runtime.Stop(ctx, kcm); err != nil {
				return err
			}
			_, err := h.runtime.StartHeld(ctx, kcm)
			return err
		}, usecase.RestoreChanging},
		{"no location", func(_ context.Context, _ *harness, last *usecase.LastStart) error {
			for i := range last.Sources {
				if last.Sources[i].Component == kcm {
					last.Sources[i].Source.Build.Resolved.Spec.Location = ""
				}
			}
			return nil
		}, usecase.RestoreSource},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := testContext(t)
			h := newHarness(t, upstreamDefault())
			f := recordStarts(t, h)
			if _, err := h.start(ctx, tag("v1.37.0")); err != nil {
				t.Fatal(err)
			}
			if _, err := h.cluster.Rebuild(ctx, kcm, changed); err != nil {
				t.Fatal(err)
			}
			last, err := f.Load()
			if err != nil {
				t.Fatal(err)
			}
			if err := c.change(ctx, h, &last); err != nil {
				t.Fatal(err)
			}
			h.config.LastStarted = last
			h.restartBackend()
			if err := h.cluster.Restore(ctx); err != nil {
				t.Fatal(err)
			}
			if got, want := problemsOf(h.cluster), map[domain.ComponentName]usecase.RestoreCause{kcm: c.want}; !reflect.DeepEqual(got, want) {
				t.Errorf("NotRestored = %v, want %v", got, want)
			}
			if got := len(h.cluster.Targets()); got != len(names())-1 {
				t.Errorf("%d targets, want every other component", got)
			}
			if _, err := h.cluster.Rebuild(ctx, kcm, domain.Settings{}); !errors.Is(err, domain.ErrNotReady) || !strings.Contains(err.Error(), "start the cluster again") {
				t.Errorf("Rebuild = %v, want ErrNotReady that says what to do", err)
			}
			if got := h.cluster.ComponentSettings(kcm); !reflect.DeepEqual(got.Flags, changed.Flags) {
				t.Errorf("settings = %+v, want %+v", got, changed)
			}
			// クラスタを起動し直すと直る。
			if _, err := h.start(ctx, tag("v1.37.0")); err != nil {
				t.Fatal(err)
			}
			if got := h.cluster.NotRestored(); len(got) != 0 || len(h.cluster.Targets()) != len(names()) {
				t.Errorf("after a start: NotRestored = %+v, targets = %+v", got, h.cluster.Targets())
			}
		})
	}
}

// 一部を読み戻せないまま、ほかのコンポーネントをビルドし直しても、読み戻せなかったコンポーネントの設定値と原因は、次に
// バックエンドを起動し直したときも失わない。
func TestRestoreKeepsWhatWasNotRestored(t *testing.T) {
	ctx := testContext(t)
	h := newHarness(t, upstreamDefault())
	f := recordStarts(t, h)
	if _, err := h.start(ctx, tag("v1.37.0")); err != nil {
		t.Fatal(err)
	}
	changed := map[string]string{"v": "4"}
	if _, err := h.cluster.Rebuild(ctx, kcm, domain.Settings{Flags: changed}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.runtime.Restart(ctx, kcm); err != nil {
		t.Fatal(err)
	}
	restartAndRestore(t, h, f)
	if _, err := h.cluster.Rebuild(ctx, etcd, domain.Settings{}); err != nil {
		t.Fatal(err)
	}
	restartAndRestore(t, h, f)
	if got, want := problemsOf(h.cluster), map[domain.ComponentName]usecase.RestoreCause{kcm: usecase.RestoreOtherProcess}; !reflect.DeepEqual(got, want) {
		t.Errorf("NotRestored = %v, want %v", got, want)
	}
	if got := h.cluster.ComponentSettings(kcm).Flags; !reflect.DeepEqual(got, changed) {
		t.Errorf("settings = %v, want %v", got, changed)
	}
}

// 起動が途中のビルドで止まると、先にビルドしたコンポーネントの最後のビルドは、動いているプロセスのソースと違うものになる。その
// コンポーネントが自分で終わっても、違うソースと組にして起動し直さない。設定値も、動いているプロセスのもののまま変わらない。
func TestPartialStartDoesNotMixTheSourceAndTheBinary(t *testing.T) {
	for _, restart := range []bool{false, true} {
		t.Run(map[bool]string{false: "same backend", true: "after the backend restarts"}[restart], func(t *testing.T) {
			ctx := testContext(t)
			h := newHarness(t, upstreamDefault(), failBuildOf("kube-scheduler", commit136))
			f := recordStarts(t, h)
			if _, err := h.start(ctx, tag("v1.37.0")); err != nil {
				t.Fatal(err)
			}
			changed := map[string]string{"v": "4"}
			if _, err := h.cluster.Rebuild(ctx, kcm, domain.Settings{Flags: changed}); err != nil {
				t.Fatal(err)
			}
			if _, err := h.cluster.Start(ctx, domain.StartSpec{Pins: kubernetesAt("v1.36.0"), ResetSettings: []domain.ComponentName{kcm}}); err == nil {
				t.Fatal("Start succeeded, want the build of kube-scheduler to fail")
			}
			if built, _ := h.runtime.BuiltFrom(kcm); built.Resolved.Commit != commit136 {
				t.Fatalf("%s was last built from %s, want %s", kcm, built.Resolved.Commit, commit136)
			}
			if restart {
				restartAndRestore(t, h, f)
			}
			if got := h.cluster.NotRestored(); len(got) != 0 || len(h.cluster.Targets()) != len(names()) {
				t.Errorf("NotRestored = %+v, targets = %+v, want every component", got, h.cluster.Targets())
			}
			if got := h.cluster.ComponentSettings(kcm).Flags; !reflect.DeepEqual(got, changed) {
				t.Errorf("settings = %v, want those of the running process %v", got, changed)
			}
			if err := h.runtime.Exit(kcm, 1); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if _, restarted, err := h.cluster.RestartFailed(ctx, kcm); restarted || (err != nil && !errors.Is(err, domain.ErrConflict)) {
					t.Errorf("RestartFailed = %v, %v, want ErrConflict", restarted, err)
				}
			}
			if slices.ContainsFunc(h.cluster.Targets(), func(target usecase.Target) bool { return target.Process.Component == kcm }) {
				t.Errorf("Targets = %+v, want no %s", h.cluster.Targets(), kcm)
			}
		})
	}
}

// 答えないエージェントがあっても、ほかのコンポーネントは読み戻す。
func TestRestoreDoesNotWaitForOneAgent(t *testing.T) {
	h := newHarness(t, upstreamDefault())
	f := recordStarts(t, h)
	if _, err := h.start(testContext(t), tag("v1.37.0")); err != nil {
		t.Fatal(err)
	}
	h.config.Processes = silentAgent{ProcessSupervisor: h.runtime, name: etcd}
	restartAndRestore(t, h, f)
	if got, want := problemsOf(h.cluster), map[domain.ComponentName]usecase.RestoreCause{etcd: usecase.RestoreState}; !reflect.DeepEqual(got, want) {
		t.Errorf("NotRestored = %v, want %v", got, want)
	}
}

// silentAgent は、name の状態を聞くと、ctx が終わるまで答えない。
type silentAgent struct {
	port.ProcessSupervisor
	name domain.ComponentName
}

func (s silentAgent) State(ctx context.Context, name domain.ComponentName) (domain.ComponentState, error) {
	if name == s.name {
		<-ctx.Done()
		return "", ctx.Err()
	}
	return s.ProcessSupervisor.State(ctx, name)
}

// 取り出したソースが手元になければ読み戻さない。
func TestRestoreNeedsTheSource(t *testing.T) {
	h := newHarness(t, upstreamDefault())
	f := recordStarts(t, h)
	if _, err := h.start(testContext(t), tag("v1.37.0")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(h.view(kcm).Build.Dir); err != nil {
		t.Fatal(err)
	}
	restartAndRestore(t, h, f)
	got := problemsOf(h.cluster)
	if got[kcm] != usecase.RestoreSource || got[etcd] != "" {
		t.Errorf("NotRestored = %v, want every Kubernetes component and not etcd", got)
	}
}

// #993 より前のファイルには、書き換え、設定値、プロセスがない。最後のバージョンだけを使い、分からないことを返す。
func TestRestoreFromAnOldFile(t *testing.T) {
	h := newHarness(t, upstreamDefault())
	f := recordStarts(t, h)
	if _, err := h.start(testContext(t), tag("v1.37.0")); err != nil {
		t.Fatal(err)
	}
	const old = `{"version": 1, "launch": "fitted", "components": [
  {"name": "etcd", "source": "etcd", "rule": "followed", "spec": {"ref": "v3.6.9"}, "commit": "` + commitEtcd369 + `", "dependency": {"from": "kubernetes", "fromCommit": "` + commit137 + `", "expected": {"ref": "v3.6.9"}}},
  {"name": "kube-controller-manager", "source": "kubernetes", "rule": "pinned", "spec": {"ref": "v1.37.0"}, "commit": "` + commit137 + `"}]}`
	if err := os.WriteFile(string(f), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	restartAndRestore(t, h, f)
	if got := refsOf(h.cluster.LastStarted().Sources); got[kcm] != "v1.37.0" {
		t.Errorf("LastStarted = %v, want v1.37.0", got)
	}
	if got := problemsOf(h.cluster); len(got) != len(names()) || got[kcm] != usecase.RestoreOldRecord {
		t.Errorf("NotRestored = %v, want every component with %s", got, usecase.RestoreOldRecord)
	}
	if got := h.cluster.Targets(); len(got) != 0 {
		t.Errorf("Targets = %+v, want none", got)
	}
}

// 途中で切れたファイルは、記録がないのと同じに扱い、読めなかったことを返す。
func TestRestoreFromABrokenFile(t *testing.T) {
	h := newHarness(t, upstreamDefault())
	f := recordStarts(t, h)
	if _, err := h.start(testContext(t), tag("v1.37.0")); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(string(f))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(string(f), data[:len(data)/2], 0o600); err != nil {
		t.Fatal(err)
	}
	restartAndRestore(t, h, f)
	if got := problemsOf(h.cluster); got[""] != usecase.RestoreUnreadable || len(got) != 1 {
		t.Errorf("NotRestored = %v, want %s", got, usecase.RestoreUnreadable)
	}
	if got := h.cluster.LastStarted(); len(got.Sources) != 0 {
		t.Errorf("LastStarted = %+v, want none", got)
	}
}

// ビルドがすべて成功し、前のプロセスを止める前にバックエンドが落ちたら、前のプロセスを新しいソースのものとして読み戻さない。
func TestRestoreAfterACrashBeforeTheRestart(t *testing.T) {
	h := newHarness(t, upstreamDefault())
	f := recordStarts(t, h)
	ctx := testContext(t)
	if _, err := h.start(ctx, tag("v1.37.0")); err != nil {
		t.Fatal(err)
	}
	// 2回目の起動の、最初に残した内容だけを使う。
	var saved []usecase.LastStart
	h.config.LastStarted, _ = f.Load()
	h.config.SaveLastStarted = func(last usecase.LastStart) error { saved = append(saved, last); return nil }
	h.restartBackend()
	if err := h.cluster.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := h.start(ctx, tag("v1.36.0")); err != nil {
		t.Fatal(err)
	}
	for name, c := range saved[0].Components {
		if c.Process != (domain.Process{}) {
			t.Errorf("%s: the first record has process %+v with the new source, want none", name, c.Process)
		}
	}
	if last := saved[len(saved)-1]; last.Components[kcm].Process == (domain.Process{}) {
		t.Errorf("the last record has no process: %+v", last.Components)
	}
}

// バックエンドを起動し直したあと、同じ内容で起動すると、前のビルドを使う。内容が変わったものと、記録を残したあとに別のビルドを
// したものは、ビルドし直す。
func TestStartReusesTheBuildsAfterTheBackendRestarts(t *testing.T) {
	stop := func(ctx context.Context, t *testing.T, h *harness) {
		if err := h.cluster.Stop(ctx); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name   string
		before func(context.Context, *testing.T, *harness)
		change func(*harness)
		ref    string
		reset  []domain.ComponentName
		// built は、2回目の起動でビルドするコンポーネント。
		built []domain.ComponentName
	}{
		{name: "the same version", ref: "v1.37.0"},
		{name: "the cluster was stopped", before: stop, ref: "v1.37.0"},
		{name: "another version", ref: "v1.36.0", built: names()},
		{name: "the settings are reset", ref: "v1.37.0", reset: []domain.ComponentName{kcm}, built: []domain.ComponentName{kcm}},
		{name: "another Go version", ref: "v1.37.0", built: names(), change: func(h *harness) {
			rules := h.config.GoVersions()
			rules.Replacements = []domain.GoReplacement{{Before: "99.0.0", Use: "99.0.0", Reason: "試験用"}}
			h.config.GoVersions = func() domain.GoVersionRules { return rules }
		}},
		{name: "built after the record", ref: "v1.37.0", built: []domain.ComponentName{kcm}, before: func(ctx context.Context, t *testing.T, h *harness) {
			plans := h.observed.planList(kcm)
			if err := h.runtime.Build(ctx, kcm, plans[len(plans)-1], domain.Settings{}); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := testContext(t)
			h := newHarness(t, upstreamDefault())
			f := recordStarts(t, h)
			if _, err := h.start(ctx, tag("v1.37.0")); err != nil {
				t.Fatal(err)
			}
			if _, err := h.cluster.Rebuild(ctx, kcm, domain.Settings{Flags: map[string]string{"v": "4"}}); err != nil {
				t.Fatal(err)
			}
			if c.before != nil {
				c.before(ctx, t, h)
			}
			if c.change != nil {
				c.change(h)
			}
			restartAndRestore(t, h, f)
			before := map[domain.ComponentName]int{}
			for _, name := range names() {
				before[name] = h.observed.buildCount(name)
			}
			if _, err := h.cluster.Start(ctx, domain.StartSpec{Pins: kubernetesAt(c.ref), ResetSettings: c.reset}); err != nil {
				t.Fatal(err)
			}
			for _, name := range names() {
				got, want := h.observed.buildCount(name)-before[name], 0
				if slices.Contains(c.built, name) {
					want = 1
				}
				if got != want {
					t.Errorf("built %s %d times after the restart, want %d", name, got, want)
				}
			}
		})
	}
}

// 変えた設定値は、参照先を変えて起動しても残り、起動の前の見込みに出る。戻すと指定したコンポーネントだけ、デフォルトに戻る。
func TestStartKeepsOrResetsSettings(t *testing.T) {
	changed := domain.Settings{Flags: map[string]string{"proxy-mode": "nftables"}}
	for _, c := range []struct {
		name  string
		ref   string
		reset []domain.ComponentName
		// builds は、2回目の起動での kcm のビルドの数。
		builds int
		want   map[string]string
	}{
		{name: "another version", ref: "v1.36.0", builds: 1, want: changed.Flags},
		{name: "another version, reset", ref: "v1.36.0", reset: []domain.ComponentName{kcm}, builds: 1},
		{name: "same version", ref: "v1.37.0", builds: 0, want: changed.Flags},
		{name: "same version, reset", ref: "v1.37.0", reset: []domain.ComponentName{kcm}, builds: 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := testContext(t)
			h := newHarness(t, upstreamDefault())
			if _, err := h.start(ctx, tag("v1.37.0")); err != nil {
				t.Fatal(err)
			}
			if _, err := h.cluster.Rebuild(ctx, kcm, changed); err != nil {
				t.Fatal(err)
			}
			preview, err := newPreviewer(t, h).Preview(ctx, kubernetesAt(c.ref))
			if err != nil {
				t.Fatal(err)
			}
			for _, p := range preview.Components {
				if want := map[domain.ComponentName]map[string]string{kcm: changed.Flags}[p.Component]; !reflect.DeepEqual(p.Settings.Flags, want) {
					t.Errorf("preview of %s has settings %+v, want %v", p.Component, p.Settings, want)
				}
			}
			before := h.observed.buildCount(kcm)
			if _, err := h.cluster.Start(ctx, domain.StartSpec{Pins: kubernetesAt(c.ref), ResetSettings: c.reset}); err != nil {
				t.Fatal(err)
			}
			if got := h.observed.buildCount(kcm) - before; got != c.builds {
				t.Errorf("built %d times, want %d", got, c.builds)
			}
			loaded, err := h.runtime.LoadedSettings(ctx, kcm)
			if err != nil {
				t.Fatal(err)
			}
			if len(loaded.Flags)+len(c.want) > 0 && !reflect.DeepEqual(loaded.Flags, c.want) {
				t.Errorf("the process runs with %v, want %v", loaded.Flags, c.want)
			}
		})
	}
}

func TestStartRejectsAnUnknownComponentToReset(t *testing.T) {
	h := newHarness(t, upstreamDefault())
	_, err := h.cluster.Start(testContext(t), domain.StartSpec{ResetSettings: []domain.ComponentName{"kaidoku-unknown"}})
	if !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Start = %v, want ErrNotFound", err)
	}
}
