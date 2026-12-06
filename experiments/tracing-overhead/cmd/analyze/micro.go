package main

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
)

// micro は micro.sh の micro.tsv から、条件ごとの1回の呼び出しの時間の中央値と、
// 1回の命中あたりの増え（追跡なしとの差を、1回の呼び出しの命中回数2で割った値）を表示する。
func micro(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	type row struct {
		ns   []float64
		hits []string
		n    string
	}
	rows := map[string]*row{}
	var order []string
	for i, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if i == 0 {
			continue
		}
		f := strings.Split(l, "\t")
		if len(f) != 5 {
			return fmt.Errorf("line %d: %d fields", i+1, len(f))
		}
		v, err := strconv.ParseFloat(f[3], 64)
		if err != nil {
			return fmt.Errorf("line %d: %w", i+1, err)
		}
		r, ok := rows[f[0]]
		if !ok {
			r = &row{n: f[2]}
			rows[f[0]] = r
			order = append(order, f[0])
		}
		r.ns = append(r.ns, v)
		r.hits = append(r.hits, f[4])
	}
	base, ok := rows["none"]
	if !ok {
		return fmt.Errorf("no none rows")
	}
	baseMed := median(base.ns)
	fmt.Println("| 条件 | 呼び出しの回数 | 1回の呼び出しの時間の中央値 (ns) | 最小〜最大 (ns) | 1回の命中あたりの増え (ns) | 命中回数 |")
	fmt.Println("| --- | --- | --- | --- | --- | --- |")
	for _, c := range order {
		r := rows[c]
		med := median(r.ns)
		lo, hi := minMax(r.ns)
		per := "-"
		if c != "none" {
			per = fmt.Sprintf("%.0f", (med-baseMed)/2)
		}
		fmt.Printf("| %s | %s | %.1f | %.1f〜%.1f | %s | %s |\n", c, r.n, med, lo, hi, per, strings.Join(r.hits, ", "))
	}
	return nil
}

func median(v []float64) float64 {
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	n := len(s)
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}

func minMax(v []float64) (float64, float64) {
	lo, hi := v[0], v[0]
	for _, x := range v {
		lo = min(lo, x)
		hi = max(hi, x)
	}
	return lo, hi
}
