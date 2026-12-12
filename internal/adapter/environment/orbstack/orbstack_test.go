package orbstack_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/environment/orbstack"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// このテストは、本物の orb の代わりに testdata/fakeorb を go build して動かす。偽の orb は、マシンの記録を状態の
// ファイルに持ち、`orb run` のコマンドをこのマシンでそのまま実行する（root での実行、つまり setup.sh だけは記録して
// 実行しない）。テストのバイナリそのものを偽の orb にしないのは、macOS では -race のバイナリの起動に1秒ほどかかるため。
// 本物の OrbStack での確かめは orbstack_integration_test.go にある。

// fakeOrbPath は TestMain がビルドした偽の orb。
var fakeOrbPath string

func TestMain(m *testing.M) {
	os.Exit(func() int {
		dir, err := os.MkdirTemp("", "fakeorb")
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		defer os.RemoveAll(dir)
		fakeOrbPath = filepath.Join(dir, "orb")
		build := exec.Command("go", "build", "-o", fakeOrbPath, "./testdata/fakeorb")
		build.Stdout, build.Stderr = os.Stderr, os.Stderr
		if err := build.Run(); err != nil {
			fmt.Fprintln(os.Stderr, "build the fake orb:", err)
			return 1
		}
		return m.Run()
	}())
}

const machine = "kaidoku-test"

var spec = domain.MachineSpec{Name: machine, Distro: "ubuntu:noble", CPUs: 2, MemoryMiB: 4096}

// newFakeOrb は偽の orb を用意し、その状態のディレクトリと Environment を返す。
func newFakeOrb(t *testing.T, version string) (string, *orbstack.Environment) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("KAIDOKU_FAKE_ORB_DIR", dir)
	t.Setenv("KAIDOKU_FAKE_ORB_VERSION", version)
	return dir, orbstack.New(orbstack.Config{Machine: machine, Orb: fakeOrbPath})
}

// setState は、偽の orb のマシンの記録を書く。
func setState(t *testing.T, state, version string, cpus, mem int) {
	t.Helper()
	out, err := exec.Command(fakeOrbPath, "x-state", state, version, strconv.Itoa(cpus), strconv.Itoa(mem)).CombinedOutput()
	if err != nil {
		t.Fatalf("x-state: %v: %s", err, out)
	}
}

func TestContract(t *testing.T) {
	contract.RunEnvironment(t, func(t *testing.T) contract.EnvironmentFixture {
		_, env := newFakeOrb(t, "2.2.5")
		return contract.EnvironmentFixture{Environment: env, Spec: spec}
	})
}

// マシンを作るときに、版つきのディストリビューション、CPU とメモリの上限を orb create に渡し、土台を root で入れる。
// 2回目の Create はマシンを作り直さない。
func TestCreatePassesSpecAndSetsUp(t *testing.T) {
	dir, env := newFakeOrb(t, "2.2.5")
	ctx := context.Background()
	for range 2 {
		if err := env.Create(ctx, spec); err != nil {
			t.Fatal(err)
		}
	}
	calls := readCalls(t, dir)
	creates := filterCalls(calls, "create")
	if want := []string{"create", "--cpus", "2", "--memory", "4096", "ubuntu:noble", machine}; len(creates) != 1 || !slices.Equal(creates[0], want) {
		t.Errorf("create calls = %q, want one %q", creates, want)
	}
	setups := filterCalls(calls, "run")
	if len(setups) != 2 {
		t.Fatalf("setup runs = %q, want 2 (setup.sh is idempotent and runs on every Create)", setups)
	}
	if got := setups[0][:7]; !slices.Equal(got, []string{"run", "-m", machine, "-u", "root", "sh", "-s"}) {
		t.Errorf("setup run = %q", setups[0])
	}
	setState(t, "stopped", "noble", 2, 4096)
	if err := env.Create(ctx, spec); err != nil {
		t.Fatal(err)
	}
	if starts := filterCalls(readCalls(t, dir), "start"); len(starts) != 1 || !slices.Equal(starts[0], []string{"start", machine}) {
		t.Errorf("start calls = %q, want one for the stopped machine", starts)
	}
}

// OS の版を固定しない指定、名前の違う指定は断る（docs/decisions/0005 の「決めたこと」の4）。
func TestCreateRejectsUnpinnedOrOtherMachine(t *testing.T) {
	_, env := newFakeOrb(t, "2.2.5")
	ctx := context.Background()
	for _, s := range []domain.MachineSpec{
		{Name: machine, Distro: "ubuntu"},
		{Name: machine, Distro: "ubuntu:"},
		{Name: "other", Distro: "ubuntu:noble"},
	} {
		if err := env.Create(ctx, s); err == nil {
			t.Errorf("Create(%+v) succeeded", s)
		}
	}
	if st, err := env.Status(ctx); err != nil || st != domain.EnvironmentNotCreated {
		t.Errorf("Status = %q, %v; want not-created", st, err)
	}
}

