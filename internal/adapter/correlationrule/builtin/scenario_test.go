package builtin_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	conformancev1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/conformance/v1"
)

// 場面のデータ（api/conformance/v1/correlation.proto）。イベントの並びと、組み込みのルールが出すべき関連付けと
// まとまりを、言語によらないファイルで持つ。作ったデータの決まり（docs/experiments/README.md）: 実機で起きる揺れ
// （処理の入り混じり、関係のないイベント、やり直し）を入れ、正解の印（truth）はルールの入力とは別に持つ。規則の要の
// 部分に変異を入れたら落ちることは mutate.sh で確かめる。
const scenarioDir = "../../../../api/conformance/v1/correlation"

// scenario は、読んだ場面と、Go の型に直したイベント。
type scenario struct {
	path   string
	data   *conformancev1.CorrelationScenario
	events []domain.Event
}

func loadScenarios(t *testing.T) []scenario {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(scenarioDir, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatalf("no scenarios in %s", scenarioDir)
	}
	var out []scenario
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		var sc conformancev1.CorrelationScenario
		if err := protojson.Unmarshal(b, &sc); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		out = append(out, scenario{path: p, data: &sc, events: toEvents(sc.GetEvents())})
	}
	return out
}

// toEvents は場面のイベントを domain.Event に直す（I/O のない変換）。
func toEvents(in []*conformancev1.ScenarioEvent) []domain.Event {
	out := make([]domain.Event, len(in))
	for i, se := range in {
		e := se.GetEvent()
		out[i] = domain.Event{
			Probe:     domain.ProbeID(e.GetProbe()),
			Component: domain.ComponentName(e.GetComponent()),
			Function:  e.GetFunction(),
			Goroutine: domain.GoroutineID(e.GetGoroutine()),
			Time:      e.GetTime().AsTime(),
			Extracted: e.GetExtracted(),
			Lost:      int(e.GetLost()),
		}
	}
	return out
}

func keyString(kind, value string) string { return kind + "=" + value }

func basisString(basis []domain.CorrelationKey) string {
	var ks []string
	for _, k := range basis {
		ks = append(ks, keyString(string(k.Kind), k.Value))
	}
	return strings.Join(ks, ",")
}

// observations は、場面のイベントをルールに渡す観測にし、観測の添字からイベントの添字への関数を返す。
// withAccesses が true なら、各イベントの後に同じコンポーネント、同じ時刻のアクセスを挟む（アクセスの添字には -1 を返す）。
func observations(events []domain.Event, withAccesses bool) ([]domain.Observation, func(int) int) {
	if !withAccesses {
		return observe(events), func(i int) int { return i }
	}
	out := make([]domain.Observation, 0, 2*len(events))
	for _, e := range events {
		out = append(out, domain.ObservedEvent(e), domain.ObservedAccess(domain.Access{Component: e.Component, Time: e.Time}))
	}
	return out, func(i int) int {
		if i%2 != 0 {
			return -1
		}
		return i / 2
	}
}

// gotLinks は、ルールごとにすべての順序付きの組を Link で判定して候補を作り、Select で絞った結果を、
// 「ルール 元 -> 先 [根拠]」の文字列で返す。
//
// withAccesses が true なら、各イベントの後に同じコンポーネントのアクセスを挟んで渡す。ルールはアクセスを見ないので、
// 結果は挟まないときと同じになる（添字はイベントの添字に戻して比べる）。
func gotLinks(t *testing.T, sc scenario, withAccesses bool) []string {
	t.Helper()
	ids := sc.data.GetEvents()
	obs, eventIndex := observations(sc.events, withAccesses)
	var out []string
	for _, r := range rules(t) {
		var candidates []domain.ObservationLink
		for i := range obs {
			for j := range obs {
				if i == j {
					continue
				}
				if basis, ok := r.Link(obs[i], obs[j]); ok {
					candidates = append(candidates, domain.ObservationLink{From: i, To: j, Basis: basis})
				}
			}
		}
		for _, l := range r.Select(obs, candidates) {
			out = append(out, fmt.Sprintf("%s %s -> %s [%s]", r.Name(), ids[eventIndex(l.From)].GetId(), ids[eventIndex(l.To)].GetId(), basisString(l.Basis)))
		}
	}
	slices.Sort(out)
	return out
}

