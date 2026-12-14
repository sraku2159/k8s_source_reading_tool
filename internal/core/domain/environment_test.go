package domain_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// phase1 は、フェーズ1の組み合わせ（単一のトポロジー、コンポーネントごとのコンテナ、提供者1つ）の定義を返す。
func phase1() domain.RuntimeDefinition {
	container := func(name string, w domain.Workload, perms ...domain.Permission) domain.Box {
		return domain.Box{
			Name: name, Kind: domain.BoxContainer, Provider: "docker", Image: "kaidoku-dev:dev",
			Workloads: []domain.Workload{w}, Permissions: perms,
			Mounts: []domain.Mount{{Volume: "build-output", Path: "/var/lib/kaidoku/build"}},
		}
	}
	return domain.RuntimeDefinition{
		Name:     "kaidoku",
		Topology: domain.Topology{Replicas: map[domain.ComponentName]int{"etcd": 1, "kube-apiserver": 1}},
		Placement: []domain.Box{
			container("etcd-0", domain.ComponentWorkload("etcd", 0), domain.PermissionEBPF, domain.PermissionPtrace),
			container("kube-apiserver-0", domain.ComponentWorkload("kube-apiserver", 0), domain.PermissionEBPF),
			container("backend", domain.Workload{Kind: domain.WorkloadBackend}),
			container("build", domain.Workload{Kind: domain.WorkloadBuild}),
		},
		Volumes:   []domain.Volume{{Name: "build-output"}},
		Network:   "kaidoku",
		AgentPort: 7070,
		UIPort:    8080,
	}
}

func TestTopologyWorkloads(t *testing.T) {
	got := domain.Topology{Replicas: map[domain.ComponentName]int{"kube-apiserver": 2, "etcd": 1}}.Workloads()
	var names []string
	for _, w := range got {
		names = append(names, w.String())
	}
	want := []string{"etcd-0", "kube-apiserver-0", "kube-apiserver-1", "backend", "build"}
	if !slices.Equal(names, want) {
		t.Errorf("Workloads = %q, want %q", names, want)
	}
}

func TestRuntimeDefinitionValidate(t *testing.T) {
	if err := phase1().Validate(); err != nil {
		t.Fatalf("Validate of the phase 1 definition: %v", err)
	}
	// 全部を1つのマシンに置く配置も同じ形で書ける。
	vm := phase1()
	vm.Placement = []domain.Box{{
		Name: "kaidoku-dev", Kind: domain.BoxMachine, Provider: "orbstack", OS: "ubuntu:noble", CPUs: 4, MemoryMiB: 8192,
		Workloads: domain.Topology{Replicas: vm.Topology.Replicas}.Workloads(),
		Mounts:    []domain.Mount{{Volume: "build-output", Path: "/var/lib/kaidoku/build"}},
	}}
	if err := vm.Validate(); err != nil {
		t.Errorf("Validate of an all-in-one machine: %v", err)
	}
	published := phase1()
	published.Placement[0].HostPorts = []int{6443}
	if err := published.Validate(); err != nil {
		t.Errorf("Validate of a box that publishes a port: %v", err)
	}

	cases := map[string]func(d *domain.RuntimeDefinition){
		"multiple instances": func(d *domain.RuntimeDefinition) {
			d.Topology.Replicas["etcd"] = 3
			for i := 1; i < 3; i++ {
				b := d.Placement[0]
				b.Name, b.Workloads = "etcd-"+string(rune('0'+i)), []domain.Workload{domain.ComponentWorkload("etcd", i)}
				d.Placement = append(d.Placement, b)
			}
		},
		"zero instances":   func(d *domain.RuntimeDefinition) { d.Topology.Replicas["etcd"] = 0 },
		"no components":    func(d *domain.RuntimeDefinition) { d.Topology.Replicas = nil },
		"unplaced backend": func(d *domain.RuntimeDefinition) { d.Placement = d.Placement[:2] },
		"placed twice":     func(d *domain.RuntimeDefinition) { d.Placement[3].Workloads = d.Placement[2].Workloads },
		"not in topology":  func(d *domain.RuntimeDefinition) { d.Placement[0].Workloads[0].Index = 1 },
		"two in a container": func(d *domain.RuntimeDefinition) {
			d.Placement[2].Workloads = append(d.Placement[2].Workloads, d.Placement[3].Workloads...)
		},
		"duplicate box":        func(d *domain.RuntimeDefinition) { d.Placement[1].Name = "etcd-0" },
		"host port not a port": func(d *domain.RuntimeDefinition) { d.Placement[0].HostPorts = []int{70000} },
		"host port twice": func(d *domain.RuntimeDefinition) {
			d.Placement[0].HostPorts, d.Placement[1].HostPorts = []int{6443}, []int{6443}
		},
		"host port is the UI port": func(d *domain.RuntimeDefinition) { d.Placement[0].HostPorts = []int{d.UIPort} },
		"box name not a label":     func(d *domain.RuntimeDefinition) { d.Placement[0].Name = "Etcd_0" },
		"container without image":  func(d *domain.RuntimeDefinition) { d.Placement[0].Image = "" },
		"machine without version": func(d *domain.RuntimeDefinition) {
			d.Placement[0].Kind, d.Placement[0].Image, d.Placement[0].OS = domain.BoxMachine, "", "ubuntu"
		},
		"unknown kind":            func(d *domain.RuntimeDefinition) { d.Placement[0].Kind = "pod" },
		"no provider":             func(d *domain.RuntimeDefinition) { d.Placement[0].Provider = "" },
		"unknown permission":      func(d *domain.RuntimeDefinition) { d.Placement[0].Permissions = []domain.Permission{"root"} },
		"unknown volume":          func(d *domain.RuntimeDefinition) { d.Placement[0].Mounts[0].Volume = "other" },
		"relative mount path":     func(d *domain.RuntimeDefinition) { d.Placement[0].Mounts[0].Path = "build" },
		"volume at another path":  func(d *domain.RuntimeDefinition) { d.Placement[1].Mounts[0].Path = "/build" },
		"volume across providers": func(d *domain.RuntimeDefinition) { d.Placement[0].Provider = "orbstack" },
		"no UI port":              func(d *domain.RuntimeDefinition) { d.UIPort = 0 },
		"no agent port":           func(d *domain.RuntimeDefinition) { d.AgentPort = 70000 },
		"no network":              func(d *domain.RuntimeDefinition) { d.Network = "" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			d := phase1()
			mutate(&d)
			if err := d.Validate(); !errors.Is(err, domain.ErrInvalidArgument) {
				t.Errorf("Validate = %v, want domain.ErrInvalidArgument", err)
			}
		})
	}
}

