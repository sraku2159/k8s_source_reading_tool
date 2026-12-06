package domain

import (
	"fmt"
	"io"
	"slices"
	"strings"
)

// MachineSpec は実行環境に作るマシンの仕様。
type MachineSpec struct {
	Name      string
	Distro    string
	CPUs      int
	MemoryMiB int
}

// Tool は実行環境に入れるツールと版。
type Tool struct {
	// Name は mise のツールの指定（例: go、go:github.com/go-delve/delve/cmd/dlv）。
	Name    string
	Version string
}

// ToolGo は、mise で Go そのものを指すツールの名前。
const ToolGo = "go"

// InstallCommand は、ツールを実行環境に入れるコマンドを返す。ツールの版は mise でそろえる
// （docs/decisions/0001-tech-stack.md の「決めたこと」）。`mise use --global` は、足りない版を入れたうえで、
// マシン全体の mise の設定にその版を書く（https://mise.jdx.dev/cli/use.html）。設定に書くだけでは PATH に載らない。
// ツールを PATH に載せるのは、`mise activate`、shims のディレクトリを PATH に入れること、`mise exec` のどれかである
// （https://mise.jdx.dev/dev-tools/shims.html）。この定義では、BackendSpec.Start を `mise exec --` 越しにして、
// バックエンドとその子プロセスが全体の設定の版を PATH で使えるようにする。また、mise の go バックエンド（go:...）は、
// 設定にある Go でツールをビルドする（https://mise.jdx.dev/dev-tools/backends/go.html）。
// 実行環境には、Environment.Create のあとで mise が使える状態になっている必要がある。
func (t Tool) InstallCommand() Command {
	return Command{Args: []string{"mise", "use", "--global", t.Name + "@" + t.Version}}
}

// usesGoBackend は、ツールが mise の go バックエンドで入れるもの（Go でビルドするもの）かを返す。
func (t Tool) usesGoBackend() bool { return strings.HasPrefix(t.Name, "go:") }

// BackendSpec は、実行環境のマシンの中でバックエンドを動かす方法。
type BackendSpec struct {
	// Start は、バックエンドを後ろで動かし始め、待ち受けを始めてから終わるコマンド。
	// すでに動いていれば、何もせずに終わる。
	//
	// Start は `mise exec --` で始める（例: `mise exec -- kaidoku-dev serve --detach`）。こうすると、
	// Tools で `mise use --global` した版（Delve、ツールの導入に使う Go）が、バックエンドとその子プロセス
	// （ComponentSupervisor が起動する Delve など）の PATH に載る（https://mise.jdx.dev/cli/exec.html）。
	// Validate がこの形を確かめる。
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
	// Tools は、マシン全体で使うツールで、書いた順に入れる。Delve と、ツールの導入に使う Go を書く。
	// etcd などのコンポーネントは、ツールとして入れず、ソースコードからビルドする（SourceDefinition）。
	// ツールの導入に使う Go（名前が ToolGo）は、Delve など go バックエンドのツールを入れるためのもので、
	// それらより前に書く。コンポーネントのビルドに使う Go はこれとは別で、ソースごとに .go-version から決め
	// （BuildSource.GoVersion）、ビルドの方法（port.Builder）がその版を使うコマンドを組み立てる。
	Tools   []Tool
	Backend BackendSpec
	// Sources は、バックエンドが最初にクラスタを起動するときの、ソースの名前ごとの参照先の指定。
	// 指定のないソースは、定義の既定（SourceDefinition）に従う。
	Sources map[SourceName]SourceSpec
}

// Validate は、定義が用意に使える形かを確かめる。ツールに名前と版があること、go バックエンドのツールより前に
// ツールの導入に使う Go があること、バックエンドの起動のコマンドが `mise exec --` で始まり、ポートがあることを確かめる。
func (d ProvisionDefinition) Validate() error {
	hasGo := false
	for _, t := range d.Tools {
		if t.Name == "" || t.Version == "" {
			return fmt.Errorf("tool %+v needs both a name and a version", t)
		}
		if t.usesGoBackend() && !hasGo {
			return fmt.Errorf("tool %q is built with Go: put %q before it in Tools", t.Name, ToolGo)
		}
		if t.Name == ToolGo {
			hasGo = true
		}
	}
	if len(d.Backend.Start.Args) == 0 || d.Backend.Port <= 0 {
		return fmt.Errorf("backend needs a start command and a port, got %+v", d.Backend)
	}
	if !d.Backend.Start.runsThroughMiseExec() {
		return fmt.Errorf("backend start command %q must begin with %q so that the tools are on PATH", d.Backend.Start.Args, "mise exec --")
	}
	return nil
}

// runsThroughMiseExec は、コマンドが `mise exec [オプション] -- <コマンド>` の形かを返す。
func (c Command) runsThroughMiseExec() bool {
	if len(c.Args) < 2 || c.Args[0] != "mise" || c.Args[1] != "exec" {
		return false
	}
	i := slices.Index(c.Args, "--")
	return i >= 2 && i+1 < len(c.Args)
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
