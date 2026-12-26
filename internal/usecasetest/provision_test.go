package usecasetest_test

import (
	"bytes"
	"errors"
	"maps"
	"slices"
	"sync"
	"testing"

	credentialfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agentcredentialissuer/fake"
	environmentfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/environment/fake"
	kubernetesfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/kubernetescredentialsource/fake"
	sourcecatalogfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcecatalog/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// runtimeDefinition は、フェーズ1の組み合わせ（単一のトポロジー、コンポーネントごとのコンテナ）の定義を返す。
// バックエンドとビルドもコンテナに置き、ビルドの出力を共有ボリュームで渡す。etcd だけは、提供者を混ぜる構成を
// 確かめるために vmProvider を指定できる（空なら同じ提供者）。
func runtimeDefinition(vmProvider string) domain.RuntimeDefinition {
	container := func(name string, w domain.Workload, perms ...domain.Permission) domain.Box {
		return domain.Box{
			Name: name, Kind: domain.BoxContainer, Provider: "containers", Image: "kaidoku-dev:dev",
			Workloads: []domain.Workload{w}, Permissions: perms,
			Mounts: []domain.Mount{{Volume: "build-output", Path: "/var/lib/kaidoku/build"}},
		}
	}
	etcd := container("etcd-0", domain.ComponentWorkload("etcd", 0), domain.PermissionEBPF, domain.PermissionPtrace)
	if vmProvider != "" {
		etcd = domain.Box{
			Name: "etcd-0", Kind: domain.BoxMachine, Provider: vmProvider, OS: "ubuntu:noble",
			Workloads: etcd.Workloads, Permissions: etcd.Permissions,
		}
	}
	return domain.RuntimeDefinition{
		Name:     "kaidoku",
		Topology: domain.Topology{Replicas: map[domain.ComponentName]int{"etcd": 1, "kube-apiserver": 1}},
		Placement: []domain.Box{
			etcd,
			container("kube-apiserver-0", domain.ComponentWorkload("kube-apiserver", 0), domain.PermissionEBPF, domain.PermissionPtrace),
			container("backend", domain.Workload{Kind: domain.WorkloadBackend}),
			container("build", domain.Workload{Kind: domain.WorkloadBuild}),
		},
		Volumes:   []domain.Volume{{Name: "build-output"}},
		Network:   "kaidoku",
		AgentPort: 7070,
		UIPort:    8080,
		// etcd は指定せず、定義のデフォルト（kubernetes の依存の情報に従う）にする。
		Sources: map[domain.SourceName]domain.SourceSpec{sourcecatalogfake.SourceKubernetes: {Location: upstream, Ref: "v1.36.0"}},
	}
}

type provisioning struct {
	provisioner *usecase.Provisioner

	mu     sync.Mutex
	events []usecase.ProgressEvent
}

func (p *provisioning) progress() []usecase.ProgressEvent {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.events)
}

