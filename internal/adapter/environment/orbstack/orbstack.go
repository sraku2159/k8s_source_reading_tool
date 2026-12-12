// Package orbstack は port.Environment の OrbStack の実装。Mac の orb コマンドで Linux マシンを作り、
// その中でコマンドを実行する（docs/decisions/0001-tech-stack.md の「決めたこと」の5）。
//
// 使う orb のコマンド（OrbStack 2.2.5 の `orb <コマンド> --help` と https://docs.orbstack.dev/machines/ で確かめた）:
//   - `orb create [--cpus N] [--memory MiB] DISTRO:VERSION NAME`: 版を指定してマシンを作る
//     （https://docs.orbstack.dev/machines/distros）。CPU とメモリの上限は OrbStack 2.2.0 で入った
//     （https://docs.orbstack.dev/release-notes）。
//   - `orb list -f json`: マシンの名前、イメージ（distro、version）、上限、状態を返す。
//   - `orb start NAME`、`orb delete -f NAME`
//   - `orb run -m NAME [-u USER] [-w DIR] COMMAND [ARGS]...`: マシンの中でコマンドを実行し、その終了コードで終わる。
//     最初の COMMAND より後ろの引数は、orb のフラグとして読まずにそのまま渡す。
//   - マシンの中で待ち受けたポートは、Mac の localhost の同じポートで開ける（https://docs.orbstack.dev/machines/network）。
//
// OS の版は MachineSpec.Distro で固定する（docs/decisions/0005 の「決めたこと」の4）。Mac の側の OrbStack は、
// 最小の版（MinVersion）を確かめるだけにする。マシンの土台（OS のパッケージと mise）は Create が setup.sh で入れる。
package orbstack

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"strconv"
	"strings"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は登録の名前。
const Name = "orbstack"

// DefaultMachine は、既定のマシンの名前。
const DefaultMachine = "kaidoku-dev"

// MinVersion は、使う Mac の OrbStack の最小の版。マシンごとの CPU とメモリの上限（orb create --cpus、--memory）が
// 2.2.0 で入った（https://docs.orbstack.dev/release-notes）。
var MinVersion = [3]int{2, 2, 0}

//go:embed setup.sh
var setupScript string

// setupID は setup.sh の内容のハッシュ。スクリプトを変えたら、済んだマシンでももう一度実行させる。
var setupID = func() string {
	sum := sha256.Sum256([]byte(setupScript))
	return hex.EncodeToString(sum[:8])
}()

// Config は Environment の設定。
type Config struct {
	// Machine は、作って使うマシンの名前。空なら DefaultMachine。Create に渡す MachineSpec.Name と同じにする。
	Machine string
	// Orb は orb コマンドのパス。空なら PATH の orb。
	Orb string
}

// Environment は port.Environment の OrbStack の実装。
type Environment struct {
	machine string
	orb     string

	// versionMu は versionChecked を守る。版の確かめは、成功するまで呼ばれるたびにやり直す
	// （OrbStack の起動中の一時的な失敗や、呼び出し側の ctx のキャンセルを覚え続けないため）。
	versionMu      sync.Mutex
	versionChecked bool
}

var _ port.Environment = (*Environment)(nil)

// New は Environment を返す。作るだけでは orb を動かさない。
func New(cfg Config) *Environment {
	if cfg.Machine == "" {
		cfg.Machine = DefaultMachine
	}
	if cfg.Orb == "" {
		cfg.Orb = "orb"
	}
	return &Environment{machine: cfg.Machine, orb: cfg.Orb}
}

// machineRecord は `orb list -f json` の1つのマシン。
type machineRecord struct {
	Name  string `json:"name"`
	Image struct {
		Distro  string `json:"distro"`
		Version string `json:"version"`
	} `json:"image"`
	Config struct {
		MemoryLimitMiB int `json:"memory_limit_mib"`
		CPULimit       int `json:"cpu_limit"`
	} `json:"config"`
	OSRelease struct {
		VersionID string `json:"version_id"`
	} `json:"os_release"`
	State string `json:"state"`
}

