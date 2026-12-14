package main

import (
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	componentbuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/environment/container"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func phase1TestComponents() []domain.ComponentName {
	return []domain.ComponentName{
		componentbuiltin.KubeScheduler, componentbuiltin.Etcd,
		componentbuiltin.KubeAPIServer, componentbuiltin.KubeControllerManager,
	}
}

func phase1TestImages() phase1Images {
	return phase1Images{
		Component: "kaidoku-dev-component:test",
		Build:     "kaidoku-dev-build:test",
		Backend:   "kaidoku-dev-backend:test",
	}
}

func phase1Set(t *testing.T) (domain.RuntimeDefinition, domain.BoxSet) {
	t.Helper()
	def, err := phase1Definition(phase1TestComponents(), phase1TestImages())
	if err != nil {
		t.Fatal(err)
	}
	sets := def.BoxSets()
	if len(sets) != 1 {
		t.Fatalf("phase 1 has %d box sets, want 1", len(sets))
	}
	return def, sets[0]
}

// 各コンポーネントの箱は、コンポーネントの箱のイメージと、追跡とデバッガの権限を持ち、共有の置き場を読むだけで置く。
func TestPhase1Definition(t *testing.T) {
	def, _ := phase1Set(t)
	images := phase1TestImages()
	if len(def.Placement) != len(phase1TestComponents())+2 {
		t.Fatalf("boxes = %d, want %d", len(def.Placement), len(phase1TestComponents())+2)
	}
	placed := map[domain.ComponentName]bool{}
	for _, b := range def.Placement {
		if b.Provider != container.Name || b.Kind != domain.BoxContainer {
			t.Errorf("box %s: provider %q kind %q, want container", b.Name, b.Provider, b.Kind)
		}
		if len(b.Mounts) == 0 || b.Mounts[0].Path != sharedDir {
			t.Errorf("box %s mounts %v, want the shared volume at %s first", b.Name, b.Mounts, sharedDir)
		}
		// コンポーネントとバックエンドの箱だけが、箱ごとのデータの置き場を boxDir に持つ（0014 の追記）。
		wantData := b.Workloads[0].Kind != domain.WorkloadBuild
		hasData := len(b.Mounts) == 2 && b.Mounts[1] == domain.Mount{Volume: "data-" + b.Name, Path: boxDir}
		if hasData != wantData || (!wantData && len(b.Mounts) != 1) {
			t.Errorf("box %s mounts %v, want a data volume at %s: %v", b.Name, b.Mounts, boxDir, wantData)
		}
		w := b.Workloads[0]
		// Mac の localhost に出すのは kube-apiserver の https のポートだけ（UI のポートは定義の UIPort）。
		wantPorts := []int(nil)
		if w.Kind == domain.WorkloadComponent && w.Component == componentbuiltin.KubeAPIServer {
			wantPorts = []int{componentbuiltin.KubeAPIServerSecurePort}
		}
		if !slices.Equal(b.HostPorts, wantPorts) {
			t.Errorf("box %s publishes %v, want %v", b.Name, b.HostPorts, wantPorts)
		}
		switch w.Kind {
		case domain.WorkloadComponent:
			placed[w.Component] = true
			if b.Image != images.Component || b.Name != w.String() {
				t.Errorf("box %s image %q, want %q named %s", b.Name, b.Image, images.Component, w)
			}
			if !b.Mounts[0].ReadOnly {
				t.Errorf("box %s writes the shared volume", b.Name)
			}
			if !slices.Equal(b.Permissions, []domain.Permission{domain.PermissionEBPF, domain.PermissionPtrace}) {
				t.Errorf("box %s permissions %v, want ebpf and ptrace", b.Name, b.Permissions)
			}
		default:
			if b.Mounts[0].ReadOnly || len(b.Permissions) > 0 {
				t.Errorf("box %s: read-only %v permissions %v, want writable and none", b.Name, b.Mounts[0].ReadOnly, b.Permissions)
			}
		}
	}
	for _, c := range phase1TestComponents() {
		if !placed[c] {
			t.Errorf("component %s has no box", c)
		}
	}
}

func TestPhase1DefinitionRejectsMissingInputs(t *testing.T) {
	for name, change := range map[string]func(*[]domain.ComponentName, *phase1Images){
		"no components":       func(c *[]domain.ComponentName, _ *phase1Images) { *c = nil },
		"duplicate component": func(c *[]domain.ComponentName, _ *phase1Images) { *c = append(*c, componentbuiltin.Etcd) },
		"no component image":  func(_ *[]domain.ComponentName, i *phase1Images) { i.Component = "" },
		"no build":            func(_ *[]domain.ComponentName, i *phase1Images) { i.Build = "" },
		"no backend":          func(_ *[]domain.ComponentName, i *phase1Images) { i.Backend = "" },
	} {
		t.Run(name, func(t *testing.T) {
			components, images := phase1TestComponents(), phase1TestImages()
			change(&components, &images)
			if _, err := phase1Definition(components, images); !errors.Is(err, domain.ErrInvalidArgument) {
				t.Errorf("phase1Definition = %v, want ErrInvalidArgument", err)
			}
		})
	}
}

