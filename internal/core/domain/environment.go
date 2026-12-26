package domain

import (
	"cmp"
	"fmt"
	"io"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
)

// 構成の定義（docs/decisions/0006-runtime-topology.md の「決めたこと」の1と4）。構成を、トポロジー（何台）、
// 配置（どの種類の Box にどうまとめるか）、Box の提供者（Box を作る実行環境の実装）の3つに分けて書く。構成の正はこの定義で、
// docker compose などの特定のツールのファイルは、Box の提供者の実装が定義から作る生成物にする。

// MaxReplicas は、フェーズ1で受け付けるコンポーネントごとのインスタンスの数（単一のトポロジー、要件の「フェーズ1」）。
// 型は台数を持てる形にしてあり、複数台を受け付けるときにこの値と、名前、証明書、etcd のメンバーの扱いを変える。
const MaxReplicas = 1

// WorkloadKind は、Box に置くものの種類。
type WorkloadKind string

const (
	// WorkloadComponent はコンポーネント（etcd、kube-apiserver など）の1つのインスタンス。
	WorkloadComponent WorkloadKind = "component"
	// WorkloadBackend はバックエンド（UI と API を持ち、エージェントとだけ話す）。構成に1つだけ置く。
	WorkloadBackend WorkloadKind = "backend"
	// WorkloadBuild はビルド（ソースからコンポーネントをビルドし、共有ボリュームにバイナリを置く）。構成に1つだけ置く。
	WorkloadBuild WorkloadKind = "build"
)

// Workload は Box に置くものの1つ。Box の中では、その Box のエージェントが起動、停止、追跡のアタッチを行う。
type Workload struct {
	Kind WorkloadKind
	// Component と Index は、Kind が WorkloadComponent のときのコンポーネントの名前とインスタンスの番号（0 から）。
	Component ComponentName
	Index     int
}

// ComponentWorkload は、コンポーネントの index 番目のインスタンスを返す。
func ComponentWorkload(name ComponentName, index int) Workload {
	return Workload{Kind: WorkloadComponent, Component: name, Index: index}
}

// String は、構成の中で Workload を区別する名前（例: etcd-0、backend、build）を返す。
func (w Workload) String() string {
	if w.Kind == WorkloadComponent {
		return string(w.Component) + "-" + strconv.Itoa(w.Index)
	}
	return string(w.Kind)
}

// Topology は、どのコンポーネントを何台動かすか。
type Topology struct {
	// Replicas は、コンポーネントごとのインスタンスの数。
	Replicas map[ComponentName]int
}

// Workloads は、トポロジーが置くものを、コンポーネントの名前と番号の順、バックエンド、ビルドの順に返す。
func (t Topology) Workloads() []Workload {
	var out []Workload
	for _, name := range slices.Sorted(maps.Keys(t.Replicas)) {
		for i := range t.Replicas[name] {
			out = append(out, ComponentWorkload(name, i))
		}
	}
	return append(out, Workload{Kind: WorkloadBackend}, Workload{Kind: WorkloadBuild})
}

// BoxKind は Box の種類。
type BoxKind string

const (
	// BoxContainer はコンテナ。置けるものは1つで、エージェントがコンテナの PID 1 になる。
	BoxContainer BoxKind = "container"
	// BoxMachine は VM などのマシン。置けるものは1つ以上で、エージェントはマシンの中のプロセスになる。
	BoxMachine BoxKind = "machine"
)

// Permission は、Box の中のエージェントが追跡のアタッチや Pod の模擬に使う権限。用途で書き、Linux の権限（capability、
// seccomp、マウント）への読み替えは Box の提供者の実装が行う（docs/decisions/0007-ebpf-main-tracing.md）。
type Permission string

