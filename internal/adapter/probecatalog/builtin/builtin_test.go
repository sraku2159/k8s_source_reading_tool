package builtin_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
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

// テストのソース（testdata）を持つタグが指すコミット（git ls-remote で確かめた）。
var (
	kubernetesV1_36_0 = domain.ResolvedSource{Spec: domain.SourceSpec{Ref: "v1.36.0"}, Commit: "ecf6decece6a6de25a57aad9ba90b6ce580f6f78"}
	etcdV3_6_8        = domain.ResolvedSource{Spec: domain.SourceSpec{Ref: "v3.6.8"}, Commit: "4e814e204934c3c682d9e185db1dfb646d2510b3"}
	unknownCommit     = domain.ResolvedSource{Spec: domain.SourceSpec{Ref: "main"}, Commit: "0123456789abcdef0123456789abcdef01234567"}
)

// sourceOf は、コンポーネントの参照先にするテストのソース。
func sourceOf(c domain.ComponentName) domain.ResolvedSource {
	if c == componentbuiltin.Etcd {
		return etcdV3_6_8
	}
	return kubernetesV1_36_0
}

// testdataBrowser は、testdata のソースを読む builtin.FileReader。コミットごとに testdata のディレクトリを引き、
// パスに .txt を足したファイルを読む（testdata/README.md）。知らないコミットとないファイルには domain.ErrNotFound を
// 返す。reads は、読んだ回数。
type testdataBrowser struct {
	mu    sync.Mutex
	reads int
}

var testdataDirs = map[string]string{
	kubernetesV1_36_0.Commit: "kubernetes-v1.36.0",
	etcdV3_6_8.Commit:        "etcd-v3.6.8",
}

