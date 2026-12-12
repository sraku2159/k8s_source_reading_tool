// analyze は results/<条件>/ の記録から、関連付けの採点、追跡の負荷の値を作る。
//
//	analyze corr  <条件のディレクトリ> keyrev|traceparent|cross   関連付けの採点
//	analyze timing <条件のディレクトリ>                            送信から最後の binding までの時間、CPU、命中回数
//	analyze watchcheck <条件のディレクトリ>                        watch の関連付けを、キーと revision 以外の観測で確かめる
package main

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"kaidoku-dev/experiments/apiserver-etcd-corr/internal/correlate"
	"kaidoku-dev/experiments/apiserver-etcd-corr/internal/event"
)

func readJSONL[T any](path string) []T {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		log.Fatal(err)
	}
	defer f.Close()
	var r interface{ Read([]byte) (int, error) } = f
	if strings.HasSuffix(path, ".gz") {
		g, err := gzip.NewReader(f)
		if err != nil {
			log.Fatal(err)
		}
		r = g
	}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	var out []T
	for sc.Scan() {
		var v T
		if err := json.Unmarshal(sc.Bytes(), &v); err != nil {
			log.Fatal(err)
		}
		out = append(out, v)
	}
	return out
}

func events(dir string) []event.Event {
	return append(readJSONL[event.Event](filepath.Join(dir, "events-apiserver.jsonl.gz")),
		readJSONL[event.Event](filepath.Join(dir, "events-etcd.jsonl.gz"))...)
}

func main() {
	log.SetFlags(0)
	switch os.Args[1] {
	case "corr":
		corr(os.Args[2], os.Args[3])
	case "timing":
		timing(os.Args[2])
	case "watchcheck":
		watchcheck(os.Args[2])
	default:
		log.Fatalf("unknown %s", os.Args[1])
	}
}

func corr(dir, rule string) {
	steps := correlate.Steps(events(dir))
	var links []correlate.Link
	switch rule {
	case "keyrev":
		links = correlate.KeyRev(steps)
	case "traceparent":
		links = correlate.Traceparent(steps)
	case "cross":
		cross(dir, steps)
		return
	}
	for _, set := range []string{"seq", "par"} {
		writes := readJSONL[correlate.Write](filepath.Join(dir, "sent-"+set+".jsonl"))
		fmt.Printf("# %s rule=%s sent=%s (ok/none/bad)\n", filepath.Base(dir), rule, set)
		fmt.Println(strings.Join(correlate.Header, "\t"))
		for _, r := range correlate.Score(writes, steps, links) {
			fmt.Println(strings.Join(correlate.Cells(r), "\t"))
		}
	}
	// 送信と関係のないステップ（リースの更新など）が、送信したキーのステップにつながっていないか
	sent := map[string]bool{}
	for _, set := range []string{"warmup", "seq", "par"} {
		for _, w := range readJSONL[correlate.Write](filepath.Join(dir, "sent-"+set+".jsonl")) {
			sent[w.Key] = true
		}
	}
	byID := map[string]correlate.Step{}
	kinds := map[string]int{}
	for _, s := range steps {
		byID[s.ID] = s
		if s.Key != "" && !sent[s.Key] {
			kinds[s.Kind]++
		}
	}
	cross := 0
	for _, l := range links {
		a, b := byID[l.From], byID[l.To]
		if sent[a.Key] != sent[b.Key] && a.Key != "" && b.Key != "" {
			cross++
		}
	}
	var ks []string
	for k, n := range kinds {
		ks = append(ks, fmt.Sprintf("%s=%d", k, n))
	}
	sort.Strings(ks)
	fmt.Printf("# unrelated steps (key not sent): %s\n# links between sent and unrelated steps: %d\n", strings.Join(ks, " "), cross)
	// 根拠の値の例（UI で見せる「根拠になった値」）
	for i, l := range links {
		if i >= 3 {
			break
		}
		fmt.Printf("# example link: %s %s -> %s %s = %s\n", byID[l.From].Kind, l.From, byID[l.To].Kind, l.To, l.Value)
	}
}

