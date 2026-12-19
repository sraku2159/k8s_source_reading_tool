package builtin_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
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
	componentbuiltin.KubeProxy,
}

// 行を確かめた版のタグが指すコミット（git ls-remote で確かめた）。
var (
	kubernetesV1_36_0 = domain.ResolvedSource{Spec: domain.SourceSpec{Ref: "v1.36.0"}, Commit: "ecf6decece6a6de25a57aad9ba90b6ce580f6f78"}
	kubernetesV1_37_0 = domain.ResolvedSource{Spec: domain.SourceSpec{Ref: "v1.37.0"}, Commit: "f54c212e3a2f75d674b717a9b29052b20b60aefc"}
	etcdV3_6_8        = domain.ResolvedSource{Spec: domain.SourceSpec{Ref: "v3.6.8"}, Commit: "4e814e204934c3c682d9e185db1dfb646d2510b3"}
	etcdV3_7_0        = domain.ResolvedSource{Spec: domain.SourceSpec{Ref: "v3.7.0"}, Commit: "4d71f7c83a2cef992d57abd3284edfaf66c91a4a"}
)

// checkedSources は、コンポーネントの参照先として行を確かめた版。
func checkedSources(c domain.ComponentName) []domain.ResolvedSource {
	if c == componentbuiltin.Etcd {
		return []domain.ResolvedSource{etcdV3_6_8, etcdV3_7_0}
	}
	return []domain.ResolvedSource{kubernetesV1_36_0, kubernetesV1_37_0}
}

func TestContract(t *testing.T) {
	for _, c := range components {
		// 確かめた版（行の定義を含む）と、知らない版（関数の入口と戻りだけ）。
		for _, src := range append(checkedSources(c), domain.ResolvedSource{Spec: domain.SourceSpec{Ref: "main"}, Commit: "0123456789abcdef0123456789abcdef01234567"}) {
			t.Run(string(c)+"@"+src.Spec.Ref, func(t *testing.T) {
				contract.RunProbeCatalog(t, func(t *testing.T) contract.ProbeCatalogFixture {
					return contract.ProbeCatalogFixture{Catalog: builtin.New(), Component: c, Source: src}
				})
			})
		}
	}
}

func probesFor(t *testing.T, c domain.ComponentName, src domain.ResolvedSource) []domain.Probe {
	t.Helper()
	probes, err := builtin.New().ProbesFor(context.Background(), c, src)
	if err != nil {
		t.Fatal(err)
	}
	return probes
}

func countPoint(probes []domain.Probe, point domain.ProbePoint) int {
	n := 0
	for _, p := range probes {
		if p.Point() == point {
			n++
		}
	}
	return n
}

// 確かめた2つの版で、定義は行番号のほかは同じ（関数と引数は両方の版で確かめた）。
func TestSameProbesForCheckedVersions(t *testing.T) {
	for _, c := range components {
		srcs := checkedSources(c)
		a, b := probesFor(t, c, srcs[0]), probesFor(t, c, srcs[1])
		ignoreLine := func(x, y domain.Probe) bool {
			x.Line, y.Line = 0, 0
			return equalProbe(x, y)
		}
		if !slices.EqualFunc(a, b, ignoreLine) {
			t.Errorf("%s: probes differ between %s and %s beyond line numbers", c, srcs[0].Spec.Ref, srcs[1].Spec.Ref)
		}
	}
}