func wantLinks(sc scenario) []string {
	var out []string
	for _, l := range sc.data.GetWantLinks() {
		var ks []string
		for _, k := range l.GetBasis() {
			ks = append(ks, keyString(k.GetKind(), k.GetValue()))
		}
		out = append(out, fmt.Sprintf("%s %s -> %s [%s]", l.GetRule(), l.GetFrom(), l.GetTo(), strings.Join(ks, ",")))
	}
	slices.Sort(out)
	return out
}

func gotMerges(t *testing.T, sc scenario, withAccesses bool) []string {
	t.Helper()
	ids := sc.data.GetEvents()
	obs, eventIndex := observations(sc.events, withAccesses)
	var out []string
	for _, r := range rules(t) {
		for _, g := range r.Merges(obs) {
			var es []string
			for _, i := range g.Indices {
				es = append(es, ids[eventIndex(i)].GetId())
			}
			out = append(out, fmt.Sprintf("%s %s [%s]", r.Name(), strings.Join(es, ","), keyString(string(g.Key.Kind), g.Key.Value)))
		}
	}
	slices.Sort(out)
	return out
}

func wantMerges(sc scenario) []string {
	var out []string
	for _, m := range sc.data.GetWantMerges() {
		out = append(out, fmt.Sprintf("%s %s [%s]", m.GetRule(), strings.Join(m.GetEvents(), ","), keyString(m.GetKey().GetKind(), m.GetKey().GetValue())))
	}
	slices.Sort(out)
	return out
}

// diff は、want にないものと got にないものを返す。
func diff(got, want []string) (extra, missing []string) {
	for _, g := range got {
		if !slices.Contains(want, g) {
			extra = append(extra, g)
		}
	}
	for _, w := range want {
		if !slices.Contains(got, w) {
			missing = append(missing, w)
		}
	}
	return extra, missing
}

// checkScenarioData は、データそのものの決まりを確かめる: 名前がファイル名と同じ、id が一意、
// 参照する id がある、check_truth なら関連付けが同じ処理のイベントどうし。
func checkScenarioData(t *testing.T, sc scenario) {
	t.Helper()
	if want := strings.TrimSuffix(filepath.Base(sc.path), ".json"); sc.data.GetName() != want {
		t.Errorf("name = %q, want %q", sc.data.GetName(), want)
	}
	truth := map[string]string{}
	for _, e := range sc.data.GetEvents() {
		if _, dup := truth[e.GetId()]; dup || e.GetId() == "" {
			t.Errorf("event id %q is empty or duplicated", e.GetId())
		}
		truth[e.GetId()] = e.GetTruth()
	}
	for _, l := range sc.data.GetWantLinks() {
		a, ok1 := truth[l.GetFrom()]
		b, ok2 := truth[l.GetTo()]
		if !ok1 || !ok2 {
			t.Errorf("link %s -> %s refers to an unknown event", l.GetFrom(), l.GetTo())
			continue
		}
		if sc.data.GetCheckTruth() && (a == "" || a != b) {
			t.Errorf("%s links %s (%q) -> %s (%q) across operations", l.GetRule(), l.GetFrom(), a, l.GetTo(), b)
		}
	}
	for _, m := range sc.data.GetWantMerges() {
		for _, id := range m.GetEvents() {
			if _, ok := truth[id]; !ok {
				t.Errorf("merge refers to an unknown event %q", id)
			}
		}
	}
}

func TestScenarios(t *testing.T) {
	for _, sc := range loadScenarios(t) {
		t.Run(sc.data.GetName(), func(t *testing.T) {
			checkScenarioData(t, sc)
			// アクセスを挟んでも結果が変わらないことも確かめる（ルールはイベントの変種だけを見る）。
			for _, withAccesses := range []bool{false, true} {
				extra, missing := diff(gotLinks(t, sc, withAccesses), wantLinks(sc))
				for _, x := range extra {
					t.Errorf("unexpected link (accesses %v): %s", withAccesses, x)
				}
				for _, x := range missing {
					t.Errorf("missing link (accesses %v): %s", withAccesses, x)
				}
				extra, missing = diff(gotMerges(t, sc, withAccesses), wantMerges(sc))
				for _, x := range extra {
					t.Errorf("unexpected merge (accesses %v): %s", withAccesses, x)
				}
				for _, x := range missing {
					t.Errorf("missing merge (accesses %v): %s", withAccesses, x)
				}
			}
		})
	}
}
