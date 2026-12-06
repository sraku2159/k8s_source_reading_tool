// analyze は、results/<実行>/<条件>/ の記録から、送信から binding までの時間、命中回数、
// CPU とメモリを求める。
//
//	analyze extract -audit kube-apiserver-audit.log -out audit.tsv   監査ログから必要な項目だけを抜き出す
//	analyze summarize <条件のディレクトリ>                            1つの条件の要約を表示する
//	analyze table -baseline <基準のディレクトリ> <条件のディレクトリ>...  条件を表にする（Markdown）
//
// summarize と table は results/ に残したファイル（audit.tsv、sent.txt、proc.txt、snapshots.tsv、
// meta.txt）だけを読むので、マシンがなくても作り直せる。
package main

import (
	"bufio"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"kaidoku-dev/experiments/tracing-overhead/internal/latency"
	"kaidoku-dev/experiments/tracing-overhead/internal/metrics"
)

const (
	namespace = "to"
	pods      = 3
)

// 記録するプロセスの名前（proc.txt の3列目）。
var procNames = []string{
	"etcd", "kube-apiserver", "kube-controller-manager", "kube-scheduler",
	"dlv-kube-apiserver", "dlv-kube-controller-manager", "dlv-kube-scheduler", "dlvtrace", "ebpftrace",
}

func main() {
	log.SetFlags(0)
	if len(os.Args) < 2 {
		log.Fatal("usage: analyze extract|summarize|table ...")
	}
	switch os.Args[1] {
	case "extract":
		fs := flag.NewFlagSet("extract", flag.ExitOnError)
		audit := fs.String("audit", "", "監査ログ")
		out := fs.String("out", "audit.tsv", "書き出すファイル")
		fs.Parse(os.Args[2:])
		if err := extract(*audit, *out); err != nil {
			log.Fatal(err)
		}
	case "summarize":
		for _, dir := range os.Args[2:] {
			c, err := load(dir)
			if err != nil {
				log.Fatal(err)
			}
			c.print(os.Stdout)
		}
	case "table":
		fs := flag.NewFlagSet("table", flag.ExitOnError)
		base := fs.String("baseline", "", "追跡なしの条件のディレクトリ（1回の命中あたりの時間に使う）")
		fs.Parse(os.Args[2:])
		if err := table(*base, fs.Args()); err != nil {
			log.Fatal(err)
		}
	case "micro":
		if len(os.Args) != 3 {
			log.Fatal("usage: analyze micro <micro.tsv>")
		}
		if err := micro(os.Args[2]); err != nil {
			log.Fatal(err)
		}
	default:
		log.Fatalf("unknown command %q", os.Args[1])
	}
}

func extract(auditPath, out string) error {
	f, err := os.Open(auditPath)
	if err != nil {
		return err
	}
	defer f.Close()
	evs, err := latency.ParseAudit(f)
	if err != nil {
		return err
	}
	w, err := os.Create(out)
	if err != nil {
		return err
	}
	if err := latency.WriteTSV(w, evs); err != nil {
		return err
	}
	return w.Close()
}

// condition は1つの条件の記録と、そこから求めた値。
type condition struct {
	dir      string
	meta     map[string]string
	measured []string
	timeouts []string
	samples  []latency.Sample
	stats    latency.Stats
	procs    metrics.Procs
	snaps    map[string]metrics.Snapshot
	clkTck   int
}

func readLines(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if s := strings.TrimSpace(sc.Text()); s != "" {
			out = append(out, s)
		}
	}
	return out, sc.Err()
}