// Create は port.Environment を満たす。マシンがなければ作り、止まっていれば起動し、土台（setup.sh）を入れる。
// spec.Distro は `ubuntu:noble` のように版まで書く。同じ名前のマシンが別の仕様（ディストリビューション、版、
// CPU とメモリの上限）であれば、domain.ErrAlreadyExists を返す。
func (e *Environment) Create(ctx context.Context, spec domain.MachineSpec) error {
	if spec.Name != e.machine {
		return fmt.Errorf("orbstack: spec.Name %q differs from the configured machine %q", spec.Name, e.machine)
	}
	distro, version, ok := strings.Cut(spec.Distro, ":")
	if !ok || distro == "" || version == "" {
		return fmt.Errorf("orbstack: spec.Distro %q must pin the OS version as <distro>:<version> (e.g. ubuntu:noble)", spec.Distro)
	}
	rec, err := e.find(ctx)
	if err != nil {
		return err
	}
	switch {
	case rec == nil:
		args := []string{"create"}
		if spec.CPUs > 0 {
			args = append(args, "--cpus", strconv.Itoa(spec.CPUs))
		}
		if spec.MemoryMiB > 0 {
			args = append(args, "--memory", strconv.Itoa(spec.MemoryMiB))
		}
		if _, err := e.orbOutput(ctx, append(args, spec.Distro, e.machine)...); err != nil {
			return err
		}
	case !sameSpec(*rec, spec, distro, version):
		return fmt.Errorf("orbstack: machine %q already exists as %s:%s (cpus %d, memory %d MiB), want %s (cpus %d, memory %d MiB): %w",
			e.machine, rec.Image.Distro, rec.Image.Version, rec.Config.CPULimit, rec.Config.MemoryLimitMiB,
			spec.Distro, spec.CPUs, spec.MemoryMiB, domain.ErrAlreadyExists)
	case rec.State != "running":
		if _, err := e.orbOutput(ctx, "start", e.machine); err != nil {
			return err
		}
	}
	return e.setup(ctx)
}

// sameSpec は、あるマシンが spec のとおりかを返す。版は、orb が記録するコードネーム（noble）と、
// 番号（24.04）のどちらで書いてもよい。
func sameSpec(rec machineRecord, spec domain.MachineSpec, distro, version string) bool {
	if rec.Image.Distro != distro || (rec.Image.Version != version && rec.OSRelease.VersionID != version) {
		return false
	}
	if spec.CPUs > 0 && rec.Config.CPULimit != spec.CPUs {
		return false
	}
	return spec.MemoryMiB <= 0 || rec.Config.MemoryLimitMiB == spec.MemoryMiB
}

// setup はマシンの中で setup.sh を root で実行する。済んでいれば、スクリプトがすぐに終わる。
func (e *Environment) setup(ctx context.Context) error {
	var out bytes.Buffer
	cmd := exec.CommandContext(ctx, e.orb, "run", "-m", e.machine, "-u", "root", "sh", "-s", "--", setupID)
	cmd.Stdin = strings.NewReader(setupScript)
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("orbstack: set up machine %q: %w: %s", e.machine, err, tail(out.String(), 2048))
	}
	return nil
}

// Destroy は port.Environment を満たす。
func (e *Environment) Destroy(ctx context.Context) error {
	rec, err := e.find(ctx)
	if err != nil || rec == nil {
		return err
	}
	_, err = e.orbOutput(ctx, "delete", "-f", e.machine)
	return err
}

// Status は port.Environment を満たす。動いている（running）以外の状態は、止まっているとみなす。
func (e *Environment) Status(ctx context.Context) (domain.EnvironmentState, error) {
	rec, err := e.find(ctx)
	switch {
	case err != nil:
		return "", err
	case rec == nil:
		return domain.EnvironmentNotCreated, nil
	case rec.State == "running":
		return domain.EnvironmentRunning, nil
	default:
		return domain.EnvironmentStopped, nil
	}
}