// 行の定義は確かめた版でだけ返し、知らない版や書きかけの作業ツリーでは返さない。関数の入口と戻りの定義は版によらない。
func TestLinesOnlyForCheckedVersions(t *testing.T) {
	wantLines := map[domain.ComponentName]int{
		componentbuiltin.KubeControllerManager: 13, // 0002 の案C の行
		componentbuiltin.Etcd:                  2,  // 0009 の Txn の戻りの行と C3
	}
	for _, c := range components {
		known := checkedSources(c)[0]
		dirty := known
		dirty.Spec = domain.SourceSpec{Location: "/src", WorkingTree: true}
		dirty.WorkTree, dirty.Dirty = "/src", true
		clean := dirty
		clean.Dirty = false
		other := checkedSources(componentbuiltin.Etcd)[0]
		if c == componentbuiltin.Etcd {
			other = kubernetesV1_36_0
		}
		base := probesFor(t, c, domain.ResolvedSource{})
		if n := countPoint(base, domain.ProbeLine); n != 0 {
			t.Errorf("%s: %d line probes for an unknown source, want 0", c, n)
		}
		for name, tc := range map[string]struct {
			src  domain.ResolvedSource
			want int
		}{
			"checked tag":                 {known, wantLines[c]},
			"clean work tree at the tag":  {clean, wantLines[c]},
			"dirty work tree":             {dirty, 0},
			"tag of another repository":   {other, 0},
			"tag name without its commit": {domain.ResolvedSource{Spec: known.Spec}, 0},
		} {
			probes := probesFor(t, c, tc.src)
			if n := countPoint(probes, domain.ProbeLine); n != tc.want {
				t.Errorf("%s, %s: %d line probes, want %d", c, name, n, tc.want)
			}
			// 行のほかの定義は、参照先によらず同じ。
			var rest []domain.Probe
			for _, p := range probes {
				if p.Point() != domain.ProbeLine {
					rest = append(rest, p)
				}
			}
			if !slices.EqualFunc(rest, base, equalProbe) {
				t.Errorf("%s, %s: entry and return probes differ from those for an unknown source", c, name)
			}
		}
	}
}

