package domain_test

import (
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func ms(n float64) time.Duration { return time.Duration(n * float64(time.Millisecond)) }

// runs は、なしの側を 10ms にそろえ、ありの側を gaps だけ長くした組を作る。
func runs(gaps ...float64) []domain.OverheadRun {
	rs := make([]domain.OverheadRun, len(gaps))
	for i, g := range gaps {
		rs[i] = domain.OverheadRun{WithTracing: ms(10 + g), WithoutTracing: ms(10)}
	}
	return rs
}

// TestNewOverheadTakesMediansOfEachSide は、両側の値をそれぞれの中央値にし、組はコピーして持つことを確かめる。
func TestNewOverheadTakesMediansOfEachSide(t *testing.T) {
	in := []domain.OverheadRun{
		{WithTracing: ms(30), WithoutTracing: ms(12)},
		{WithTracing: ms(20), WithoutTracing: ms(10)},
		{WithTracing: ms(25), WithoutTracing: ms(20)},
		{WithTracing: ms(40), WithoutTracing: ms(11)},
	}
	o := domain.NewOverhead(in)
	if o.WithTracing != ms(27.5) || o.WithoutTracing != ms(11.5) {
		t.Errorf("中央値 = (%v, %v), want (27.5ms, 11.5ms)", o.WithTracing, o.WithoutTracing)
	}
	in[0].WithTracing = 0
	if o.Runs[0].WithTracing != ms(30) {
		t.Errorf("渡した組を書き換えると Runs も変わった: %v", o.Runs[0])
	}
}

// TestNewOverheadWithoutRuns は、組がないときは値が 0 で、差は読めないことを確かめる。
func TestNewOverheadWithoutRuns(t *testing.T) {
	o := domain.NewOverhead(nil)
	if o.WithTracing != 0 || o.WithoutTracing != 0 || o.Runs != nil {
		t.Errorf("NewOverhead(nil) = %+v", o)
	}
	if _, ok := o.GapSummary(); ok {
		t.Error("組がないのに GapSummary が読めた")
	}
}

// TestGapSummary は、組ごとの差の中央値、25%・75% 点、中央値の 95% の幅を確かめる。15組なら幅は小さい方から
// 4番目と大きい方から4番目（両端の外に出る確率は 2·P(B(15,1/2) ≤ 3) ≈ 3.5%）。
func TestGapSummary(t *testing.T) {
	// 並べると -9 -7 -6 -3 -1 -1 0 0 0 4 5 7 10 11 34（順番を崩して渡す）。
	o := domain.NewOverhead(runs(34, -9, 0, 5, -7, 11, -1, 0, 4, -6, 10, -3, 7, -1, 0))
	got, ok := o.GapSummary()
	if !ok {
		t.Fatal("GapSummary が読めない")
	}
	want := domain.GapSummary{
		Median: 0, Q1: ms(-2), Q3: ms(6),
		MedianLow: ms(-3), MedianHigh: ms(7), HasMedianRange: true,
	}
	if got != want {
		t.Errorf("GapSummary = %+v, want %+v", got, want)
	}
}

// TestGapSummaryMedianRangeNeedsSixRuns は、5組以下では中央値の 95% の幅が決まらず、6組で最小と最大になることを
// 確かめる（6組で両端の外に出る確率は 2/64 ≈ 3.1%）。
func TestGapSummaryMedianRangeNeedsSixRuns(t *testing.T) {
	five, _ := domain.NewOverhead(runs(1, 2, 3, 4, 5)).GapSummary()
	if five.HasMedianRange {
		t.Errorf("5組で幅が決まった: %+v", five)
	}
	six, _ := domain.NewOverhead(runs(6, 1, 2, 3, 4, 5)).GapSummary()
	if !six.HasMedianRange || six.MedianLow != ms(1) || six.MedianHigh != ms(6) {
		t.Errorf("6組の幅 = %+v, want 1ms..6ms", six)
	}
}

// TestGapSummaryOneRun は、1組でも中央値と点は読め、点はすべてその組の差になることを確かめる。
func TestGapSummaryOneRun(t *testing.T) {
	got, ok := domain.NewOverhead(runs(3)).GapSummary()
	if !ok || got.Median != ms(3) || got.Q1 != ms(3) || got.Q3 != ms(3) || got.HasMedianRange {
		t.Errorf("1組の GapSummary = %+v, %v", got, ok)
	}
}
