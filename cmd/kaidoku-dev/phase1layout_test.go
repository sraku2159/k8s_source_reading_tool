package main

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 組み込みの型が読め、呼ぶたびに新しい値を返す（呼んだ側が変えても次の呼び出しに残らない）。
func TestPhase1LayoutFresh(t *testing.T) {
	a := phase1Layout()
	a.Volumes[0] = "changed"
	a.ComponentBox.Mounts[0].Path = "/changed"
	b := phase1Layout()
	if b.Volumes[0] == "changed" || b.ComponentBox.Mounts[0].Path == "/changed" {
		t.Errorf("phase1Layout shares state between calls: %+v", b)
	}
}

const layoutTestYAML = `
name: lab
network: labnet
agentPort: 7000
uiPort: 9000
volumes: [shared, cache]
componentBox:
  provider: container
  image: comp
  mounts:
    - {volume: shared, path: /srv, readOnly: true}
    - {volume: data, path: /var/lib/x, perBox: true}
  permissions: [ebpf, ptrace]
otherBoxes:
  - name: build
    workload: build
    provider: container
    image: bld
    mounts:
      - {volume: cache, path: /cache}
  - name: backend
    workload: backend
    provider: other
    image: bk
componentPermissions:
  - {component: kube-apiserver, permissions: [ptrace, pod-network]}
`

func layoutTestFull() runtimeLayout {
	return runtimeLayout{
		Name: "lab", Network: "labnet", AgentPort: 7000, UIPort: 9000,
		Volumes: []string{"shared", "cache"},
		ComponentBox: boxTemplate{
			Provider: "container", Image: "comp",
			Mounts: []mountTemplate{
				{Volume: "shared", Path: "/srv", ReadOnly: true},
				{Volume: "data", Path: "/var/lib/x", PerBox: true},
			},
			Permissions: []domain.Permission{domain.PermissionEBPF, domain.PermissionPtrace},
		},
		OtherBoxes: []boxTemplate{
			{Name: "build", Workload: domain.WorkloadBuild, Provider: "container", Image: "bld",
				Mounts: []mountTemplate{{Volume: "cache", Path: "/cache"}}},
			{Name: "backend", Workload: domain.WorkloadBackend, Provider: "other", Image: "bk"},
		},
		ComponentPermissions: map[domain.ComponentName][]domain.Permission{
			"kube-apiserver": {domain.PermissionPtrace, domain.PermissionPodNetwork},
		},
	}
}

// loadLayout は全部の項目を読む。YAML でも JSON でも同じ値になる。
func TestLoadLayout(t *testing.T) {
	const asJSON = `{"name":"lab","network":"labnet","agentPort":7000,"uiPort":9000,"volumes":["shared","cache"],
"componentBox":{"provider":"container","image":"comp","mounts":[{"volume":"shared","path":"/srv","readOnly":true},
{"volume":"data","path":"/var/lib/x","perBox":true}],"permissions":["ebpf","ptrace"]},
"otherBoxes":[{"name":"build","workload":"build","provider":"container","image":"bld","mounts":[{"volume":"cache","path":"/cache"}]},
{"name":"backend","workload":"backend","provider":"other","image":"bk"}],
"componentPermissions":[{"component":"kube-apiserver","permissions":["ptrace","pod-network"]}]}`
	for name, in := range map[string]string{"yaml": layoutTestYAML, "json": asJSON} {
		t.Run(name, func(t *testing.T) {
			got, err := loadLayout([]byte(in))
			if err != nil {
				t.Fatal(err)
			}
			if want := layoutTestFull(); !reflect.DeepEqual(got, want) {
				t.Errorf("loadLayout =\n%+v\nwant\n%+v", got, want)
			}
		})
	}
}

// 知らない項目、知らない権限と置くもの、コンテナの形の書き漏れはエラー。
func TestLoadLayoutRejects(t *testing.T) {
	cases := map[string]struct {
		old, new string
		invalid  bool // ErrInvalidArgument を包むか（形のエラーは protojson か YAML のエラー）
	}{
		"unknown field":            {"uiPort: 9000", "uiPort: 9000\nreplicas: 2", false},
		"wrong type":               {"agentPort: 7000", "agentPort: seven", false},
		"broken yaml":              {"volumes: [shared, cache]", "volumes: [shared, cache", false},
		"unknown permission":       {"[ebpf, ptrace]", "[ebpf, root]", true},
		"component box name":       {"  provider: container\n  image: comp", "  name: x\n  provider: container\n  image: comp", true},
		"component box workload":   {"  provider: container\n  image: comp", "  workload: build\n  provider: container\n  image: comp", true},
		"other box without name":   {"  - name: build\n", "  - name: \"\"\n", true},
		"other box component":      {"workload: backend", "workload: component", true},
		"other box empty workload": {"    workload: backend\n", "", true},
		"empty provider":           {"provider: other", "provider: \"\"", true},
		"empty image":              {"image: bk", "image: \"\"", true},
		"no component box":         {"componentBox:", "unusedBox:", false},
		"unknown extra permission": {"[ptrace, pod-network]", "[ptrace, root]", true},
		"no extra permissions":     {"[ptrace, pod-network]", "[]", true},
		"extra without component":  {"component: kube-apiserver,", "", true},
		"extra twice": {"  - {component: kube-apiserver, permissions: [ptrace, pod-network]}\n",
			"  - {component: kube-apiserver, permissions: [ptrace, pod-network]}\n  - {component: kube-apiserver, permissions: [ebpf]}\n", true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(layoutTestYAML, c.old) {
				t.Fatalf("test data has no %q", c.old)
			}
			_, err := loadLayout([]byte(strings.Replace(layoutTestYAML, c.old, c.new, 1)))
			if err == nil {
				t.Fatal("loadLayout = nil, want an error")
			}
			if got := errors.Is(err, domain.ErrInvalidArgument); got != c.invalid {
				t.Errorf("loadLayout = %v, ErrInvalidArgument %v, want %v", err, got, c.invalid)
			}
		})
	}
}