// cross は同じ実行に2つの規則を当て、kube-apiserver の書き込みから etcd の受信へのつながりが一致するかを数える。
// traceparent は OpenTelemetry が作る乱数の ID で、キーと revision とは別の観測である。
func cross(dir string, steps []correlate.Step) {
	kr, tp := map[string]string{}, map[string]string{}
	byID := map[string]correlate.Step{}
	for _, s := range steps {
		byID[s.ID] = s
	}
	for _, l := range correlate.KeyRev(steps) {
		if byID[l.To].Kind == correlate.EtcdRecv {
			kr[l.From] += l.To + " "
		}
	}
	for _, l := range correlate.Traceparent(steps) {
		tp[l.From] += l.To + " "
	}
	var agree, differ, onlyKR, onlyTP, writes int
	for _, s := range steps {
		if s.Kind != correlate.ASWrite {
			continue
		}
		writes++
		a, b := kr[s.ID], tp[s.ID]
		switch {
		case a != "" && a == b:
			agree++
		case a != "" && b != "":
			differ++
		case a != "":
			onlyKR++
		case b != "":
			onlyTP++
		}
	}
	fmt.Printf("# %s cross-check apiserver-write -> etcd-recv\nwrites\tagree\tdiffer\tonly-keyrev\tonly-traceparent\n%d\t%d\t%d\t%d\t%d\n",
		filepath.Base(dir), writes, agree, differ, onlyKR, onlyTP)
	for id := range kr {
		if kr[id] != tp[id] && tp[id] != "" {
			fmt.Printf("# differ: %s keyrev=%s traceparent=%s\n", id, kr[id], tp[id])
		}
	}
	for _, s := range steps {
		if s.Kind == correlate.ASWrite && kr[s.ID] != "" && tp[s.ID] == "" {
			fmt.Printf("# only-keyrev: %s key=%s rev=%d ok=%v\n", s.ID, s.Key, s.Rev, s.Succeeded)
		}
		if s.Kind == correlate.ASWrite && kr[s.ID] == "" && tp[s.ID] != "" {
			fmt.Printf("# only-traceparent: %s key=%s rev=%d ok=%v\n", s.ID, s.Key, s.Rev, s.Succeeded)
		}
	}
}

func pct(xs []float64, p float64) float64 {
	s := append([]float64(nil), xs...)
	sort.Float64s(s)
	i := int(math.Ceil(p*float64(len(s)))) - 1
	if i < 0 {
		i = 0
	}
	return s[i]
}

