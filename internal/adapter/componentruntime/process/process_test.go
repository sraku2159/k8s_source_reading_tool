//go:build linux

// このパッケージのテストは、t.TempDir() に小さな Go のプログラムを書き、PATH の go で実際にビルドして
// コンポーネントとして起動する。/proc を読むので Linux でだけ動く。外部の環境（ネットワークや mise）は要らない。
package process_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	catalogfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/process"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// componentSource は、テストのコンポーネントのプログラム。--listen で待ち受け、/ready で準備ができたことを、
// /args で受け取った引数を返す。--data-dir があれば、その中に marker を書く。--tls-cert-file と
// --tls-private-key-file があれば https で待ち受ける。
const componentSource = `package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

func main() {
	var listen, data, certFile, keyFile string
	for _, a := range os.Args[1:] {
		if v, ok := strings.CutPrefix(a, "--tls-cert-file="); ok {
			certFile = v
		}
		if v, ok := strings.CutPrefix(a, "--tls-private-key-file="); ok {
			keyFile = v
		}
		if v, ok := strings.CutPrefix(a, "--listen="); ok {
			listen = v
		}
		if v, ok := strings.CutPrefix(a, "--data-dir="); ok {
			data = v
		}
		if a == "--ignore-term" {
			signal.Ignore(syscall.SIGTERM)
		}
		if a == "--spawn-child" {
			child := exec.Command("sleep", "300")
			if err := child.Start(); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			os.WriteFile(filepath.Join(data, "child"), []byte(strconv.Itoa(child.Process.Pid)), 0o600)
		}
	}
	if data != "" {
		if err := os.WriteFile(filepath.Join(data, "marker"), []byte(version), 0o600); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	// SIGUSR1 を受けたら、リーダーを失ったプロセスと同じく、ログを書いて終了コード1で終わる。
	lost := make(chan os.Signal, 1)
	signal.Notify(lost, syscall.SIGUSR1)
	go func() {
		<-lost
		fmt.Fprintln(os.Stderr, "leaderelection lost")
		os.Exit(1)
	}()
	http.HandleFunc("/ready", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "ok") })
	http.HandleFunc("/args", func(w http.ResponseWriter, _ *http.Request) { json.NewEncoder(w).Encode(os.Args[1:]) })
	fmt.Println("version", version, "listening on", listen)
	serve := func() error { return http.ListenAndServe(listen, nil) }
	if certFile != "" {
		serve = func() error { return http.ListenAndServeTLS(listen, certFile, keyFile, nil) }
	}
	if err := serve(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
`

const (
	good    domain.ComponentName = "alpha"
	other   domain.ComponentName = "beta"
	broken  domain.ComponentName = "broken"
	missing domain.ComponentName = "kaidoku-missing"
)