const (
	// PermissionEBPF は eBPF（uprobe）で記録する権限。BPF と perf の権限（CAP_BPF、CAP_PERFMON など）と
	// tracefs を含む。
	PermissionEBPF Permission = "ebpf"
	// PermissionPtrace は、Delve のブレークポイントとコアダンプのためにプロセスにアタッチする権限
	// （CAP_SYS_PTRACE と、それを妨げない seccomp の設定など）。
	PermissionPtrace Permission = "ptrace"
	// PermissionPodNetwork は、模擬する Node の Box の中に Pod のサンドボックス（network namespace、veth、経路）を作り、
	// kube-proxy に iptables か nftables の規則を書かせる権限（CAP_NET_ADMIN、namespace を作って入る CAP_SYS_ADMIN、
	// Box の net.ipv4.ip_forward を 1 にすることなど。docs/decisions/0024-pod-sandbox-and-node-runtime.md）。
	PermissionPodNetwork Permission = "pod-network"
)

// Valid は、p が知っている権限かを返す。
func (p Permission) Valid() bool {
	switch p {
	case PermissionEBPF, PermissionPtrace, PermissionPodNetwork:
		return true
	}
	return false
}

// Mount は、共有ボリュームを Box の中のパスに置くこと。1つの共有ボリュームは、どの Box でも同じパスに置く。
type Mount struct {
	// Volume は RuntimeDefinition.Volumes の名前。
	Volume string
	// Path は Box の中の絶対パス。
	Path     string
	ReadOnly bool
}

// Box は配置の1つの単位で、コンポーネントやバックエンドを置くコンテナか VM などのマシン（BoxKind）。
type Box struct {
	// Name は構成の中で一意な名前。内側のネットワークでのホスト名になる（英小文字、数字、- で、始まりと終わりは
	// 英小文字か数字、63文字まで）。
	Name string
	Kind BoxKind
	// Provider は、この Box を作る Box の提供者（実行環境の実装）の名前。1つの構成で複数の提供者を使える。
	Provider string
	// Image は、Kind が BoxContainer のときのイメージ。エージェントと、置くものに要るものを含める。
	Image string
	// OS は、Kind が BoxMachine のときの OS のバージョン（<ディストリビューション>:<バージョン>、例: ubuntu:noble）。
	// バージョンを固定する（docs/decisions/0005-rebuild-tool-versions-delve.md の「決めたこと」の4）。
	OS string
	// CPUs と MemoryMiB は Box の上限。0 なら提供者のデフォルト。
	CPUs      int
	MemoryMiB int
	// Workloads は、この Box に置くもの。
	Workloads   []Workload
	Mounts      []Mount
	Permissions []Permission
	// HostPorts は、Box の中のポートのうち、Box の提供者が Mac の localhost（127.0.0.1）だけに同じ番号で出すもの。
	// Mac の kubectl から kube-apiserver に触れるのに使う（Issue #541）。UIPort はここに書かず、バックエンドの
	// Box の提供者が出す。
	HostPorts []int
}

// Holds は、Box に w が置かれているかを返す。
func (b Box) Holds(w Workload) bool { return slices.Contains(b.Workloads, w) }

// Volume は共有ボリューム（ビルドの出力、ソースなど）。
type Volume struct {
	Name string
}

// RuntimeDefinition は構成の定義。どの実行環境でも同じ定義の形を使い回す（要件の「クラスタの起動と設定」）。
// Mac の側の起動のコマンドが、Box の提供者ごとに Box を作り、エージェントへのつなぎ先と UI のアドレスを得る
// （usecase.Provisioner）。ソースコードの取得、ビルド、起動は、バックエンドがエージェント越しに行う。
type RuntimeDefinition struct {
	// Name は構成の名前。提供者は、作る Box、共有ボリューム、ネットワークの名前をこれで区切り、同じ Mac の
	// ほかの構成と混ぜない。
	Name      string
	Topology  Topology
	Placement []Box
	Volumes   []Volume
	// Network は内側のネットワークの名前。すべての Box がつながり、Box の名前で引ける。外には出さない。
	Network string
	// AgentPort は、各 Box のエージェントが内側のネットワークで待ち受けるポート。
	AgentPort int
	// UIPort は、バックエンドが UI と API を待ち受ける Box の中のポート。バックエンドの Box の提供者が
	// Mac の localhost だけに出す（CLAUDE.md の「構造の決まり」）。ほかに出すポートは Box.HostPorts に書く。
	UIPort int
	// Sources は、バックエンドが最初にクラスタを起動するときの、ソースの名前ごとの参照先の指定。
	// 指定のないソースは、定義のデフォルト（SourceDefinition）に従う。
	Sources map[SourceName]SourceSpec
}

