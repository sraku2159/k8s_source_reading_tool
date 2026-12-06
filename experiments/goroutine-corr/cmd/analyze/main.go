// analyze は、tracer の記録と kube-apiserver の監査ログから、案ごとにトレースを組み立てて数を出す。
//
//	analyze -mode c -events events.jsonl -audit kube-apiserver-audit.log -sent sent.tsv [-links 名前]
//
// sent.tsv は「名前 UID resourceVersion」をタブで区切った行で、kubectl の POST のレスポンスから作る。
// -audit を省くと、監査ログを使う集計（案D、所要時間、案B の Audit-ID、案C の監査ログとの突き合わせ）を出さない。
package main

import (
	"bufio"
	"flag"
	"fmt"
	"log"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"kaidoku-dev/experiments/goroutine-corr/internal/audit"
	"kaidoku-dev/experiments/goroutine-corr/internal/correlate"
	"kaidoku-dev/experiments/goroutine-corr/internal/event"
)

func main() {
	mode := flag.String("mode", "none", "a、b、c、none（none は監査ログだけを使う案D と所要時間）")
	eventsPath := flag.String("events", "", "tracer の記録")
	auditPath := flag.String("audit", "", "kube-apiserver の監査ログ")
	sentPath := flag.String("sent", "", "送信した Deployment の一覧")
	links := flag.String("links", "", "関連付けを表示する送信の名前")
	flag.Parse()

	sent, err := readSent(*sentPath)
	if err != nil {
		log.Fatal(err)
	}
	var entries []audit.Entry
	if *auditPath != "" {
		entries, err = readAudit(*auditPath)
		if err != nil {
			log.Fatal(err)
		}
	}
	var evs []event.Event
	if *eventsPath != "" {
		f, err := os.Open(*eventsPath)
		if err != nil {
			log.Fatal(err)
		}
		evs, err = event.ReadAll(f)
		f.Close()
		if err != nil {
			log.Fatal(err)
		}
	}

	if *auditPath != "" {
		fmt.Printf("# 案D（監査ログ）と所要時間\n")
		fmt.Printf("name\tRS_POST\tPod_POST\tcovered/6\tlatency_ms\n")
		for _, t := range correlate.CorrelateD(entries, sent) {
			fmt.Printf("%s\t%d\t%d\t%d\t%.1f\n", t.Sent.Name, t.RSPosts, t.PodPosts, t.Covered, float64(t.Latency)/float64(time.Millisecond))
		}
	}
	if len(evs) > 0 {
		fmt.Printf("\n# 記録\nevents\t%d\n", len(evs))
		counts := map[string]int{}
		related := 0
		for _, ev := range evs {
			counts[ev.Point]++
			if o := correlate.Owner(ev); o != "" && o != "?" {
				related++
			}
		}
		fmt.Printf("related_events\t%d\n", related)
		var names []string
		for p := range counts {
			names = append(names, p)
		}
		sort.Strings(names)
		for _, p := range names {
			fmt.Printf("point\t%s\t%d\n", p, counts[p])
		}
	}

	var traces []correlate.Trace
	switch *mode {
	case "c":
		variants := []struct {
			title string
			opts  correlate.COptions
		}{
			{"案C（UID、resourceVersion、キーと前後関係だけ）", correlate.COptions{}},
			{"案C（関数の呼び出しの中の goroutine の ID と、Add の分岐を加える）", correlate.COptions{GoroutineInCall: true, AddBranch: true}},
		}
		for _, va := range variants {
			var coal []correlate.TraceCoalesce
			var st correlate.CStats
			traces, coal, st = correlate.CorrelateC(evs, sent, va.opts)
			fmt.Printf("\n# %s\nname\tcovered/6\tforeign\tsteps\tcoalesce_inferred\tcoalesce_observed\tcoalesce_counted\n", va.title)
			diff, diffCounted, obsCounted := 0, 0, 0
			for i, t := range traces {
				c := coal[i]
				fmt.Printf("%s\t%d\t%d\t%d\t%d\t%d\t%d\n", t.Sent.Name, t.Covered, t.Foreign, len(t.Steps), c.Inferred, c.Observed, c.Counted)
				if c.Inferred != c.Observed {
					diff++
				}
				if c.Inferred != c.Counted {
					diffCounted++
				}
				if c.Observed != c.Counted {
					obsCounted++
				}
			}
			// coalesce_disagree は推定と #L236 の観測（自己整合）、coalesce_disagree_counted は推定と、
			// Add と sync の入口の数から数えた独立の値、observed_vs_counted は #L236 の観測と独立の値の食い違い。
			fmt.Printf("coalesce_disagree\t%d/%d\n", diff, len(traces))
			fmt.Printf("coalesce_disagree_counted\t%d/%d\n", diffCounted, len(traces))
			fmt.Printf("observed_vs_counted\t%d/%d\n", obsCounted, len(traces))
			fmt.Printf("handler_links\t%d\nhandler_mismatch_order_only\t%d\nqueue_links\t%d\nqueue_same_stop\t%d\n",
				st.HandlerLinks, st.HandlerMismatch, st.QueueLinks, st.SameStop)
			fmt.Printf("rv_checked\t%d\nrv_backward\t%d\n", st.RVChecked, st.RVBackward)
		}
		if *auditPath != "" {
			m := correlate.MatchPostsToAudit(evs, entries)
			fmt.Printf("rs_post_audit_match\t%d/%d\npod_post_audit_match\t%d/%d\n", m.RSMatched, m.RSTotal, m.PodMatched, m.PodTotal)
		}
	case "a":
		var st correlate.AStats
		traces, st = correlate.CorrelateA(evs, sent)
		fmt.Printf("\n# 案A\nname\tbest_group_covered/6\tgroups_with_required_kind\tgroups_needed_for_6\tforeign\tsteps\n")
		for _, t := range traces {
			fmt.Printf("%s\t%d\t%d\t%d\t%d\t%d\n", t.Sent.Name, t.Covered, t.Groups, t.NeededGroups, t.Foreign, len(t.Steps))
		}
		fmt.Printf("child_pod_creates\t%d\nparent_matched\t%d\nparentGoid_readable\t%d/%d\n", st.ChildPOSTs, st.ParentMatched, st.ParentReadable, st.ParentTotal)
	case "b":
		var st correlate.BStats
		traces, st = correlate.CorrelateB(evs, entries, sent)
		fmt.Printf("\n# 案B\nname\tcovered\tforeign\tsteps\n")
		for _, t := range traces {
			fmt.Printf("%s\t%d\t%d\t%d\n", t.Sent.Name, t.Covered, t.Foreign, len(t.Steps))
		}
		fmt.Printf("ctx_values\t%d\n", len(st.CtxValues))
		for v, n := range st.CtxValues {
			fmt.Printf("ctx\t%d\t%s\n", n, v)
		}
		fmt.Printf("responses\t%d\ntraceparent\t%d\ncorr_posts\t%d\naudit_id_read\t%d\naudit_id_matched\t%d\n",
			st.Requests, st.Traceparent, st.Posts, st.AuditIDRead, st.AuditIDMatched)
	}
	// 案C では、最後に組み立てた規則（分岐を観測する規則）のトレースの形を比べる。
	if len(traces) > 0 {
		printShapes(traces)
	}
	if *links != "" {
		byseq := map[int]event.Event{}
		for _, ev := range evs {
			byseq[ev.Seq] = ev
		}
		for _, t := range traces {
			if t.Sent.Name != *links {
				continue
			}
			fmt.Printf("\n# %s の関連付け\n", *links)
			for _, l := range t.Links {
				from := "送信（kubectl の POST のレスポンス）"
				if l.From != 0 {
					from = fmt.Sprintf("%d %s", l.From, byseq[l.From].Point)
				}
				fmt.Printf("%s -> %d %s\t%s\t%s\n", from, l.To, byseq[l.To].Point, l.Kind, l.Value)
			}
		}
	}
}

