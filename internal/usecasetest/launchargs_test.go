package usecasetest_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	factfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/factsource/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

const (
	bindArg = "--bind-address=0.0.0.0"
	// goneArg は、テストのバイナリが受け取らない引数。
	goneArg  = "--service-account-issuer=https://kubernetes.default.svc"
	etcd3Arg = "--storage-backend=etcd3"
)

// definedArgs は、テストの kube-apiserver の定義の引数。
var definedArgs = []string{bindArg, goneArg, "--v=2"}

// launchArgsHarness は、kube-apiserver のバイナリが、--storage-backend のデフォルトを etcd2 とし、定義の引数のうち goneArg だけを
// 受け取らないクラスタ。
type launchArgsHarness struct {
	*harness
	accepted *factfake.Source
}

func newLaunchArgsHarness(t *testing.T) launchArgsHarness {
	t.Helper()
	flags, accepted := factfake.New(domain.FactFlag), factfake.New(domain.FactFlagAccepted)
	flags.Set(apiserverName, "flag:--storage-backend", "Options: 'etcd2' (default), 'etcd3'")
	accepted.Set(apiserverName, "flag-accepted:--bind-address", "")
	accepted.Set(apiserverName, "flag-accepted:--v", "")
	facts, err := usecase.NewFactCollector(flags, accepted)
	if err != nil {
		t.Fatal(err)
	}
	define := func(def *domain.ComponentDefinition) {
		if def.Name != apiserverName {
			return
		}
		def.Args = definedArgs
		def.ExtraArgs = []domain.Candidate[domain.ExtraArgs]{{
			ID:    "etcd3",
			When:  []domain.Condition{{Fact: "flag:--storage-backend", Op: domain.OpContains, Value: "'etcd2' (default)"}},
			Value: domain.ExtraArgs{Args: []string{etcd3Arg}, Reason: "etcd v3 で保存する"},
		}}
	}
	return launchArgsHarness{harness: newHarness(t, upstreamDefault(), withFacts(facts), withDefinitions(define)), accepted: accepted}
}

// state は、name の今の起動の引数の通知を返す。
func (h launchArgsHarness) state(name domain.ComponentName) *usecase.LaunchArgsEvent {
	h.t.Helper()
	list, err := h.cluster.Status(testContext(h.t))
	if err != nil {
		h.t.Fatal(err)
	}
	i := slices.IndexFunc(list, func(e usecase.ComponentStateEvent) bool { return e.Component == string(name) })
	return list[i].LaunchArgs
}

// TestStartFitsTheArguments は、合わせて起動すると、バイナリが受け取らない引数を外し、要る引数を足して起動し、変えたことを
// 状態で知らせることを確かめる。ビルドし直しても同じ渡し方のままにする。
func TestStartFitsTheArguments(t *testing.T) {
	h := newLaunchArgsHarness(t)
	ctx := testContext(t)
	if got := h.state(apiserverName); got != nil {
		t.Errorf("launch arguments before the first start = %+v, want none", got)
	}
	if _, err := h.cluster.Start(ctx, domain.StartSpec{}); err != nil {
		t.Fatal(err)
	}
	want := []string{bindArg, "--v=2", etcd3Arg}
	check := func(when string) {
		t.Helper()
		if got := h.runtime.LaunchedArgs(apiserverName); !slices.Equal(got, want) {
			t.Errorf("%s: kube-apiserver got %q, want %q", when, got, want)
		}
		got := h.state(apiserverName)
		if got == nil || got.Mode != "fitted" || !slices.Equal(got.Adjustments, []usecase.ArgAdjustmentEvent{
			{Action: "removed", Arg: goneArg}, {Action: "added", Arg: etcd3Arg, Reason: "etcd v3 で保存する"},
		}) || len(got.Undecided) != 0 {
			t.Errorf("%s: launch arguments = %+v", when, got)
		}
	}
	check("after Start")
	if got := h.state(kcm); got == nil || len(got.Adjustments) != 0 {
		t.Errorf("launch arguments of %s = %+v, want nothing changed", kcm, got)
	}
	if _, err := h.cluster.Rebuild(ctx, apiserverName, domain.Settings{}); err != nil {
		t.Fatal(err)
	}
	check("after Rebuild")
	if err := h.runtime.Exit(apiserverName, 1); err != nil {
		t.Fatal(err)
	}
	if _, restarted, err := h.cluster.RestartFailed(ctx, apiserverName); err != nil || !restarted {
		t.Fatalf("RestartFailed = %v, %v", restarted, err)
	}
	check("after RestartFailed")
}