func load(dir string) (*condition, error) {
	c := &condition{dir: dir, meta: map[string]string{}}
	metaLines, err := readLines(filepath.Join(dir, "meta.txt"))
	if err != nil {
		return nil, err
	}
	for _, l := range metaLines {
		k, v, _ := strings.Cut(l, " ")
		c.meta[k] = strings.TrimSpace(v)
	}
	c.clkTck, _ = strconv.Atoi(c.meta["clk_tck"])
	sent, err := readLines(filepath.Join(dir, "sent.txt"))
	if err != nil {
		return nil, err
	}
	for _, l := range sent {
		kind, name, _ := strings.Cut(l, " ")
		switch kind {
		case "measure":
			c.measured = append(c.measured, name)
		case "timeout":
			c.timeouts = append(c.timeouts, name)
		}
	}
	af, err := os.Open(filepath.Join(dir, "audit.tsv"))
	if err != nil {
		return nil, err
	}
	defer af.Close()
	evs, err := latency.ReadTSV(af)
	if err != nil {
		return nil, err
	}
	c.samples = latency.Samples(evs, namespace, c.measured, pods)
	c.stats = latency.Summarize(c.samples)
	pf, err := os.Open(filepath.Join(dir, "proc.txt"))
	if err != nil {
		return nil, err
	}
	defer pf.Close()
	if c.procs, err = metrics.ParseProc(pf); err != nil {
		return nil, err
	}
	c.snaps = map[string]metrics.Snapshot{}
	if sf, err := os.Open(filepath.Join(dir, "snapshots.tsv")); err == nil {
		defer sf.Close()
		if c.snaps, err = metrics.ParseSnapshots(sf); err != nil {
			return nil, err
		}
	}
	return c, nil
}

func ms(d time.Duration) string { return fmt.Sprintf("%.1f", float64(d)/float64(time.Millisecond)) }

// hitsPerSend は、計測のあいだ（measure_start から measure_end）の命中回数を送信の数で割った値。
// 送信と関係なく呼ばれる分（リースの更新など）も含む。
func (c *condition) hitsPerSend() (float64, bool) {
	d, _, ok := metrics.Delta(c.snaps, "measure_start", "measure_end", "all/hits")
	if !ok || c.stats.N == 0 {
		return 0, false
	}
	return float64(d) / float64(len(c.measured)), true
}

func (c *condition) idleHitsPerSec() (float64, bool) {
	d, secs, ok := metrics.Delta(c.snaps, "idle_start", "idle_end", "all/hits")
	if !ok || secs == 0 {
		return 0, false
	}
	return float64(d) / secs, true
}

func (c *condition) cpu(name, from, to string) (float64, bool) {
	a, okA := c.procs[from][name]
	b, okB := c.procs[to][name]
	if !okA || !okB {
		return 0, false
	}
	return metrics.CPUPercent(a, b, c.clkTck)
}

func (c *condition) print(w *os.File) {
	fmt.Fprintf(w, "# %s\n", c.dir)
	for _, k := range sortedKeys(c.meta) {
		fmt.Fprintf(w, "meta %s %s\n", k, c.meta[k])
	}
	fmt.Fprintf(w, "sends measured=%d complete=%d timeouts=%d\n", len(c.measured), c.stats.N, len(c.timeouts))
	fmt.Fprintf(w, "duration_ms median=%s p95=%s min=%s max=%s\n", ms(c.stats.Median), ms(c.stats.P95), ms(c.stats.Min), ms(c.stats.Max))
	var ds []string
	for _, s := range c.samples {
		if s.Complete {
			ds = append(ds, ms(s.Duration()))
		} else {
			ds = append(ds, fmt.Sprintf("incomplete(%d)", s.Bindings))
		}
	}
	fmt.Fprintf(w, "duration_ms each=%s\n", strings.Join(ds, ","))
	if h, ok := c.hitsPerSend(); ok {
		fmt.Fprintf(w, "hits per_send=%.0f\n", h)
	}
	for _, p := range []string{"kube-apiserver", "kube-controller-manager", "kube-scheduler"} {
		if d, _, ok := metrics.Delta(c.snaps, "measure_start", "measure_end", p+"/hits"); ok {
			fmt.Fprintf(w, "hits %s measure=%d per_send=%.0f\n", p, d, float64(d)/float64(len(c.measured)))
		}
	}
	if h, ok := c.idleHitsPerSec(); ok {
		fmt.Fprintf(w, "hits idle_per_sec=%.1f\n", h)
	}
	for _, k := range []string{"lost", "received", "bpf_run_cnt", "bpf_run_time_ns", "bpf_recursion_misses"} {
		if d, _, ok := metrics.Delta(c.snaps, "measure_start", "measure_end", "all/"+k); ok {
			fmt.Fprintf(w, "ebpf measure %s=%d\n", k, d)
		}
	}
	if n, _, ok := metrics.Delta(c.snaps, "measure_start", "measure_end", "all/bpf_run_cnt"); ok && n > 0 {
		t, _, _ := metrics.Delta(c.snaps, "measure_start", "measure_end", "all/bpf_run_time_ns")
		fmt.Fprintf(w, "ebpf measure ns_per_run=%.0f\n", float64(t)/float64(n))
	}
	for _, p := range procNames {
		end, ok := c.procs["measure_end"][p]
		if !ok {
			continue
		}
		line := fmt.Sprintf("proc %s", p)
		if v, ok := c.cpu(p, "idle_start", "idle_end"); ok {
			line += fmt.Sprintf(" cpu_idle_pct=%.1f", v)
		}
		if v, ok := c.cpu(p, "measure_start", "measure_end"); ok {
			line += fmt.Sprintf(" cpu_measure_pct=%.1f", v)
		}
		line += fmt.Sprintf(" rss_mb=%.0f hwm_mb=%.0f", float64(end.RSSKB)/1024, float64(end.HWMKB)/1024)
		fmt.Fprintln(w, line)
	}
	fmt.Fprintln(w)
}