func readSent(path string) ([]correlate.Sent, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []correlate.Sent
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fs := strings.Fields(sc.Text())
		if len(fs) < 3 {
			continue
		}
		out = append(out, correlate.Sent{Name: fs[0], UID: fs[1], RV: fs[2]})
	}
	return out, sc.Err()
}

func readAudit(path string) ([]audit.Entry, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return audit.ReadAll(f)
}

// renamed は、名前だけを変えて送った送信（<案>s<n> と <案>b<n>）の名前に一致する。replicas を変えた <案>co1 は外す。
var renamed = regexp.MustCompile(`^[a-z]+[sb][0-9]+$`)

// printShapes は、名前だけを変えた送信のトレースの形を、5つの定義で比べる。
//
//   - shape_seq: 受入条件の定義（ステップの種類の並び。数と順序を含む）
//   - shape_counts: ステップの種類ごとの数（順序を除く）
//   - shape_norm: 提案する定義。種類ごとの数を比べ、sync の繰り返しと workqueue の中の処理だけを
//     「1回以上」にまとめる（Trace.NormShape）
//   - shape_norm_seq: shape_norm の種類を観測した順に並べたもの（並びで比べるかを決めるため）
//   - shape_kinds: ステップの種類の集合（数も順序も除く）
//
// 形はトレースに入ったすべてのステップで数える。続けて、要るステップの数が送信で決まる数と一致した
// 送信の数（required_exact）を出す。
func printShapes(traces []correlate.Trace) {
	defs := []struct {
		name string
		of   func(correlate.Trace) string
	}{
		{"shape_seq", func(t correlate.Trace) string { return t.Shape }},
		{"shape_counts", func(t correlate.Trace) string { return t.Counts }},
		{"shape_norm", func(t correlate.Trace) string { return t.NormShape }},
		{"shape_norm_seq", func(t correlate.Trace) string { return t.NormSeq }},
		{"shape_kinds", func(t correlate.Trace) string {
			var ks []string
			for _, f := range strings.Fields(t.Counts) {
				k, _, _ := strings.Cut(f, "=")
				ks = append(ks, k)
			}
			return strings.Join(ks, " ")
		}},
	}
	fmt.Printf("\n# 名前だけを変えた送信のトレースの形\n")
	for _, d := range defs {
		count := map[string]int{}
		n := 0
		for _, t := range traces {
			if renamed.MatchString(t.Sent.Name) {
				count[d.of(t)]++
				n++
			}
		}
		keys := make([]string, 0, len(count))
		for k := range count {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			if count[keys[i]] != count[keys[j]] {
				return count[keys[i]] > count[keys[j]]
			}
			return keys[i] < keys[j]
		})
		best := 0
		if len(keys) > 0 {
			best = count[keys[0]]
		}
		fmt.Printf("%s\tvariants\t%d\tmost_common\t%d/%d\n", d.name, len(keys), best, n)
		if d.name == "shape_seq" || d.name == "shape_norm_seq" {
			continue // 並びは長いので、種類の数だけを出す
		}
		for _, k := range keys {
			fmt.Printf("%s_variant\t%d\t%s\n", d.name, count[k], k)
		}
	}
	exact, n := 0, 0
	for _, t := range traces {
		if renamed.MatchString(t.Sent.Name) {
			n++
			if t.RequiredExact {
				exact++
			}
		}
	}
	fmt.Printf("required_exact\t%d/%d\n", exact, n)
}