// writeSource は、コンポーネントのプログラムを dir に書く。broken/ にはコンパイルできないプログラムを置く。
func writeSource(t *testing.T, dir string, main string) {
	t.Helper()
	files := map[string]string{
		"go.mod":         "module example.com/component\n\ngo 1.22\n",
		"main.go":        main,
		"broken/main.go": "package main\n\nfunc main() { undefined() }\n",
	}
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func source(t *testing.T, dir, commit string) domain.BuildSource {
	return domain.BuildSource{
		Resolved:  domain.ResolvedSource{Spec: domain.SourceSpec{Location: dir, Ref: "test"}, Commit: commit},
		Dir:       dir,
		GoVersion: strings.TrimPrefix(goVersion(t), "go"),
	}
}

func goVersion(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("go", "env", "GOVERSION").Output()
	if err != nil {
		t.Fatalf("go env GOVERSION: %v", err)
	}
	return strings.TrimSpace(string(out))
}

// buildScript は、version.go にコミットを書いて（手元のソースコードを1行変えることにあたる）、ビルドする。
// 引数は、コミット、出力先、パッケージ。
const buildScript = `printf 'package main\n\nconst version = "%s"\n' "$1" > version.go && go build -o "$2" "$3"`

// plan は、src から name をビルドする計画を返す。broken は broken/ をビルドするので失敗する。
func plan(name domain.ComponentName, src domain.BuildSource) domain.BuildPlan {
	pkg := "."
	if name == broken {
		pkg = "./broken"
	}
	binary := filepath.Join(src.Dir, "bin", string(name))
	return domain.BuildPlan{
		Source: src,
		Target: pkg,
		Command: domain.Command{
			Args: []string{"sh", "-c", buildScript, "sh", src.Resolved.Commit, binary, pkg},
			Env:  []string{"GOWORK=off", "CGO_ENABLED=0", "GOFLAGS="},
			Dir:  src.Dir,
		},
		Binary: binary,
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

// definition は、空いたポートで待ち受けるコンポーネントの定義を返す。
func definition(t *testing.T, name domain.ComponentName, extra ...string) domain.ComponentDefinition {
	port := strconv.Itoa(freePort(t))
	return domain.ComponentDefinition{
		Name:     name,
		Args:     append([]string{"--listen=127.0.0.1:" + port, "--data-dir={{data}}"}, extra...),
		ReadyURL: "http://127.0.0.1:" + port + "/ready",
	}
}

func newRuntime(t *testing.T, cfg process.Config, defs ...domain.ComponentDefinition) *process.Runtime {
	t.Helper()
	catalog, err := catalogfake.New(defs...)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Catalog = catalog
	if cfg.Dir == "" {
		cfg.Dir = t.TempDir()
	}
	if cfg.ReadyTimeout == 0 {
		cfg.ReadyTimeout = 20 * time.Second
	}
	if cfg.StopTimeout == 0 {
		cfg.StopTimeout = 5 * time.Second
	}
	r, err := process.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r
}

func runningBinary(t *testing.T, p domain.Process) string {
	t.Helper()
	return hashFile(t, fmt.Sprintf("/proc/%d/exe", p.PID))
}

func hashFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// definedArg は、契約テストで外す、Good の定義の引数。
const definedArg = "--defined=1"

// runningArgs は、動いているプロセス p に渡した引数を返す。
func runningArgs(t *testing.T, p domain.Process) []string {
	t.Helper()
	return procStrings(t, p, "cmdline")[1:]
}

func runningEnv(t *testing.T, p domain.Process) []string {
	t.Helper()
	return procStrings(t, p, "environ")
}

// procStrings は、/proc/<PID>/<name> の、NUL で区切った文字列を返す。
func procStrings(t *testing.T, p domain.Process, name string) []string {
	t.Helper()
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/%s", p.PID, name))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00")
}

func newFixture(t *testing.T) contract.ComponentRuntimeFixture {
	dir := t.TempDir()
	writeSource(t, dir, componentSource)
	brokenDir := t.TempDir()
	writeSource(t, brokenDir, "package main\n\nfunc main() { undefined() }\n")
	r := newRuntime(t, process.Config{}, definition(t, good, definedArg), definition(t, other), definition(t, broken))
	return contract.ComponentRuntimeFixture{
		Runtime:       r,
		Source:        source(t, dir, "1111111111111111111111111111111111111111"),
		BrokenSource:  source(t, brokenDir, "2222222222222222222222222222222222222222"),
		NewSource:     source(t, dir, "3333333333333333333333333333333333333333"),
		RunningBinary: runningBinary,
		Plan:          plan,
		Good:          good,
		DefinedArg:    definedArg,
		RunningArgs:   runningArgs,
		RunningEnv:    runningEnv,
		Settings: domain.Settings{
			Flags:        map[string]string{"sample-flag": "10"},
			FeatureGates: map[string]bool{"SampleGate": true},
		},
		Other:   other,
		Broken:  broken,
		Missing: missing,
		Exit: func(t *testing.T, p domain.Process) {
			if err := syscall.Kill(p.PID, syscall.SIGUSR1); err != nil {
				t.Fatalf("signal %d: %v", p.PID, err)
			}
		},
	}
}

func TestBuildRunnerContract(t *testing.T)       { contract.RunBuildRunner(t, newFixture) }
func TestProcessSupervisorContract(t *testing.T) { contract.RunProcessSupervisor(t, newFixture) }
func TestLogSourceContract(t *testing.T)         { contract.RunLogSource(t, newFixture) }
func TestDataResetterContract(t *testing.T)      { contract.RunDataResetter(t, newFixture) }
func TestLaunchArgsContract(t *testing.T)        { contract.RunLaunchArgs(t, newFixture) }
func TestDataVersionsContract(t *testing.T)      { contract.RunDataVersions(t, newFixture) }

func testContext(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	return ctx
}

func must(t *testing.T, err error, what string) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
}

func goodSource(t *testing.T) domain.BuildSource {
	dir := t.TempDir()
	writeSource(t, dir, componentSource)
	return source(t, dir, "1111111111111111111111111111111111111111")
}

// 0005 の前提: Kubernetes の make は、最後に cp で計画の Binary を上書きする。計画の Binary を起動していると、
// cp は ETXTBSY で失敗し、make は成功のまま古いバイナリが残る。複製を起動するので、ビルドし直した
// バイナリが Restart で起動する。
func TestRebuildOverwritingTheBinaryWithCp(t *testing.T) {
	ctx := testContext(t)
	src := goodSource(t)
	first := plan(good, src)
	r := newRuntime(t, process.Config{}, definition(t, good))
	must(t, r.Build(ctx, good, first, domain.Settings{}), "Build")

	// 計画の Binary そのものを動かしていると、cp は Text file busy で失敗する（案D でなければ起きること）。
	direct := exec.Command(first.Binary, "--listen=127.0.0.1:0")
	must(t, direct.Start(), "start the plan's binary")
	out, err := exec.Command("cp", "-p", first.Binary, first.Binary+".tmp").CombinedOutput()
	must(t, err, "cp "+string(out))
	out, err = exec.Command("cp", "-p", first.Binary+".tmp", first.Binary).CombinedOutput()
	if err == nil || !strings.Contains(string(out), "busy") {
		t.Errorf("cp over the running plan's binary: err %v, output %q, want Text file busy", err, out)
	}
	_ = direct.Process.Kill()
	_ = direct.Wait()

	before, err := r.Start(ctx, good)
	must(t, err, "Start")
	oldHash := runningBinary(t, before)

	// make と同じく、別の場所にビルドしてから cp で計画の Binary を上書きし、cp の失敗を終了コードに出さない。
	newSrc := src
	newSrc.Resolved.Commit = "3333333333333333333333333333333333333333"
	rebuild := plan(good, newSrc)
	rebuild.Command.Args = []string{"sh", "-c",
		buildScript + ` && cp -p "$2" "$4" || true`,
		"sh", newSrc.Resolved.Commit, filepath.Join(src.Dir, "out", "alpha"), ".", rebuild.Binary}
	must(t, r.Build(ctx, good, rebuild, domain.Settings{}), "rebuild")
	newHash := hashFile(t, rebuild.Binary)
	if newHash == oldHash {
		t.Fatal("the rebuild did not overwrite the plan's binary")
	}
	after, err := r.Restart(ctx, good)
	must(t, err, "Restart")
	if got := runningBinary(t, after); got != newHash {
		t.Errorf("Restart runs %s (old %s), want the rebuilt binary %s", got, oldHash, newHash)
	}
}

func copies(t *testing.T, dir string, name domain.ComponentName) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(dir, string(name), "builds"))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, filepath.Join(dir, string(name), "builds", e.Name()))
	}
	return out
}

