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
// （docs/decisions/0001-tech-stack.md の「決めたこと」）。`mise use --global` は、足りない版を入れたうえで、
// マシン全体の mise の設定にその版を書く（https://mise.jdx.dev/cli/use.html）。
// 実行環境には、Environment.Create のあとで mise が使える状態になっている必要がある。
func (t Tool) InstallCommand() Command {
	return Command{Args: []string{"mise", "use", "--global", t.Name + "@" + t.Version}}
}

// ProvisionDefinition は実行環境の用意の定義。どの実行環境でも同じ定義を使い回す
// （要件の「クラスタの起動と設定」）。ツールの導入は、各 Tool の InstallCommand を Environment.Exec で実行して行う。
// ソースコードの取得は、Source を SourceRepository で解決したコミットを、SourceRepository.Fetch で取り出して行う。
type ProvisionDefinition struct {
	Machine MachineSpec
	Tools   []Tool
	// Source は最初に起動するときの参照先。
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