// コンポーネントとビルドの箱のコマンドは、エージェントの指定としてそのまま受け付けられ、コンポーネントの箱では
// ほかのコンポーネントを箱の名前で引き、自分の箱の名前を広告する。
func TestBoxCommandsAreAgentOptions(t *testing.T) {
	def, set := phase1Set(t)
	wantHosts := map[domain.ComponentName]string{}
	for name := range def.Topology.Replicas {
		wantHosts[name] = domain.ComponentWorkload(name, 0).String()
	}
	for _, b := range set.Boxes {
		cmd := boxCommand(set, b)
		if cmd[0] != kaidokuBinary {
			t.Errorf("box %s runs %q, want %s", b.Name, cmd[0], kaidokuBinary)
		}
		w := b.Workloads[0]
		if w.Kind == domain.WorkloadBackend {
			if cmd[1] != backendBoxCommand {
				t.Errorf("backend box runs %q, want %s", cmd[1], backendBoxCommand)
			}
			opts, err := parseBackendBoxOptions(cmd[2:], io.Discard)
			if err != nil {
				t.Fatalf("backend box: parseBackendBoxOptions(%q): %v", cmd[2:], err)
			}
			// admin の鍵と kubeconfig は共有の置き場の外に作り、kube-apiserver の箱を名前で引く（#326）。
			if strings.HasPrefix(opts.kubeDir, sharedDir+"/") || !strings.HasPrefix(opts.kubeDir, boxDir+"/") {
				t.Errorf("backend box kube dir %q, want it under %s and off the shared volume", opts.kubeDir, boxDir)
			}
			if opts.componentBoxes["kube-apiserver"] != wantHosts["kube-apiserver"] {
				t.Errorf("backend box kube-apiserver box %q, want %q", opts.componentBoxes["kube-apiserver"], wantHosts["kube-apiserver"])
			}
			continue
		}
		if cmd[1] != agentCommand {
			t.Fatalf("box %s runs %q, want %s", b.Name, cmd[1], agentCommand)
		}
		opts, err := parseAgentOptions(cmd[2:], io.Discard)
		if err != nil {
			t.Fatalf("box %s: parseAgentOptions(%q): %v", b.Name, cmd[2:], err)
		}
		if opts.credentials != container.CredentialsDir {
			t.Errorf("box %s credentials %q, want %s", b.Name, opts.credentials, container.CredentialsDir)
		}
		// ビルドの箱が入れた Delve を、コンポーネントの箱が同じパスで読む（0015）。
		if opts.delveDir != delveDir || !strings.HasPrefix(opts.delveDir, sharedDir+"/") {
			t.Errorf("box %s delve dir %q, want %s on the shared volume", b.Name, opts.delveDir, delveDir)
		}
		switch w.Kind {
		case domain.WorkloadComponent:
			if !slices.Equal(opts.components, []domain.ComponentName{w.Component}) {
				t.Errorf("box %s components %v, want %s", b.Name, opts.components, w.Component)
			}
			if opts.bind != "0.0.0.0" || opts.advertise != b.Name {
				t.Errorf("box %s bind %q advertise %q, want 0.0.0.0 and %s", b.Name, opts.bind, opts.advertise, b.Name)
			}
			if len(opts.hosts) != len(wantHosts) {
				t.Errorf("box %s hosts %v, want %v", b.Name, opts.hosts, wantHosts)
			}
			for c, h := range wantHosts {
				if opts.hosts[c] != h {
					t.Errorf("box %s host of %s = %q, want %q", b.Name, c, opts.hosts[c], h)
				}
			}
			for point, impl := range map[string]string{"tracer": "ebpf", "debugger": "delve", "dumper": "gcore", "dumpopener": "delve", "forker": "forksnap"} {
				if opts.use[point] != impl {
					t.Errorf("box %s uses %s=%q, want %s", b.Name, point, opts.use[point], impl)
				}
			}
		case domain.WorkloadBuild:
			if len(opts.components) != len(def.Topology.Replicas) {
				t.Errorf("build box components %v, want all of %v", opts.components, def.Topology.Replicas)
			}
			if opts.workDir != sharedDir+"/"+buildBox {
				t.Errorf("build box work dir %q, want it on the shared volume", opts.workDir)
			}
		}
	}
}