func sortedKeys(m map[string]string) []string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

func table(baseDir string, dirs []string) error {
	var base *condition
	if baseDir != "" {
		var err error
		if base, err = load(baseDir); err != nil {
			return err
		}
	}
	fmt.Println("| 条件 | 関数の数 | 完了した送信 | 中央値 (ms) | 95パーセンタイル (ms) | 最小〜最大 (ms) | 命中回数（1回の送信） | 1回の命中あたりの増え (µs) | CPU % (apiserver / kcm / scheduler / 追跡の側) | VmHWM MB (apiserver / kcm / scheduler / 追跡の側) | リース | 記録 |")
	fmt.Println("| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |")
	for _, d := range dirs {
		c, err := load(d)
		if err != nil {
			return err
		}
		hits := "-"
		perHit := "-"
		if h, ok := c.hitsPerSend(); ok {
			hits = fmt.Sprintf("%.0f", h)
			if base != nil && h > 0 && c.stats.N > 0 {
				perHit = fmt.Sprintf("%.0f", float64(c.stats.Median-base.stats.Median)/float64(time.Microsecond)/h)
			}
		}
		var cpus, hwms []string
		for _, p := range []string{"kube-apiserver", "kube-controller-manager", "kube-scheduler"} {
			cpus = append(cpus, pct(c.cpu(p, "measure_start", "measure_end")))
			hwms = append(hwms, mb(c.procs["measure_end"][p].HWMKB))
		}
		cpus = append(cpus, tracerCPU(c))
		hwms = append(hwms, tracerHWM(c))
		fmt.Printf("| %s | %s | %d / %d | %s | %s | %s〜%s | %s | %s | %s | %s | %s | `%s` |\n",
			c.meta["condition"], c.meta["funcs"], c.stats.N, len(c.measured), ms(c.stats.Median), ms(c.stats.P95),
			ms(c.stats.Min), ms(c.stats.Max), hits, perHit, strings.Join(cpus, " / "), strings.Join(hwms, " / "),
			c.meta["lease"], d)
	}
	return nil
}

func pct(v float64, ok bool) string {
	if !ok {
		return "-"
	}
	return fmt.Sprintf("%.0f", v)
}

func mb(kb uint64) string {
	if kb == 0 {
		return "-"
	}
	return fmt.Sprintf("%.0f", float64(kb)/1024)
}

// tracerCPU は追跡の側のプロセス（案A では3つの dlv と dlvtrace、案C では ebpftrace）の CPU の合計。
func tracerCPU(c *condition) string {
	var sum float64
	found := false
	for _, p := range procNames[4:] {
		if v, ok := c.cpu(p, "measure_start", "measure_end"); ok {
			sum += v
			found = true
		}
	}
	return pct(sum, found)
}

func tracerHWM(c *condition) string {
	var sum uint64
	for _, p := range procNames[4:] {
		sum += c.procs["measure_end"][p].HWMKB
	}
	return mb(sum)
}
