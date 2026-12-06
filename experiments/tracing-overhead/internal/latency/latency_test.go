package latency

import (
	"bytes"
	"strconv"
	"strings"
	"testing"
	"time"
)

func ts(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		panic(err)
	}
	return t
}

// 監査ログの1行。実際の行から、この計測に使わない項目を除いた形。
func line(stage, verb, resource, sub, name string, code int, recv, stageTS string) string {
	subField := ""
	if sub != "" {
		subField = `,"subresource":"` + sub + `"`
	}
	return `{"kind":"Event","stage":"` + stage + `","verb":"` + verb + `","objectRef":{"resource":"` + resource + `","namespace":"to","name":"` + name + `"` + subField +
		`},"responseStatus":{"metadata":{},"code":` + strconv.Itoa(code) + `},"requestReceivedTimestamp":"` + recv + `","stageTimestamp":"` + stageTS + `"}`
}

// 受入条件「追跡を有効にした状態と無効にした状態で、同じデータを送信する」の
// 「送信から最後のステップまでの時間の差が計測される」の行のうち、時間を求める部分。
func TestSamplesUsesDeploymentReceivedAndLatestBinding(t *testing.T) {
	log := strings.Join([]string{
		line("ResponseComplete", "create", "deployments", "", "trace-overhead-01", 201, "2026-12-06T10:00:00.000000Z", "2026-12-06T10:00:00.010000Z"),
		line("ResponseComplete", "create", "pods", "binding", "trace-overhead-01-abc-1", 201, "2026-12-06T10:00:00.300000Z", "2026-12-06T10:00:00.310000Z"),
		line("ResponseComplete", "create", "pods", "binding", "trace-overhead-01-abc-2", 201, "2026-12-06T10:00:00.500000Z", "2026-12-06T10:00:00.900000Z"),
		line("ResponseComplete", "create", "pods", "binding", "trace-overhead-01-abc-3", 201, "2026-12-06T10:00:00.400000Z", "2026-12-06T10:00:00.450000Z"),
		// 別の送信。名前の前置きが重なる（trace-overhead-01 と trace-overhead-011）が混ざらないこと。
		line("ResponseComplete", "create", "deployments", "", "trace-overhead-011", 201, "2026-12-06T10:00:01.000000Z", "2026-12-06T10:00:01.010000Z"),
		line("ResponseComplete", "create", "pods", "binding", "trace-overhead-011-def-1", 201, "2026-12-06T10:00:09.000000Z", "2026-12-06T10:00:09.100000Z"),
		// 失敗した binding と RequestReceived の段階は数えない。
		line("ResponseComplete", "create", "pods", "binding", "trace-overhead-01-abc-9", 409, "2026-12-06T10:00:05.000000Z", "2026-12-06T10:00:05.000000Z"),
		line("RequestReceived", "create", "pods", "binding", "trace-overhead-01-abc-8", 0, "2026-12-06T10:00:06.000000Z", "2026-12-06T10:00:06.000000Z"),
	}, "\n")
	evs, err := ParseAudit(strings.NewReader(log))
	if err != nil {
		t.Fatal(err)
	}
	got := Samples(evs, "to", []string{"trace-overhead-01", "trace-overhead-011"}, 3)
	if !got[0].Complete || got[0].Bindings != 3 {
		t.Fatalf("trace-overhead-01: %+v", got[0])
	}
	if d := got[0].Duration(); d != 900*time.Millisecond {
		t.Errorf("trace-overhead-01 duration = %v, want 900ms", d)
	}
	if got[1].Complete || got[1].Bindings != 1 || got[1].Duration() != 0 {
		t.Errorf("trace-overhead-011 should be incomplete with 1 binding: %+v", got[1])
	}
}

func TestTSVRoundTrip(t *testing.T) {
	evs := []Event{
		{Verb: "create", Resource: "deployments", Namespace: "to", Name: "a", Code: 201, Received: ts("2026-12-06T10:00:00.123456Z"), Stage: ts("2026-12-06T10:00:00.2Z")},
		{Verb: "create", Resource: "pods", Subresource: "binding", Namespace: "to", Name: "a-x-1", Code: 201, Received: ts("2026-12-06T10:00:01Z"), Stage: ts("2026-12-06T10:00:01.5Z")},
	}
	var buf bytes.Buffer
	if err := WriteTSV(&buf, evs); err != nil {
		t.Fatal(err)
	}
	back, err := ReadTSV(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if len(back) != 2 {
		t.Fatalf("got %d events", len(back))
	}
	for i := range evs {
		if !back[i].Received.Equal(evs[i].Received) || !back[i].Stage.Equal(evs[i].Stage) || back[i].Subresource != evs[i].Subresource || back[i].Name != evs[i].Name {
			t.Errorf("event %d: got %+v, want %+v", i, back[i], evs[i])
		}
	}
}

func sample(ms int) Sample {
	start := ts("2026-12-06T10:00:00Z")
	return Sample{Start: start, End: start.Add(time.Duration(ms) * time.Millisecond), Complete: true}
}

func TestSummarizeMedianAndP95(t *testing.T) {
	var s []Sample
	// 1..30 ms を逆順に入れる。N=30 の95パーセンタイルは29番目（29ms）、中央値は15と16の平均。
	for i := 30; i >= 1; i-- {
		s = append(s, sample(i))
	}
	s = append(s, Sample{Name: "incomplete"})
	st := Summarize(s)
	if st.N != 30 {
		t.Errorf("N = %d, want 30", st.N)
	}
	if st.Median != 15500*time.Microsecond {
		t.Errorf("median = %v, want 15.5ms", st.Median)
	}
	if st.P95 != 29*time.Millisecond {
		t.Errorf("p95 = %v, want 29ms", st.P95)
	}
	if st.Min != time.Millisecond || st.Max != 30*time.Millisecond {
		t.Errorf("min %v max %v", st.Min, st.Max)
	}
	odd := Summarize([]Sample{sample(5), sample(1), sample(3)})
	if odd.Median != 3*time.Millisecond || odd.P95 != 5*time.Millisecond {
		t.Errorf("odd: %+v", odd)
	}
}
