// analyze は、tracer の記録（案A、案B、案C）か kube-scheduler のログ（案D）と、kube-apiserver の監査ログから、
// 送信した Deployment の Pod ごとのトレースを組み立てて数を出す。
//
//	analyze -mode a -audit audit-min.jsonl.gz -sent sent-a.tsv -schedlog schedlog-pods.tsv -events events-a.jsonl.gz
//
// -mode none では tracer の記録を使わず、案D（ログ）の関連付けと所要時間だけを出す。
// 名前が .gz で終わるファイルは gzip として読む。-schedlog は、名前が .tsv で終われば extract.sh が抜き出した TSV、
// そうでなければ kube-scheduler のログそのものとして読む。
package main

import (
	"bufio"
	"compress/gzip"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"kaidoku-dev/experiments/scheduler-queue/internal/audit"
	"kaidoku-dev/experiments/scheduler-queue/internal/correlate"
	"kaidoku-dev/experiments/scheduler-queue/internal/event"
	"kaidoku-dev/experiments/scheduler-queue/internal/schedlog"
)

type sent struct{ name, uid string }

func main() {
	mode := flag.String("mode", "", "案（none、a、b、c）")
	auditPath := flag.String("audit", "", "kube-apiserver の監査ログ")
	sentPath := flag.String("sent", "", "送信した Deployment の一覧（名前、UID、resourceVersion の TSV）")
	eventsPath := flag.String("events", "", "tracer の記録（JSON Lines）")
	schedlogPath := flag.String("schedlog", "", "kube-scheduler のログか、抜き出した TSV")
	replicas := flag.Int("replicas", 3, "送信した Deployment の replicas（送信で決まる Pod の数）")
	flag.Parse()

	entries := must(readFile(*auditPath, audit.ReadAll))
	sends := must(readSent(*sentPath))
	sentMap := map[string]string{}
	for _, s := range sends {
		sentMap[s.uid] = s.name
	}
	pods := correlate.Pods(entries, sentMap)
	bindings := correlate.Bindings(entries)
	podsByDep := map[string][]correlate.Pod{}
	for _, p := range pods {
		podsByDep[p.Deployment] = append(podsByDep[p.Deployment], p)
	}
	uids := map[string]bool{}
	for _, p := range pods {
		uids[p.UID] = true
	}
	var ours []audit.Entry
	for _, b := range bindings {
		if uids[b.ReqUID] {
			ours = append(ours, b)
		}
	}

	fmt.Printf("案 %s\n", *mode)
	fmt.Printf("送信した Deployment: %d、Pod: %d、binding の POST（応答 201）: %d\n", len(sends), len(pods), len(ours))
	timings(entries, *mode, sends, podsByDep)
	podTimings(*mode, pods, ours)

	readLog := schedlog.ReadAll
	if strings.HasSuffix(*schedlogPath, ".tsv") {
		readLog = schedlog.ReadTSV
	}
	lines := must(readFile(*schedlogPath, readLog))

	if *mode == "none" {
		res := correlate.ByName(pods, lines, ours)
		fmt.Println()
		fmt.Println("## 案D: kube-scheduler のログの pod=\"namespace/name\" で結ぶ")
		fmt.Printf("ログの行（pod= を持つもの）: %d、送信した Pod のもの以外: %d\n", len(lines), res.Unrelated)
		report(*mode, res.Traces, len(res.UnlinkedBindings), *replicas)
		example(res.Traces, *mode+"s1")
		return
	}

	evs := must(readFile(*eventsPath, event.ReadAll))
	res := correlate.ByUID(pods, evs, ours)
	fmt.Println()
	fmt.Println("## Pod の UID で結ぶ")
	fmt.Printf("tracepoint のイベント: %d、送信した Pod の UID を持たないもの: %d\n", len(evs), len(res.Unrelated))
	counts := map[string]int{}
	for _, ev := range evs {
		counts[ev.Point]++
	}
	fmt.Printf("tracepoint ごとのイベント: %s\n", mapString(counts))
	report(*mode, res.Traces, len(res.UnlinkedBindings), *replicas)
	goroutines(evs, res.Traces)
	independent(evs, res.Traces, lines, len(ours))
	retries(*mode, res.Traces)
	example(res.Traces, *mode+"s1")
}

// group は送信の名前から、順（s）、同時（b）、再試行（r）を返す。
func group(mode, dep string) string {
	rest := strings.TrimPrefix(dep, mode)
	if rest == "" {
		return "?"
	}
	return rest[:1]
}

