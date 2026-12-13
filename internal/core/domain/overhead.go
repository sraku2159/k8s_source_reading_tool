package domain

import (
	"math"
	"slices"
	"time"
)

// Overhead は追跡の負荷の計測値（#396）。追跡なしと追跡ありで同じ形のオブジェクトを1つずつ送り、それぞれ処理が
// 落ち着くまでの時間を測った組を Runs に並べる。WithTracing と WithoutTracing は、それぞれの側の値の中央値。
// 1回ずつの値は毎回の処理の揺れで大きくばらつくので、差の読み方は GapSummary が決める。
type Overhead struct {
	WithTracing    time.Duration
	WithoutTracing time.Duration
	Runs           []OverheadRun
}

// OverheadRun は、追跡なしと追跡ありを1回ずつ測った1組。
type OverheadRun struct {
	WithTracing    time.Duration
	WithoutTracing time.Duration
}

// Gap は、この組の追跡ありとなしの差（あり − なし）。
func (r OverheadRun) Gap() time.Duration { return r.WithTracing - r.WithoutTracing }

// NewOverhead は、測った組から計測値を作る。両側の値は組の中央値にする。runs はコピーして持つ。
func NewOverhead(runs []OverheadRun) Overhead {
	side := func(f func(OverheadRun) time.Duration) time.Duration {
		return quantile(sortedDurations(runs, f), 0.5)
	}
	return Overhead{
		WithTracing:    side(func(r OverheadRun) time.Duration { return r.WithTracing }),
		WithoutTracing: side(func(r OverheadRun) time.Duration { return r.WithoutTracing }),
		Runs:           slices.Clone(runs),
	}
}

// GapSummary は、組ごとの差（あり − なし）の読み方。
type GapSummary struct {
	// Median は組ごとの差の中央値。
	Median time.Duration
	// Q1 と Q3 は組ごとの差の 25% 点と 75% 点（真ん中の半分の組の差がこの間に入る）。毎回の差がどれくらい
	// ばらつくかを表す。点の間は線形に補う。
	Q1, Q3 time.Duration
	// MedianLow と MedianHigh は、差の本当の中央値が 95% 以上の確率で入る幅。並べた差の順位から決める
	// （分布の形を仮定せず、乱数を使わないので、同じ組からは毎回同じ幅になる）。組が少なくて決まらない
	// ときは HasMedianRange が false。
	MedianLow, MedianHigh time.Duration
	HasMedianRange        bool
}

// GapSummary は、組ごとの差を読む。組がないときは false を返す。
func (o Overhead) GapSummary() (GapSummary, bool) {
	gaps := sortedDurations(o.Runs, OverheadRun.Gap)
	if len(gaps) == 0 {
		return GapSummary{}, false
	}
	s := GapSummary{Median: quantile(gaps, 0.5), Q1: quantile(gaps, 0.25), Q3: quantile(gaps, 0.75)}
	if k, ok := medianRangeRank(len(gaps)); ok {
		s.MedianLow, s.MedianHigh, s.HasMedianRange = gaps[k-1], gaps[len(gaps)-k], true
	}
	return s, true
}

func sortedDurations(runs []OverheadRun, f func(OverheadRun) time.Duration) []time.Duration {
	ds := make([]time.Duration, len(runs))
	for i, r := range runs {
		ds[i] = f(r)
	}
	slices.Sort(ds)
	return ds
}

// quantile は、並べた値の p 点（0 ≤ p ≤ 1）を、隣の値の間を線形に補って返す。空なら 0。
func quantile(sorted []time.Duration, p float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	h := float64(len(sorted)-1) * p
	lo := int(math.Floor(h))
	if lo >= len(sorted)-1 {
		return sorted[len(sorted)-1]
	}
	frac := h - float64(lo)
	return sorted[lo] + time.Duration(math.Round(frac*float64(sorted[lo+1]-sorted[lo])))
}

// medianRangeRank は、n 個の値の中央値が 95% 以上の確率で入る幅を、小さい方から k 番目と大きい方から k 番目の
// 値で表すときの k を返す。二項分布 B(n, 1/2) で、両端の外に出る確率 2·P(X ≤ k−1) が 5% 以下になる最大の k。
// n が 6 未満では決まらない。
func medianRangeRank(n int) (int, bool) {
	p := math.Pow(0.5, float64(n)) // P(X = 0)
	cdf, k := 0.0, 0
	for i := 0; i < n; i++ {
		cdf += p
		if 2*cdf > 0.05 {
			break
		}
		k = i + 1
		p = p * float64(n-i) / float64(i+1)
	}
	return k, k > 0
}