func layoutTestImages() map[string]string {
	return map[string]string{"comp": "img-comp", "bld": "img-bld", "bk": "img-bk"}
}

// expandLayout はコンポーネントのコンテナを名前の順に置き、ほかのコンテナを型の順に置く。コンテナごとのボリュームは「ボリューム-コンテナの名前」で、
// 共有ボリュームのあとにコンテナの順で並ぶ。
func TestExpandLayout(t *testing.T) {
	l := layoutTestFull()
	l.OtherBoxes[1].Provider = "container" // Validate は提供者の名前を問わないが、テストの値をそろえる
	in := []domain.ComponentName{"kube-apiserver", "etcd"}
	def, err := expandLayout(l, in, layoutTestImages())
	if err != nil {
		t.Fatal(err)
	}
	box := func(name, image string, w domain.Workload, mounts []domain.Mount, perms ...domain.Permission) domain.Box {
		return domain.Box{Name: name, Kind: domain.BoxContainer, Provider: "container", Image: image,
			Workloads: []domain.Workload{w}, Mounts: mounts, Permissions: perms}
	}
	comp := func(name domain.ComponentName, extra ...domain.Permission) domain.Box {
		w := domain.ComponentWorkload(name, 0)
		return box(w.String(), "img-comp", w, []domain.Mount{
			{Volume: "shared", Path: "/srv", ReadOnly: true},
			{Volume: "data-" + w.String(), Path: "/var/lib/x"},
		}, append([]domain.Permission{domain.PermissionEBPF, domain.PermissionPtrace}, extra...)...)
	}
	want := domain.RuntimeDefinition{
		Name:     "lab",
		Topology: domain.Topology{Replicas: map[domain.ComponentName]int{"etcd": 1, "kube-apiserver": 1}},
		Placement: []domain.Box{
			// kube-apiserver のコンテナには、型の権限のあとに、まだない pod-network だけを足す。
			comp("etcd"), comp("kube-apiserver", domain.PermissionPodNetwork),
			box("build", "img-bld", domain.Workload{Kind: domain.WorkloadBuild}, []domain.Mount{{Volume: "cache", Path: "/cache"}}),
			box("backend", "img-bk", domain.Workload{Kind: domain.WorkloadBackend}, []domain.Mount{}),
		},
		Volumes:   []domain.Volume{{Name: "shared"}, {Name: "cache"}, {Name: "data-etcd-0"}, {Name: "data-kube-apiserver-0"}},
		Network:   "labnet",
		AgentPort: 7000,
		UIPort:    9000,
	}
	if !reflect.DeepEqual(def, want) {
		t.Errorf("expandLayout =\n%+v\nwant\n%+v", def, want)
	}
	if !slices.Equal(l.ComponentBox.Permissions, []domain.Permission{domain.PermissionEBPF, domain.PermissionPtrace}) {
		t.Errorf("expandLayout changed the component box's permissions to %v", l.ComponentBox.Permissions)
	}
	if !slices.Equal(in, []domain.ComponentName{"kube-apiserver", "etcd"}) {
		t.Errorf("expandLayout changed its input to %v", in)
	}
	again, err := expandLayout(l, in, layoutTestImages())
	if err != nil || !reflect.DeepEqual(again, def) {
		t.Errorf("expandLayout is not repeatable: %v\n%+v", err, again)
	}
}

// expandLayout は、コンポーネントがない、同じコンポーネントが2回ある、役のイメージがない、組み立てた定義が Validate を
// 通らない入力を ErrInvalidArgument にする。
func TestExpandLayoutRejects(t *testing.T) {
	without := func(role string) map[string]string {
		m := layoutTestImages()
		delete(m, role)
		return m
	}
	badName := layoutTestFull()
	badName.Network = "Not A Label"
	cases := map[string]struct {
		l          runtimeLayout
		components []domain.ComponentName
		images     map[string]string
	}{
		"no components":        {layoutTestFull(), nil, layoutTestImages()},
		"duplicate component":  {layoutTestFull(), []domain.ComponentName{"etcd", "kube-apiserver", "etcd"}, layoutTestImages()},
		"no component image":   {layoutTestFull(), []domain.ComponentName{"etcd"}, without("comp")},
		"no build image":       {layoutTestFull(), []domain.ComponentName{"etcd"}, without("bld")},
		"empty backend image":  {layoutTestFull(), []domain.ComponentName{"etcd"}, map[string]string{"comp": "a", "bld": "b", "bk": ""}},
		"invalid network name": {badName, []domain.ComponentName{"etcd"}, layoutTestImages()},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := expandLayout(c.l, c.components, c.images); !errors.Is(err, domain.ErrInvalidArgument) {
				t.Errorf("expandLayout = %v, want ErrInvalidArgument", err)
			}
		})
	}
}