var groups = []struct{ key, label string }{{"s", "順に送った5回"}, {"b", "同時に送った5回"}, {"r", "再試行の1回"}}

func report(mode string, ts []correlate.Trace, unlinkedBindings, replicas int) {
	complete := map[string]int{}
	total := map[string]int{}
	hits := map[string][]int{}
	nameMismatch, sameStop := 0, 0
	kinds := map[string]int{}
	var deps []string
	depTraces := map[string][]correlate.Trace{}
	for _, t := range ts {
		g := group(mode, t.Pod.Deployment)
		total[g]++
		if t.Complete {
			complete[g]++
		}
		n := 0
		for _, s := range t.Steps {
			if s.Event != nil || s.Line != nil {
				n++
			}
		}
		hits[g] = append(hits[g], n)
		nameMismatch += t.NameMismatch
		sameStop += t.SameStopLinks
		for _, l := range t.Links {
			kinds[l.Kind]++
		}
		if _, ok := depTraces[t.Pod.Deployment]; !ok {
			deps = append(deps, t.Pod.Deployment)
		}
		depTraces[t.Pod.Deployment] = append(depTraces[t.Pod.Deployment], t)
	}
	for _, g := range groups {
		fmt.Printf("受信から binding の POST までがつながった Pod（%s）: %d/%d\n", g.label, complete[g.key], total[g.key])
	}
	fmt.Printf("UID と同じ式の前置きで読んだ名前が Pod と違うステップ（Delve の読み取りの整合）: %d\n", nameMismatch)
	fmt.Printf("関連付けられなかった binding の POST: %d\n", unlinkedBindings)
	fmt.Printf("根拠の種類ごとの関連付けの数: %s\n", mapString(kinds))
	fmt.Printf("前後のステップが同じ回の停止で観測された関連付け: %d\n", sameStop)
	for _, g := range groups {
		h := hits[g.key]
		if len(h) == 0 {
			continue
		}
		sort.Ints(h)
		fmt.Printf("1つの Pod あたりのステップ（tracepoint の到達かログの行）（%s）: 中央値 %d、最小 %d、最大 %d\n", g.label, h[len(h)/2], h[0], h[len(h)-1])
	}

	fmt.Println()
	fmt.Println("### Deployment ごとのトレースの形")
	sort.Strings(deps)
	type tally struct {
		sends, complete, exact, multiStops  int
		seq, byPod, byStop, podSeqs, counts map[string][]string
	}
	tallies := map[string]*tally{}
	for _, dep := range deps {
		g := group(mode, dep)
		tl := tallies[g]
		if tl == nil {
			tl = &tally{seq: map[string][]string{}, byPod: map[string][]string{}, byStop: map[string][]string{}, podSeqs: map[string][]string{}, counts: map[string][]string{}}
			tallies[g] = tl
		}
		sh := correlate.ShapeOf(depTraces[dep], replicas)
		tl.sends++
		if sh.Complete {
			tl.complete++
		}
		if sh.RequiredExact {
			tl.exact++
		}
		tl.seq[sh.Seq] = append(tl.seq[sh.Seq], dep)
		tl.byPod[sh.SeqByPod] = append(tl.byPod[sh.SeqByPod], dep)
		tl.byStop[sh.SeqByStop] = append(tl.byStop[sh.SeqByStop], dep)
		tl.multiStops += correlate.StopsWithSeveralPods(depTraces[dep])
		tl.podSeqs[sh.PodSeqs] = append(tl.podSeqs[sh.PodSeqs], dep)
		tl.counts[sh.Counts] = append(tl.counts[sh.Counts], dep)
	}
	for _, g := range groups {
		tl := tallies[g.key]
		if tl == nil {
			continue
		}
		fmt.Printf("%s: 送信 %d、トレースがそろった送信 %d、要るステップの数が送信で決まる数と一致した送信 %d、2つ以上の Pod のステップを含む Delve の停止 %d\n",
			g.label, tl.sends, tl.complete, tl.exact, tl.multiStops)
		fmt.Printf("  形の種類: 受入条件の定義（種類の並び）%d、種類の並び（Pod を区別）%d、Pod ごとの並びの組（Pod の間の順序を比べない）%d、提案の定義（Pod ごとの種類ごとの数）%d\n",
			len(tl.seq), len(tl.byPod), len(tl.podSeqs), len(tl.counts))
		fmt.Printf("  同じ形になった送信の数の最大: 受入条件の定義 %d/%d、Pod を区別 %d/%d、Pod ごとの並びの組 %d/%d、提案の定義 %d/%d\n",
			maxLen(tl.seq), tl.sends, maxLen(tl.byPod), tl.sends, maxLen(tl.podSeqs), tl.sends, maxLen(tl.counts), tl.sends)
		fmt.Printf("  受入条件の定義の並びを、停止の番号の順に並べ、同じ停止の中を種類の名前の順に並べ直したとき: 形の種類 %d、同じ形になった送信の数の最大 %d/%d\n",
			len(tl.byStop), maxLen(tl.byStop), tl.sends)
	}
	for _, g := range groups[:2] {
		tl := tallies[g.key]
		if tl == nil {
			continue
		}
		fmt.Printf("受入条件の定義の形（%s）:\n", g.label)
		for _, k := range sortedShapes(tl.seq) {
			fmt.Printf("  %s: %s\n", strings.Join(tl.seq[k], ","), k)
		}
		fmt.Printf("提案の定義の形（%s）:\n", g.label)
		for _, k := range sortedShapes(tl.counts) {
			fmt.Printf("  %s: %s\n", strings.Join(tl.counts[k], ","), k)
		}
	}
}