// 最後に成功したビルドと、動いているプロセスの複製だけを残す。失敗したビルドは前の複製を残す。
func TestKeepsOnlyNeededCopies(t *testing.T) {
	ctx := testContext(t)
	src := goodSource(t)
	dir := t.TempDir()
	r := newRuntime(t, process.Config{Dir: dir}, definition(t, good))
	build := func(commit string) {
		s := src
		s.Resolved.Commit = commit
		must(t, r.Build(ctx, good, plan(good, s), domain.Settings{}), "Build "+commit)
	}

	build("a")
	build("b")
	if got := copies(t, dir, good); len(got) != 1 {
		t.Fatalf("copies after two builds = %v, want only the last", got)
	}
	last := copies(t, dir, good)[0]
	brokenSrc := src
	brokenSrc.Dir = t.TempDir()
	writeSource(t, brokenSrc.Dir, "package main\n\nfunc main() { undefined() }\n")
	if err := r.Build(ctx, good, plan(good, brokenSrc), domain.Settings{}); err == nil {
		t.Fatal("broken build succeeded")
	}
	if got := copies(t, dir, good); !slices.Equal(got, []string{last}) {
		t.Fatalf("copies after a failed build = %v, want %v", got, []string{last})
	}

	p, err := r.Start(ctx, good)
	must(t, err, "Start")
	if filepath.Dir(p.BinaryPath) != last {
		t.Errorf("started %s, want the copy in %s", p.BinaryPath, last)
	}
	build("c")
	build("d")
	got := copies(t, dir, good)
	if len(got) != 2 || !slices.Contains(got, last) {
		t.Errorf("copies while running = %v, want the running copy %s and the last build", got, last)
	}
}