// Validate は、定義が Box を作るのに使える形かを確かめる。受け付けない定義には ErrInvalidArgument を包んで返す。
// トポロジーが置くものすべてがちょうど1つの Box に置かれていること、フェーズ1では各コンポーネントが MaxReplicas 台で
// あることを含む。
func (d RuntimeDefinition) Validate() error {
	if err := d.validate(); err != nil {
		return fmt.Errorf("runtime definition: %w: %w", err, ErrInvalidArgument)
	}
	return nil
}

func (d RuntimeDefinition) validate() error {
	if !isLabel(d.Name) || !isLabel(d.Network) {
		return fmt.Errorf("name %q and network %q must be lowercase DNS labels", d.Name, d.Network)
	}
	if !validPort(d.AgentPort) || !validPort(d.UIPort) {
		return fmt.Errorf("agent port %d and UI port %d must be between 1 and 65535", d.AgentPort, d.UIPort)
	}
	if len(d.Topology.Replicas) == 0 {
		return fmt.Errorf("topology has no components")
	}
	for name, n := range d.Topology.Replicas {
		if name == "" || n < 1 {
			return fmt.Errorf("topology needs a component name and at least one instance, got %q: %d", name, n)
		}
		if n > MaxReplicas {
			return fmt.Errorf("component %q has %d instances, but only %d is supported for now", name, n, MaxReplicas)
		}
	}
	// volumes は、共有ボリュームの名前から、それを使う提供者へ（まだ使われていなければ空）。paths は、共有ボリュームの
	// 名前から、それを置いた Box の中のパスへ。
	volumes := map[string]string{}
	paths := map[string]string{}
	for _, v := range d.Volumes {
		if !isLabel(v.Name) {
			return fmt.Errorf("volume name %q must be a lowercase DNS label", v.Name)
		}
		if _, dup := volumes[v.Name]; dup {
			return fmt.Errorf("volume %q is defined twice", v.Name)
		}
		volumes[v.Name] = ""
	}
	workloads := d.Topology.Workloads()
	placed := map[Workload]string{}
	boxes := map[string]bool{}
	// hostPorts は、Mac の localhost に出すポートから、それを出す Box へ。UIPort はバックエンドの Box が出す。
	hostPorts := map[int]string{d.UIPort: "the UI"}
	for _, b := range d.Placement {
		if err := b.validate(); err != nil {
			return fmt.Errorf("box %q: %w", b.Name, err)
		}
		for _, p := range b.HostPorts {
			if !validPort(p) {
				return fmt.Errorf("box %q publishes port %d, which is not between 1 and 65535", b.Name, p)
			}
			if other, dup := hostPorts[p]; dup {
				return fmt.Errorf("port %d is published by both %s and box %q", p, other, b.Name)
			}
			hostPorts[p] = fmt.Sprintf("box %q", b.Name)
		}
		if boxes[b.Name] {
			return fmt.Errorf("box %q is defined twice", b.Name)
		}
		boxes[b.Name] = true
		for _, w := range b.Workloads {
			if !slices.Contains(workloads, w) {
				return fmt.Errorf("box %q holds %s, which is not in the topology", b.Name, w)
			}
			if other, dup := placed[w]; dup {
				return fmt.Errorf("%s is placed in both %q and %q", w, other, b.Name)
			}
			placed[w] = b.Name
		}
		for _, m := range b.Mounts {
			p, ok := volumes[m.Volume]
			switch {
			case !ok:
				return fmt.Errorf("box %q mounts unknown volume %q", b.Name, m.Volume)
			case p != "" && p != b.Provider:
				// 共有ボリュームは1つの提供者の中で作る。提供者をまたいで共有する形は、要るときに決める。
				return fmt.Errorf("volume %q is mounted by boxes of providers %q and %q", m.Volume, p, b.Provider)
			}
			volumes[m.Volume] = b.Provider
			// ソースとビルドの出力を、どの Box でも同じパスに見せる。ビルドの Box で埋め込んだパス（デバッグ情報、
			// BuildPlan.Binary）をそのままほかの Box で使え、パスの対応表が要らない（#128、#125）。
			if p, ok := paths[m.Volume]; ok && p != m.Path {
				return fmt.Errorf("volume %q is mounted at %q and %q; mount it at the same path in every box", m.Volume, p, m.Path)
			}
			paths[m.Volume] = m.Path
		}
	}
	for _, w := range workloads {
		if _, ok := placed[w]; !ok {
			return fmt.Errorf("%s is not placed in any box", w)
		}
	}
	return nil
}

