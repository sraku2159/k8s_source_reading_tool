package helpcmd_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/helpcmd"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// modeEnv が空でなければ、このテストのバイナリは、--help に答えるコンポーネントの代わりをする。
const modeEnv = "KAIDOKU_HELPCMD_MODE"

func TestMain(m *testing.M) {
	switch os.Getenv(modeEnv) {
	case "":
		os.Exit(m.Run())
	case "answer":
		dir, _ := os.Getwd()
		fmt.Println(os.Args[1:], dir)
		fmt.Fprintln(os.Stderr, "exiting")
		os.Exit(2)
	case "killed":
		fmt.Println("Flags:")
		_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
	case "flood":
		block := make([]byte, 1<<20)
		for range helpcmd.MaxOutput/len(block) + 1 {
			os.Stdout.Write(block)
		}
	}
}

func self(t *testing.T) string {
	t.Helper()
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// Mac の一時ディレクトリはシンボリックリンクの先にあり、子プロセスの Getwd はリンクを解いたパスを返す。
	if path, err = filepath.EvalSymlinks(path); err != nil {
		t.Fatal(err)
	}
	return path
}

// 足した環境変数を渡し、バイナリのディレクトリで --help だけを付けて実行する。終了コードが 0 でなくても出力を返す。
func TestRun(t *testing.T) {
	path := self(t)
	out, err := helpcmd.Run(t.Context(), path, []string{modeEnv + "=answer"})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(out.Stdout), "[--help] "+filepath.Dir(path)+"\n"; got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}
	if string(out.Stderr) != "exiting\n" || out.Status != "exit status 2" {
		t.Errorf("stderr = %q, status = %q, want %q and %q", out.Stderr, out.Status, "exiting\n", "exit status 2")
	}
}

// シグナルで終わったら、出力は途中までかもしれないので返さず、シグナルの名前を理由に入れる。
func TestRunKilled(t *testing.T) {
	out, err := helpcmd.Run(t.Context(), self(t), []string{modeEnv + "=killed"})
	if err == nil || !strings.Contains(err.Error(), "signal: killed") {
		t.Errorf("Run = %v, want an error with %q", err, "signal: killed")
	}
	if len(out.Stdout) > 0 {
		t.Errorf("stdout = %q, want none", out.Stdout)
	}
}

// 出力を読み取れない理由を、原因の種類で返す。
func TestRunErrors(t *testing.T) {
	notProgram := filepath.Join(t.TempDir(), "component")
	if err := os.WriteFile(notProgram, []byte("not a program"), 0o600); err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	for _, c := range []struct {
		name   string
		ctx    context.Context
		binary string
		mode   string
		want   domain.UnknownCause
	}{
		{"cannot run", t.Context(), notProgram, "", domain.UnknownNotRun},
		{"too much output", t.Context(), self(t), "flood", domain.UnknownUnreadableAnswer},
		{"killed", t.Context(), self(t), "killed", domain.UnknownUnreadableAnswer},
		{"canceled", canceled, self(t), "answer", domain.UnknownTimedOut},
	} {
		_, err := helpcmd.Run(c.ctx, c.binary, []string{modeEnv + "=" + c.mode})
		var unknown *domain.UnknownError
		if !errors.As(err, &unknown) || unknown.Cause != c.want {
			t.Errorf("%s: Run = %v, want the cause %q", c.name, err, c.want)
		}
	}
}