// 設定値とプレースホルダーを起動の引数にし、データのディレクトリを ResetData で消す。
func TestArgumentsAndData(t *testing.T) {
	ctx := testContext(t)
	dir := t.TempDir()
	def := definition(t, good)
	r := newRuntime(t, process.Config{Dir: dir}, def)
	settings := domain.Settings{
		Flags:        map[string]string{"b-flag": "2", "a-flag": "x y"},
		FeatureGates: map[string]bool{"Zeta": false, "Alpha": true},
	}
	must(t, r.Build(ctx, good, plan(good, goodSource(t)), settings), "Build")
	_, err := r.Start(ctx, good)
	must(t, err, "Start")

	resp, err := http.Get(strings.TrimSuffix(def.ReadyURL, "/ready") + "/args")
	must(t, err, "get args")
	defer resp.Body.Close()
	var args []string
	must(t, json.NewDecoder(resp.Body).Decode(&args), "decode args")
	data := filepath.Join(dir, string(good), "data")
	want := []string{def.Args[0], "--data-dir=" + data, "--a-flag=x y", "--b-flag=2", "--feature-gates=Alpha=true,Zeta=false"}
	if !slices.Equal(args, want) {
		t.Errorf("args = %q, want %q", args, want)
	}
	if _, err := os.Stat(filepath.Join(data, "marker")); err != nil {
		t.Errorf("the component did not write to its data directory: %v", err)
	}

	must(t, r.Stop(ctx, good), "Stop")
	must(t, r.ResetData(ctx, good), "ResetData")
	if _, err := os.Stat(data); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("data directory after ResetData: %v, want removed", err)
	}
}