func (b Box) validate() error {
	if !isLabel(b.Name) {
		return fmt.Errorf("name must be a lowercase DNS label")
	}
	if b.Provider == "" {
		return fmt.Errorf("no provider")
	}
	if b.CPUs < 0 || b.MemoryMiB < 0 {
		return fmt.Errorf("negative limits: cpus %d, memory %d MiB", b.CPUs, b.MemoryMiB)
	}
	switch b.Kind {
	case BoxContainer:
		if b.Image == "" || b.OS != "" {
			return fmt.Errorf("a container needs an image and no OS")
		}
		if len(b.Workloads) != 1 {
			return fmt.Errorf("a container holds exactly one workload, got %d", len(b.Workloads))
		}
	case BoxMachine:
		distro, version, ok := strings.Cut(b.OS, ":")
		if !ok || distro == "" || version == "" || b.Image != "" {
			return fmt.Errorf("a machine needs an OS as <distro>:<version> and no image, got OS %q", b.OS)
		}
		if len(b.Workloads) == 0 {
			return fmt.Errorf("a machine holds at least one workload")
		}
	default:
		return fmt.Errorf("unknown kind %q", b.Kind)
	}
	for _, m := range b.Mounts {
		if !path.IsAbs(m.Path) || path.Clean(m.Path) != m.Path {
			return fmt.Errorf("mount path %q must be a clean absolute path", m.Path)
		}
	}
	for _, p := range b.Permissions {
		if !p.Valid() {
			return fmt.Errorf("unknown permission %q", p)
		}
	}
	return nil
}

// BoxSet は、1つの Box の提供者に渡す、その提供者が作る Box の組と、それらが使う共有ボリュームとネットワーク。
type BoxSet struct {
	// Name、Network、AgentPort は RuntimeDefinition のもの。
	Name      string
	Provider  string
	Network   string
	AgentPort int
	// UIPort は、この組にバックエンドの Box があるときだけ RuntimeDefinition.UIPort で、ないときは 0。
	UIPort  int
	Boxes   []Box
	Volumes []Volume
	// Credentials は、Box の名前から、その Box のエージェントに渡す証明書と鍵へ（docs/decisions/0010-agent-api.md の
	// 「決めたこと」の2と3）。起動のコマンド（usecase.Provisioner）が起動のたびに発行して入れる。BoxSets は入れない。
	Credentials map[string]AgentCredentials
}

// DestroyScope は、Box の組を消すときに、どこまで消すか（docs/decisions/0014-cluster-ca-across-boxes.md の
// 「決めたこと」の追記）。ゼロ値はデータを残す方にする。
type DestroyScope int

const (
	// DestroyBoxes は、Box と内側のネットワークを消し、ボリューム（共有ボリュームと Box ごとのデータボリューム）と中身を残す。
	// 次に同じ構成を作ると、残したボリュームをそのまま使う。
	DestroyBoxes DestroyScope = iota
	// DestroyWithData は、ボリュームと中身（ソース、ビルドの出力、etcd のデータ、スナップショットなど）も消す。
	DestroyWithData
)

// BackendClientName は、バックエンドのクライアントの証明書の名前（Subject の CommonName）。エージェントは、
// 構成の認証局が発行したこの名前の証明書を持つ相手だけを受け付ける。
const BackendClientName = "backend"

