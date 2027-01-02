package main

import (
	"errors"
	"io"
	"net/netip"
	"slices"
	"strings"
	"testing"

	componentbuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/environment/container"
	kubenodes "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/nodesimulator/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func phase1TestComponents() []domain.ComponentName {
	return []domain.ComponentName{
		componentbuiltin.KubeScheduler, componentbuiltin.Etcd,
		componentbuiltin.KubeAPIServer, componentbuiltin.KubeControllerManager, componentbuiltin.KubeProxy,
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

// 各コンポーネントのコンテナは、コンポーネントのコンテナのイメージと、追跡とデバッガの権限を持ち、共有ボリュームを読むだけで置く。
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
		// コンポーネントとバックエンドのコンテナだけが、コンテナごとのデータボリュームを boxDir に持つ（0014 の追記）。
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
			// kube-proxy のコンテナ（模擬する Node）だけが、Pod のサンドボックスを作る pod-network の権限も持つ（0024）。
			want := []domain.Permission{domain.PermissionEBPF, domain.PermissionPtrace}
			if w.Component == componentbuiltin.KubeProxy {
				want = append(want, domain.PermissionPodNetwork)
			}
			if !slices.Equal(b.Permissions, want) {
				t.Errorf("box %s permissions %v, want %v", b.Name, b.Permissions, want)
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

// コンポーネントとビルドのコンテナのコマンドは、エージェントの指定としてそのまま受け付けられ、コンポーネントのコンテナでは
// ほかのコンポーネントをコンテナの名前で引き、自分のコンテナの名前を広告する。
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
			// admin の鍵と kubeconfig は共有ボリュームの外に作り、kube-apiserver のコンテナを名前で引く（#326）。
			if strings.HasPrefix(opts.kubeDir, sharedDir+"/") || !strings.HasPrefix(opts.kubeDir, boxDir+"/") {
				t.Errorf("backend box kube dir %q, want it under %s and off the shared volume", opts.kubeDir, boxDir)
			}
			// 画面で保存したトークンも、ほかのコンテナから読めない所に残す（docs/decisions/0040-tool-settings.md）。
			if !strings.HasPrefix(opts.secretDir, boxDir+"/") {
				t.Errorf("backend box secret dir %q, want it under %s", opts.secretDir, boxDir)
			}
			if opts.componentBoxes["kube-apiserver"] != wantHosts["kube-apiserver"] {
				t.Errorf("backend box kube-apiserver box %q, want %q", opts.componentBoxes["kube-apiserver"], wantHosts["kube-apiserver"])
			}
			// Pod は、模擬する Node（pod-network の権限を持つ kube-proxy のコンテナ）で動かす。
			if opts.nodeBox != wantHosts[componentbuiltin.KubeProxy] {
				t.Errorf("backend box node box %q, want the kube-proxy box %q", opts.nodeBox, wantHosts[componentbuiltin.KubeProxy])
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
		// ビルドのコンテナが入れた Delve を、コンポーネントのコンテナが同じパスで読む（0015）。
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
			// Pod のサンドボックスは、pod-network の権限を持つコンテナ（kube-proxy、模擬する Node）だけが作る。
			node := w.Component == componentbuiltin.KubeProxy
			if got := slices.Contains(b.Permissions, domain.PermissionPodNetwork); got != node {
				t.Errorf("box %s has pod-network %v, want %v", b.Name, got, node)
			}
			if got := opts.use["sandbox"] == "netns" && opts.podCIDR == nodePodCIDR; got != node {
				t.Errorf("box %s sandbox %q pod CIDR %q, want sandboxes from %s: %v", b.Name, opts.use["sandbox"], opts.podCIDR, nodePodCIDR, node)
			}
			// Service へのアクセス（kube-proxy の規則で宛先が書き換わる接続）も、模擬する Node のコンテナだけが観測する（0030）。
			if got := opts.use["netobserver"] == "ebpf"; got != node {
				t.Errorf("box %s netobserver %q, want ebpf: %v", b.Name, opts.use["netobserver"], node)
			}
			// kube-proxy が書き込む sysctl を書けるようにするのも、模擬する Node のコンテナだけ。
			if got := slices.Equal(opts.writableSysctls, []string{nodeWritableSysctl}); got != node || (!node && len(opts.writableSysctls) > 0) {
				t.Errorf("box %s writable sysctls %q, want %s: %v", b.Name, opts.writableSysctls, nodeWritableSysctl, node)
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

// kube-proxy は模擬する Node の名前で動き、その Node が Pod に配る範囲は kube-proxy の --cluster-cidr の中にある。
func TestKubeProxyMatchesSimulatedNode(t *testing.T) {
	var args []string
	for _, d := range componentbuiltin.ControlPlane() {
		if d.Name == componentbuiltin.KubeProxy {
			args = d.Args
		}
	}
	if args == nil {
		t.Fatal("no kube-proxy in the built-in components")
	}
	flag := func(name string) string {
		for _, a := range args {
			if v, ok := strings.CutPrefix(a, "--"+name+"="); ok {
				return v
			}
		}
		return ""
	}
	if got := flag("hostname-override"); got != kubenodes.DefaultNodeName {
		t.Errorf("kube-proxy --hostname-override=%q, want the simulated node %q", got, kubenodes.DefaultNodeName)
	}
	cluster, err := netip.ParsePrefix(flag("cluster-cidr"))
	if err != nil {
		t.Fatalf("kube-proxy --cluster-cidr: %v", err)
	}
	pods := netip.MustParsePrefix(nodePodCIDR)
	if !cluster.Contains(pods.Addr()) || pods.Bits() < cluster.Bits() {
		t.Errorf("node pod CIDR %s is not inside kube-proxy's --cluster-cidr %s", pods, cluster)
	}
}