// newProvisioning は、envs の提供者を使う Provisioner を返す。
func newProvisioning(t *testing.T, envs map[string]port.Environment) *provisioning {
	t.Helper()
	p := &provisioning{}
	var err error
	p.provisioner, err = usecase.NewProvisioner(usecase.ProvisionerConfig{
		Environments: envs,
		Credentials:  credentialfake.New(),
		Kubernetes:   kubernetesfake.New(nil),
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

// TestProvisionWithFakeEnvironmentThenStartCluster は、要件の「実行環境をフェイク実装に差し替えて、テストを動かす」行を
// 確かめる。Mac の側で、フェイクの実行環境の提供者にコンポーネントごとのコンテナを作り、エージェントのつなぎ先と UI のアドレスを得る。
// そのあと、バックエンドにあたる Cluster が、定義の参照先でクラスタを起動する。
func TestProvisionWithFakeEnvironmentThenStartCluster(t *testing.T) {
	env := environmentfake.New()
	p := newProvisioning(t, map[string]port.Environment{"containers": env})
	ctx := testContext(t)
	def := runtimeDefinition("")

	ep, err := p.provisioner.Provision(ctx, def)
	if err != nil {
		t.Fatalf("Provision: %v", err)
	}
	if ep.UI != "127.0.0.1:8080" {
		t.Errorf("UI address = %q, want 127.0.0.1:8080", ep.UI)
	}
	want := map[string]string{
		"etcd-0": "etcd-0:7070", "kube-apiserver-0": "kube-apiserver-0:7070", "backend": "backend:7070", "build": "build:7070",
	}
	if !maps.Equal(ep.Agents, want) {
		t.Errorf("agent endpoints = %v, want %v", ep.Agents, want)
	}
	if got := env.Boxes(); !slices.Equal(got, slices.Sorted(maps.Keys(want))) {
		t.Errorf("boxes = %q", got)
	}
	expectCredentials(t, env, def)
	if got := steps(p.progress(), usecase.StatusSucceeded); !slices.Equal(got, []string{"create-boxes containers: etcd-0,kube-apiserver-0,backend,build"}) {
		t.Errorf("succeeded steps = %q", got)
	}

	// バックエンドが、定義の参照先でクラスタを起動する。
	h := newHarness(t)
	if _, err := h.cluster.Start(ctx, domain.StartSpec{Pins: domain.SourcePins{Sources: def.Sources}}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	h.expectAll(ctx, domain.StateRunning)
	h.expectBuiltFrom(commit136, "1.26.2")
	h.expectEtcdBuiltFrom(commitEtcd368, "1.24.13")

	// 作ったコンテナを削除し、同じ定義から作り直す（要件の「作ったコンテナと保存したデータを削除し、同じ定義から作り直す」）。
	if err := p.provisioner.Destroy(ctx, def, domain.DestroyWithData); err != nil {
		t.Fatalf("Destroy: %v", err)
	}
	if got := env.Boxes(); len(got) != 0 {
		t.Errorf("boxes after Destroy = %q, want none", got)
	}
	again, err := p.provisioner.Provision(ctx, def)
	if err != nil {
		t.Fatalf("Provision after Destroy: %v", err)
	}
	if !maps.Equal(again.Agents, ep.Agents) || again.UI != ep.UI {
		t.Errorf("Provision after Destroy = %+v, want the same endpoints %+v", again, ep)
	}
}

// expectCredentials は、def のすべてのコンテナのエージェントに、同じ認証局の証明書が置かれ、バックエンドのコンテナだけが
// クライアントの証明書を持つことを確かめる（docs/decisions/0010-agent-api.md の「決めたこと」の2と3）。
// コンポーネントとバックエンドのコンテナだけが、Kubernetes の認証局のファイルを持つことも確かめる（0014）。
func expectCredentials(t *testing.T, env *environmentfake.Environment, def domain.RuntimeDefinition) {
	t.Helper()
	var ca []byte
	for _, b := range def.Placement {
		c, ok := env.Credentials(b.Name)
		if !ok || len(c.Cert) == 0 || len(c.Key) == 0 {
			t.Errorf("box %q got no agent credentials", b.Name)
			continue
		}
		if ca == nil {
			ca = c.CA
		} else if !bytes.Equal(ca, c.CA) {
			t.Errorf("box %q got another CA", b.Name)
		}
		if backend := b.Holds(domain.Workload{Kind: domain.WorkloadBackend}); backend != (len(c.ClientCert) > 0) {
			t.Errorf("box %q: holds the backend %t, has a client certificate %t", b.Name, backend, len(c.ClientCert) > 0)
		}
		wantKube := !b.Holds(domain.Workload{Kind: domain.WorkloadBuild})
		if got := len(c.Kubernetes) > 0; got != wantKube {
			t.Errorf("box %q: has Kubernetes credentials %t, want %t", b.Name, got, wantKube)
		}
		if wantKube && string(c.Kubernetes["ca.crt"]) != "fake kubernetes ca" {
			t.Errorf("box %q: Kubernetes ca.crt = %q", b.Name, c.Kubernetes["ca.crt"])
		}
	}
}

// 起動のたびに、新しい認証局で証明書を発行し直して、提供者に渡す。
func TestProvisionIssuesNewCredentialsEveryTime(t *testing.T) {
	env := environmentfake.New()
	p := newProvisioning(t, map[string]port.Environment{"containers": env})
	ctx := testContext(t)
	def := runtimeDefinition("")
	if _, err := p.provisioner.Provision(ctx, def); err != nil {
		t.Fatalf("Provision: %v", err)
	}
	first, _ := env.Credentials("backend")
	if _, err := p.provisioner.Provision(ctx, def); err != nil {
		t.Fatalf("second Provision: %v", err)
	}
	second, _ := env.Credentials("backend")
	if bytes.Equal(first.CA, second.CA) {
		t.Error("the second Provision kept the old CA")
	}
	expectCredentials(t, env, def)
}

// 証明書を発行できなければ、コンテナを作らない。
func TestProvisionStopsWhenCredentialsFail(t *testing.T) {
	env := environmentfake.New()
	issuer := credentialfake.New()
	issuer.FailWith(errors.New("no entropy"))
	p, err := usecase.NewProvisioner(usecase.ProvisionerConfig{Environments: map[string]port.Environment{"containers": env}, Credentials: issuer, Kubernetes: kubernetesfake.New(nil)})
	if err != nil {
		t.Fatalf("NewProvisioner: %v", err)
	}
	if _, err := p.Provision(testContext(t), runtimeDefinition("")); err == nil {
		t.Fatal("Provision succeeded without credentials")
	}
	if got := env.Boxes(); len(got) != 0 {
		t.Errorf("boxes = %q, want none", got)
	}
	if _, err := usecase.NewProvisioner(usecase.ProvisionerConfig{Environments: map[string]port.Environment{"containers": env}, Kubernetes: kubernetesfake.New(nil)}); err == nil {
		t.Error("NewProvisioner accepted a config without Credentials")
	}
	if _, err := usecase.NewProvisioner(usecase.ProvisionerConfig{Environments: map[string]port.Environment{"containers": env}, Credentials: issuer}); err == nil {
		t.Error("NewProvisioner accepted a config without Kubernetes")
	}
}

// Kubernetes の認証局のファイルを得られないか、ファイルの名前がディレクトリを含めば、コンテナを作らない（0014）。
func TestProvisionStopsWhenKubernetesCredentialsFail(t *testing.T) {
	failing := kubernetesfake.New(nil)
	failing.FailWith(errors.New("no entropy"))
	for name, source := range map[string]*kubernetesfake.Source{
		"failure":       failing,
		"path in name":  kubernetesfake.New(map[string][]byte{"../ca.key": []byte("x")}),
		"parent folder": kubernetesfake.New(map[string][]byte{"..": []byte("x")}),
	} {
		t.Run(name, func(t *testing.T) {
			env := environmentfake.New()
			p, err := usecase.NewProvisioner(usecase.ProvisionerConfig{
				Environments: map[string]port.Environment{"containers": env}, Credentials: credentialfake.New(), Kubernetes: source,
			})
			if err != nil {
				t.Fatalf("NewProvisioner: %v", err)
			}
			if _, err := p.Provision(testContext(t), runtimeDefinition("")); err == nil {
				t.Fatal("Provision succeeded")
			}
			if got := env.Boxes(); len(got) != 0 {
				t.Errorf("boxes = %q, want none", got)
			}
		})
	}
}

// 1つの構成で複数の提供者を使える。コンテナは提供者ごとに渡り、つなぎ先はまとめて返る。
func TestProvisionWithMixedProviders(t *testing.T) {
	containers, machines := environmentfake.New(), environmentfake.New()
	p := newProvisioning(t, map[string]port.Environment{"containers": containers, "machines": machines})
	ep, err := p.provisioner.Provision(testContext(t), runtimeDefinition("machines"))
	if err != nil {
		t.Fatalf("Provision: %v", err)
	}
	if got := machines.Boxes(); !slices.Equal(got, []string{"etcd-0"}) {
		t.Errorf("machine boxes = %q, want [etcd-0]", got)
	}
	if got := containers.Boxes(); !slices.Equal(got, []string{"backend", "build", "kube-apiserver-0"}) {
		t.Errorf("container boxes = %q", got)
	}
	if len(ep.Agents) != 4 || ep.UI != "127.0.0.1:8080" {
		t.Errorf("endpoints = %+v, want 4 agents and the UI", ep)
	}
	wantSteps := []string{
		"create-boxes containers: kube-apiserver-0,backend,build",
		"create-boxes machines: etcd-0",
	}
	if got := steps(p.progress(), usecase.StatusSucceeded); !slices.Equal(got, wantSteps) {
		t.Errorf("succeeded steps = %q, want %q", got, wantSteps)
	}
}

// 定義が受け付けられないか、組み立てていない提供者のコンテナがあれば、何も作らない。
func TestProvisionRejectsBeforeCreating(t *testing.T) {
	for name, def := range map[string]domain.RuntimeDefinition{
		"multiple instances": func() domain.RuntimeDefinition {
			d := runtimeDefinition("")
			d.Topology.Replicas["etcd"] = 3
			return d
		}(),
		"unknown provider": runtimeDefinition("machines"),
	} {
		t.Run(name, func(t *testing.T) {
			env := environmentfake.New()
			p := newProvisioning(t, map[string]port.Environment{"containers": env})
			if _, err := p.provisioner.Provision(testContext(t), def); !errors.Is(err, domain.ErrInvalidArgument) {
				t.Fatalf("Provision = %v, want domain.ErrInvalidArgument", err)
			}
			if got := env.Boxes(); len(got) != 0 {
				t.Errorf("boxes = %q, want none", got)
			}
			if len(p.progress()) != 0 {
				t.Errorf("progress was reported for a rejected definition: %+v", p.progress())
			}
		})
	}
}

// 提供者が失敗したら、そこで止めて失敗を知らせ、残りの提供者のコンテナを作らない。
func TestProvisionStopsWhenProviderFails(t *testing.T) {
	containers, machines := environmentfake.New(), environmentfake.New()
	containers.FailCreate(errors.New("image not found"))
	p := newProvisioning(t, map[string]port.Environment{"containers": containers, "machines": machines})
	if _, err := p.provisioner.Provision(testContext(t), runtimeDefinition("machines")); err == nil {
		t.Fatal("Provision succeeded although the container provider failed")
	}
	if got := machines.Boxes(); len(got) != 0 {
		t.Errorf("machine boxes = %q, want none after the first provider failed", got)
	}
	failed := steps(p.progress(), usecase.StatusFailed)
	if !slices.Equal(failed, []string{"create-boxes containers: kube-apiserver-0,backend,build"}) {
		t.Errorf("failed steps = %q", failed)
	}
}

// steps は、status の進み具合を「手順 対象」の形で返す。
func steps(events []usecase.ProgressEvent, status usecase.Status) []string {
	var out []string
	for _, e := range events {
		if e.Status == status {
			out = append(out, string(e.Step)+" "+e.Target)
		}
	}
	return out
}
