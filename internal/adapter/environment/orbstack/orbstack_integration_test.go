//go:build integration

// このテストは、本物の OrbStack で Linux マシンを作って消す。通常の go test（mise run test）では動かない。
//
// 動かし方（Mac で。OrbStack 2.2.0 以上を入れておく。パッケージ、mise、Go の取得にネットワークが要る）:
//
//	KAIDOKU_ORBSTACK=1 go test -tags integration -count=1 -v -timeout 30m ./internal/adapter/environment/orbstack/
//
// KAIDOKU_ORBSTACK がなければ skip する。マシンの名前は kaidoku-contract-orbstack と kaidoku-provision-orbstack で、
// 同じ名前のマシンがあればテストの最初に消す。
package orbstack_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/environment/orbstack"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// OS の版を固定する（docs/decisions/0005 の「決めたこと」の4）。
const integrationDistro = "ubuntu:noble"

func realOrb(t *testing.T, name string) *orbstack.Environment {
	t.Helper()
	if os.Getenv("KAIDOKU_ORBSTACK") == "" {
		t.Skip("set KAIDOKU_ORBSTACK=1 to run against the real OrbStack")
	}
	env := orbstack.New(orbstack.Config{Machine: name})
	if err := env.DestroyMachine(context.Background()); err != nil {
		t.Fatal(err)
	}
	return env
}

func TestContractWithOrbStack(t *testing.T) {
	contract.RunEnvironment(t, func(t *testing.T) contract.EnvironmentFixture {
		const name = "kaidoku-contract-orbstack"
		workloads := domain.Topology{Replicas: map[domain.ComponentName]int{"etcd": 1}}.Workloads()
		set := func(os string) domain.BoxSet {
			return domain.BoxSet{
				Name: "kaidoku-contract", Provider: orbstack.Name, Network: "kaidoku-contract", AgentPort: 7070, UIPort: 8080,
				Boxes: []domain.Box{{Name: name, Kind: domain.BoxMachine, Provider: orbstack.Name, OS: os, CPUs: 2, MemoryMiB: 4096, Workloads: workloads}},
			}
		}
		return contract.EnvironmentFixture{Environment: realOrb(t, name), Set: set(integrationDistro), Changed: set("ubuntu:jammy"), RefusesChanged: true}
	})
}

// OrbStack のマシンで、マシンの作成、ツールの導入（mise で Go）、サーバーの起動、ポートを Mac から開けることまでが済み、
// マシンを消しても同じ手順で作り直せる。バックエンドの代わりに、
// 入れた Go で動かす小さな HTTP サーバーを使う（マシンの中の 127.0.0.1 だけで待ち受ける）。
func TestProvisionAndRecreateWithOrbStack(t *testing.T) {
	const name = "kaidoku-provision-orbstack"
	env := realOrb(t, name)
	t.Cleanup(func() { _ = env.DestroyMachine(context.Background()) })
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Minute)
	defer cancel()

	const port = 18473
	const goVersion = "1.26.2"
	server := fmt.Sprintf(`package main

import (
	"fmt"
	"net/http"
	"runtime"
)

func main() {
	http.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, runtime.Version()) })
	panic(http.ListenAndServe("127.0.0.1:%d", nil))
}
`, port)
	// start は、サーバーを後ろで動かし、待ち受けを始めてから終わる。
	start := fmt.Sprintf(`set -eu
if curl -fs http://127.0.0.1:%[1]d/ >/dev/null; then exit 0; fi
dir="$(mktemp -d)"
cat >"$dir/main.go"
cd "$dir"
go mod init example.invalid/server >/dev/null 2>&1
go build -o server .
nohup ./server >server.log 2>&1 &
for i in $(seq 100); do
	if curl -fs http://127.0.0.1:%[1]d/ >/dev/null; then exit 0; fi
	sleep 0.2
done
cat server.log >&2
exit 1
`, port)
	provision := func(round string) {
		t.Helper()
		if err := env.CreateMachine(ctx, orbstack.MachineSpec{Name: name, Distro: integrationDistro, CPUs: 2, MemoryMiB: 4096}); err != nil {
			t.Fatalf("%s: CreateMachine: %v", round, err)
		}
		// Go を mise でマシン全体に入れ、`mise exec --` 越しにサーバーを起動する。
		for _, args := range [][]string{
			{"mise", "use", "--global", "go@" + goVersion},
			{"mise", "exec", "--", "sh", "-c", start},
		} {
			var out strings.Builder
			cmd := domain.Command{Args: args, Stdout: &out, Stderr: &out}
			if args[1] == "exec" {
				cmd.Stdin = strings.NewReader(server)
			}
			code, err := env.Exec(ctx, cmd)
			if err != nil || code != 0 {
				t.Fatalf("%s: %q = %d, %v: %s", round, args, code, err, out.String())
			}
		}
		addr, err := env.Address(ctx, port)
		if err != nil {
			t.Fatal(err)
		}
		if want := "127.0.0.1:" + strconv.Itoa(port); addr != want {
			t.Errorf("%s: address = %q, want %q", round, addr, want)
		}
		body := get(t, ctx, "http://"+addr+"/")
		if body != "go"+goVersion {
			t.Errorf("%s: GET from the Mac = %q, want %q (the Go installed in the machine)", round, body, "go"+goVersion)
		}
	}

	provision("first")
	// 2回目は何も変えずに成功する。
	provision("again")

	if err := env.DestroyMachine(ctx); err != nil {
		t.Fatal(err)
	}
	if st, err := env.MachineStatus(ctx); err != nil || st != domain.BoxNotCreated {
		t.Fatalf("Status after Destroy = %q, %v", st, err)
	}
	provision("recreated")
}

// get は、Mac の側から url を開いて本文を返す。転送が始まるまで少し待つ。
func get(t *testing.T, ctx context.Context, url string) string {
	t.Helper()
	var lastErr error
	for range 50 {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			b, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			if err == nil && resp.StatusCode == http.StatusOK {
				return string(b)
			}
			lastErr = fmt.Errorf("status %d, %v", resp.StatusCode, err)
		} else {
			lastErr = err
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("GET %s: %v", url, lastErr)
	return ""
}
