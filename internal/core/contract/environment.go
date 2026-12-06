package contract

import (
	"bytes"
	"context"
	"net"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// EnvironmentFixture は Environment の契約テストの入力。
// 実行環境の作成は時間がかかるので、テストは1つの環境を作ってから順に確かめる。
type EnvironmentFixture struct {
	Environment port.Environment
	// Spec は作るマシンの仕様。テストのあとで削除する。
	Spec domain.MachineSpec
}

// RunEnvironment は Environment の契約テスト。
func RunEnvironment(t *testing.T, newFixture func(t *testing.T) EnvironmentFixture) {
	f := newFixture(t)
	env := f.Environment
	ctx := testContext(t)
	t.Cleanup(func() { _ = env.Destroy(context.Background()) })

	t.Run("BeforeCreate", func(t *testing.T) {
		st, err := env.Status(ctx)
		must(t, err, "Status")
		if st != domain.EnvironmentNotCreated {
			t.Fatalf("Status before Create = %q, want %q", st, domain.EnvironmentNotCreated)
		}
		_, err = env.Exec(ctx, domain.Command{Args: []string{"true"}})
		expectErrorIs(t, err, domain.ErrNotReady, "Exec before Create")
	})

	t.Run("Create", func(t *testing.T) {
		must(t, env.Create(ctx, f.Spec), "Create")
		must(t, env.Create(ctx, f.Spec), "second Create")
		st, err := env.Status(ctx)
		must(t, err, "Status")
		if st != domain.EnvironmentRunning {
			t.Fatalf("Status after Create = %q, want %q", st, domain.EnvironmentRunning)
		}
	})

	t.Run("ExecOutputAndExitCode", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code, err := env.Exec(ctx, domain.Command{
			Args:   []string{"sh", "-c", "printf hello; printf oops >&2; exit 3"},
			Stdout: &out,
			Stderr: &errOut,
		})
		must(t, err, "Exec")
		if code != 3 || out.String() != "hello" || errOut.String() != "oops" {
			t.Errorf("Exec = (%d, %q, %q), want (3, \"hello\", \"oops\")", code, out.String(), errOut.String())
		}
	})

	t.Run("ExecEnvDirStdin", func(t *testing.T) {
		var out bytes.Buffer
		code, err := env.Exec(ctx, domain.Command{
			Args:   []string{"sh", "-c", `printf '%s|%s|' "$KAIDOKU_CONTRACT" "$(pwd)"; cat`},
			Env:    []string{"KAIDOKU_CONTRACT=1"},
			Dir:    "/",
			Stdin:  strings.NewReader("input"),
			Stdout: &out,
		})
		must(t, err, "Exec")
		if code != 0 || out.String() != "1|/|input" {
			t.Errorf("Exec = (%d, %q), want (0, \"1|/|input\")", code, out.String())
		}
	})

	t.Run("ExecMissingCommand", func(t *testing.T) {
		code, err := env.Exec(ctx, domain.Command{Args: []string{"kaidoku-contract-no-such-command"}})
		if err == nil && code == 0 {
			t.Error("Exec of a missing command reported success")
		}
	})

	t.Run("Address", func(t *testing.T) {
		addr, err := env.Address(ctx, 8080)
		must(t, err, "Address")
		host, _, err := net.SplitHostPort(addr)
		if err != nil {
			t.Fatalf("Address = %q is not host:port: %v", addr, err)
		}
		// UI と API は localhost だけで待ち受ける（CLAUDE.md の「構造の決まり」）。
		if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			t.Errorf("Address = %q is not a loopback address", addr)
		}
	})

	t.Run("Destroy", func(t *testing.T) {
		must(t, env.Destroy(ctx), "Destroy")
		st, err := env.Status(ctx)
		must(t, err, "Status")
		if st != domain.EnvironmentNotCreated {
			t.Errorf("Status after Destroy = %q, want %q", st, domain.EnvironmentNotCreated)
		}
		must(t, env.Destroy(ctx), "second Destroy")
	})
}