func timing(dir string) {
	// 監査ログ: resource, subresource, name, requestReceived, stage, code
	b, err := os.ReadFile(filepath.Join(dir, "audit.tsv"))
	if err != nil {
		log.Fatal(err)
	}
	start := map[string]time.Time{}
	end := map[string]time.Time{}
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		f := strings.Split(line, "\t")
		if len(f) < 5 {
			continue
		}
		rr, _ := time.Parse(time.RFC3339Nano, f[3])
		st, _ := time.Parse(time.RFC3339Nano, f[4])
		switch {
		case f[0] == "deployments":
			start[f[2]] = rr
		case f[0] == "pods" && f[1] == "binding":
			// Pod の名前は <Deployment>-rs-<k>。Deployment の名前に戻す
			dep := f[2][:strings.LastIndex(f[2], "-rs-")]
			if st.After(end[dep]) {
				end[dep] = st
			}
		}
	}
	var durs []float64
	for _, w := range readJSONL[correlate.Write](filepath.Join(dir, "sent-seq.jsonl")) {
		if w.Kind != "deployment" {
			continue
		}
		durs = append(durs, end[w.Name].Sub(start[w.Name]).Seconds()*1000)
	}
	fmt.Printf("%s\tN=%d\tmedian_ms=%.1f\tp95_ms=%.1f\tmin_ms=%.1f\tmax_ms=%.1f\n", filepath.Base(dir), len(durs),
		pct(durs, 0.5), pct(durs, 0.95), pct(durs, 0), pct(durs, 1))
	// CPU: label, name, utime, stime, rssKB, hwmKB, unix
	cb, _ := os.ReadFile(filepath.Join(dir, "cpu.tsv"))
	type snap struct{ ticks, t, rss, hwm float64 }
	snaps := map[string]snap{}
	for _, line := range strings.Split(strings.TrimSpace(string(cb)), "\n") {
		f := strings.Split(line, "\t")
		if len(f) < 7 {
			continue
		}
		u, _ := strconv.ParseFloat(f[2], 64)
		s, _ := strconv.ParseFloat(f[3], 64)
		rss, _ := strconv.ParseFloat(f[4], 64)
		hwm, _ := strconv.ParseFloat(f[5], 64)
		t, _ := strconv.ParseFloat(f[6], 64)
		snaps[f[0]+"/"+f[1]] = snap{u + s, t, rss, hwm}
	}
	const clk = 100.0 // getconf CLK_TCK（このマシンでは 100）
	for _, p := range []string{"apiserver", "etcd", "dlv-40001", "dlv-40002"} {
		for _, w := range []string{"idle", "seq"} {
			a, ok1 := snaps[w+"-start/"+p]
			z, ok2 := snaps[w+"-end/"+p]
			if !ok1 || !ok2 {
				continue
			}
			fmt.Printf("%s\tcpu\t%s\t%s\t%.1f%%\tVmHWM_MB=%.0f\n", filepath.Base(dir), p, w, (z.ticks-a.ticks)/clk/(z.t-a.t)*100, z.hwm/1024)
		}
	}
	// 命中回数: 待っているあいだ（1分あたり）と、測った送信のあいだ（1回の送信あたり）
	evs := events(dir)
	if len(evs) == 0 {
		return
	}
	readT := func(name string) time.Time {
		b, _ := os.ReadFile(filepath.Join(dir, name))
		t, _ := time.Parse(time.RFC3339Nano, strings.TrimSpace(string(b)))
		return t
	}
	is, ie := readT("idle-start.txt"), readT("idle-end.txt")
	seq := readJSONL[correlate.Write](filepath.Join(dir, "sent-seq.jsonl"))
	type sw struct{ Start, End time.Time }
	ss := readJSONL[sw](filepath.Join(dir, "sent-seq.jsonl"))
	if len(ss) == 0 {
		return
	}
	qs, qe := ss[0].Start, ss[len(ss)-1].End
	rounds := 0
	for _, w := range seq {
		if w.Kind == "deployment" {
			rounds++
		}
	}
	idle, busy := map[string]int{}, map[string]int{}
	for _, e := range evs {
		switch {
		case !e.Time.Before(is) && e.Time.Before(ie):
			idle[e.Proc+"/"+e.Point]++
		case !e.Time.Before(qs) && !e.Time.After(qe):
			busy[e.Proc+"/"+e.Point]++
		}
	}
	var keys []string
	for k := range idle {
		keys = append(keys, k)
	}
	for k := range busy {
		if _, ok := idle[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Printf("%s\thits\t%s\tidle_per_min=%.1f\tper_round=%.1f\n", filepath.Base(dir), k,
			float64(idle[k])/ie.Sub(is).Minutes(), float64(busy[k])/float64(rounds))
	}
}

// watchcheck は、キーと revision で関連付けた watch の通知（etcd → kube-apiserver）を、規則の入力ではない2つの観測で確かめる。
//   - etcd の送信の goroutine（gRPC のストリームごとの sendLoop）と、kube-apiserver の受信の goroutine の組が、
//     リソースごとに1対1になっているか（違うストリームの通知に関連付けていれば、組が増える）。
//   - etcd の側で止まった時刻が、kube-apiserver の側で止まった時刻より前か（tracer が状態を受け取った時刻で、同じマシンの時計）。
func watchcheck(dir string) {
	steps := correlate.Steps(events(dir))
	byID := map[string]correlate.Step{}
	for _, s := range steps {
		byID[s.ID] = s
	}
	pairs := map[string]int{}
	var before, after int
	for _, l := range correlate.KeyRev(steps) {
		f, t := byID[l.From], byID[l.To]
		if f.Kind != correlate.EtcdWatch || t.Kind != correlate.ASWatchRecv {
			continue
		}
		res := strings.Split(f.Key, "/")[2]
		pairs[fmt.Sprintf("%s\tetcd-goroutine=%d\tapiserver-goroutine=%d", res, f.GID, t.GID)]++
		if f.Time.Before(t.Time) {
			before++
		} else {
			after++
		}
	}
	var ks []string
	for k := range pairs {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	fmt.Printf("# %s watch links by goroutine pair\n", filepath.Base(dir))
	for _, k := range ks {
		fmt.Printf("%s\tlinks=%d\n", k, pairs[k])
	}
	fmt.Printf("etcd-step-before-apiserver-step=%d\tnot-before=%d\n", before, after)
}