func maxLen(m map[string][]string) int {
	n := 0
	for _, v := range m {
		n = max(n, len(v))
	}
	return n
}

// sortedShapes は形を、その形になった最初の送信の名前の順に並べる。
func sortedShapes(m map[string][]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return m[keys[i]][0] < m[keys[j]][0] })
	return keys
}

// independent は、関連付けに使わなかった観測で関連付けを確かめる。
func independent(evs []event.Event, ts []correlate.Trace, lines []schedlog.Line, bindings int) {
	fmt.Println()
	fmt.Println("### 関連付けに使わなかった観測での確認")
	c := correlate.CompareWithLog(ts, lines)
	fmt.Printf("Pod ごとの試行と binding の POST を送った数が、ログ（名前でまとめたもの）と一致した Pod: %d/%d",
		c.Checked-len(c.Mismatched), c.Checked)
	if len(c.Mismatched) > 0 {
		fmt.Printf("（食い違い: %s）", strings.Join(c.Mismatched, " "))
	}
	fmt.Println()
	// 次の2つは、ステップをほかの Pod に結んでも変わらないので、関連付けの確認ではない。
	fmt.Println()
	fmt.Println("### 参考の値（関連付けの確認ではない）")
	m, n := correlate.ParentCheck(ts)
	fmt.Printf("binding cycle のステップの parentGoid が、その Pod をスケジューリングした goroutine の ID と一致: %d/%d\n", m, n)
	fmt.Printf("UID を使わずに数えた binding cycle の goroutine: %d、送信した Pod の binding の POST: %d\n",
		correlate.BindingCycleGoroutines(evs), bindings)
}

// goroutines は、どの goroutine がどのステップを動かしたかを数える。
func goroutines(evs []event.Event, ts []correlate.Trace) {
	byPoint := map[string]map[int64]bool{}
	for _, ev := range evs {
		if byPoint[ev.Point] == nil {
			byPoint[ev.Point] = map[int64]bool{}
		}
		byPoint[ev.Point][ev.GID] = true
	}
	n := map[string]int{}
	for p, g := range byPoint {
		n[p] = len(g)
	}
	fmt.Printf("tracepoint ごとの goroutine の ID の種類: %s\n", mapString(n))
	gs := correlate.BindingGoroutines(ts)
	fmt.Printf("binding cycle のステップが1つの goroutine にそろった Pod: %d/%d、binding cycle の goroutine の ID の種類: %d\n",
		len(gs.PodsWithOneGoroutine), gs.PodsWithBindingSteps, gs.Distinct)
	gostmt := map[string]int{}
	for _, ev := range evs {
		file := ev.GoStatement
		if i := strings.Index(file, "/kubernetes/"); i >= 0 {
			file = file[i+len("/kubernetes/"):]
		}
		gostmt[ev.Point+" "+file+" "+ev.StartFunc]++
	}
	fmt.Println("tracepoint ごとの goroutine を起こした go 文と最初の関数:")
	keys := sortedKeys(gostmt)
	for _, k := range keys {
		fmt.Printf("  %s: %d\n", k, gostmt[k])
	}
}

