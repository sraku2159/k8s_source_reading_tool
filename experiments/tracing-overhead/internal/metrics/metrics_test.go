package metrics

import (
	"math"
	"strings"
	"testing"
)

func TestCPUPercentFromProcLines(t *testing.T) {
	in := strings.Join([]string{
		"measure_start 2026-12-06T10:00:00.000000000Z kube-apiserver 100 1000 500 200000 210000",
		"measure_start 2026-12-06T10:00:00.000000000Z dlv - - - - -",
		"measure_end 2026-12-06T10:00:10.000000000Z kube-apiserver 100 1300 700 250000 260000",
		// 起動し直したプロセスは比べない。
		"measure_start 2026-12-06T10:00:00.000000000Z kube-scheduler 200 10 10 1 1",
		"measure_end 2026-12-06T10:00:10.000000000Z kube-scheduler 201 20 20 1 1",
	}, "\n")
	p, err := ParseProc(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := p["measure_start"]["dlv"]; ok {
		t.Error("line without pid should be skipped")
	}
	// 10秒で 500 ticks（CLK_TCK=100 で5秒）= 50%
	pct, ok := CPUPercent(p["measure_start"]["kube-apiserver"], p["measure_end"]["kube-apiserver"], 100)
	if !ok || math.Abs(pct-50) > 1e-9 {
		t.Errorf("cpu = %v %v, want 50", pct, ok)
	}
	if p["measure_end"]["kube-apiserver"].HWMKB != 260000 {
		t.Errorf("hwm = %d", p["measure_end"]["kube-apiserver"].HWMKB)
	}
	if _, ok := CPUPercent(p["measure_start"]["kube-scheduler"], p["measure_end"]["kube-scheduler"], 100); ok {
		t.Error("pid changed: should not compute cpu")
	}
}

func TestSnapshotDelta(t *testing.T) {
	in := "measure_start\t2026-12-06T10:00:00Z\tkube-apiserver\thits\t100\n" +
		"measure_start\t2026-12-06T10:00:00Z\tall\thits\t150\n" +
		"measure_end\t2026-12-06T10:01:00Z\tkube-apiserver\thits\t400\n" +
		"measure_end\t2026-12-06T10:01:00Z\tall\thits\t1150\n"
	s, err := ParseSnapshots(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	d, secs, ok := Delta(s, "measure_start", "measure_end", "all/hits")
	if !ok || d != 1000 || secs != 60 {
		t.Errorf("delta = %d %v %v", d, secs, ok)
	}
	if _, _, ok := Delta(s, "idle_start", "measure_end", "all/hits"); ok {
		t.Error("missing label should not be ok")
	}
}
