package main

import (
	"fmt"
	"maps"
	"path"
	"slices"
	"strconv"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/environment/container"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// フェーズ1の構成（docs/decisions/0006-runtime-topology.md の「決めたこと」の3、0013）。コントロールプレーンの
// 各コンポーネントを1台ずつ別々のコンテナに置き、ビルドとバックエンドにもコンテナを1つずつ置く。
const (
	phase1Name      = "kaidoku"
	phase1AgentPort = 7070
	phase1UIPort    = 8080

	// sharedVolume は共有の置き場。ソース、ビルドの出力、バックエンドの作業用のディレクトリを置き、どの箱でも
	// sharedDir に置く（ソースとビルドの出力のパスを、どの箱でも同じにするため）。コンポーネントの箱では読むだけ。
	sharedVolume = "shared"
	sharedDir    = "/srv/kaidoku"
	// boxDir は、箱の中だけの作業用のディレクトリ（コンポーネントのデータ、証明書、スナップショット）。
	// コンポーネントとバックエンドの箱では、箱ごとのデータの置き場（dataVolumePrefix＋箱の名前）を当てる。
	// 箱を作り直しても中身は残り、down -data で消える（docs/decisions/0014-cluster-ca-across-boxes.md の追記）。
	boxDir = "/var/lib/kaidoku"
	// dataVolumePrefix は、箱ごとのデータの置き場の名前の前につける。
	dataVolumePrefix = "data-"
	// delveDir は Delve の置き場（docs/decisions/0015-delve-in-shared-volume.md）。共有の置き場の中に置き、
	// ビルドの箱が入れ、コンポーネントの箱が読む。
	delveDir = sharedDir + "/tools/delve"
	// kaidokuBinary は、イメージの中の kaidoku-dev のパス。
	kaidokuBinary = "/usr/local/bin/kaidoku-dev"

	buildBox   = "build"
	backendBox = "backend"
)

// phase1Images は、フェーズ1の箱のイメージ（0013 の「決めたこと」の2、0015 の「決めたこと」の1）。
// 起動のコマンドが作って渡す。
type phase1Images struct {
	// Component は、すべてのコンポーネントの箱で使うイメージ。
	Component string
	Build     string
	Backend   string
}

// phase1Definition は、components を1台ずつ別々のコンテナに置くフェーズ1の構成を返す。コンポーネントの箱には、
// 追跡（eBPF）と、Delve とコアダンプの権限を付ける。ビルドとバックエンドの箱には権限を付けない。
func phase1Definition(components []domain.ComponentName, images phase1Images) (domain.RuntimeDefinition, error) {
	if len(components) == 0 {
		return domain.RuntimeDefinition{}, fmt.Errorf("phase 1 definition: no components: %w", domain.ErrInvalidArgument)
	}
	if images.Component == "" || images.Build == "" || images.Backend == "" {
		return domain.RuntimeDefinition{}, fmt.Errorf("phase 1 definition: missing images: %w", domain.ErrInvalidArgument)
	}
	var dataVolumes []domain.Volume
	box := func(name, image string, w domain.Workload, readOnly, data bool, perms ...domain.Permission) domain.Box {
		mounts := []domain.Mount{{Volume: sharedVolume, Path: sharedDir, ReadOnly: readOnly}}
		if data {
			v := dataVolumePrefix + name
			dataVolumes = append(dataVolumes, domain.Volume{Name: v})
			mounts = append(mounts, domain.Mount{Volume: v, Path: boxDir})
		}
		return domain.Box{
			Name:        name,
			Kind:        domain.BoxContainer,
			Provider:    container.Name,
			Image:       image,
			Workloads:   []domain.Workload{w},
			Mounts:      mounts,
			Permissions: perms,
		}
	}
	def := domain.RuntimeDefinition{
		Name:      phase1Name,
		Topology:  domain.Topology{Replicas: map[domain.ComponentName]int{}},
		Volumes:   []domain.Volume{{Name: sharedVolume}},
		Network:   phase1Name,
		AgentPort: phase1AgentPort,
		UIPort:    phase1UIPort,
	}
	for _, name := range slices.Sorted(slices.Values(components)) {
		if _, dup := def.Topology.Replicas[name]; dup {
			return domain.RuntimeDefinition{}, fmt.Errorf("phase 1 definition: component %q appears twice: %w", name, domain.ErrInvalidArgument)
		}
		w := domain.ComponentWorkload(name, 0)
		def.Topology.Replicas[name] = 1
		def.Placement = append(def.Placement, box(w.String(), images.Component, w, true, true, domain.PermissionEBPF, domain.PermissionPtrace))
	}
	def.Placement = append(def.Placement,
		box(buildBox, images.Build, domain.Workload{Kind: domain.WorkloadBuild}, false, false),
		box(backendBox, images.Backend, domain.Workload{Kind: domain.WorkloadBackend}, false, true))
	def.Volumes = append(def.Volumes, dataVolumes...)
	if err := def.Validate(); err != nil {
		return domain.RuntimeDefinition{}, err
	}
	return def, nil
}

// boxCommand は、フェーズ1の箱のコンテナで PID 1 として動かすコマンド（container.Config.Command）を返す。
//   - コンポーネントの箱: そのコンポーネントを置いたエージェント。コンポーネントは 0.0.0.0 で待ち受け、箱の IP を
//     広告し、ほかのコンポーネントを箱の名前で引く。追跡は eBPF、デバッガとダンプの開き方は Delve、ダンプは gcore。
//   - ビルドの箱: すべてのコンポーネントをビルドするエージェント。作業用のディレクトリは共有の置き場に置き、
//     できたバイナリをコンポーネントの箱から読めるようにする。
//   - バックエンドの箱: バックエンドの箱のサブコマンド（backendBoxCommand）。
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
			"-bind", "0.0.0.0",
			"-advertise", box.Name,
		)
		for _, c := range slices.Sorted(maps.Keys(hosts)) {
			args = append(args, "-host", string(c)+"="+hosts[c])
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
		return args
	}
}