// Box は提供者ごとの組に分かれ、UI のポートはバックエンドの Box を含む組にだけ渡る。
func TestRuntimeDefinitionBoxSets(t *testing.T) {
	d := phase1()
	d.Placement[0].Provider = "orbstack"
	d.Placement[0].Mounts = nil
	if err := d.Validate(); err != nil {
		t.Fatal(err)
	}
	sets := d.BoxSets()
	if len(sets) != 2 || sets[0].Provider != "docker" || sets[1].Provider != "orbstack" {
		t.Fatalf("BoxSets providers = %+v, want docker then orbstack", sets)
	}
	var docker []string
	for _, b := range sets[0].Boxes {
		docker = append(docker, b.Name)
	}
	if !slices.Equal(docker, []string{"kube-apiserver-0", "backend", "build"}) {
		t.Errorf("docker boxes = %q", docker)
	}
	if sets[0].UIPort != 8080 || sets[1].UIPort != 0 {
		t.Errorf("UI ports = %d, %d, want 8080 for the set with the backend and 0 for the other", sets[0].UIPort, sets[1].UIPort)
	}
	if !slices.Equal(sets[0].Volumes, []domain.Volume{{Name: "build-output"}}) || len(sets[1].Volumes) != 0 {
		t.Errorf("volumes = %+v, %+v", sets[0].Volumes, sets[1].Volumes)
	}
	for _, s := range sets {
		if s.Name != "kaidoku" || s.Network != "kaidoku" || s.AgentPort != 7070 {
			t.Errorf("set %q = %+v, want the definition's name, network and agent port", s.Provider, s)
		}
	}
}

func TestAgentCredentialsDoNotPrintKeys(t *testing.T) {
	c := domain.AgentCredentials{CA: []byte("ca"), Cert: []byte("cert"), Key: []byte("SECRET-KEY"), ClientCert: []byte("client"), ClientKey: []byte("SECRET-CLIENT")}
	set := domain.BoxSet{Name: "kaidoku", Credentials: map[string]domain.AgentCredentials{"backend": c}}
	for _, format := range []string{"%v", "%+v", "%#v", "%s"} {
		out := fmt.Sprintf(format, set)
		if strings.Contains(out, "SECRET") {
			t.Errorf("%s prints a private key: %s", format, out)
		}
	}
}

func TestPermissionValid(t *testing.T) {
	for _, p := range []domain.Permission{domain.PermissionEBPF, domain.PermissionPtrace, domain.PermissionPodNetwork} {
		if !p.Valid() {
			t.Errorf("%q is not valid", p)
		}
	}
	for _, p := range []domain.Permission{"", "root", "privileged"} {
		if p.Valid() {
			t.Errorf("%q is valid", p)
		}
	}
}
