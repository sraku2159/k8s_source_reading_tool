package usecasetest_test

import (
	"context"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"

	environmentfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/environment/fake"
	sourcecatalogfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcecatalog/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

const backendPort = 8080

func provisionDefinition() domain.ProvisionDefinition {
	return domain.ProvisionDefinition{
		Machine: domain.MachineSpec{Name: "kaidoku", Distro: "ubuntu", CPUs: 4, MemoryMiB: 8192},
		// ツールの導入に使う Go を先に入れる。Delve は go バックエンドなので、この Go でビルドして入れる。
		// コンポーネントのビルドに使う Go は、ソースごとにビルドの方法が版を指定して使うので、ここには書かない。
		// etcd はツールとして入れず、ソースコードからビルドする。
		Tools: []domain.Tool{
			{Name: domain.ToolGo, Version: "1.26.2"},
			{Name: "go:github.com/go-delve/delve/cmd/dlv", Version: "1.25.2"},
		},
		Backend: domain.BackendSpec{
			// mise exec 越しに起動し、Tools で入れた版をバックエンドとその子プロセスの PATH に載せる。
			Start: domain.Command{Args: []string{"mise", "exec", "--", "kaidoku-dev", "serve", "--detach"}},
			Port:  backendPort,
		},
		// etcd は指定せず、定義の既定（kubernetes の依存の情報に従う）にする。
		Sources: map[domain.SourceName]domain.SourceSpec{sourcecatalogfake.SourceKubernetes: {Location: upstream, Ref: "v1.36.0"}},
	}
}

type provisioning struct {
	provisioner *usecase.Provisioner
	env         *environmentfake.Environment

	mu     sync.Mutex
	events []usecase.ProgressEvent
}

func (p *provisioning) progress() []usecase.ProgressEvent {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.events)
}

// newProvisioning は、偽の実行環境を使う Provisioner を返す。偽の実行環境のコマンドは、このプロセスのマシンでは
// 実行せず、終了コードだけを返す。failTool で始まるツールの導入は失敗させる。
func newProvisioning(t *testing.T, failTool string) *provisioning {
	t.Helper()
	runner := func(_ context.Context, cmd domain.Command) (int, error) {
		if cmd.Stdout != nil {
			_, _ = io.WriteString(cmd.Stdout, "running "+strings.Join(cmd.Args, " ")+"\n")
		}
		if failTool != "" && len(cmd.Args) > 0 && strings.HasPrefix(cmd.Args[len(cmd.Args)-1], failTool+"@") {
			if cmd.Stderr != nil {
				_, _ = io.WriteString(cmd.Stderr, "mise ERROR failed to install "+failTool+"\n")
			}
			return 1, nil
		}
		return 0, nil
	}
	p := &provisioning{env: environmentfake.New(runner)}
	var err error
	p.provisioner, err = usecase.NewProvisioner(usecase.ProvisionerConfig{
		Environment: p.env,
		Report: func(e usecase.ProgressEvent) {
			p.mu.Lock()
			defer p.mu.Unlock()
			p.events = append(p.events, e)
		},
	})
	if err != nil {
		t.Fatalf("NewProvisioner: %v", err)
	}
	return p
}