func (b *testdataBrowser) ReadFile(_ context.Context, src domain.ResolvedSource, path string) ([]byte, error) {
	b.mu.Lock()
	b.reads++
	b.mu.Unlock()
	dir, ok := testdataDirs[src.Commit]
	if !ok {
		return nil, fmt.Errorf("commit %s: %w", src.Commit, domain.ErrNotFound)
	}
	data, err := os.ReadFile(filepath.Join("testdata", dir, filepath.FromSlash(path)+".txt"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%s: %w", path, domain.ErrNotFound)
	}
	return data, err
}

func newCatalog(t *testing.T) *builtin.Catalog {
	t.Helper()
	c, err := builtin.New(&testdataBrowser{})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestNewNeedsBrowser(t *testing.T) {
	if _, err := builtin.New(nil); err == nil {
		t.Error("New(nil) succeeded")
	}
}

func TestContract(t *testing.T) {
	for _, c := range components {
		// 行が見つかるソース（行の定義を含む）と、知らないコミット（関数の入口と戻りだけ）。
		for _, src := range []domain.ResolvedSource{sourceOf(c), unknownCommit} {
			t.Run(string(c)+"@"+src.Spec.Ref, func(t *testing.T) {
				// 知らないコミットではファイルが読めないので、行の定義のあるコンポーネントには置けなかった定義がある。
				unplaced := src == unknownCommit && (c == componentbuiltin.KubeControllerManager || c == componentbuiltin.Etcd)
				contract.RunProbeCatalog(t, func(t *testing.T) contract.ProbeCatalogFixture {
					return contract.ProbeCatalogFixture{Catalog: newCatalog(t), Component: c, Source: src, Unplaced: unplaced}
				})
			})
		}
	}
}

func probesFor(t *testing.T, c domain.ComponentName, src domain.ResolvedSource) []domain.Probe {
	t.Helper()
	probes, err := newCatalog(t).ProbesFor(context.Background(), c, src)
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

// 行の定義は、参照先のソースで行が見つかるときだけ返し、知らないコミット、ファイルのない参照先、書きかけの作業ツリー
// では返さない。関数の入口と戻りの定義は参照先によらない。
func TestLinesFromSource(t *testing.T) {
	wantLines := map[domain.ComponentName]int{
		componentbuiltin.KubeControllerManager: 13, // 0002 の案C の行
		componentbuiltin.Etcd:                  2,  // 0009 の Txn の戻りの行と C3
	}
	for _, c := range components {
		known := sourceOf(c)
		dirty := known
		dirty.Spec = domain.SourceSpec{Location: "/src", WorkingTree: true}
		dirty.WorkTree, dirty.Dirty = "/src", true
		clean := dirty
		clean.Dirty = false
		other := etcdV3_6_8
		if c == componentbuiltin.Etcd {
			other = kubernetesV1_36_0
		}
		base := probesFor(t, c, domain.ResolvedSource{})
		if n := countPoint(base, domain.ProbeLine); n != 0 {
			t.Errorf("%s: %d line probes for a source without a commit, want 0", c, n)
		}
		for name, tc := range map[string]struct {
			src  domain.ResolvedSource
			want int
		}{
			"tag":                         {known, wantLines[c]},
			"clean work tree at the tag":  {clean, wantLines[c]},
			"dirty work tree":             {dirty, 0},
			"unknown commit":              {unknownCommit, 0},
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
				t.Errorf("%s, %s: entry and return probes differ from those for a source without a commit", c, name)
			}
		}
	}
}

// 行の定義を置けなかった理由は、参照先ごとに決まる。行が見つかるソースでは何も返さない。
func TestUnplacedFor(t *testing.T) {
	c := newCatalog(t)
	ctx := context.Background()
	component := componentbuiltin.KubeControllerManager
	dirty := kubernetesV1_36_0
	dirty.WorkTree, dirty.Dirty = "/src", true
	for name, tc := range map[string]struct {
		src    domain.ResolvedSource
		reason domain.UnplacedReason
		n      int
	}{
		"tag":             {kubernetesV1_36_0, "", 0},
		"dirty work tree": {dirty, domain.UnplacedUncommittedChanges, 13},
		"unknown commit":  {unknownCommit, domain.UnplacedFileMissing, 13},
		"no commit":       {domain.ResolvedSource{}, "", 0},
	} {
		got, err := c.UnplacedFor(ctx, component, tc.src)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != tc.n {
			t.Errorf("%s: %d unplaced probes, want %d", name, len(got), tc.n)
		}
		for _, u := range got {
			if u.Reason != tc.reason || u.Point != domain.ProbeLine || u.Probe.Line != 0 {
				t.Errorf("%s: %s is %s at %s line %d, want %s at a line with no number", name, u.Probe.ID, u.Reason, u.Point, u.Probe.Line, tc.reason)
			}
		}
	}
	// 入口と戻りの定義しかないコンポーネントは、まだ確かめないので何も返さない。
	if got, err := c.UnplacedFor(ctx, componentbuiltin.KubeScheduler, unknownCommit); err != nil || len(got) != 0 {
		t.Errorf("kube-scheduler: %d unplaced probes, %v, want none", len(got), err)
	}
}

// 行を探した結果はコミットごとに覚え、同じコミットのファイルを読み直さない。ないファイルの結果も覚える。
func TestPlacementsAreRemembered(t *testing.T) {
	b := &testdataBrowser{}
	c, err := builtin.New(b)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, src := range []domain.ResolvedSource{kubernetesV1_36_0, unknownCommit} {
		if _, err := c.ProbesFor(ctx, componentbuiltin.KubeControllerManager, src); err != nil {
			t.Fatal(err)
		}
	}
	first := b.reads
	// 4つのファイル（deployment_controller.go、queue.go、sync.go、replica_set.go）を、コミットごとに1回ずつ。
	if first != 8 {
		t.Errorf("read %d files, want 8", first)
	}
	for _, src := range []domain.ResolvedSource{kubernetesV1_36_0, unknownCommit} {
		if _, err := c.ProbesFor(ctx, componentbuiltin.KubeControllerManager, src); err != nil {
			t.Fatal(err)
		}
	}
	if b.reads != first {
		t.Errorf("read %d more files for the same commits", b.reads-first)
	}
}

func TestProbeIDsAreUnique(t *testing.T) {
	ids := map[domain.ProbeID]bool{}
	for _, c := range components {
		for _, p := range probesFor(t, c, sourceOf(c)) {
			if ids[p.ID] {
				t.Errorf("probe ID %s is used twice", p.ID)
			}
			ids[p.ID] = true
		}
	}
}

// 返した定義を書き換えても、次の呼び出しの結果は変わらない。
func TestProbesForReturnsCopies(t *testing.T) {
	c := newCatalog(t)
	ctx := context.Background()
	// 行の定義（覚えた結果から返すもの）も含める。
	first, err := c.ProbesFor(ctx, componentbuiltin.Etcd, etcdV3_6_8)
	if err != nil {
		t.Fatal(err)
	}
	for i := range first {
		first[i].Function = "changed"
		first[i].Extract[0].Expr = "changed"
	}
	second, err := c.ProbesFor(ctx, componentbuiltin.Etcd, etcdV3_6_8)
	if err != nil {
		t.Fatal(err)
	}
	if countPoint(second, domain.ProbeLine) == 0 {
		t.Fatal("no line probes")
	}
	for _, p := range second {
		if p.Function == "changed" || p.Extract[0].Expr == "changed" {
			t.Errorf("changing the returned probe %s changed the catalog", p.ID)
		}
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
		for _, p := range probesFor(t, c, sourceOf(c)) {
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
