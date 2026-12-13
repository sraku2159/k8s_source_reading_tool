package agent_test

import (
	"errors"
	"path/filepath"
	"testing"

	boxagent "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc/agentrpctest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func newAgent(t *testing.T, components ...fake.Component) *boxagent.Agent {
	t.Helper()
	var names []domain.ComponentName
	for _, c := range components {
		names = append(names, c.Name)
	}
	a, err := boxagent.New(boxagent.Config{Components: names, Runtime: fake.New(components...)})
	if err != nil {
		t.Fatalf("agent.New: %v", err)
	}
	return a
}

// コンポーネントを2つの箱に分け、箱ごとのエージェントは偽の実装でビルドと起動をする。
func newFixture(t *testing.T) contract.ComponentRuntimeFixture {
	return newFixtureWith(t, transports[0].wrap)
}

// newFixtureWith は、エージェントを wrap でつないだ newFixture。
func newFixtureWith(t *testing.T, wrap func(*testing.T, boxagent.API) boxagent.API) contract.ComponentRuntimeFixture {
	const brokenCommit = "badbadbadbadbadbadbadbadbadbadbadbadbad0"
	failOnBrokenCommit := func(src domain.BuildSource) bool { return src.Resolved.Commit == brokenCommit }
	r, err := agent.New(
		agent.Box{
			Agent: wrap(t, newAgent(t,
				fake.Component{Name: "kube-controller-manager", FailWhen: failOnBrokenCommit},
				fake.Component{Name: "broken", BuildFails: true})),
			Components: []domain.ComponentName{"kube-controller-manager", "broken"},
		},
		agent.Box{
			Agent:      wrap(t, newAgent(t, fake.Component{Name: "kube-scheduler"})),
			Components: []domain.ComponentName{"kube-scheduler"},
		},
	)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	source := domain.BuildSource{
		Resolved: domain.ResolvedSource{
			Spec:   domain.SourceSpec{Location: "https://github.com/kubernetes/kubernetes", Ref: "v1.36.0"},
			Commit: "0123456789abcdef0123456789abcdef01234567",
		},
		Dir:       t.TempDir(),
		GoVersion: "1.26.2",
	}
	newSource := source
	newSource.Resolved.Commit = "89abcdef0123456789abcdef0123456789abcdef"
	return contract.ComponentRuntimeFixture{
		Runtime:       r,
		Source:        source,
		NewSource:     newSource,
		RunningBinary: func(_ *testing.T, p domain.Process) string { return p.BinaryPath },
		BrokenSource: domain.BuildSource{
			Resolved: domain.ResolvedSource{
				Spec:   domain.SourceSpec{Location: "https://github.com/kubernetes/kubernetes", Ref: "broken"},
				Commit: brokenCommit,
			},
			Dir:       t.TempDir(),
			GoVersion: "1.26.2",
		},
		Plan: func(name domain.ComponentName, src domain.BuildSource) domain.BuildPlan {
			return domain.BuildPlan{
				Source:  src,
				Target:  "cmd/" + string(name),
				Command: domain.Command{Args: []string{"make", "WHAT=cmd/" + string(name), "DBG=1"}, Dir: src.Dir},
				Binary:  filepath.Join(src.Dir, "_output", "bin", string(name)),
			}
		},
		Good: "kube-controller-manager",
		Settings: domain.Settings{
			Flags:        map[string]string{"concurrent-deployment-syncs": "10"},
			FeatureGates: map[string]bool{"SampleGate": true},
		},
		Other:   "kube-scheduler",
		Broken:  "broken",
		Missing: "kaidoku-missing",
	}
}

// transports は、バックエンドの側の実装とエージェントのあいだのつなぎ方。同じ契約テストを、同じプロセスの中でも、
// Connect と mTLS の通信越しにも通す。
var transports = []struct {
	name string
	wrap func(*testing.T, boxagent.API) boxagent.API
}{
	{"InProcess", func(_ *testing.T, a boxagent.API) boxagent.API { return a }},
	{"OverConnect", func(t *testing.T, a boxagent.API) boxagent.API { return agentrpctest.Serve(t, a) }},
}

func TestContract(t *testing.T) {
	for _, tr := range transports {
		t.Run(tr.name, func(t *testing.T) {
			fixture := func(t *testing.T) contract.ComponentRuntimeFixture { return newFixtureWith(t, tr.wrap) }
			t.Run("BuildRunner", func(t *testing.T) { contract.RunBuildRunner(t, fixture) })
			t.Run("ProcessSupervisor", func(t *testing.T) { contract.RunProcessSupervisor(t, fixture) })
			t.Run("LogSource", func(t *testing.T) { contract.RunLogSource(t, fixture) })
			t.Run("DataResetter", func(t *testing.T) { contract.RunDataResetter(t, fixture) })
		})
	}
}

func TestComponentInTwoBoxes(t *testing.T) {
	a := newAgent(t, fake.Component{Name: "etcd"})
	b := newAgent(t, fake.Component{Name: "etcd"})
	_, err := agent.New(
		agent.Box{Agent: a, Components: []domain.ComponentName{"etcd"}},
		agent.Box{Agent: b, Components: []domain.ComponentName{"etcd"}},
	)
	if !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("New with etcd in two boxes: %v, want ErrInvalidArgument", err)
	}
}
