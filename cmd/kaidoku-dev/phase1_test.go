package main

import (
	"errors"
	"io"
	"slices"
	"testing"

	componentbuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/environment/container"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func phase1TestImages() phase1Images {
	return phase1Images{
		Components: map[domain.ComponentName]string{
			componentbuiltin.Etcd:                  "kaidoku-dev-etcd:test",
			componentbuiltin.KubeAPIServer:         "kaidoku-dev-kube-apiserver:test",
			componentbuiltin.KubeControllerManager: "kaidoku-dev-kube-controller-manager:test",
			componentbuiltin.KubeScheduler:         "kaidoku-dev-kube-scheduler:test",
		},
		Build:   "kaidoku-dev-build:test",
		Backend: "kaidoku-dev-backend:test",
	}
}

func phase1Set(t *testing.T) (domain.RuntimeDefinition, domain.BoxSet) {
	t.Helper()
	def, err := phase1Definition(phase1TestImages())
	if err != nil {
		t.Fatal(err)
	}
	sets := def.BoxSets()
	if len(sets) != 1 {
		t.Fatalf("phase 1 has %d box sets, want 1", len(sets))
	}
	return def, sets[0]
}

// 各コンポーネントの箱は、そのコンポーネントのイメージと、追跡とデバッガの権限を持ち、共有の置き場を読むだけで置く。
func TestPhase1Definition(t *testing.T) {
	def, _ := phase1Set(t)
	images := phase1TestImages()
	if len(def.Placement) != len(images.Components)+2 {
		t.Fatalf("boxes = %d, want %d", len(def.Placement), len(images.Components)+2)
	}
	for _, b := range def.Placement {
		if b.Provider != container.Name || b.Kind != domain.BoxContainer {
			t.Errorf("box %s: provider %q kind %q, want container", b.Name, b.Provider, b.Kind)
		}
		if len(b.Mounts) != 1 || b.Mounts[0].Path != sharedDir {
			t.Errorf("box %s mounts %v, want the shared volume at %s", b.Name, b.Mounts, sharedDir)
		}
		w := b.Workloads[0]
		switch w.Kind {
		case domain.WorkloadComponent:
			if b.Image != images.Components[w.Component] || b.Name != w.String() {
				t.Errorf("box %s image %q, want %q named %s", b.Name, b.Image, images.Components[w.Component], w)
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
}

func TestPhase1DefinitionRejectsMissingImages(t *testing.T) {
	for name, change := range map[string]func(*phase1Images){
		"no components":   func(i *phase1Images) { i.Components = nil },
		"empty component": func(i *phase1Images) { i.Components[componentbuiltin.Etcd] = "" },
		"no build":        func(i *phase1Images) { i.Build = "" },
		"no backend":      func(i *phase1Images) { i.Backend = "" },
	} {
		t.Run(name, func(t *testing.T) {
			images := phase1TestImages()
			change(&images)
			if _, err := phase1Definition(images); !errors.Is(err, domain.ErrInvalidArgument) {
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
			for point, impl := range map[string]string{"tracer": "ebpf", "debugger": "delve", "dumper": "gcore", "dumpopener": "delve"} {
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