// TestLaunchArgsTellTheChangedSettings は、起動に使った、変えてある設定値を状態で知らせ、デフォルトに戻して起動すると知らせなくなることを
// 確かめる。
func TestLaunchArgsTellTheChangedSettings(t *testing.T) {
	h := newLaunchArgsHarness(t)
	ctx := testContext(t)
	if _, err := h.cluster.Start(ctx, domain.StartSpec{}); err != nil {
		t.Fatal(err)
	}
	if got := h.state(apiserverName); got == nil || got.Settings != nil {
		t.Errorf("launch arguments with the default settings = %+v, want no settings", got)
	}
	changed := domain.Settings{Flags: map[string]string{"v": "4"}, FeatureGates: map[string]bool{"A": false}}
	if _, err := h.cluster.Rebuild(ctx, apiserverName, changed); err != nil {
		t.Fatal(err)
	}
	want := &usecase.SettingsEvent{Flags: changed.Flags, FeatureGates: changed.FeatureGates}
	if got := h.state(apiserverName); got == nil || !reflect.DeepEqual(got.Settings, want) {
		t.Errorf("launch arguments after Rebuild = %+v, want the settings %+v", got, want)
	}
	if got := h.state(kcm); got == nil || got.Settings != nil {
		t.Errorf("launch arguments of %s = %+v, want no settings", kcm, got)
	}
	if _, err := h.cluster.Start(ctx, domain.StartSpec{ResetSettings: []domain.ComponentName{apiserverName}}); err != nil {
		t.Fatal(err)
	}
	if got := h.state(apiserverName); got == nil || got.Settings != nil {
		t.Errorf("launch arguments after the reset = %+v, want no settings", got)
	}
}

// TestStartAsDefined は、そのまま起動すると、バイナリに合わなくても定義の引数を渡すことを確かめる。コンポーネントごとに参照先を
// 指定したときは、指定がなければこうなる。
func TestStartAsDefined(t *testing.T) {
	for name, spec := range map[string]domain.StartSpec{
		"chosen": {Launch: domain.LaunchAsDefined},
		"default of mixed versions": {Pins: domain.SourcePins{
			Components: map[domain.ComponentName]domain.SourceSpec{kcm: tag("v1.37.0")},
		}},
	} {
		t.Run(name, func(t *testing.T) {
			h := newLaunchArgsHarness(t)
			ctx := testContext(t)
			// 前に合わせて起動していても、その変更を残さない。
			for _, s := range []domain.StartSpec{{}, spec} {
				if _, err := h.cluster.Start(ctx, s); err != nil {
					t.Fatal(err)
				}
			}
			if got := h.runtime.LaunchedArgs(apiserverName); !slices.Equal(got, definedArgs) {
				t.Errorf("kube-apiserver got %q, want the definition %q", got, definedArgs)
			}
			if got := h.state(apiserverName); got == nil || got.Mode != "as-defined" || len(got.Adjustments) != 0 {
				t.Errorf("launch arguments = %+v, want as-defined without changes", got)
			}
		})
	}
}

