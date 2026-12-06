// analyze は、tracer の記録（案A、案B、案C）か kube-scheduler のログ（案D）と、kube-apiserver の監査ログから、
// 送信した Deployment の Pod ごとのトレースを組み立てて数を出す。
//
//	analyze -mode a -audit audit.log -sent sent-a.tsv -schedlog kube-scheduler.log -events events-a.jsonl
//
// -mode none では tracer の記録を使わず、案D（ログ）の関連付けと所要時間だけを出す。
package main

import (
	"bufio"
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
	schedlogPath := flag.String("schedlog", "", "kube-scheduler のログ")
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

	if *mode == "none" {
		lines := must(readFile(*schedlogPath, schedlog.ReadAll))
		res := correlate.ByName(pods, lines, ours)
		fmt.Println()
		fmt.Println("## 案D: kube-scheduler のログの pod=\"namespace/name\" で結ぶ")
		fmt.Printf("ログの行（pod= を持つもの）: %d、送信した Pod のもの以外: %d\n", len(lines), res.Unrelated)
		report(*mode, res.Traces, len(res.UnlinkedBindings))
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
	report(*mode, res.Traces, len(res.UnlinkedBindings))
	goroutines(evs, res.Traces)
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

func report(mode string, ts []correlate.Trace, unlinkedBindings int) {
	complete := map[string]int{}
	total := map[string]int{}
	hits := map[string][]int{}
	mis, sameStop := 0, 0
	kinds := map[string]int{}
	shapes := map[string]map[string]bool{}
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
		mis += t.Misattributed
		sameStop += t.SameStopLinks
		for _, l := range t.Links {
			kinds[l.Kind]++
		}
		depTraces[t.Pod.Deployment] = append(depTraces[t.Pod.Deployment], t)
	}
	for dep, dts := range depTraces {
		g := group(mode, dep)
		if shapes[g] == nil {
			shapes[g] = map[string]bool{}
		}
		shapes[g][correlate.DeploymentShape(dts)] = true
	}
	for _, g := range groups {
		fmt.Printf("受信から binding の POST までがつながった Pod（%s）: %d/%d\n", g.label, complete[g.key], total[g.key])
	}
	fmt.Printf("誤って関連付けたステップ（名前が Pod と違う）: %d\n", mis)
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
	for _, g := range groups {
		if len(shapes[g.key]) > 0 {
			fmt.Printf("Deployment ごとのトレースの形の種類（%s）: %d\n", g.label, len(shapes[g.key]))
		}
	}
	for _, g := range groups[:2] {
		for s := range shapes[g.key] {
			fmt.Printf("形（%s）:\n  %s\n", g.label, strings.ReplaceAll(s, "\n", "\n  "))
		}
	}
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
	return read(f)
}

func must[T any](v T, err error) T {
	if err != nil {
		log.Fatal(err)
	}
	return v
}