// AgentCredentials は、1つの Box のエージェントに渡す証明書と鍵（どれも PEM）。認証局の秘密鍵は含めない。
// 秘密鍵を含むので、String と GoString は中身を出さない。
type AgentCredentials struct {
	// CA は構成の認証局の証明書。相手の証明書を確かめるのに使う。
	CA []byte
	// Cert と Key は、この Box のエージェントのサーバーの証明書（SAN は Box の名前）と秘密鍵。
	Cert []byte
	Key  []byte
	// ClientCert と ClientKey は、バックエンドを置いた Box だけが持つ、バックエンドのクライアントの証明書
	// （名前は BackendClientName）と秘密鍵。ほかの Box では空。
	ClientCert []byte
	ClientKey  []byte
	// Kubernetes は、構成で1つの Kubernetes の認証局と、複数のコンポーネントが共有する鍵のファイル
	// （docs/decisions/0014-cluster-ca-across-boxes.md）。ファイルの名前（ca.crt、ca.key、service-account.key
	// など。ディレクトリを含まない）から中身へ。コンポーネントかバックエンドを置いた Box だけが持ち、ほかの Box では空。
	// エージェントは、コンポーネントの証明書のディレクトリにこのファイルを置いてから、証明書を発行させる。
	Kubernetes map[string][]byte
}

// String は、秘密鍵を出さずに、持っているものだけを示す。
func (c AgentCredentials) String() string {
	return fmt.Sprintf("AgentCredentials{CA: %t, Cert: %t, Key: redacted, ClientCert: %t, ClientKey: redacted, Kubernetes: %d files redacted}",
		len(c.CA) > 0, len(c.Cert) > 0, len(c.ClientCert) > 0, len(c.Kubernetes))
}

// GoString は String と同じ（%#v でも秘密鍵を出さない）。
func (c AgentCredentials) GoString() string { return c.String() }

// BoxSets は、定義の Box を提供者ごとの組に分け、提供者の名前の順に返す。組の中の Box は定義の順のまま。
// 定義が Validate を通ることを前提にする。
func (d RuntimeDefinition) BoxSets() []BoxSet {
	byProvider := map[string]*BoxSet{}
	for _, b := range d.Placement {
		s, ok := byProvider[b.Provider]
		if !ok {
			s = &BoxSet{Name: d.Name, Provider: b.Provider, Network: d.Network, AgentPort: d.AgentPort}
			byProvider[b.Provider] = s
		}
		s.Boxes = append(s.Boxes, b)
		if b.Holds(Workload{Kind: WorkloadBackend}) {
			s.UIPort = d.UIPort
		}
		for _, m := range b.Mounts {
			if !slices.ContainsFunc(s.Volumes, func(v Volume) bool { return v.Name == m.Volume }) {
				s.Volumes = append(s.Volumes, Volume{Name: m.Volume})
			}
		}
	}
	out := make([]BoxSet, 0, len(byProvider))
	for _, s := range byProvider {
		out = append(out, *s)
	}
	slices.SortFunc(out, func(a, b BoxSet) int { return cmp.Compare(a.Provider, b.Provider) })
	return out
}

// Endpoints は、作った Box へのつなぎ先。
type Endpoints struct {
	// Agents は、Box の名前から、その Box のエージェントへのつなぎ先（host:port）。バックエンドの Box から内側の
	// ネットワークで届くアドレスにする。
	Agents map[string]string
	// UI は、Mac のブラウザから UI を開くアドレス（host:port）。ホストはループバックにする。
	// 組にバックエンドの Box がなければ空。
	UI string
	// HostPorts は、Box.HostPorts のポートから、Mac からそのポートを開くアドレス（host:port）へ。ホストは
	// ループバックで、ポートは同じ番号にする。HostPorts を持つ Box がなければ空。
	HostPorts map[int]string
}

// BoxState は Box の状態。
type BoxState string

const (
	BoxNotCreated BoxState = "not-created"
	BoxRunning    BoxState = "running"
	BoxStopped    BoxState = "stopped"
)

// isLabel は、s が DNS のラベル（RFC 1123）として使える英小文字の名前かを返す。
func isLabel(s string) bool {
	if s == "" || len(s) > 63 || s[0] == '-' || s[len(s)-1] == '-' {
		return false
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
			return false
		}
	}
	return true
}

func validPort(p int) bool { return p > 0 && p <= 65535 }

// Command は、ビルドの計画などで実行するコマンド。
type Command struct {
	Args []string
	// Env は "名前=値" の形で足す環境変数。
	Env    []string
	Dir    string
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}