// Exec は port.Environment を満たす。マシンが動いていなければ domain.ErrNotReady を返す。
// コマンドは `orb run -m <マシン> -w <Dir> env -- <Env>... <Args>...` で実行する。env を挟むのは、
// 環境変数を渡すためと、Args[0] が orb のフラグに見えても orb に読ませないためである。
// Dir が空なら、マシンの中のユーザーのホームで実行する（`sh -c 'cd && exec env -- "$@"'` を挟む）。orb の既定の
// 作業ディレクトリは Mac の作業ディレクトリと同じパスで、マシンからは Mac の /Users が見えるので、そのままでは
// Mac のファイルがマシンの中のコマンドに効いてしまう（例: mise が親のディレクトリの .config/mise/config.toml を読む）。
func (e *Environment) Exec(ctx context.Context, c domain.Command) (int, error) {
	if len(c.Args) == 0 {
		return 0, errors.New("orbstack: empty command")
	}
	for _, kv := range c.Env {
		// env は "=" のない引数をコマンドとして実行してしまうので、ここで断る。
		if name, _, ok := strings.Cut(kv, "="); !ok || name == "" {
			return 0, fmt.Errorf("orbstack: environment variable %q is not NAME=VALUE", kv)
		}
	}
	st, err := e.Status(ctx)
	if err != nil {
		return 0, err
	}
	if st != domain.EnvironmentRunning {
		return 0, fmt.Errorf("orbstack: machine %q is %s: %w", e.machine, st, domain.ErrNotReady)
	}
	args := []string{"run", "-m", e.machine}
	if c.Dir != "" {
		args = append(args, "-w", c.Dir, "env", "--")
	} else {
		args = append(args, "-w", "/", "sh", "-c", homeWrapper, "sh")
	}
	args = append(append(args, c.Env...), c.Args...)
	cmd := exec.CommandContext(ctx, e.orb, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = c.Stdin, c.Stdout, c.Stderr
	err = cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() >= 0 {
		return ee.ExitCode(), nil
	}
	if err != nil {
		return 0, fmt.Errorf("orbstack: run %q: %w", c.Args, err)
	}
	return 0, nil
}

// homeWrapper は、ユーザーのホームに移ってから、残りの引数（<Env>... <Args>...）を env で実行するシェルのコマンド。
const homeWrapper = `cd && exec env -- "$@"`

// Address は port.Environment を満たす。OrbStack は、マシンの中で待ち受けたポートを Mac の localhost の
// 同じポートに転送する（https://docs.orbstack.dev/machines/network）。
func (e *Environment) Address(ctx context.Context, port int) (string, error) {
	rec, err := e.find(ctx)
	if err != nil {
		return "", err
	}
	if rec == nil {
		return "", fmt.Errorf("orbstack: machine %q is not created: %w", e.machine, domain.ErrNotReady)
	}
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), nil
}

// find は、設定のマシンの記録を返す。なければ nil を返す。
func (e *Environment) find(ctx context.Context) (*machineRecord, error) {
	out, err := e.orbOutput(ctx, "list", "-f", "json")
	if err != nil {
		return nil, err
	}
	var recs []machineRecord
	if err := json.Unmarshal(out, &recs); err != nil {
		return nil, fmt.Errorf("orbstack: parse `orb list -f json`: %w", err)
	}
	for i := range recs {
		if recs[i].Name == e.machine {
			return &recs[i], nil
		}
	}
	return nil, nil
}

// orbOutput は orb を実行して標準出力を返す。初めて呼ばれたときに、OrbStack の版を確かめる。
func (e *Environment) orbOutput(ctx context.Context, args ...string) ([]byte, error) {
	if err := e.ensureVersion(ctx); err != nil {
		return nil, err
	}
	return e.run(ctx, args...)
}

// ensureVersion は、まだ確かめていなければ OrbStack の版を確かめる。成功したときだけ覚える。
func (e *Environment) ensureVersion(ctx context.Context) error {
	e.versionMu.Lock()
	defer e.versionMu.Unlock()
	if e.versionChecked {
		return nil
	}
	if err := e.checkVersion(ctx); err != nil {
		return err
	}
	e.versionChecked = true
	return nil
}

func (e *Environment) run(ctx context.Context, args ...string) ([]byte, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, e.orb, args...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("orbstack: orb %s: %w: %s", strings.Join(args, " "), err, tail(stderr.String(), 2048))
	}
	return stdout.Bytes(), nil
}

// checkVersion は、`orb version` の「Version: 2.2.5 (2020500)」の行を読み、MinVersion 以上かを確かめる。
func (e *Environment) checkVersion(ctx context.Context) error {
	out, err := e.run(ctx, "version")
	if err != nil {
		return err
	}
	v, err := parseVersion(string(out))
	if err != nil {
		return fmt.Errorf("orbstack: %w", err)
	}
	for i := range v {
		if v[i] != MinVersion[i] {
			if v[i] < MinVersion[i] {
				return fmt.Errorf("orbstack: OrbStack %d.%d.%d is older than the minimum %d.%d.%d: update OrbStack",
					v[0], v[1], v[2], MinVersion[0], MinVersion[1], MinVersion[2])
			}
			break
		}
	}
	return nil
}

func parseVersion(out string) ([3]int, error) {
	var v [3]int
	for line := range strings.SplitSeq(out, "\n") {
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), "Version:")
		if !ok {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			break
		}
		parts := strings.SplitN(fields[0], ".", 3)
		if len(parts) != 3 {
			break
		}
		for i, p := range parts {
			n, err := strconv.Atoi(p)
			if err != nil {
				return v, fmt.Errorf("parse version %q: %w", fields[0], err)
			}
			v[i] = n
		}
		return v, nil
	}
	return v, fmt.Errorf("no \"Version: X.Y.Z\" line in `orb version`: %q", tail(out, 256))
}

func tail(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		// バイト数で切るので、UTF-8 の途中で切れた先頭の文字は落とす。
		return "…" + strings.ToValidUTF8(s[len(s)-n:], "")
	}
	return s
}
