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
	return newFixtureWith(t, transports[0].wrap, false)
}

// newFixtureWith は、エージェントを wrap でつないだ newFixture。buildBox なら、ビルドはビルドの箱のエージェントで行い、
// コンポーネントの箱のエージェントはビルドの結果を取り込んで起動する（NewWithBuildBox）。
func newFixtureWith(t *testing.T, wrap func(*testing.T, boxagent.API) boxagent.API, buildBox bool) contract.ComponentRuntimeFixture {
	const brokenCommit = "badbadbadbadbadbadbadbadbadbadbadbadbad0"
	failOnBrokenCommit := func(src domain.BuildSource) bool { return src.Resolved.Commit == brokenCommit }
	controller := fake.Component{Name: "kube-controller-manager", FailWhen: failOnBrokenCommit}
	broken := fake.Component{Name: "broken", BuildFails: true}
	scheduler := fake.Component{Name: "kube-scheduler"}
	boxes := func(controller, broken, scheduler fake.Component) []agent.Box {
		return []agent.Box{
			{
				Agent:      wrap(t, newAgent(t, controller, broken)),
				Components: []domain.ComponentName{"kube-controller-manager", "broken"},
			},
			{
				Agent:      wrap(t, newAgent(t, scheduler)),
				Components: []domain.ComponentName{"kube-scheduler"},
			},
		}
	}
	var r *agent.Runtime
	var err error
	if buildBox {
		// ビルドが失敗するかはビルドの箱だけが決め、コンポーネントの箱は取り込むだけにする。
		build := wrap(t, newAgent(t, controller, broken, scheduler))
		r, err = agent.NewWithBuildBox(build, boxes(fake.Component{Name: controller.Name}, fake.Component{Name: broken.Name}, scheduler)...)
	} else {
		r, err = agent.New(boxes(controller, broken, scheduler)...)
	}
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
		for _, layout := range []struct {
			name     string
			buildBox bool
		}{{"BuildInEachBox", false}, {"BuildBox", true}} {
			t.Run(tr.name+"/"+layout.name, func(t *testing.T) {
				fixture := func(t *testing.T) contract.ComponentRuntimeFixture {
					return newFixtureWith(t, tr.wrap, layout.buildBox)
				}
				t.Run("BuildRunner", func(t *testing.T) { contract.RunBuildRunner(t, fixture) })
				t.Run("ProcessSupervisor", func(t *testing.T) { contract.RunProcessSupervisor(t, fixture) })
				t.Run("LogSource", func(t *testing.T) { contract.RunLogSource(t, fixture) })
				t.Run("DataResetter", func(t *testing.T) { contract.RunDataResetter(t, fixture) })
			})
		}
	}
}

func TestNewWithBuildBoxNeedsAnAgent(t *testing.T) {
	a := newAgent(t, fake.Component{Name: "etcd"})
	if _, err := agent.NewWithBuildBox(nil, agent.Box{Agent: a, Components: []domain.ComponentName{"etcd"}}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("NewWithBuildBox without a build agent: %v, want ErrInvalidArgument", err)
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
