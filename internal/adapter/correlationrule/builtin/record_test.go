package builtin_test

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/correlationrule/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// 実験 0013（Issue #97）の実機の記録を、組み込みのルールそのものに通す。作ったデータと違い、正解の印はない。
// 正解は記録の中の別の値で決める: resource-version は、結んだ watch の受信のキーが、queue への追加の Pod の
// キー（/registry/pods/<namespace>/<name>）と同じこと。etcd-txn-goroutine は、受信と戻りが同じ goroutine で
// 同じキーであること。どちらも、受け側の1件に送り側がちょうど1件結ばれることを確かめる。
const recordPath = "../../../../experiments/correlation-premises/results/run1/events.jsonl"

type recorded struct {
	Probe     domain.ProbeID       `json:"probe"`
	Component domain.ComponentName `json:"component"`
	Goroutine domain.GoroutineID   `json:"goroutine"`
	Time      int64                `json:"time"`
	Extracted map[string]string    `json:"extracted"`
	Lost      uint64               `json:"lost"`
}

// loadRecord は記録から、probes の観測する箇所のイベントだけを、記録の順に読む。
func loadRecord(t *testing.T, probes ...domain.ProbeID) []domain.Event {
	t.Helper()
	f, err := os.Open(recordPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	want := map[domain.ProbeID]bool{}
	for _, p := range probes {
		want[p] = true
	}
	var out []domain.Event
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		var r recorded
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		if !want[r.Probe] {
			continue
		}
		out = append(out, domain.Event{
			Probe: r.Probe, Component: r.Component, Goroutine: r.Goroutine,
			Time: time.Unix(0, r.Time), Extracted: r.Extracted, Lost: int(r.Lost),
		})
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func rule(t *testing.T, name string) port.CorrelationRule {
	t.Helper()
	for _, d := range builtin.Definitions() {
		if d.Name == name {
			r, err := builtin.New(d)
			if err != nil {
				t.Fatal(err)
			}
			return r
		}
	}
	t.Fatalf("no rule %s", name)
	return nil
}

// checkOneToOne は、to の観測する箇所のイベントすべてに、from の観測する箇所のイベントがちょうど1件結ばれ、
// その組が same を満たすことを確かめ、結べた数を返す。
func checkOneToOne(t *testing.T, events []domain.Event, links []link, from, to domain.ProbeID, same func(f, t domain.Event) error) int {
	t.Helper()
	in := map[int][]int{}
	for _, l := range links {
		if events[l.from].Probe == from && events[l.to].Probe == to {
			in[l.to] = append(in[l.to], l.from)
		}
	}
	n, bad := 0, 0
	for i, e := range events {
		if e.Probe != to {
			continue
		}
		n++
		fs := in[i]
		if len(fs) != 1 {
			bad++
			if bad <= 5 {
				t.Errorf("%s #%d %v: %d links from %s, want 1", to, i, e.Extracted, len(fs), from)
			}
			continue
		}
		if err := same(events[fs[0]], e); err != nil {
			bad++
			if bad <= 5 {
				t.Errorf("%s #%d linked from #%d: %v", to, i, fs[0], err)
			}
		}
	}
	if n == 0 {
		t.Fatalf("no %s in the record", to)
	}
	return n - bad
}

func TestRecordResourceVersion(t *testing.T) {
	events := loadRecord(t, domain.ProbeID("apiserver-etcd-watch-recv"), domain.ProbeID("scheduler-queue-add"))
	links := apply(t, []port.CorrelationRule{rule(t, "resource-version")}, events)
	got := checkOneToOne(t, events, links, "apiserver-etcd-watch-recv", "scheduler-queue-add", func(f, to domain.Event) error {
		want := fmt.Sprintf("/registry/pods/%s/%s", to.Extracted["namespace"], to.Extracted["name"])
		if f.Extracted["key"] != want {
			return fmt.Errorf("watch key %q, want %q", f.Extracted["key"], want)
		}
		return nil
	})
	if got != 48 {
		t.Errorf("linked %d queue adds, want 48 (0013)", got)
	}
}

func TestRecordEtcdTxnGoroutine(t *testing.T) {
	events := loadRecord(t, domain.ProbeID("etcd-txn-recv"), domain.ProbeID("etcd-txn-done"))
	links := apply(t, []port.CorrelationRule{rule(t, "etcd-txn-goroutine")}, events)
	same := func(f, to domain.Event) error {
		if f.Goroutine != to.Goroutine || f.Extracted["key"] != to.Extracted["key"] {
			return fmt.Errorf("recv g%d %q, done g%d %q", f.Goroutine, f.Extracted["key"], to.Goroutine, to.Extracted["key"])
		}
		return nil
	}
	got := checkOneToOne(t, events, links, "etcd-txn-recv", "etcd-txn-done", same)
	// 受信の側からも1件ずつ（戻りが2つの受信に結ばれていないことは上で、受信が2つの戻りに結ばれていないことはここで）。
	out := map[int]int{}
	for _, l := range links {
		out[l.from]++
	}
	for i, e := range events {
		if e.Probe == "etcd-txn-recv" && out[i] != 1 {
			t.Errorf("etcd-txn-recv #%d %v: %d links, want 1", i, e.Extracted, out[i])
		}
	}
	if got != 365 {
		t.Errorf("linked %d txns, want 365 (0013)", got)
	}
}
