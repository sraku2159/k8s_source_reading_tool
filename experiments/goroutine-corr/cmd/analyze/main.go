// analyze は、tracer の記録と kube-apiserver の監査ログから、案ごとにトレースを組み立てて数を出す。
//
//	analyze -mode c -events events.jsonl -audit kube-apiserver-audit.log -sent sent.tsv [-links 名前]
//
// sent.tsv は「名前 UID resourceVersion」をタブで区切った行で、kubectl の POST のレスポンスから作る。
package main

import (
	"bufio"
	"flag"
	"fmt"
	"log"
	"os"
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
	entries, err := readAudit(*auditPath)
	if err != nil {
		log.Fatal(err)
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

	fmt.Printf("# 案D（監査ログ）と所要時間\n")
	fmt.Printf("name\tRS_POST\tPod_POST\tcovered/6\tlatency_ms\n")
	for _, t := range correlate.CorrelateD(entries, sent) {
		fmt.Printf("%s\t%d\t%d\t%d\t%.1f\n", t.Sent.Name, t.RSPosts, t.PodPosts, t.Covered, float64(t.Latency)/float64(time.Millisecond))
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
			fmt.Printf("\n# %s\nname\tcovered/6\tforeign\tsteps\tcoalesce_inferred\tcoalesce_observed\n", va.title)
			diff := 0
			for i, t := range traces {
				fmt.Printf("%s\t%d\t%d\t%d\t%d\t%d\n", t.Sent.Name, t.Covered, t.Foreign, len(t.Steps), coal[i].Inferred, coal[i].Observed)
				if coal[i].Inferred != coal[i].Observed {
					diff++
				}
			}
			fmt.Printf("coalesce_disagree\t%d/%d\n", diff, len(traces))
			fmt.Printf("handler_links\t%d\nhandler_mismatch_order_only\t%d\nqueue_links\t%d\nqueue_same_stop\t%d\n",
				st.HandlerLinks, st.HandlerMismatch, st.QueueLinks, st.SameStop)
		}
		m := correlate.MatchPostsToAudit(evs, entries)
		fmt.Printf("rs_post_audit_match\t%d/%d\npod_post_audit_match\t%d/%d\n", m.RSMatched, m.RSTotal, m.PodMatched, m.PodTotal)
	case "a":
		var st correlate.AStats
		traces, st = correlate.CorrelateA(evs, sent)
		fmt.Printf("\n# 案A\nname\tbest_group_covered/6\tgroups\tforeign\tsteps\n")
		for _, t := range traces {
			fmt.Printf("%s\t%d\t%d\t%d\t%d\n", t.Sent.Name, t.Covered, t.Groups, t.Foreign, len(t.Steps))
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
	if len(traces) > 0 {
		shapes := map[string]int{}
		for _, t := range traces {
			shapes[t.Shape]++
		}
		best := 0
		for _, n := range shapes {
			best = max(best, n)
		}
		fmt.Printf("shapes\t%d\tmost_common\t%d/%d\n", len(shapes), best, len(traces))
		for s, n := range shapes {
			fmt.Printf("shape\t%d\t%s\n", n, s)
		}
		// 数を除いた、ステップの種類だけの形。
		kinds := map[string]int{}
		for _, t := range traces {
			var ks []string
			for _, f := range strings.Fields(t.Shape) {
				k, _, _ := strings.Cut(f, "=")
				ks = append(ks, k)
			}
			kinds[strings.Join(ks, " ")]++
		}
		best = 0
		for _, n := range kinds {
			best = max(best, n)
		}
		fmt.Printf("kind_shapes\t%d\tmost_common\t%d/%d\n", len(kinds), best, len(traces))
		for s, n := range kinds {
			fmt.Printf("kind_shape\t%d\t%s\n", n, s)
		}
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
