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
	Name    string
	Version string
}

// ProvisionDefinition は実行環境の用意の定義。どの実行環境でも同じ定義を使い回す
// （要件の「クラスタの起動と設定」）。ツールの導入とソースコードの取得は Environment.Exec で行う。
type ProvisionDefinition struct {
	Machine MachineSpec
	Tools   []Tool
	Source  SourceSpec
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