// 同じ名前のマシンが別の仕様なら ErrAlreadyExists を返す。版は番号で書いてもコードネームと同じに扱う。
func TestCreateWithAnotherSpec(t *testing.T) {
	_, env := newFakeOrb(t, "2.2.5")
	ctx := context.Background()
	setState(t, "running", "noble", 2, 4096)
	for _, s := range []domain.MachineSpec{
		{Name: machine, Distro: "ubuntu:jammy", CPUs: 2, MemoryMiB: 4096},
		{Name: machine, Distro: "debian:noble", CPUs: 2, MemoryMiB: 4096},
		{Name: machine, Distro: "ubuntu:noble", CPUs: 4, MemoryMiB: 4096},
		{Name: machine, Distro: "ubuntu:noble", CPUs: 2, MemoryMiB: 8192},
	} {
		if err := env.Create(ctx, s); !errors.Is(err, domain.ErrAlreadyExists) {
			t.Errorf("Create(%+v) = %v, want ErrAlreadyExists", s, err)
		}
	}
	if err := env.Create(ctx, domain.MachineSpec{Name: machine, Distro: "ubuntu:24.04", CPUs: 2, MemoryMiB: 4096}); err != nil {
		t.Errorf("Create with the version number: %v", err)
	}
}

// 止まっているマシンでは Exec を断る。
func TestExecOnStoppedMachine(t *testing.T) {
	_, env := newFakeOrb(t, "2.2.5")
	setState(t, "stopped", "noble", 0, 0)
	if _, err := env.Exec(context.Background(), domain.Command{Args: []string{"true"}}); !errors.Is(err, domain.ErrNotReady) {
		t.Errorf("Exec on a stopped machine = %v, want ErrNotReady", err)
	}
}

// Exec は env を挟むので、orb のフラグに見える引数もコマンドにそのまま渡る。
func TestExecPassesFlagLikeArgs(t *testing.T) {
	dir, env := newFakeOrb(t, "2.2.5")
	ctx := context.Background()
	if err := env.Create(ctx, spec); err != nil {
		t.Fatal(err)
	}
	if _, err := env.Exec(ctx, domain.Command{Args: []string{"echo", "-m", "x"}, Env: []string{"A=1"}, Dir: "/"}); err != nil {
		t.Fatal(err)
	}
	runs := filterCalls(readCalls(t, dir), "run")
	want := []string{"run", "-m", machine, "-w", "/", "env", "--", "A=1", "echo", "-m", "x"}
	if got := runs[len(runs)-1]; !slices.Equal(got, want) {
		t.Errorf("run = %q, want %q", got, want)
	}
}

// Dir がなければ、Mac の作業ディレクトリではなく、マシンの中のユーザーのホームで実行する。
func TestExecWithoutDirRunsInHome(t *testing.T) {
	dir, env := newFakeOrb(t, "2.2.5")
	ctx := context.Background()
	if err := env.Create(ctx, spec); err != nil {
		t.Fatal(err)
	}
	if _, err := env.Exec(ctx, domain.Command{Args: []string{"true"}, Env: []string{"A=1"}}); err != nil {
		t.Fatal(err)
	}
	runs := filterCalls(readCalls(t, dir), "run")
	want := []string{"run", "-m", machine, "-w", "/", "sh", "-c", `cd && exec env -- "$@"`, "sh", "A=1", "true"}
	if got := runs[len(runs)-1]; !slices.Equal(got, want) {
		t.Errorf("run = %q, want %q", got, want)
	}
}

// Mac の OrbStack は最小の版だけを確かめる（docs/decisions/0005 の「決めたこと」の4）。
func TestRejectsOldOrbStack(t *testing.T) {
	for version, ok := range map[string]bool{"2.1.9": false, "1.9.0": false, "2.2.0": true, "3.0.0": true} {
		t.Run(version, func(t *testing.T) {
			_, env := newFakeOrb(t, version)
			_, err := env.Status(context.Background())
			if ok != (err == nil) {
				t.Errorf("Status with OrbStack %s = %v, want ok=%v", version, err, ok)
			}
			if !ok && err != nil && !strings.Contains(err.Error(), "older than the minimum 2.2.0") {
				t.Errorf("error = %v, want the minimum version", err)
			}
		})
	}
}

// 版の確かめに失敗しても覚え続けず、次の呼び出しで確かめ直す。
func TestVersionCheckIsRetriedAfterFailure(t *testing.T) {
	_, env := newFakeOrb(t, "broken")
	ctx := context.Background()
	if _, err := env.Status(ctx); err == nil {
		t.Fatal("Status with an unreadable version succeeded")
	}
	t.Setenv("KAIDOKU_FAKE_ORB_VERSION", "2.2.5")
	if st, err := env.Status(ctx); err != nil || st != domain.EnvironmentNotCreated {
		t.Errorf("Status after OrbStack recovered = %q, %v; want not-created", st, err)
	}
}

// NAME=VALUE でない環境変数は、env がコマンドとして実行しないよう、orb を呼ぶ前に断る。
func TestExecRejectsMalformedEnv(t *testing.T) {
	_, env := newFakeOrb(t, "2.2.5")
	ctx := context.Background()
	if err := env.Create(ctx, spec); err != nil {
		t.Fatal(err)
	}
	for _, kv := range []string{"FOO", "=1"} {
		if _, err := env.Exec(ctx, domain.Command{Args: []string{"true"}, Env: []string{kv}}); err == nil {
			t.Errorf("Exec with Env %q succeeded", kv)
		}
	}
}

func readCalls(t *testing.T, dir string) [][]string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "calls"))
	if err != nil {
		t.Fatal(err)
	}
	var calls [][]string
	for line := range strings.SplitSeq(strings.TrimSpace(string(b)), "\n") {
		var c []string
		if err := json.Unmarshal([]byte(line), &c); err != nil {
			t.Fatal(err)
		}
		calls = append(calls, c)
	}
	return calls
}

func filterCalls(calls [][]string, sub string) [][]string {
	var out [][]string
	for _, c := range calls {
		if len(c) > 0 && c[0] == sub {
			out = append(out, c)
		}
	}
	return out
}