func TestRejectsInvalidDefinitions(t *testing.T) {
	ctx := testContext(t)
	unknown := definition(t, "unknown-placeholder")
	unknown.Args = append(unknown.Args, "--x={{nope}}")
	remote := definition(t, "remote-ready")
	remote.ReadyURL = "http://192.0.2.1:80/ready"
	certs := definition(t, "certs")
	certs.Certificates = []domain.CertificateRequest{{Name: "certs", CommonName: "certs", Usage: domain.CertificateServer}}
	dependent := definition(t, "dependent")
	dependent.DependsOn = []domain.ComponentName{"certs"}
	r := newRuntime(t, process.Config{}, unknown, remote, certs, dependent)
	src := goodSource(t)
	for _, tc := range []struct {
		name domain.ComponentName
		want error
	}{
		{unknown.Name, domain.ErrInvalidArgument},
		{remote.Name, domain.ErrInvalidArgument},
		{certs.Name, process.ErrNoCertificateIssuer},
		{dependent.Name, domain.ErrNotReady},
	} {
		must(t, r.Build(ctx, tc.name, plan(tc.name, src), domain.Settings{}), "Build "+string(tc.name))
		if _, err := r.Start(ctx, tc.name); !errors.Is(err, tc.want) {
			t.Errorf("Start(%q) = %v, want %v", tc.name, err, tc.want)
		}
		if st, _ := r.State(ctx, tc.name); st != domain.StateStopped {
			t.Errorf("State(%q) = %q after a rejected start, want stopped", tc.name, st)
		}
	}
}

// プロセスが準備のできる前に終わると Start は失敗し、動いている最中に終わると failed になる。
func TestProcessExit(t *testing.T) {
	ctx := testContext(t)
	exits := definition(t, "exits")
	exits.Args = []string{"--listen=not-an-address"}
	r := newRuntime(t, process.Config{}, exits, definition(t, good))
	src := goodSource(t)

	must(t, r.Build(ctx, exits.Name, plan(exits.Name, src), domain.Settings{}), "Build")
	if _, err := r.Start(ctx, exits.Name); err == nil {
		t.Error("Start of a component that exits at once succeeded")
	}
	if st, _ := r.State(ctx, exits.Name); st != domain.StateFailed {
		t.Errorf("State after exiting before ready = %q, want failed", st)
	}

	must(t, r.Build(ctx, good, plan(good, src), domain.Settings{}), "Build")
	p, err := r.Start(ctx, good)
	must(t, err, "Start")
	states, err := r.States(ctx)
	must(t, err, "States")
	must(t, syscall.Kill(p.PID, syscall.SIGKILL), "kill")
	for c := range states {
		if c.Component == good && c.State == domain.StateFailed {
			break
		}
	}
	if _, err := r.LoadedSettings(ctx, good); !errors.Is(err, domain.ErrNotReady) {
		t.Errorf("LoadedSettings after the process died = %v, want ErrNotReady", err)
	}
	// 止まったので、もう一度起動できる。
	_, err = r.Start(ctx, good)
	must(t, err, "Start again")
}

// alive は、pid のプロセスが動いているか（ゾンビでないか）を返す。
func alive(pid int) bool {
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return false
	}
	fields := strings.Fields(string(stat[strings.LastIndexByte(string(stat), ')')+1:]))
	return len(fields) > 0 && fields[0] != "Z"
}

// Stop はプロセスグループ全体を止め、SIGTERM で終わらなければ SIGKILL を送る。
func TestStopKillsTheProcessGroup(t *testing.T) {
	ctx := testContext(t)
	dir := t.TempDir()
	stubborn := definition(t, good, "--spawn-child", "--ignore-term")
	r := newRuntime(t, process.Config{Dir: dir, StopTimeout: 300 * time.Millisecond}, stubborn)
	must(t, r.Build(ctx, good, plan(good, goodSource(t)), domain.Settings{}), "Build")
	p, err := r.Start(ctx, good)
	must(t, err, "Start")
	b, err := os.ReadFile(filepath.Join(dir, string(good), "data", "child"))
	must(t, err, "read the child's pid")
	child, err := strconv.Atoi(string(b))
	must(t, err, "parse the child's pid")

	start := time.Now()
	must(t, r.Stop(ctx, good), "Stop")
	if time.Since(start) < 300*time.Millisecond {
		t.Errorf("Stop returned before the stop timeout although the process ignores SIGTERM")
	}
	deadline := time.Now().Add(5 * time.Second)
	for (alive(p.PID) || alive(child)) && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if alive(p.PID) || alive(child) {
		t.Errorf("process %d or its child %d still runs after Stop", p.PID, child)
	}
}