// TestStartWithoutFacts は、バイナリを調べられなければ、引数を外さずに起動し、調べられなかった理由を知らせることを確かめる。
func TestStartWithoutFacts(t *testing.T) {
	h := newLaunchArgsHarness(t)
	h.accepted.Fail(errors.New("the binary does not run"))
	if _, err := h.cluster.Start(testContext(t), domain.StartSpec{}); err != nil {
		t.Fatal(err)
	}
	if got := h.runtime.LaunchedArgs(apiserverName); !slices.Contains(got, goneArg) {
		t.Errorf("kube-apiserver got %q, want %q kept", got, goneArg)
	}
	got := h.state(apiserverName)
	if got == nil || len(got.Undecided) != 1 || got.Undecided[0].Action != "kept" || !slices.Contains(got.Undecided[0].Args, goneArg) || !strings.Contains(got.Undecided[0].Reason, "the binary does not run") {
		t.Errorf("launch arguments = %+v, want %q undecided with the reason", got, goneArg)
	}
}

// TestRestartFailedFitsAgain は、自分で終わったコンポーネントを起動し直すときも、前の起動の結果を使わずに合わせ直すことを
// 確かめる（前の起動のあとに、外の定義が変わっていることがある）。
func TestRestartFailedFitsAgain(t *testing.T) {
	h := newLaunchArgsHarness(t)
	ctx := testContext(t)
	if _, err := h.cluster.Start(ctx, domain.StartSpec{}); err != nil {
		t.Fatal(err)
	}
	h.accepted.Set(apiserverName, "flag-accepted:--service-account-issuer", "")
	if err := h.runtime.Exit(apiserverName, 1); err != nil {
		t.Fatal(err)
	}
	if _, restarted, err := h.cluster.RestartFailed(ctx, apiserverName); err != nil || !restarted {
		t.Fatalf("RestartFailed = %v, %v", restarted, err)
	}
	if got, want := h.runtime.LaunchedArgs(apiserverName), append(slices.Clone(definedArgs), etcd3Arg); !slices.Equal(got, want) {
		t.Errorf("kube-apiserver got %q, want %q", got, want)
	}
}

// TestStartPassesTheEnvironment は、定義の環境変数を、起動の引数の渡し方によらず、条件が成り立てば渡し、状態で知らせることを
// 確かめる。分からなければ渡さず、理由を知らせる。
func TestStartPassesTheEnvironment(t *testing.T) {
	const entry, reason = "SAMPLE_ARCH=arm64", "このマシンでは要る"
	for name, c := range map[string]struct {
		launch domain.LaunchMode
		answer string
		fail   error
		want   []string
		state  usecase.LaunchArgsEvent
	}{
		"fitted": {launch: domain.LaunchFitted, answer: "needs SAMPLE_ARCH", want: []string{entry},
			state: usecase.LaunchArgsEvent{Mode: "fitted", Adjustments: []usecase.ArgAdjustmentEvent{{Action: "env-set", Arg: entry, Reason: reason}}}},
		"as defined": {launch: domain.LaunchAsDefined, answer: "needs SAMPLE_ARCH", want: []string{entry},
			state: usecase.LaunchArgsEvent{Mode: "as-defined", Adjustments: []usecase.ArgAdjustmentEvent{{Action: "env-set", Arg: entry, Reason: reason}}}},
		"not needed": {launch: domain.LaunchAsDefined, answer: "Usage:", state: usecase.LaunchArgsEvent{Mode: "as-defined"}},
		"unknown": {launch: domain.LaunchAsDefined, fail: errors.New("the binary does not run"),
			state: usecase.LaunchArgsEvent{Mode: "as-defined", Undecided: []usecase.UndecidedArgsEvent{{Action: "env-not-set", Args: []string{entry}, Reason: "fake facts: the binary does not run"}}}},
	} {
		t.Run(name, func(t *testing.T) {
			help := factfake.New(domain.FactHelp)
			help.Set(etcd, domain.FactHelpOutput, c.answer)
			help.Fail(c.fail)
			facts, err := usecase.NewFactCollector(help)
			if err != nil {
				t.Fatal(err)
			}
			h := launchArgsHarness{harness: newHarness(t, upstreamDefault(), withFacts(facts), withDefinitions(func(def *domain.ComponentDefinition) {
				if def.Name == etcd {
					def.Args = nil
					def.Env = []domain.Candidate[domain.LaunchEnv]{{
						ID:    "arch",
						When:  []domain.Condition{{Fact: domain.FactHelpOutput, Op: domain.OpContains, Value: "needs SAMPLE_ARCH"}},
						Value: domain.LaunchEnv{Vars: map[string]string{"SAMPLE_ARCH": "arm64"}, Reason: reason},
					}}
				}
			}))}
			if _, err := h.cluster.Start(testContext(t), domain.StartSpec{Launch: c.launch}); err != nil {
				t.Fatal(err)
			}
			if got := h.runtime.LaunchedEnv(etcd); !slices.Equal(got, c.want) {
				t.Errorf("etcd got the environment %q, want %q", got, c.want)
			}
			got := h.state(etcd)
			if got == nil || got.Mode != c.state.Mode || !slices.Equal(got.Adjustments, c.state.Adjustments) || !reflect.DeepEqual(got.Undecided, c.state.Undecided) {
				t.Errorf("launch arguments = %+v, want %+v", got, c.state)
			}
		})
	}
}

