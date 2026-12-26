//go:build linux && (delve_v1_26 || delve_v1_27 || delve_old)

// fork でコピーしたコピー（forksnap）を gcore でコアにし、CoreOpener で開いて、当たった goroutine のスタックと、
// そこから1階層ずつ開いた値を読む（判断の記録 0019 の案G の「後で読む」、Issue #400 の (3)）。動かし方は
// contract_delve_test.go と同じで、加えて gcore（gdb に含まれる）が要る。
package delve_test

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/forksnap"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/procdump"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/delve"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// forkOnce は、tg の main.handle に1回当たったときのコピーを作り、その Hit を返す。コピーを作ったら外れる。
func forkOnce(t *testing.T, tg *target, line string) forksnap.Hit {
	t.Helper()
	ctx := context.Background()
	s, err := forksnap.Start(ctx, tg.process.PID, tg.process.BinaryPath, forksnap.Options{})
	if errors.Is(err, forksnap.ErrUnsupported) {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)
	if err := s.SetFunctions(ctx, []forksnap.Target{{Function: "main.handle", Limit: 1}}); err != nil {
		t.Fatal(err)
	}
	// コピーしているあいだも、対象は答え続ける（止まるのは当たったスレッドだけで、数ミリ秒）。
	if got := tg.send(t, line); got != "handled "+line+" 6" {
		t.Fatalf("target answered %q", got)
	}
	select {
	case h := <-s.Hits():
		if h.Err != nil || h.Child == 0 {
			t.Fatalf("hit = %+v, want a child", h)
		}
		t.Cleanup(func() {
			_ = unix.Kill(h.Child, unix.SIGKILL)
			var st unix.WaitStatus
			_, _ = unix.Wait4(h.Child, &st, 0, nil) // コピーの親は対象の親（このテスト）
		})
		return h
	case <-time.After(10 * time.Second):
		t.Fatal("no hit")
		return forksnap.Hit{}
	}
}

// open は、v に開いていない中身があれば LoadValue で1階層開く。
func open(t *testing.T, view port.SnapshotView, v domain.Value) domain.Value {
	t.Helper()
	if v.Ref == "" {
		return v
	}
	got, err := view.LoadValue(context.Background(), v.Ref)
	if err != nil {
		t.Fatalf("LoadValue(%s): %v", v.Name, err)
	}
	return got
}

// child は、v を開いてから名前が name の子を返す。
func child(t *testing.T, view port.SnapshotView, v domain.Value, name string) domain.Value {
	t.Helper()
	v = open(t, view, v)
	if c := findValue(v.Children, name); c != nil {
		return *c
	}
	// ポインタは、ポインタの先の値が1つの子になる。
	if len(v.Children) == 1 && v.Children[0].Name == "" {
		return child(t, view, v.Children[0], name)
	}
	t.Fatalf("%s (%s) has no %s: %+v", v.Name, v.Type, name, v.Children)
	return domain.Value{}
}

func TestForkSnapshotOpensWithDelve(t *testing.T) {
	dlv := dlvPath(t)
	tg := startTarget(t)
	tg.send(t, "warm") // ランタイムが落ち着いてからコピーする
	hit := forkOnce(t, tg, "snap-1")
	if minor, err := delve.GoMinor(testGoToolchain); err != nil {
		t.Fatal(err)
	} else if runtime.GOARCH == "amd64" && minor < 17 && hit.Goroutine == 0 {
		// g のレジスタ（R14）は Go 1.17 から（https://go.dev/doc/go1.17#compiler）。arm64 は前から R28 にある。
		t.Skip("amd64 binaries built with Go 1.16 and older do not tell the goroutine at the entry")
	}

	ctx := context.Background()
	core := filepath.Join(t.TempDir(), "child.core")
	if err := procdump.New(procdump.Config{}).Dump(ctx, hit.Child, core); err != nil {
		t.Fatal(err)
	}
	view, err := delve.NewCoreOpener(delve.Config{
		Launcher:     func(string) []string { return []string{dlv} },
		SocketParent: t.TempDir(),
		StartTimeout: time.Minute,
	}).OpenDump(ctx, core, tg.process.BinaryPath)
	if err != nil {
		t.Fatal(err)
	}
	defer view.Close(ctx)

	frames, values, err := view.Stack(ctx, domain.GoroutineID(hit.Goroutine), 3)
	if err != nil {
		t.Fatalf("Stack(goroutine %d): %v", hit.Goroutine, err)
	}
	if len(frames) < 2 || frames[0].Function != "main.handle" || frames[1].Function != "main.main" {
		t.Fatalf("frames = %+v, want main.handle called from main.main", frames)
	}
	r := findValue(values[0].Args, "r")
	if r == nil {
		t.Fatalf("main.handle args = %+v, want r", values[0].Args)
	}
	if r.Unreadable != "" {
		t.Fatalf("r is unreadable at the entry: %s", r.Unreadable)
	}
	// コピーは handle の入口の瞬間なので、r は "snap-1" の要求。深い値は1階層ずつ開く。
	if name := child(t, view, *r, "Name"); name.Text != `"snap-1"` {
		t.Errorf("r.Name = %s, want \"snap-1\"", name.Text)
	}
	owner := child(t, view, child(t, view, child(t, view, *r, "Meta"), "Owner"), "Name")
	if owner.Text != `"owner-snap-1"` {
		t.Errorf("r.Meta.Owner.Name = %s, want \"owner-snap-1\"", owner.Text)
	}
}