// TestProvisionWithFakeEnvironmentThenStartCluster は、要件の「実行環境を偽の実装に差し替えて、テストを動かす」行を
// 確かめる。Mac の側で、偽の実行環境にマシンを作り、定義のツールを入れ、バックエンドを起動して UI のアドレスを得る。
// そのあと、マシンの中のバックエンドにあたる Cluster が、定義の参照先でクラスタを起動する。
func TestProvisionWithFakeEnvironmentThenStartCluster(t *testing.T) {
	p := newProvisioning(t, "")
	ctx := testContext(t)
	def := provisionDefinition()

	addr, err := p.provisioner.Provision(ctx, def)
	if err != nil {
		t.Fatalf("Provision: %v", err)
	}
	if addr != "127.0.0.1:8080" {
		t.Errorf("UI address = %q, want 127.0.0.1:8080", addr)
	}
	if st, err := p.env.Status(ctx); err != nil || st != domain.EnvironmentRunning {
		t.Errorf("environment status = %q, %v, want running", st, err)
	}
	var got [][]string
	for _, c := range p.env.Commands() {
		got = append(got, c.Args)
	}
	var want [][]string
	for _, tool := range def.Tools {
		want = append(want, tool.InstallCommand().Args)
	}
	want = append(want, def.Backend.Start.Args)
	if !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("commands run in the environment = %q, want %q", got, want)
	}
	// ツールはマシン全体で使えるように入れる（mise use --global）。Go は Delve より前に入れる。
	wantInstall := [][]string{
		{"mise", "use", "--global", "go@1.26.2"},
		{"mise", "use", "--global", "go:github.com/go-delve/delve/cmd/dlv@1.25.2"},
	}
	if len(got) < len(wantInstall) || !slices.EqualFunc(got[:len(wantInstall)], wantInstall, slices.Equal) {
		t.Errorf("install commands = %q, want %q", got, wantInstall)
	}
	for _, e := range p.progress() {
		if e.Status == usecase.StatusFailed {
			t.Errorf("unexpected failure: %+v", e)
		}
	}
	wantSteps := []usecase.Step{usecase.StepCreateMachine, usecase.StepInstallTool, usecase.StepStartBackend, usecase.StepExposeUI}
	if steps := succeededSteps(p.progress()); !slices.Equal(steps, wantSteps) {
		t.Errorf("succeeded steps = %v, want %v", steps, wantSteps)
	}

	// マシンの中のバックエンドが、定義の参照先でクラスタを起動する。
	h := newHarness(t)
	if _, err := h.cluster.Start(ctx, def.Sources); err != nil {
		t.Fatalf("Start: %v", err)
	}
	h.expectAll(ctx, domain.StateRunning)
	h.expectBuiltFrom(commit136, "1.26.2")
	h.expectEtcdBuiltFrom(commitEtcd368, "1.24.13")
	wantSteps = []usecase.Step{
		usecase.StepResolveSource, usecase.StepFetchSource, usecase.StepGoVersion, // kubernetes
		usecase.StepReadDependency, usecase.StepResolveSource, usecase.StepFetchSource, usecase.StepGoVersion, // etcd
		usecase.StepBuild, usecase.StepStop, usecase.StepStart,
	}
	if steps := succeededSteps(h.progress()); !slices.Equal(steps, wantSteps) {
		t.Errorf("succeeded cluster steps = %v, want %v", steps, wantSteps)
	}
}

// TestProvisionStopsWhenToolInstallFails は、ツールの導入に失敗したら、そこで止めて失敗を知らせ、
// バックエンドを起動しないことを確かめる。
func TestProvisionStopsWhenToolInstallFails(t *testing.T) {
	p := newProvisioning(t, "go:github.com/go-delve/delve/cmd/dlv")
	ctx := testContext(t)

	if _, err := p.provisioner.Provision(ctx, provisionDefinition()); err == nil {
		t.Fatal("Provision succeeded although installing Delve failed")
	}
	if n := len(p.env.Commands()); n != 2 {
		t.Errorf("%d commands ran, want 2 (stop at the failed tool, before starting the backend)", n)
	}
	var failed *usecase.ProgressEvent
	for _, e := range p.progress() {
		if e.Step == usecase.StepStartBackend {
			t.Errorf("the backend was started although provisioning failed: %+v", e)
		}
		if e.Status == usecase.StatusFailed {
			failed = &e
		}
	}
	if failed == nil || failed.Step != usecase.StepInstallTool ||
		failed.Target != "go:github.com/go-delve/delve/cmd/dlv@1.25.2" || !strings.Contains(failed.Error, "mise ERROR") {
		t.Errorf("failed progress = %+v, want a failed install-tool of Delve with the command output", failed)
	}
}

// TestProvisionRejectsGoToolBeforeGo は、go バックエンドのツール（Delve）を、ツールの導入に使う Go より前に
// 入れる定義を、マシンを作る前に断ることを確かめる。Go がまだないと、Delve をビルドして入れられないため。
func TestProvisionRejectsGoToolBeforeGo(t *testing.T) {
	for name, tools := range map[string][]domain.Tool{
		"delve before go": {
			{Name: "go:github.com/go-delve/delve/cmd/dlv", Version: "1.25.2"},
			{Name: domain.ToolGo, Version: "1.26.2"},
		},
		"delve without go": {
			{Name: "go:github.com/go-delve/delve/cmd/dlv", Version: "1.25.2"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := newProvisioning(t, "")
			def := provisionDefinition()
			def.Tools = tools
			if _, err := p.provisioner.Provision(testContext(t), def); err == nil {
				t.Fatal("Provision accepted a go backend tool before Go")
			}
			if n := len(p.env.Commands()); n != 0 {
				t.Errorf("%d commands ran, want none", n)
			}
			if len(p.progress()) != 0 {
				t.Errorf("progress was reported for a rejected definition: %+v", p.progress())
			}
		})
	}
}
