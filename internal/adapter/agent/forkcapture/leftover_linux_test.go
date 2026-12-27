//go:build linux && (amd64 || arm64)

package forkcapture_test

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/forkcapture"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/forksnap"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// dyingHelperEnv があれば、テストのバイナリは、子プロセスを作ったと知らせた直後に落ちるヘルパーになる。SetFunctions の結果は
// 知らせない（SetFunctions の途中で落ちたのと同じになる）。
const dyingHelperEnv = "FORKCAPTURE_TEST_DYING_HELPER"

func init() {
	if os.Getenv(dyingHelperEnv) == "" {
		return
	}
	if err := forksnap.RunHelper(context.Background(), os.Args[1:], os.Stdin, dieAfterForked{os.Stdout}); err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

type dieAfterForked struct{ w io.Writer }

func (d dieAfterForked) Write(b []byte) (int, error) {
	if bytes.HasPrefix(b, []byte(`{"result":`)) {
		return len(b), nil
	}
	n, err := d.w.Write(b)
	if bytes.HasPrefix(b, []byte(`{"forked":`)) {
		_ = unix.Kill(os.Getpid(), unix.SIGKILL)
		select {} // シグナルが届くまでに先へ進まない
	}
	return n, err
}

// failingDumper は、呼ばれたらテストを落とす（中身を読めない子プロセスは、コアダンプを取らずに捨てる）。
type failingDumper struct{ t *testing.T }

func (d failingDumper) Dump(context.Context, int, string) error {
	d.t.Error("a child without a snapshot was dumped")
	return errors.New("not a snapshot")
}

// startTarget は、forksnap のテストの対象を起動する。
func startTarget(t *testing.T) domain.Process {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "leftover-target")
	build := exec.Command("go", "build", "-o", bin, ".")
	build.Dir = filepath.Join("..", "forksnap", "testdata", "target")
	build.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=", "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build the target: %v\n%s", err, out)
	}
	cmd := exec.Command(bin)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || line != "ready\n" {
		t.Fatalf("target: %q, %v", line, err)
	}
	return domain.Process{Component: "target", PID: cmd.Process.Pid, BinaryPath: bin}
}

// 本物のプロセスとヘルパーで、子プロセスを作ったあとにヘルパーが落ちると、その子プロセスを捨てる（#1048）。記録の途中なら、
// 記録できなかったと知らせる。Resume の途中なら、Resume がエラーを返す。
func TestHelperDiesAfterFork(t *testing.T) {
	plan := domain.CapturePlan{Targets: []domain.CaptureTarget{{Function: "main.handle", Limit: 1}}}
	for _, c := range []struct {
		name   string
		paused bool
		want   []string
	}{
		{"while recording", false, []string{"skipped:failed"}},
		{"while resuming", true, []string{"paused"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var discarded []int
			caps, err := forkcapture.New(forkcapture.Config{
				Dir:    t.TempDir(),
				Forker: forkcapture.FromHelper(&forksnap.Helper{Path: os.Args[0], Env: append(os.Environ(), dyingHelperEnv+"=1"), Stderr: os.Stderr}),
				Dumper: failingDumper{t},
				Opener: newWorld(), // 開かない
				Discard: func(pid int) error {
					discarded = append(discarded, pid)
					return forkcapture.Kill(pid)
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			p := startTarget(t)
			attach := caps.Capture
			if c.paused {
				attach = caps.CapturePaused
			}
			s, err := attach(t.Context(), p)
			if err != nil {
				t.Fatal(err)
			}
			err = s.SetPlan(t.Context(), plan)
			if c.paused && err == nil {
				err = s.(agent.PausableCaptureSession).Resume(t.Context())
			}
			if !errors.Is(err, forksnap.ErrClosed) {
				t.Errorf("the helper died, but got %v, want ErrClosed", err)
			}
			_ = s.Close(t.Context()) // ヘルパーが落ちたことを返す
			var events []domain.CaptureEvent
			for e := range s.Events() {
				events = append(events, e)
			}
			if got := kinds(events); !slices.Equal(got, c.want) {
				t.Errorf("events %v, want %v", got, c.want)
			}
			if len(discarded) != 1 {
				t.Fatalf("discarded %v, want one child", discarded)
			}
			if err := unix.Kill(discarded[0], 0); !errors.Is(err, unix.ESRCH) {
				t.Errorf("child %d is left: %v", discarded[0], err)
			}
		})
	}
}