// checkedStart は、コンポーネントを起動する直前に check を呼ぶ port.ProcessSupervisor。
type checkedStart struct {
	port.ProcessSupervisor
	check func(domain.ComponentName)
}

func (s checkedStart) Start(ctx context.Context, name domain.ComponentName) (domain.Process, error) {
	s.check(name)
	return s.ProcessSupervisor.Start(ctx, name)
}

// ビルドし直して起動し直すとき、状態で知らせる設定値は、前のプロセスを止め終わるまでは前のもので、起動する前に新しくなる（起動の
// 途中の状態も、新しいプロセスのものとして知らせる）。止められなければ、動いている前のプロセスのもののままにする。
func TestLaunchArgsFollowTheRunningProcess(t *testing.T) {
	ctx := testContext(t)
	h := newHarness(t)
	parts := newSwitchable(h)
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"}); err != nil {
		t.Fatal(err)
	}
	verbosity := func() string {
		t.Helper()
		list, err := h.cluster.Status(ctx)
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(list, func(e usecase.ComponentStateEvent) bool { return e.Component == string(kcm) })
		if list[i].LaunchArgs == nil || list[i].LaunchArgs.Settings == nil {
			return ""
		}
		return list[i].LaunchArgs.Settings.Flags["v"]
	}
	rebuild := func(v string) error {
		_, err := h.cluster.Rebuild(ctx, kcm, domain.Settings{Flags: map[string]string{"v": v}})
		return err
	}
	if err := rebuild("3"); err != nil {
		t.Fatal(err)
	}

	atStop, atStart := "not stopped", "not started"
	watched := h.config
	watched.Processes = checkedStop{
		ProcessSupervisor: checkedStart{h.config.Processes, func(domain.ComponentName) { atStart = verbosity() }},
		check:             func(domain.ComponentName) { atStop = verbosity() },
	}
	restore := parts.use(watched)
	if err := rebuild("4"); err != nil {
		t.Fatal(err)
	}
	restore()
	if atStop != "3" || atStart != "4" || verbosity() != "4" {
		t.Errorf("the settings said --v=%s before the stop, --v=%s before the start and --v=%s after it, want 3, 4 and 4", atStop, atStart, verbosity())
	}

	broken := h.config
	broken.Processes = &switchedStop{ProcessSupervisor: h.config.Processes, broken: true}
	parts.use(broken)
	if err := rebuild("5"); !errors.Is(err, errDisk) {
		t.Fatalf("Rebuild = %v, want the failure to stop", err)
	}
	if got := verbosity(); got != "4" {
		t.Errorf("the settings said --v=%s while the process of --v=4 still runs", got)
	}
}
