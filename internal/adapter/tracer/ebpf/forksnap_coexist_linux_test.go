//go:build linux

package ebpf_test

import (
	"context"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/forksnap"
	tracer "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/testtarget"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/uprobe"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 同じ関数に、eBPF の入口の観測と fork のコピー（forksnap、判断の記録 0019 の案G）を同時に置いても、どちらも
// 届く。同じアドレスに int3 を置くとカーネルの uprobe が先に受け取ってコピーが作られないので（実験 0017）、forksnap は
// 入口の uprobe の次の命令に置く。
func TestCoexistsWithForkSnapshot(t *testing.T) {
	requireEBPF(t)
	for _, b := range testtarget.Builds() {
		t.Run(b.String(), func(t *testing.T) {
			tg := startTarget(t, b)
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			s, err := tracer.NewTracer(tracer.Config{Method: uprobe.PMU}).Attach(ctx, tg.process)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Detach(ctx)
			fs, err := forksnap.Start(ctx, tg.process.PID, tg.process.BinaryPath, forksnap.Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer fs.Close(ctx)
			if err := contract.SetProbes(ctx, s, []domain.Probe{probe()}); err != nil {
				t.Fatal(err)
			}
			if err := fs.SetFunctions(ctx, []forksnap.Target{{Function: probeFunction, Limit: 1}}); err != nil {
				t.Fatal(err)
			}
			if got := tg.send(t, "web-1"); got != "handled web-1 13" {
				t.Errorf("target answered %q", got)
			}
			select {
			case te := <-s.Events():
				e := eventOf(t, te)
				if e.Extracted["name"] != "web-1" {
					t.Errorf("entry Extracted[name] = %q, want web-1", e.Extracted["name"])
				}
			case <-time.After(contract.WaitTimeout):
				t.Fatal("no eBPF event")
			}
			select {
			case h := <-fs.Hits():
				if h.Child == 0 || h.Err != nil {
					t.Errorf("hit = %+v, want a child", h)
				}
				if h.Child != 0 {
					unix.Kill(h.Child, unix.SIGKILL)
					var st unix.WaitStatus
					unix.Wait4(h.Child, &st, 0, nil)
				}
			case <-time.After(contract.WaitTimeout):
				t.Fatal("no fork snapshot")
			}
		})
	}
}
