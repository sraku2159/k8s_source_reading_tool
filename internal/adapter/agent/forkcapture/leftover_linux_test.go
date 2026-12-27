//go:build linux && (amd64 || arm64)

package forkcapture_test

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/forkcapture"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/forksnap"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// dyingHelperEnv があれば、テストのバイナリは、子プロセスを作ったと知らせた直後に落ちるヘルパーになる。SetFunctions の結果は
// 知らせない（SetFunctions の途中で落ちたのと同じになる）。
const dyingHelperEnv = "FORKCAPTURE_TEST_DYING_HELPER"

// helperEnv があれば、テストのバイナリは、本番と同じヘルパーになる。
const helperEnv = "FORKCAPTURE_TEST_HELPER"

func init() {
	if os.Getenv(dyingHelperEnv) == "" && os.Getenv(helperEnv) == "" {
		return
	}
	out := io.Writer(os.Stdout)
	if os.Getenv(dyingHelperEnv) != "" {
		out = dieAfterForked{os.Stdout}
	}
	if err := forksnap.RunHelper(context.Background(), os.Args[1:], os.Stdin, out); err != nil {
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

// realHelper は、本物のヘルパーでアタッチする Captures を返す。
func realHelper(t *testing.T) *forkcapture.Captures {
	t.Helper()
	caps, err := forkcapture.New(forkcapture.Config{
		Dir:    t.TempDir(),
		Forker: forkcapture.FromHelper(&forksnap.Helper{Path: os.Args[0], Env: append(os.Environ(), helperEnv+"=1"), Stderr: os.Stderr}),
		Dumper: writeCore{}, Opener: newWorld(), // 開かない
		OnError: func(err error) { t.Logf("reported: %v", err) },
	})
	if err != nil {
		t.Fatal(err)
	}
	return caps
}

// killHelper は、いま動いているヘルパーを SIGKILL で終わらせる。
func killHelper(t *testing.T) {
	t.Helper()
	pids := childrenNamed(t, os.Args[0])
	if len(pids) != 1 {
		t.Fatalf("helpers %v, want one", pids)
	}
	if err := unix.Kill(pids[0], unix.SIGKILL); err != nil {
		t.Fatal(err)
	}
}

// writeCore は、コアダンプの代わりに短いファイルを書く。
type writeCore struct{}

func (writeCore) Dump(_ context.Context, _ int, core string) error {
	return os.WriteFile(core, []byte("core"), 0o600)
}

// handlePlan は main.handle を limit 回取る計画。
func handlePlan(limit int) domain.CapturePlan {
	return domain.CapturePlan{Targets: []domain.CaptureTarget{{Function: "main.handle", Limit: limit}}}
}

func nextEvent(t *testing.T, s port.CaptureSession) (domain.CaptureEvent, bool) {
	t.Helper()
	select {
	case e, ok := <-s.Events():
		return e, ok
	case <-time.After(10 * time.Second):
		t.Fatal("no event")
		return domain.CaptureEvent{}, false
	}
}

// ヘルパーだけが落ちたら、取るはずだった関数を取れないと知らせて終わる。そのあとデバッガを付け外ししても（Pause と Resume）、
// 失敗も待ち続けもせず、読まれない当たりの子プロセスを作らない。
func TestHelperDiesWhileRecording(t *testing.T) {
	caps := realHelper(t)
	p := startTarget(t)
	s, err := caps.Capture(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	// 当たらない関数（スナップショットを取るのは、このあと）。
	never := domain.CapturePlan{Targets: []domain.CaptureTarget{{Function: "main.churnThreads", Limit: 2}}}
	if err := s.SetPlan(t.Context(), never); err != nil {
		t.Fatal(err)
	}
	killHelper(t)
	e, _ := nextEvent(t, s)
	if e.Kind != domain.CaptureSkipped || e.Reason != domain.CaptureFailed || e.Function != "main.churnThreads" || e.Err == "" {
		t.Errorf("event = %+v, want main.churnThreads skipped because the helper failed", e)
	}
	if e, ok := nextEvent(t, s); ok {
		t.Errorf("another event %+v, want the end", e)
	}
	ps := s.(agent.PausableCaptureSession)
	for range 2 { // 前は、2回目の Pause が返らなかった
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		if err := errors.Join(ps.Pause(ctx), ps.Resume(ctx)); err != nil {
			t.Errorf("Pause and Resume after the helper died: %v", err)
		}
		cancel()
	}
	if err := s.Close(t.Context()); err != nil {
		t.Errorf("Close: %v", err)
	}
	if left := childrenNamed(t, p.BinaryPath); len(left) != 1 {
		t.Errorf("processes %v, want only the target", left)
	}
}

// ヘルパーが落ちたことに気づく前に Pause しても、失敗しない（デバッガを1回目から付けられる）。Resume すれば、残りを取る。
func TestPauseWhenHelperDied(t *testing.T) {
	caps := realHelper(t)
	p := startTarget(t)
	s, err := caps.CapturePaused(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	ps := s.(agent.PausableCaptureSession)
	if err := s.SetPlan(t.Context(), domain.CapturePlan{Targets: []domain.CaptureTarget{{Function: "main.churnThreads", Limit: 1}}}); err != nil {
		t.Fatal(err)
	}
	if err := ps.Resume(t.Context()); err != nil {
		t.Fatal(err)
	}
	killHelper(t)
	if err := ps.Pause(t.Context()); err != nil {
		t.Errorf("Pause right after the helper died: %v", err)
	}
	if err := s.Close(t.Context()); err != nil {
		t.Errorf("Close: %v", err)
	}
}

// 対象が終わったときは、取れなかったとは知らせずに終わる。Close もエラーにしない。
func TestTargetExitsWhileRecording(t *testing.T) {
	caps := realHelper(t)
	p := startTarget(t)
	s, err := caps.Capture(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetPlan(t.Context(), handlePlan(1)); err != nil {
		t.Fatal(err)
	}
	if e, _ := nextEvent(t, s); e.Kind != domain.CaptureTaken {
		t.Fatalf("event = %+v, want taken", e)
	}
	if err := s.SetPlan(t.Context(), domain.CapturePlan{Targets: []domain.CaptureTarget{{Function: "main.churnThreads", Limit: 1}}}); err != nil {
		t.Fatal(err)
	}
	if err := unix.Kill(p.PID, unix.SIGKILL); err != nil {
		t.Fatal(err)
	}
	if e, ok := nextEvent(t, s); ok {
		t.Errorf("event %+v after the target exited, want the end", e)
	}
	if err := s.Close(t.Context()); err != nil {
		t.Errorf("Close: %v", err)
	}
}

// childrenNamed は、このプロセスの子のうち、バイナリ bin のものの pid を返す。
func childrenNamed(t *testing.T, bin string) []int {
	t.Helper()
	files, err := filepath.Glob("/proc/[0-9]*/stat")
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Base(bin)
	name = name[:min(len(name), 15)] // カーネルが覚える長さ
	var out []int
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue // 読むあいだに終わったプロセス
		}
		var pid, ppid int
		open, end := bytes.IndexByte(b, '('), bytes.LastIndexByte(b, ')')
		if _, err := fmt.Sscanf(string(b[end+2:]), "%s %d", new(string), &ppid); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if _, err := fmt.Sscan(string(b[:open]), &pid); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if ppid == os.Getpid() && string(b[open+1:end]) == name {
			out = append(out, pid)
		}
	}
	return out
}