// 同じ関数の入口と戻り（行）の観測は別の ID にする（#87 の申し送り）。ID はコンポーネントをまたいでも重ならない。
func TestProbeIDsAreUnique(t *testing.T) {
	ids := map[domain.ProbeID]bool{}
	for _, c := range components {
		for _, p := range probesFor(t, c, checkedSources(c)[0]) {
			if ids[p.ID] {
				t.Errorf("probe ID %s is used twice", p.ID)
			}
			ids[p.ID] = true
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
		builtin.ValueSucceeded, builtin.ValueExpectedRevision, builtin.ValueWatchID, builtin.ValueIndex,
		builtin.ValuePodIP, builtin.ValueServicePort, builtin.ValueChain, builtin.ValueClusterIPLen, builtin.ValuePort,
		builtin.ValueProtocol,
	}
	known = append(known, builtin.ValueClusterIPBytes...)
	for _, c := range components {
		for _, p := range probesFor(t, c, checkedSources(c)[0]) {
			for _, x := range p.Extract {
				if !slices.Contains(known, x.Name) {
					t.Errorf("probe %s extracts %q, which is not one of the known value names", p.ID, x.Name)
				}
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

// point は、tracepoint の loc が関数のどこを指すか。行は「パス:行」、戻りは return、ほかは関数の入口。
func (tp tracepoint) point() domain.ProbePoint {
	switch {
	case tp.Return:
		return domain.ProbeReturn
	case strings.Contains(tp.Loc, ".go:"):
		return domain.ProbeLine
	default:
		return domain.ProbeEntry
	}
}

// matches は、定義が tracepoint と同じ位置を指すか。行の tracepoint の loc は、実験のマシンの絶対パスか
// パスの末尾で書いてあるので、定義の File（リポジトリからの相対パス）が loc のパスの末尾に一致するかで比べる。
func (tp tracepoint) matches(p domain.Probe) bool {
	if p.Point() != tp.point() {
		return false
	}
	if tp.point() != domain.ProbeLine {
		return p.Function == tp.Loc
	}
	i := strings.LastIndex(tp.Loc, ":")
	path, line := tp.Loc[:i], tp.Loc[i+1:]
	return strconv.Itoa(p.Line) == line && (path == p.File || strings.HasSuffix("/"+p.File, "/"+path) || strings.HasSuffix(path, "/"+p.File))
}

// movedFromExperiment は、実験のあとで関数を変えた観測する箇所と、実験で置いた関数。取り出す値の式は実験と同じ。
// kcm-workqueue-add は、workqueue 自身が積み直す Add を観測しないよう、controller が呼ぶ delayingType の Add に
// 移した（#438。引数の名前 item は同じ）。
var movedFromExperiment = map[domain.ProbeID]string{
	"kcm-workqueue-add": "k8s.io/client-go/util/workqueue.(*Typed[string]).Add",
}

// notFromExperiment は、実験の tracepoint にない観測する箇所と、どこで確かめたか。Service へのアクセス（0030）の
// つなぎのために足したもので、式は本物のバイナリ（Kubernetes v1.36.0、-N -l）の DWARF で翻訳できることを確かめた。
var notFromExperiment = map[domain.ProbeID]string{
	"apiserver-pod-status":  "#680",
	"apiserver-etcd-delete": "#680",
}

// asInExperiment は、movedFromExperiment の観測する箇所の関数を、実験で置いた関数に戻した probes を返す。
func asInExperiment(probes []domain.Probe) []domain.Probe {
	out := slices.Clone(probes)
	for i, p := range out {
		if fn, ok := movedFromExperiment[p.ID]; ok {
			out[i].Function = fn
		}
	}
	return out
}

// TestCoversChosenExperimentProbes は、選んだ案の tracepoint をすべて定義が同じ位置で含み、定義の式が実験で読んだ
// 式のどれかであることを確かめる。行と戻りの式は、同じ関数の入口の tracepoint で読んだ式でもよい（etcd の Txn の
// 戻りの行のキーは、実験では入口で読んだ）。実験の行は Kubernetes v1.36.0 と etcd v3.6.8 のもの。定義は、ここに
// 挙げた実験の tracepoint のほかには何も持たない。実験のあとで関数を変えたものは movedFromExperiment で照らす。
func TestCoversChosenExperimentProbes(t *testing.T) {
	for _, tc := range []struct {
		file      string
		component domain.ComponentName
		source    domain.ResolvedSource
	}{
		// 0002 の案C。
		{"goroutine-corr/tracepoints/c.json", componentbuiltin.KubeControllerManager, kubernetesV1_36_0},
		// 0003 の案B。
		{"scheduler-queue/tracepoints/b.json", componentbuiltin.KubeScheduler, kubernetesV1_36_0},
		// 0009 の案A の kube-apiserver の側（C3 の実行でも同じものを使った）。
		{"apiserver-etcd-corr/tracepoints/a-apiserver.json", componentbuiltin.KubeAPIServer, kubernetesV1_36_0},
		// 0009 の C3。
		{"apiserver-etcd-corr/tracepoints/cloop-etcd.json", componentbuiltin.Etcd, etcdV3_6_8},
	} {
		t.Run(tc.file, func(t *testing.T) {
			tps := readTracepoints(t, tc.file)
			probes := asInExperiment(probesFor(t, tc.component, tc.source))
			entryVars := map[string][]string{}
			for _, tp := range tps {
				if tp.point() == domain.ProbeEntry {
					entryVars[tp.Loc] = tp.Vars
				}
			}
			used := map[domain.ProbeID]bool{}
			for _, tp := range tps {
				i := slices.IndexFunc(probes, tp.matches)
				if i < 0 {
					t.Errorf("tracepoint %s (%s) is not in the catalog", tp.Name, tp.Loc)
					continue
				}
				p := probes[i]
				used[p.ID] = true
				if len(p.Extract) == 0 {
					t.Errorf("probe %s extracts nothing", p.ID)
				}
				read := tp.Vars
				if tp.point() != domain.ProbeEntry {
					read = append(slices.Clone(read), entryVars[p.Function]...)
				}
				for _, x := range p.Extract {
					if !slices.Contains(read, x.Expr) {
						t.Errorf("probe %s reads %q, which tracepoint %s did not read %v", p.ID, x.Expr, tp.Name, read)
					}
				}
			}
			for _, p := range probes {
				if _, ok := notFromExperiment[p.ID]; !used[p.ID] && !ok {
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
	return a.ID == b.ID && a.Component == b.Component && a.Function == b.Function && a.File == b.File && a.Line == b.Line &&
		a.Return == b.Return && a.Detail == b.Detail &&
		a.Condition == b.Condition && a.StepKind == b.StepKind && slices.Equal(a.Extract, b.Extract)
}
