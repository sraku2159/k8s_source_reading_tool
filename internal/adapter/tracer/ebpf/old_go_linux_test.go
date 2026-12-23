//go:build linux

package ebpf_test

import (
	"context"
	"io"
	"maps"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	tracer "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/testtarget"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 古い Go でビルドしたプログラムでも、引数、ローカル変数、戻り値を記録できる。
//
//	sudo -E env "PATH=$PATH" KAIDOKU_BINFO_GO_VERSIONS=go1.8.7,go1.9.7,go1.10.8,go1.12.17,go1.16.15,go1.17.13,go1.18.10 go test -count=1 -run TestOldGoValues ./internal/adapter/tracer/ebpf/
func TestOldGoValues(t *testing.T) {
	requireEBPF(t)
	for _, tc := range testtarget.Toolchains() {
		t.Run("go="+tc, func(t *testing.T) { oldGoValues(t, testtarget.OldGo(t, tc, runtime.GOARCH)) })
	}
}

func oldGoValues(t *testing.T, bin string) {
	cmd := exec.Command(bin)
	stdin, err := cmd.StdinPipe()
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
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	s, err := tracer.NewTracer(tracer.Config{}).Attach(ctx, domain.Process{Component: "oldgo", PID: cmd.Process.Pid, BinaryPath: bin})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Detach(context.Background()) })
	probe := domain.Probe{ID: "entry", Component: "oldgo", Function: "main.sync", Detail: domain.DetailStep}
	// 埋め込みのフィールドは短い名前で、interface の中身は型を確かめて読む。
	probe.Extract = []domain.Extraction{{Name: "uid", Expr: "p.meta.UID"}, {Name: "objUID", Expr: "obj.(*main.pod).meta.UID"}}
	line, ret := probe, probe
	line.ID, line.File, line.Line = "line", strings.Replace(targetFile, "/target/", "/oldgo/", 1), testtarget.OldGoLine(t)
	ret.ID, ret.Return = "return", true
	// 観測した行で宣言する doubled には、まだ値がない。
	declare := line
	declare.ID, declare.Line = "declare", testtarget.OldGoDeclareLine(t)
	if err := contract.SetProbes(ctx, s, []domain.Probe{probe, declare, line, ret}); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(stdin, "default/web\n"); err != nil {
		t.Fatal(err)
	}
	args := map[string]string{
		"key": `"default/web"`,
		"p":   "*main.pod {meta: main.meta {...}, Name: (string len 3, not read), Replicas: 3, Hook: nil}",
		"obj": "interface {}(*main.pod) *main.pod {meta: main.meta {...}, Name: (string len 3, not read), Replicas: 5, Hook: nil}",
	}
	body := map[string]string{"doubled": "6", "total": "17", "err": "nil"}
	points := []domain.ProbePoint{domain.ProbeEntry, domain.ProbeLine, domain.ProbeLine, domain.ProbeReturn}
	for i, want := range []map[string]string{args, args, merge(args, body), merge(args, body)} {
		select {
		case te := <-s.Events():
			e := eventOf(t, te)
			if want := map[string]string{"uid": "u-1", "objUID": "u-2"}; !maps.Equal(e.Extracted, want) {
				t.Errorf("event %q: extracted %v, want %v", e.Probe, e.Extracted, want)
			}
			if got := e.Values[0].Point; got != points[i] {
				t.Errorf("event %q: point %q, want %q", e.Probe, got, points[i])
			}
			for _, name := range []string{"total", "doubled"} {
				if v, ok := value(e, name); ok && i == 0 || ok && name == "doubled" && i == 1 {
					t.Errorf("event %q: %s = %q, want no value before it is assigned", e.Probe, name, v.Text)
				}
			}
			for _, v := range slices.Concat(e.Values[0].Args, e.Values[0].Locals) {
				if v.Doubt != "" {
					t.Errorf("event %q: %s is doubtful (%s)", e.Probe, v.Name, v.Doubt)
				}
			}
			for name, text := range want {
				if v, ok := value(e, name); !ok || v.Text != text {
					t.Errorf("event %q: %s = %q (found %v, unreadable %q), want %q", e.Probe, name, v.Text, ok, v.Unreadable, text)
				}
			}
		case <-time.After(contract.WaitTimeout):
			t.Fatal("no event")
		}
	}
}

func merge(ms ...map[string]string) map[string]string {
	out := map[string]string{}
	for _, m := range ms {
		maps.Copy(out, m)
	}
	return out
}
