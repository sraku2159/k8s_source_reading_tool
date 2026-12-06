package domain

import "io"

// MachineSpec は実行環境に作るマシンの仕様。
type MachineSpec struct {
	Name      string
	Distro    string
	CPUs      int
	MemoryMiB int
}

// Tool は実行環境に入れるツールと版。
type Tool struct {
	// Name は mise のツールの指定（例: go、aqua:etcd-io/etcd）。
	Name    string
	Version string
}

// InstallCommand は、ツールを実行環境に入れるコマンドを返す。ツールの版は mise でそろえる
// （docs/decisions/0001-tech-stack.md の「決めたこと」）。`mise install` は指定した版を入れるだけで、
// mise の設定は変えない（https://mise.jdx.dev/cli/install.html）。そのため、参照先ごとに違う版を並べて置ける。
// 使う側は `mise exec <Name>@<Version> -- ...` のように版を指定して実行する。
// 実行環境には、Environment.Create のあとで mise が使える状態になっている必要がある。
func (t Tool) InstallCommand() Command {
	return Command{Args: []string{"mise", "install", t.Name + "@" + t.Version}}
}

// BackendSpec は、実行環境のマシンの中でバックエンドを動かす方法。
type BackendSpec struct {
	// Start は、バックエンドを後ろで動かし始め、待ち受けを始めてから終わるコマンド。
	// すでに動いていれば、何もせずに終わる。
	Start Command
	// Port は、バックエンドが UI と API を待ち受けるマシンの中のポート。
	Port int
}

// ProvisionDefinition は実行環境の用意の定義。どの実行環境でも同じ定義を使い回す
// （要件の「クラスタの起動と設定」）。Mac の側で、マシンの作成、ツールの導入（各 Tool の InstallCommand を
// Environment.Exec で実行する）、バックエンドの起動、UI のポートを開けることまでを行う。
// ソースコードの取得とビルドは、マシンの中のバックエンドが行う（docs/decisions/0002-provisioning-and-cluster.md）。
type ProvisionDefinition struct {
	Machine MachineSpec
	// Tools は、参照先によらず定義の版を使うツール（etcd、Delve など）。Kubernetes のビルドに使う Go は
	// 参照先ごとに版が違うので、ここには書かず、ビルドするときに参照先の .go-version から決める。
	Tools   []Tool
	Backend BackendSpec
	// Source は、バックエンドが最初にクラスタを起動するときの参照先。
	Source SourceSpec
}

// EnvironmentState は実行環境の状態。
type EnvironmentState string

const (
	EnvironmentNotCreated EnvironmentState = "not-created"
	EnvironmentRunning    EnvironmentState = "running"
	EnvironmentStopped    EnvironmentState = "stopped"
)

// Command は実行環境の中で実行するコマンド。
type Command struct {
	Args []string
	// Env は "名前=値" の形で足す環境変数。
	Env    []string
	Dir    string
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}