func retries(mode string, ts []correlate.Trace) {
	fmt.Println("再試行の Pod:")
	for _, t := range ts {
		if group(mode, t.Pod.Deployment) != "r" {
			continue
		}
		rvs := []string{}
		seen := map[string]bool{}
		attempts := 0
		for _, s := range t.Steps {
			if s.Event == nil {
				continue
			}
			f := correlate.Fields(*s.Event)
			if f.RV != "" && !seen[f.RV] {
				seen[f.RV] = true
				rvs = append(rvs, f.RV)
			}
			if a, err := strconv.Atoi(f.Attempts); err == nil && a > attempts {
				attempts = a
			}
		}
		fmt.Printf("  %s つながった=%v 観測した resourceVersion=%s Attempts の最大=%d 取り出しごとの置き換わり=%v\n    %s\n",
			t.Pod.Name, t.Complete, strings.Join(rvs, ","), attempts, t.UpdatesMerged, correlate.Shape(t))
	}
}

func example(ts []correlate.Trace, dep string) {
	for _, t := range ts {
		if t.Pod.Deployment != dep {
			continue
		}
		fmt.Printf("\n例: %s の Pod %s（UID %s）\n", dep, t.Pod.Name, t.Pod.UID)
		for _, l := range t.Links {
			fmt.Printf("  %s -> %s  %s  %s\n", label(t.Steps[l.From]), label(t.Steps[l.To]), l.Kind, l.Value)
		}
		return
	}
}

func label(s correlate.Step) string {
	switch {
	case s.Event != nil:
		return fmt.Sprintf("%d %s(g%d)", s.Event.Seq, s.Label, s.Event.GID)
	case s.Line != nil:
		return fmt.Sprintf("L%d %s %q", s.Line.No, s.Line.Source, s.Label)
	}
	return s.Label
}

func timings(entries []audit.Entry, mode string, sends []sent, podsByDep map[string][]correlate.Pod) {
	byGroup := map[string][]time.Duration{}
	for _, s := range sends {
		d, ok := correlate.SendToLastBinding(entries, s.uid, podsByDep[s.name])
		if !ok {
			fmt.Printf("所要時間を測れなかった送信: %s\n", s.name)
			continue
		}
		g := group(mode, s.name)
		byGroup[g] = append(byGroup[g], d)
	}
	for _, g := range groups[:2] {
		ds := byGroup[g.key]
		if len(ds) == 0 {
			continue
		}
		var strs []string
		for _, d := range ds {
			strs = append(strs, ms(d))
		}
		sorted := append([]time.Duration(nil), ds...)
		sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
		fmt.Printf("Deployment の POST の受信から3つ目の binding の POST の応答まで（%s）: 中央値 %s（%s）\n",
			g.label, ms(sorted[len(sorted)/2]), strings.Join(strs, " "))
	}
}

// podTimings は、Pod ごとに Pod の POST の応答から binding の POST の受信までを測る。
// kube-apiserver が binding の POST にかけた時間を含まないので、kube-scheduler の中の時間に近い。
func podTimings(mode string, pods []correlate.Pod, bindings []audit.Entry) {
	byGroup := map[string][]time.Duration{}
	for _, p := range pods {
		if d, ok := correlate.PodToBinding(p, bindings); ok {
			g := group(mode, p.Deployment)
			byGroup[g] = append(byGroup[g], d)
		}
	}
	for _, g := range groups[:2] {
		ds := byGroup[g.key]
		if len(ds) == 0 {
			continue
		}
		sort.Slice(ds, func(i, j int) bool { return ds[i] < ds[j] })
		fmt.Printf("Pod の POST の応答から binding の POST の受信まで（%s、Pod %d）: 中央値 %s、最小 %s、最大 %s\n",
			g.label, len(ds), ms(ds[len(ds)/2]), ms(ds[0]), ms(ds[len(ds)-1]))
	}
}

func ms(d time.Duration) string { return fmt.Sprintf("%.1f ms", float64(d.Microseconds())/1000) }

func mapString(m map[string]int) string {
	var parts []string
	for _, k := range sortedKeys(m) {
		parts = append(parts, fmt.Sprintf("%s=%d", k, m[k]))
	}
	return strings.Join(parts, " ")
}

func sortedKeys(m map[string]int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func readSent(path string) ([]sent, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []sent
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		cols := strings.Split(sc.Text(), "\t")
		if len(cols) < 2 {
			continue
		}
		out = append(out, sent{name: cols[0], uid: cols[1]})
	}
	return out, sc.Err()
}

func readFile[T any](path string, read func(io.Reader) (T, error)) (T, error) {
	var zero T
	f, err := os.Open(path)
	if err != nil {
		return zero, err
	}
	defer f.Close()
	if !strings.HasSuffix(path, ".gz") {
		return read(f)
	}
	z, err := gzip.NewReader(f)
	if err != nil {
		return zero, err
	}
	defer z.Close()
	return read(z)
}

func must[T any](v T, err error) T {
	if err != nil {
		log.Fatal(err)
	}
	return v
}
