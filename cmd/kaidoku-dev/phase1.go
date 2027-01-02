package main

import (
	"maps"
	"path"
	"slices"
	"strconv"

	componentbuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/environment/container"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// フェーズ1の構成の並べ方は layout.yaml に書く（docs/decisions/0017-runtime-layout-as-data.md）。
// コンテナで動かすコマンド（boxCommand）は、次のパスとコンテナの名前を前提にする。layout.yaml と合っていることはテストで確かめる。
const (
	// sharedDir は、共有ボリュームをどのコンテナでも置くパス。
	sharedDir = "/srv/kaidoku"
	// boxDir は、コンテナの中だけの作業用のディレクトリ（コンポーネントのデータ、証明書、スナップショット、バックエンドの
	// kubeconfig）。コンポーネントとバックエンドのコンテナでは、コンテナごとのデータボリュームを当てる（0014 の追記）。
	boxDir = "/var/lib/kaidoku"
	// delveDir は、Delve を入れるディレクトリ（docs/decisions/0015-delve-in-shared-volume.md）。コンテナが共有する
	// ボリュームの中にある。ビルドのコンテナが書き込み、コンポーネントのコンテナが読む。
	delveDir = sharedDir + "/tools/delve"
	// definitionsDir は、up -definitions のディレクトリを見せるパス。
	definitionsDir = "/etc/kaidoku/definitions"
	// recordsMount は、up -records のディレクトリを、バックエンドのコンテナに見せるパス。
	recordsMount = "/srv/kaidoku-records"
	// kaidokuBinary は、イメージの中の kaidoku-dev のパス。
	kaidokuBinary = "/usr/local/bin/kaidoku-dev"

	buildBox   = "build"
	backendBox = "backend"

	// nodePodCIDR は、模擬する Node が Pod に IP を配る範囲（Node の spec.podCIDR）。pod-network の権限を持つコンテナの
	// エージェントが、Pod のサンドボックスにこの範囲から IP を配る（docs/decisions/0024-pod-sandbox-and-node-runtime.md）。
	// kube-proxy の --cluster-cidr（components.yaml）の中にあることはテストで確かめる。
	nodePodCIDR = "10.244.0.0/24"
	// nodeWritableSysctl は、模擬する Node のコンテナの中で書けるようにする sysctl。値は、コンテナを作るときに 1 にする
	// （environment/container の pod-network の権限）。v1.12 までの kube-proxy は、値が 1 でもここに書き込み、書けないと終わる
	// （https://github.com/kubernetes/kubernetes/blob/v1.12.10/pkg/proxy/iptables/proxier.go#L296）。v1.13 からは、1 なら
	// 書き込まない。書けるようにしても値は変わらないので、バージョンでは分けない。
	nodeWritableSysctl = "net.ipv4.conf.all.route_localnet"
)

// phase1Images は、フェーズ1のコンテナのイメージ（0013 の「決めたこと」の2、0015 の「決めたこと」の1）。
// 起動のコマンドが作って渡す。
type phase1Images struct {
	// Component は、すべてのコンポーネントのコンテナで使うイメージ。
	Component string
	Build     string
	Backend   string
}

// byRole は、layout.yaml のイメージの役割の名前ごとのイメージ。
func (i phase1Images) byRole() map[string]string {
	return map[string]string{"component": i.Component, "build": i.Build, "backend": i.Backend}
}

// phase1Definition は、フェーズ1の並べ方の型（phase1Layout）に沿って、components を1台ずつ別々のコンテナに置く
// 構成を返す。kube-apiserver のコンテナは、https のポートを Mac の localhost に出す（Mac の kubectl から触れるため。
// Issue #541）。
func phase1Definition(components []domain.ComponentName, images phase1Images) (domain.RuntimeDefinition, error) {
	def, err := expandLayout(phase1Layout(), components, images.byRole())
	if err != nil {
		return domain.RuntimeDefinition{}, err
	}
	return publishComponentPorts(def, map[domain.ComponentName][]int{
		componentbuiltin.KubeAPIServer: {componentbuiltin.KubeAPIServerSecurePort},
	})
}

// publishComponentPorts は、def のコンテナのうち ports にあるコンポーネントを置いたコンテナに、Mac の localhost に出すポートを
// 足した定義を返す。def は変えない。ポートが重なれば Validate のエラーを返す。
func publishComponentPorts(def domain.RuntimeDefinition, ports map[domain.ComponentName][]int) (domain.RuntimeDefinition, error) {
	boxes := slices.Clone(def.Placement)
	for i, b := range boxes {
		for _, w := range b.Workloads {
			if w.Kind == domain.WorkloadComponent {
				boxes[i].HostPorts = slices.Concat(b.HostPorts, ports[w.Component])
			}
		}
	}
	def.Placement = boxes
	if err := def.Validate(); err != nil {
		return domain.RuntimeDefinition{}, err
	}
	return def, nil
}

// boxCommand は、フェーズ1のコンテナで PID 1 として動かすコマンド（container.Config.Command）を返す。
//   - コンポーネントのコンテナ: そのコンポーネントを置いたエージェント。コンポーネントは 0.0.0.0 で待ち受け、コンテナの IP を
//     広告し、ほかのコンポーネントをコンテナの名前で引く。追跡は eBPF、デバッガとダンプの開き方は Delve、ダンプは gcore。
//     pod-network の権限を持つコンテナ（模擬する Node）では、Pod のサンドボックスも作り（nodePodCIDR から IP を配る）、
//     kube-proxy が書き込む sysctl（nodeWritableSysctl）を書けるようにする。
//   - ビルドのコンテナ: すべてのコンポーネントをビルドするエージェント。作業用のディレクトリは共有ボリュームに置き、
//     できたバイナリをコンポーネントのコンテナから読めるようにする。
//   - バックエンドのコンテナ: バックエンドのコンテナのサブコマンド（backendBoxCommand）。模擬する Node のコンテナがあれば、そのコンテナで
//     Node に割り当てられた Pod を動かす（-node-box）。
func boxCommand(set domain.BoxSet, box domain.Box) []string {
	hosts := map[domain.ComponentName]string{}
	for _, b := range set.Boxes {
		for _, w := range b.Workloads {
			if w.Kind == domain.WorkloadComponent {
				hosts[w.Component] = b.Name
			}
		}
	}
	agentArgs := func(workDir string, components []domain.ComponentName) []string {
		args := []string{kaidokuBinary, agentCommand,
			"-listen", ":" + strconv.Itoa(set.AgentPort),
			"-credentials", container.CredentialsDir,
			"-workdir", workDir,
			"-use", "componentcatalog=builtin",
			"-use", "componentruntime=process",
			"-delve-dir", delveDir,
		}
		for _, c := range components {
			args = append(args, "-component", string(c))
		}
		return args
	}
	w := box.Workloads[0]
	switch w.Kind {
	case domain.WorkloadComponent:
		args := agentArgs(boxDir, []domain.ComponentName{w.Component})
		args = append(args,
			"-snapshots", path.Join(boxDir, "snapshots"),
			"-use", "tracer=ebpf",
			"-use", "debugger=delve",
			"-use", "dumper=gcore",
			"-use", "dumpopener=delve",
			"-captures", path.Join(boxDir, "captures"),
			"-use", "forker=forksnap",
			"-bind", "0.0.0.0",
			"-advertise", box.Name,
		)
		for _, c := range slices.Sorted(maps.Keys(hosts)) {
			args = append(args, "-host", string(c)+"="+hosts[c])
		}
		if slices.Contains(box.Permissions, domain.PermissionPodNetwork) {
			// Node のコンテナでは、kube-proxy が書いた規則で宛先が書き換わる接続（Service へのアクセス）も観測する（0030）。
			args = append(args, "-use", "sandbox=netns", "-pod-cidr", nodePodCIDR, "-use", "netobserver=ebpf",
				"-writable-sysctl", nodeWritableSysctl)
		}
		return args
	case domain.WorkloadBuild:
		return agentArgs(path.Join(sharedDir, buildBox), slices.Sorted(maps.Keys(hosts)))
	default:
		args := []string{kaidokuBinary, backendBoxCommand,
			"-listen", ":" + strconv.Itoa(set.AgentPort),
			"-ui", ":" + strconv.Itoa(set.UIPort),
			"-credentials", container.CredentialsDir,
			"-workdir", path.Join(sharedDir, backendBox),
			"-kube-dir", path.Join(boxDir, "kube"),
			"-agent-port", strconv.Itoa(set.AgentPort),
			"-build-box", buildBox,
		}
		for _, c := range slices.Sorted(maps.Keys(hosts)) {
			args = append(args, "-component-box", string(c)+"="+hosts[c])
		}
		if node, ok := nodeBox(set); ok {
			args = append(args, "-node-box", node)
		}
		return args
	}
}

// nodeBox は、模擬する Node のコンテナ（pod-network の権限を持つ最初のコンポーネントのコンテナ）の名前を返す。
func nodeBox(set domain.BoxSet) (string, bool) {
	for _, b := range set.Boxes {
		if slices.Contains(b.Permissions, domain.PermissionPodNetwork) && len(b.Workloads) > 0 && b.Workloads[0].Kind == domain.WorkloadComponent {
			return b.Name, true
		}
	}
	return "", false
}
