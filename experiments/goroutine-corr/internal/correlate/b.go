package correlate

import (
	"net/url"
	"strings"

	"kaidoku-dev/experiments/goroutine-corr/internal/audit"
	"kaidoku-dev/experiments/goroutine-corr/internal/event"
)

// BStats は案B（ctx をたどる）の検査の数。
type BStats struct {
	// CtxValues は sync と Pod の作成で観測した ctx の値の種類と、その数。
	CtxValues map[string]int
	// Posts は送信用の名前空間への POST のレスポンスを観測した数。
	Posts int
	// AuditIDRead はそのうちレスポンスの Audit-ID を読めた数。AuditIDMatched は監査ログの auditID と
	// 動詞とパスまで一致した数。
	AuditIDRead, AuditIDMatched int
	// Traceparent はリクエストに traceparent のヘッダがあった数。
	Traceparent int
	// Requests は transformResponse で観測したレスポンスの総数。
	Requests int
}

// CorrelateB は案B を調べる。ctx の値が sync ごとに変わるかと、レスポンスの Audit-ID を監査ログと
// 突き合わせられるかを数える。ctx の値が1種類なら、ctx で関連付けるとすべての送信が1つにまとまる。
func CorrelateB(evs []event.Event, entries []audit.Entry, sent []Sent) ([]Trace, BStats) {
	st := BStats{CtxValues: map[string]int{}}
	byID := map[string]audit.Entry{}
	for _, e := range entries {
		byID[e.AuditID] = e
	}
	for _, ev := range evs {
		switch ev.Point {
		case "dcSync", "rscSync", "podCreate":
			st.CtxValues[ev.Vars["ctx"]]++
		case "transformResponse":
			st.Requests++
			if !strings.HasPrefix(ev.Vars["req.Header[\"Traceparent\"]"], "unreadable") {
				st.Traceparent++
			}
			path := ev.Vars["req.URL.Path"]
			if ev.Vars["req.Method"] != "POST" || !strings.Contains(path, "/namespaces/"+Namespace+"/") {
				continue
			}
			st.Posts++
			id := firstQuoted(ev.Vars["resp.Header[\"Audit-Id\"]"])
			if id == "" {
				continue
			}
			st.AuditIDRead++
			if a, ok := byID[id]; ok && a.Verb == "create" && uriPath(a.URI) == path {
				st.AuditIDMatched++
			}
		}
	}
	// ctx の値でまとめたトレース。値が同じイベントをすべて1つのトレースに入れる。
	byseq := index(evs)
	kind := func(ev event.Event) string {
		switch ev.Point {
		case "dcSync":
			return StepSync
		case "podCreate":
			return StepPodPost
		}
		return ""
	}
	var traces []Trace
	for _, s := range sent {
		// 送信の sync に付いた ctx の値を探し、同じ値のイベントをすべて集める。
		var ctx string
		for _, ev := range evs {
			if ev.Point == "dcSync" && Owner(ev) == s.Name {
				ctx = ev.Vars["ctx"]
				break
			}
		}
		t := Trace{Sent: s}
		if ctx != "" {
			for _, ev := range evs {
				if (ev.Point == "dcSync" || ev.Point == "rscSync" || ev.Point == "podCreate") && ev.Vars["ctx"] == ctx {
					t.Steps = append(t.Steps, ev.Seq)
				}
			}
			t.Groups = 1
		}
		finish(&t, byseq, kind)
		traces = append(traces, t)
	}
	return traces, st
}

// firstQuoted は Delve の []string の表示（[]string len: 1, cap: 1, ["..."]）から最初の要素を取り出す。
func firstQuoted(s string) string {
	_, rest, ok := strings.Cut(s, "[\"")
	if !ok {
		return ""
	}
	val, _, ok := strings.Cut(rest, "\"")
	if !ok {
		return ""
	}
	return val
}

func uriPath(uri string) string {
	u, err := url.Parse(uri)
	if err != nil {
		return uri
	}
	return u.Path
}
