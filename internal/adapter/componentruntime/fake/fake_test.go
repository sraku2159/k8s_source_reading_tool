package fake_test

import (
	"path/filepath"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// definedArg は、契約テストで外す、Good の定義の引数。
const definedArg = "--defined=1"

func newFixture(t *testing.T) contract.ComponentRuntimeFixture {
	const brokenCommit = "badbadbadbadbadbadbadbadbadbadbadbadbad0"
	failOnBrokenCommit := func(src domain.BuildSource) bool { return src.Resolved.Commit == brokenCommit }
	r := fake.New(
		fake.Component{Name: "kube-controller-manager", Args: []string{definedArg}, FailWhen: failOnBrokenCommit},
		fake.Component{Name: "kube-scheduler"},
		fake.Component{Name: "broken", BuildFails: true},
	)
	source := domain.BuildSource{
		Resolved: domain.ResolvedSource{
			Spec:   domain.SourceSpec{Location: "https://github.com/kubernetes/kubernetes", Ref: "v1.36.0"},
			Commit: "0123456789abcdef0123456789abcdef01234567",
		},
		Dir:       t.TempDir(),
		GoVersion: "1.26.2",
	}
	// 同じ作業ディレクトリの中身を変えたもの。計画の Binary は Source と同じになる。
	newSource := source
	newSource.Resolved.Commit = "89abcdef0123456789abcdef0123456789abcdef"
	return contract.ComponentRuntimeFixture{
		Runtime:     r,
		Source:      source,
		NewSource:   newSource,
		DefinedArg:  definedArg,
		RunningArgs: func(_ *testing.T, p domain.Process) []string { return r.LaunchedArgs(p.Component) },
		RunningEnv:  func(_ *testing.T, p domain.Process) []string { return r.LaunchedEnv(p.Component) },
		// フェイク実装は、ビルドごとに違う複製のパスで起動する。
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
			binary := filepath.Join(src.Dir, "_output", "bin", string(name))
			return domain.BuildPlan{
				Source:  src,
				Target:  "cmd/" + string(name),
				Command: domain.Command{Args: []string{"mise", "exec", "go@" + src.GoVersion, "--", "make", "WHAT=cmd/" + string(name), "DBG=1"}, Dir: src.Dir},
				Binary:  binary,
			}
		},
		Good: "kube-controller-manager",
		Settings: domain.Settings{
			Flags:        map[string]string{"concurrent-deployment-syncs": "10"},
			FeatureGates: map[string]bool{"SampleGate": true},
		},
		Other:  "kube-scheduler",
		Broken: "broken",
		Exit: func(t *testing.T, p domain.Process) {
			if err := r.Exit(p.Component, 1); err != nil {
				t.Fatalf("Exit: %v", err)
			}
		},
		Missing: "kaidoku-missing",
	}
}

func TestBuildRunnerContract(t *testing.T)       { contract.RunBuildRunner(t, newFixture) }
func TestProcessSupervisorContract(t *testing.T) { contract.RunProcessSupervisor(t, newFixture) }
func TestLogSourceContract(t *testing.T)         { contract.RunLogSource(t, newFixture) }
func TestDataResetterContract(t *testing.T)      { contract.RunDataResetter(t, newFixture) }
func TestLaunchArgsContract(t *testing.T)        { contract.RunLaunchArgs(t, newFixture) }
func TestDataVersionsContract(t *testing.T)      { contract.RunDataVersions(t, newFixture) }
