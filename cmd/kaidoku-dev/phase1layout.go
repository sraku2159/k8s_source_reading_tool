package main

// このファイルは、構成の並べ方の型（docs/decisions/0017-runtime-layout-as-data.md）を読み、コンポーネントの一覧と
// 役割ごとのイメージから構成の定義（domain.RuntimeDefinition）を組み立てる。組み込みの型は layout.yaml。

import (
	_ "embed"
	"fmt"
	"slices"

	"google.golang.org/protobuf/encoding/protojson"
	"sigs.k8s.io/yaml"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	catalogv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/catalog/v1"
)

// phase1LayoutYAML は、フェーズ1の並べ方の型（api/catalog/v1/layout.proto の RuntimeLayout を YAML で書いたもの）。
//
//go:embed layout.yaml
var phase1LayoutYAML []byte

// runtimeLayout は構成の並べ方の型。意味は api/catalog/v1/layout.proto の RuntimeLayout と同じ。
type runtimeLayout struct {
	Name      string
	Network   string
	AgentPort int
	UIPort    int
	// Volumes は、コンテナのあいだで共有するボリュームの名前。
	Volumes []string
	// ComponentBox は、コンポーネントごとに1台置くコンテナの形。Name と Workload は空。
	ComponentBox boxTemplate
	// OtherBoxes は、コンポーネントのほかに置くコンテナ。
	OtherBoxes []boxTemplate
	// ComponentPermissions は、コンポーネントの名前から、そのコンテナに ComponentBox の権限に足して付ける権限。
	ComponentPermissions map[domain.ComponentName][]domain.Permission
}

// boxTemplate はコンテナの形。
type boxTemplate struct {
	Name     string
	Workload domain.WorkloadKind
	Provider string
	// Image はイメージの役割の名前。expandLayout に渡すイメージの名前をこれで引く。
	Image       string
	Mounts      []mountTemplate
	Permissions []domain.Permission
}

// mountTemplate は、ボリュームをコンテナの中のパスに置くこと。PerBox なら、コンテナごとのボリューム「Volume-コンテナの名前」を当てる。
type mountTemplate struct {
	Volume   string
	Path     string
	ReadOnly bool
	PerBox   bool
}

// phase1Layout は、フェーズ1の並べ方の型を返す。呼ぶたびに新しい値を返す。組み込みの型が読めないのはプログラムのバグなので
// （テストで確かめる）、そのときは panic する。
func phase1Layout() runtimeLayout {
	l, err := loadLayout(phase1LayoutYAML)
	if err != nil {
		panic(fmt.Sprintf("built-in layout (layout.yaml): %v", err))
	}
	return l
}

// loadLayout は、RuntimeLayout を YAML か JSON（protojson）で書いたファイルの中身を、並べ方の型に直す。知らない項目、
// 知らない権限と置くもの、コンテナの形の書き漏れは ErrInvalidArgument を包んだエラーにする。
func loadLayout(b []byte) (runtimeLayout, error) {
	j, err := yaml.YAMLToJSON(b)
	if err != nil {
		return runtimeLayout{}, fmt.Errorf("layout: parse yaml: %w", err)
	}
	var p catalogv1.RuntimeLayout
	if err := protojson.Unmarshal(j, &p); err != nil {
		return runtimeLayout{}, fmt.Errorf("layout: %w", err)
	}
	l, err := layoutFromProto(&p)
	if err != nil {
		return runtimeLayout{}, fmt.Errorf("layout: %w: %w", err, domain.ErrInvalidArgument)
	}
	return l, nil
}

