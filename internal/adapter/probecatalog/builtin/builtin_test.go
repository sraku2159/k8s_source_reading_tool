package builtin_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	componentbuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 観測する箇所の定義があるコンポーネント。フェーズ1のコントロールプレーンの4つすべて。
var components = []domain.ComponentName{
	componentbuiltin.Etcd,
	componentbuiltin.KubeAPIServer,
	componentbuiltin.KubeControllerManager,
	componentbuiltin.KubeScheduler,
}

func TestContract(t *testing.T) {
	for _, c := range components {
		t.Run(string(c), func(t *testing.T) {
			contract.RunProbeCatalog(t, func(t *testing.T) contract.ProbeCatalogFixture {
				return contract.ProbeCatalogFixture{
					Catalog:   builtin.New(),
					Component: c,
					Source:    domain.ResolvedSource{Spec: domain.SourceSpec{Ref: "v1.36.0"}, Commit: "ecf6decece6a6de25a57aad9ba90b6ce580f6f78"},
				}
			})
		})
	}
}

// 定義は参照先の版によらない（v1.36.0 と v1.37.0 で同じ関数と引数を確かめた）。
func TestSameProbesForCheckedVersions(t *testing.T) {
	c := builtin.New()
	for _, comp := range components {
		a, err := c.ProbesFor(context.Background(), comp, domain.ResolvedSource{Spec: domain.SourceSpec{Ref: "v1.36.0"}})
		if err != nil {
			t.Fatal(err)
		}
		b, err := c.ProbesFor(context.Background(), comp, domain.ResolvedSource{Spec: domain.SourceSpec{Ref: "v1.37.0"}})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.EqualFunc(a, b, equalProbe) {
			t.Errorf("%s: probes differ between v1.36.0 and v1.37.0", comp)
		}
	}
}

// 返した定義を書き換えても、次の呼び出しの結果は変わらない。
func TestProbesForReturnsCopies(t *testing.T) {
	c := builtin.New()
	ctx := context.Background()
	first, err := c.ProbesFor(ctx, componentbuiltin.Etcd, domain.ResolvedSource{})
	if err != nil {
		t.Fatal(err)
	}
	first[0].Function = "changed"
	first[0].Extract[0].Expr = "changed"
	second, err := c.ProbesFor(ctx, componentbuiltin.Etcd, domain.ResolvedSource{})
	if err != nil {
		t.Fatal(err)
	}
	if second[0].Function == "changed" || second[0].Extract[0].Expr == "changed" {
		t.Error("changing the returned probes changed the catalog")
	}
}

// 値の名前は関連付けのルール（#32）との約束なので、名前の一覧の外の名前を使わない。
func TestExtractionNamesAreKnown(t *testing.T) {
	known := []string{
		builtin.ValueUID, builtin.ValueNamespace, builtin.ValueName, builtin.ValueResourceVersion,
		builtin.ValueOwnerUID, builtin.ValueGenerateName, builtin.ValueResource, builtin.ValueKey,
		builtin.ValueRevision, builtin.ValueNode, builtin.ValueAttempts, builtin.ValueCode, builtin.ValueParentGoroutine,
	}
	for _, p := range builtin.Probes() {
		for _, x := range p.Extract {
			if !slices.Contains(known, x.Name) {
				t.Errorf("probe %s extracts %q, which is not one of the known value names", p.ID, x.Name)
			}
		}
	}
}

// tracepoint は、実験で使った tracepoints/*.json の1件。
type tracepoint struct {
	Name   string   `json:"name"`
	Loc    string   `json:"loc"`
	Return bool     `json:"return"`
	Vars   []string `json:"vars"`
}

// atFunctionEntry は、loc が関数の入口を指すか。行（パス:行）と戻りは domain.Probe でまだ書けない（#87）。
func (tp tracepoint) atFunctionEntry() bool {
	return !tp.Return && !strings.Contains(tp.Loc, ".go:")
}

// TestCoversChosenExperimentProbes は、選んだ案の tracepoint のうち、関数の入口のものをすべて定義が含み、
// 定義の式が実験で読んだ式のどれかであることを確かめる。行と戻りの tracepoint は #89 で足すので、その数を固定する。
// 定義は、ここに挙げた実験の tracepoint のほかには何も持たない。
func TestCoversChosenExperimentProbes(t *testing.T) {
	for _, tc := range []struct {
		file      string
		component domain.ComponentName
		// deferred は、行か戻りにあるので #89 まで入れない tracepoint の数。
		deferred int
	}{
		// 0002 の案C。
		{"goroutine-corr/tracepoints/c.json", componentbuiltin.KubeControllerManager, 13},
		// 0003 の案B。
		{"scheduler-queue/tracepoints/b.json", componentbuiltin.KubeScheduler, 0},
		// 0009 の案A の kube-apiserver の側（C3 の実行でも同じものを使った）。OptimisticPut の戻りは #89。
		{"apiserver-etcd-corr/tracepoints/a-apiserver.json", componentbuiltin.KubeAPIServer, 1},
		// 0009 の C3。Txn の戻りの行と sendLoop の行は #89。
		{"apiserver-etcd-corr/tracepoints/cloop-etcd.json", componentbuiltin.Etcd, 2},
	} {
		t.Run(tc.file, func(t *testing.T) {
			tps := readTracepoints(t, tc.file)
			probes, err := builtin.New().ProbesFor(context.Background(), tc.component, domain.ResolvedSource{})
			if err != nil {
				t.Fatal(err)
			}
			byFunction := map[string]domain.Probe{}
			for _, p := range probes {
				byFunction[p.Function] = p
			}
			deferred := 0
			used := map[string]bool{}
			for _, tp := range tps {
				if !tp.atFunctionEntry() {
					deferred++
					continue
				}
				p, ok := byFunction[tp.Loc]
				if !ok {
					t.Errorf("tracepoint %s (%s) is not in the catalog", tp.Name, tp.Loc)
					continue
				}
				used[tp.Loc] = true
				if len(p.Extract) == 0 {
					t.Errorf("probe %s extracts nothing", p.ID)
				}
				for _, x := range p.Extract {
					if !slices.Contains(tp.Vars, x.Expr) {
						t.Errorf("probe %s reads %q, which tracepoint %s did not read %v", p.ID, x.Expr, tp.Name, tp.Vars)
					}
				}
			}
			if deferred != tc.deferred {
				t.Errorf("%d tracepoints are at a line or a return, want %d", deferred, tc.deferred)
			}
			for _, p := range probes {
				if !used[p.Function] {
					t.Errorf("probe %s (%s) is not a chosen tracepoint of %s", p.ID, p.Function, tc.file)
				}
			}
		})
	}
}

func readTracepoints(t *testing.T, name string) []tracepoint {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "experiments", filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	var tps []tracepoint
	if err := json.Unmarshal(data, &tps); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if len(tps) == 0 {
		t.Fatalf("%s has no tracepoints", name)
	}
	return tps
}

func equalProbe(a, b domain.Probe) bool {
	return a.ID == b.ID && a.Component == b.Component && a.Function == b.Function && a.Detail == b.Detail &&
		a.Condition == b.Condition && a.StepKind == b.StepKind && slices.Equal(a.Extract, b.Extract)
}