// expandLayout は、l の型に沿って、components を1台ずつ別々のコンテナに置く構成の定義を組み立てる。images は、イメージの役割の
// 名前ごとのイメージの名前。コンポーネントのコンテナはコンポーネントの名前の順に置き、そのあとにほかのコンテナを型に書いた順に
// 置く。ボリュームは、共有ボリュームのあとに、コンテナごとのボリュームをコンテナの順に並べる。入力だけで結果が決まる。受け付けない入力と、
// 組み立てた定義が Validate を通らないときは ErrInvalidArgument を包んだエラーを返す。
func expandLayout(l runtimeLayout, components []domain.ComponentName, images map[string]string) (domain.RuntimeDefinition, error) {
	if len(components) == 0 {
		return domain.RuntimeDefinition{}, fmt.Errorf("layout %s: no components: %w", l.Name, domain.ErrInvalidArgument)
	}
	sorted := slices.Sorted(slices.Values(components))
	if i := duplicateName(sorted); i >= 0 {
		return domain.RuntimeDefinition{}, fmt.Errorf("layout %s: component %q appears twice: %w", l.Name, sorted[i], domain.ErrInvalidArgument)
	}
	boxes := make([]domain.Box, 0, len(sorted)+len(l.OtherBoxes))
	replicas := make(map[domain.ComponentName]int, len(sorted))
	for _, name := range sorted {
		w := domain.ComponentWorkload(name, 0)
		replicas[name] = 1
		b, err := boxFromTemplate(withPermissions(l.ComponentBox, l.ComponentPermissions[name]), w.String(), w, images)
		if err != nil {
			return domain.RuntimeDefinition{}, fmt.Errorf("layout %s: %w", l.Name, err)
		}
		boxes = append(boxes, b)
	}
	for _, t := range l.OtherBoxes {
		b, err := boxFromTemplate(t, t.Name, domain.Workload{Kind: t.Workload}, images)
		if err != nil {
			return domain.RuntimeDefinition{}, fmt.Errorf("layout %s: %w", l.Name, err)
		}
		boxes = append(boxes, b)
	}
	def := domain.RuntimeDefinition{
		Name:      l.Name,
		Topology:  domain.Topology{Replicas: replicas},
		Placement: boxes,
		Volumes:   layoutVolumes(l.Volumes, boxes),
		Network:   l.Network,
		AgentPort: l.AgentPort,
		UIPort:    l.UIPort,
	}
	if err := def.Validate(); err != nil {
		return domain.RuntimeDefinition{}, err
	}
	return def, nil
}

// boxFromTemplate は、型 t から name のコンテナを作る。
func boxFromTemplate(t boxTemplate, name string, w domain.Workload, images map[string]string) (domain.Box, error) {
	image := images[t.Image]
	if image == "" {
		return domain.Box{}, fmt.Errorf("box %s: no image for role %q: %w", name, t.Image, domain.ErrInvalidArgument)
	}
	mounts := make([]domain.Mount, len(t.Mounts))
	for i, m := range t.Mounts {
		mounts[i] = domain.Mount{Volume: volumeName(m, name), Path: m.Path, ReadOnly: m.ReadOnly}
	}
	return domain.Box{
		Name:        name,
		Kind:        domain.BoxContainer,
		Provider:    t.Provider,
		Image:       image,
		Workloads:   []domain.Workload{w},
		Mounts:      mounts,
		Permissions: slices.Clone(t.Permissions),
	}, nil
}

// withPermissions は、t の権限の後ろに、t にない extra の権限を足した型を返す。t は変えない。
func withPermissions(t boxTemplate, extra []domain.Permission) boxTemplate {
	perms := slices.Clone(t.Permissions)
	for _, p := range extra {
		if !slices.Contains(perms, p) {
			perms = append(perms, p)
		}
	}
	t.Permissions = perms
	return t
}

// volumeName は、コンテナ box に m で当てるボリュームの名前。
func volumeName(m mountTemplate, box string) string {
	if m.PerBox {
		return m.Volume + "-" + box
	}
	return m.Volume
}

// layoutVolumes は、共有ボリューム shared のあとに、boxes のコンテナごとのボリュームをコンテナの順に並べる。
func layoutVolumes(shared []string, boxes []domain.Box) []domain.Volume {
	out := make([]domain.Volume, 0, len(shared)+len(boxes))
	for _, v := range shared {
		out = append(out, domain.Volume{Name: v})
	}
	for _, b := range boxes {
		for _, m := range b.Mounts {
			if !slices.Contains(shared, m.Volume) {
				out = append(out, domain.Volume{Name: m.Volume})
			}
		}
	}
	return out
}

// duplicateName は、並べ替えた names で前と同じ名前の位置を返す。なければ -1。
func duplicateName(names []domain.ComponentName) int {
	for i := 1; i < len(names); i++ {
		if names[i] == names[i-1] {
			return i
		}
	}
	return -1
}

// 以下は、生成した型から並べ方の型への変換。I/O を持たず、空のリストは nil にする。

func layoutFromProto(p *catalogv1.RuntimeLayout) (runtimeLayout, error) {
	cb, err := boxFromProto(p.GetComponentBox())
	if err != nil {
		return runtimeLayout{}, fmt.Errorf("component box: %w", err)
	}
	if cb.Name != "" || cb.Workload != "" {
		return runtimeLayout{}, fmt.Errorf("component box: name and workload come from each component, got %q and %q", cb.Name, cb.Workload)
	}
	var others []boxTemplate
	for _, pb := range p.GetOtherBoxes() {
		b, err := boxFromProto(pb)
		if err != nil {
			return runtimeLayout{}, fmt.Errorf("box %q: %w", pb.GetName(), err)
		}
		if b.Name == "" {
			return runtimeLayout{}, fmt.Errorf("a box other than the component box needs a name")
		}
		if b.Workload != domain.WorkloadBuild && b.Workload != domain.WorkloadBackend {
			return runtimeLayout{}, fmt.Errorf("box %q: workload %q, want %q or %q", b.Name, b.Workload, domain.WorkloadBuild, domain.WorkloadBackend)
		}
		others = append(others, b)
	}
	extra, err := componentPermissionsFromProto(p.GetComponentPermissions())
	if err != nil {
		return runtimeLayout{}, err
	}
	return runtimeLayout{
		Name:                 p.GetName(),
		Network:              p.GetNetwork(),
		AgentPort:            int(p.GetAgentPort()),
		UIPort:               int(p.GetUiPort()),
		Volumes:              cloneNonEmpty(p.GetVolumes()),
		ComponentBox:         cb,
		OtherBoxes:           others,
		ComponentPermissions: extra,
	}, nil
}

func componentPermissionsFromProto(ps []*catalogv1.ComponentPermissions) (map[domain.ComponentName][]domain.Permission, error) {
	if len(ps) == 0 {
		return nil, nil
	}
	out := make(map[domain.ComponentName][]domain.Permission, len(ps))
	for _, p := range ps {
		name := domain.ComponentName(p.GetComponent())
		if name == "" {
			return nil, fmt.Errorf("component permissions: no component")
		}
		if _, ok := out[name]; ok {
			return nil, fmt.Errorf("component permissions: %q appears twice", name)
		}
		perms, err := permissionsFromProto(p.GetPermissions())
		if err != nil {
			return nil, fmt.Errorf("component permissions %q: %w", name, err)
		}
		if len(perms) == 0 {
			return nil, fmt.Errorf("component permissions %q: no permissions", name)
		}
		out[name] = perms
	}
	return out, nil
}

func boxFromProto(p *catalogv1.BoxTemplate) (boxTemplate, error) {
	if p.GetProvider() == "" || p.GetImage() == "" {
		return boxTemplate{}, fmt.Errorf("provider %q and image role %q must not be empty", p.GetProvider(), p.GetImage())
	}
	perms, err := permissionsFromProto(p.GetPermissions())
	if err != nil {
		return boxTemplate{}, err
	}
	var mounts []mountTemplate
	for _, m := range p.GetMounts() {
		mounts = append(mounts, mountTemplate{Volume: m.GetVolume(), Path: m.GetPath(), ReadOnly: m.GetReadOnly(), PerBox: m.GetPerBox()})
	}
	return boxTemplate{
		Name:        p.GetName(),
		Workload:    domain.WorkloadKind(p.GetWorkload()),
		Provider:    p.GetProvider(),
		Image:       p.GetImage(),
		Mounts:      mounts,
		Permissions: perms,
	}, nil
}

// permissionsFromProto は、権限の名前を権限に直す。知らない名前はエラー。空なら nil。
func permissionsFromProto(names []string) ([]domain.Permission, error) {
	var perms []domain.Permission
	for _, s := range names {
		perm := domain.Permission(s)
		if !perm.Valid() {
			return nil, fmt.Errorf("unknown permission %q", s)
		}
		perms = append(perms, perm)
	}
	return perms, nil
}

func cloneNonEmpty(s []string) []string {
	if len(s) == 0 {
		return nil
	}
	return slices.Clone(s)
}
