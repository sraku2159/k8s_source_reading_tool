package file

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

var update = flag.Bool("update", false, "testdata/golden を書き直す")

func newStore(t *testing.T, root string) *Store {
	t.Helper()
	s, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// TestContract は、要件の「トレースの保存先をフェイク実装に差し替えて、トレースを保存してから開き直す」行と
// 「拡張が必要なところごとに契約テストを実行する」行を、本物の実装で確かめる。
func TestContract(t *testing.T) {
	contract.RunTraceStore(t, func(t *testing.T) contract.TraceStoreFixture {
		root := t.TempDir()
		s := newStore(t, root)
		return contract.TraceStoreFixture{
			Store:  s,
			Reopen: func(t *testing.T) port.TraceStore { return newStore(t, root) },
			Break: func(t *testing.T, id domain.TraceID) {
				must(t, os.WriteFile(filepath.Join(s.dir(id), metaFile), []byte(`{"format": "kaidoku-dev/tr`), 0o600))
			},
		}
	})
}

// TestVersion4WithoutLateFiles は、restarts.jsonl と accesses.jsonl を足す前に作ったバージョン 4 のトレース（ファイルが
// ない）を、起動し直したマークとアクセスがないものとして読み、書き足せないことを確かめる。
func TestVersion4WithoutLateFiles(t *testing.T) {
	ctx := t.Context()
	s := newStore(t, t.TempDir())
	header, steps, values, _ := sampleTrace()
	id, err := s.Create(ctx, header)
	if err != nil {
		t.Fatal(err)
	}
	must(t, s.AppendStep(ctx, id, steps[0], values[0]))
	for _, name := range []string{restartsFile, accessesFile, lossesFile} {
		must(t, os.Remove(filepath.Join(s.dir(id), name)))
	}
	setFormatVersion(t, filepath.Join(s.dir(id), metaFile), 4)

	got, err := s.Get(ctx, id)
	if err != nil || got.Restarts != nil || got.Accesses != nil || len(got.Steps) != 1 {
		t.Fatalf("Get of version 4 without the files = %+v, %v, want one step and no restart marks or accesses", got, err)
	}
	if err := s.AppendRestart(ctx, id, sampleRestarts()[0]); !errors.Is(err, domain.ErrTraceFinished) {
		t.Errorf("AppendRestart to version 4 = %v, want ErrTraceFinished", err)
	}
	// 消した記録は、バージョン 4 のトレースにも足せる（バージョン 4 にも関数の入口のスナップショットのマークがあるため）。
	if got.CaptureDeletions != nil {
		t.Errorf("CaptureDeletions of version 4 without the file = %+v, want none", got.CaptureDeletions)
	}
	must(t, s.AppendCaptureDeletion(ctx, id, sampleCaptureDeletions()[0]))
	got, err = s.Get(ctx, id)
	if err != nil || !reflect.DeepEqual(got.CaptureDeletions, sampleCaptureDeletions()) {
		t.Errorf("CaptureDeletions of version 4 = %+v, %v, want %+v", got.CaptureDeletions, err, sampleCaptureDeletions())
	}
}

// setFormatVersion は、meta.json の形式のバージョンを version に書き換える。
func setFormatVersion(t *testing.T, path string, version int) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cur := fmt.Sprintf(`"version": %d`, formatVersion)
	if !strings.Contains(string(data), cur) {
		t.Fatalf("meta.json has no %s", cur)
	}
	data = []byte(strings.Replace(string(data), cur, fmt.Sprintf(`"version": %d`, version), 1))
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestNewRejectsRelativeRoot(t *testing.T) {
	if _, err := New("traces"); !errors.Is(err, domain.ErrInvalidPath) {
		t.Fatalf("New(relative) = %v, want ErrInvalidPath", err)
	}
}

func sampleTrace() (domain.TraceHeader, []domain.Step, []domain.StepValues, domain.TraceResult) {
	at := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	header := domain.TraceHeader{
		Object: domain.SubmittedObject{
			GVK:       domain.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"},
			Namespace: "default", Name: "sample", Operation: domain.OperationCreate,
		},
		Source: domain.ResolvedSource{
			Spec:   domain.SourceSpec{Location: "https://github.com/kubernetes/kubernetes", Ref: "v1.36.0"},
			Commit: "c0ffee", RemoteURL: "https://github.com/kubernetes/kubernetes",
		},
		Sources: map[domain.ComponentName]domain.ResolvedSource{
			"kube-apiserver": {
				Spec:   domain.SourceSpec{Location: "https://github.com/kubernetes/kubernetes", Ref: "v1.36.0"},
				Commit: "c0ffee", RemoteURL: "https://github.com/kubernetes/kubernetes",
			},
			"kube-controller-manager": {
				Spec:   domain.SourceSpec{Location: "https://github.com/kubernetes/kubernetes", Ref: "v1.35.0"},
				Commit: "decade", RemoteURL: "https://github.com/kubernetes/kubernetes",
			},
		},
		Settings: map[domain.ComponentName]domain.Settings{
			"kube-controller-manager": {Flags: map[string]string{"concurrent-deployment-syncs": "5"}},
		},
		Edits: map[domain.ComponentName]domain.EditVersionID{"kube-controller-manager": "e1"},
		Unplaced: map[domain.ComponentName][]domain.UnplacedProbe{
			"kube-scheduler": {
				{
					Probe: domain.Probe{ID: "scheduler-assume", Component: "kube-scheduler", Function: "k8s.io/kubernetes/pkg/scheduler.(*Scheduler).assume", StepKind: "scheduler-assume"},
					Point: domain.ProbeEntry, Reason: domain.UnplacedVariableMissing, Variables: []string{"assumedPodInfo"},
				},
				{
					Probe: domain.Probe{ID: "kcm-workqueue-push", Component: "kube-scheduler", Function: "k8s.io/client-go/util/workqueue.(*Typed[string]).Add", File: "staging/src/k8s.io/client-go/util/workqueue/queue.go", StepKind: "workqueue-push"},
					Point: domain.ProbeLine, Reason: domain.UnplacedLineAmbiguous, Lines: []int{249, 260},
				},
			},
		},
		StartedAt: at,
	}
	steps := []domain.Step{
		{
			ID: "s1", Probe: "apiserver-create", Component: "kube-apiserver", Kind: "apiserver-create",
			Function: "k8s.io/apiserver/pkg/endpoints/handlers.CreateResource", Goroutine: 10, Time: at,
			Stack: []domain.Frame{{Function: "k8s.io/apiserver/pkg/endpoints/handlers.CreateResource", File: "staging/src/k8s.io/apiserver/pkg/endpoints/handlers/create.go", Line: 52}},
			Keys:  []domain.CorrelationKey{{Kind: domain.KeyAuditID, Value: "audit-1"}},
		},
		{
			ID: "s2", Probe: "etcd-write", Component: "kube-apiserver", Kind: "etcd-write",
			Function: "k8s.io/apiserver/pkg/storage/etcd3.(*store).Create", Goroutine: 10, Time: at.Add(time.Millisecond),
			Keys: []domain.CorrelationKey{{Kind: domain.KeyAuditID, Value: "audit-1"}, {Kind: domain.KeyResourceVersion, Value: "101"}},
		},
	}
	values := []domain.StepValues{
		{Frames: []domain.FrameValues{{Args: []domain.Value{{Name: "scope", Type: "*handlers.RequestScope", Text: "0xc000123456", Ref: "ref-1"}}}}},
		{Frames: []domain.FrameValues{{Locals: []domain.Value{
			{Name: "obj", Type: "runtime.Object", ConcreteType: "*apps.Deployment", Text: "*apps.Deployment{...}"},
			{Name: "rv", Type: "string", Unreadable: "no location in the debug information"},
		}}}},
	}
	result := domain.TraceResult{
		Links:      []domain.Link{{From: "s1", To: "s2", Rule: "audit-id", Basis: []domain.CorrelationKey{{Kind: domain.KeyAuditID, Value: "audit-1"}}}},
		Overhead:   &domain.Overhead{WithTracing: 1500 * time.Millisecond, WithoutTracing: 200 * time.Millisecond},
		FinishedAt: at.Add(time.Second),
	}
	return header, steps, values, result
}

// sampleMarks は、sampleTrace の1つ目のステップのあとに取ったスナップショットのマーク。
func sampleMarks() []domain.SnapshotMark {
	return []domain.SnapshotMark{{ID: "snap-0123456789abcdef", TakenAt: time.Date(2026, 12, 6, 10, 0, 0, 500_000_000, time.UTC)}}
}

// sampleRestarts は、sampleTrace の1つ目のステップのあとに起動し直したマーク。
func sampleRestarts() []domain.RestartMark {
	return []domain.RestartMark{{
		Component: "kube-controller-manager",
		At:        time.Date(2026, 12, 6, 10, 0, 0, 700_000_000, time.UTC),
		Reason:    domain.RestartLeaderLost,
	}}
}

func sampleAccesses() []domain.TraceAccess {
	return []domain.TraceAccess{{
		ID: "a1",
		Access: domain.Access{
			Component: "kube-proxy-0",
			Time:      time.Date(2026, 12, 6, 10, 0, 0, 800_000_000, time.UTC),
			Flow: domain.FlowFacts{
				Protocol: domain.FlowTCP,
				Hook:     domain.FlowPrerouting,
				Original: domain.FlowTuple{SrcIP: "10.244.0.5", SrcPort: 40000, DstIP: "10.96.0.100", DstPort: 80},
				Reply:    domain.FlowTuple{SrcIP: "10.244.0.7", SrcPort: 8080, DstIP: "10.244.0.5", DstPort: 40000},
			},
		},
	}}
}

// sampleLosses は、sampleTrace の1つ目のステップのあとに届いた捨てた数の通知。
func sampleLosses() []domain.TraceLoss {
	return []domain.TraceLoss{{
		ID:   "l1",
		Lost: domain.LostEvents{Component: "kube-apiserver", Time: time.Date(2026, 12, 6, 10, 0, 0, 900_000_000, time.UTC), Count: 7},
	}}
}

// sampleCaptureDeletions は、sampleTrace を完了したあとに足した、マークが指すスナップショットを消した記録。
func sampleCaptureDeletions() []domain.CaptureDeletion {
	return []domain.CaptureDeletion{{
		Capture: "c1", At: time.Date(2026, 12, 6, 11, 0, 0, 0, time.UTC), Reason: domain.CaptureDeletedForSpace,
	}}
}

func record(t *testing.T, s *Store) domain.TraceID {
	t.Helper()
	ctx := context.Background()
	header, steps, values, result := sampleTrace()
	id, err := s.Create(ctx, header)
	if err != nil {
		t.Fatal(err)
	}
	for i := range steps {
		if err := s.AppendStep(ctx, id, steps[i], values[i]); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			for _, m := range sampleMarks() {
				if err := s.AppendSnapshot(ctx, id, m); err != nil {
					t.Fatal(err)
				}
			}
			for _, m := range sampleRestarts() {
				if err := s.AppendRestart(ctx, id, m); err != nil {
					t.Fatal(err)
				}
			}
			for _, a := range sampleAccesses() {
				if err := s.AppendAccess(ctx, id, a); err != nil {
					t.Fatal(err)
				}
			}
			for _, l := range sampleLosses() {
				if err := s.AppendLoss(ctx, id, l); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	if err := s.Finish(ctx, id, result); err != nil {
		t.Fatal(err)
	}
	for _, d := range sampleCaptureDeletions() {
		if err := s.AppendCaptureDeletion(ctx, id, d); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

// TestGoldenFormat は、保存の形式が変わっていないことを確かめる。domain の型を変えてこのテストが落ちたら、
// formatVersion を上げてから -update で書き直す。testdata/golden の今のバージョンのトレースを読めることも確かめる。
func TestGoldenFormat(t *testing.T) {
	const goldenID = "20261206T100000.000Z-000000000000"
	golden := filepath.Join("testdata", "golden", goldenID)
	s := newStore(t, t.TempDir())
	s.now = func() time.Time { return time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC) }
	id := record(t, s)
	for _, name := range []string{metaFile, stepsFile, valuesFile, marksFile, restartsFile, accessesFile, lossesFile, resultFile, captureDeletionsFile} {
		got, err := os.ReadFile(filepath.Join(s.dir(id), name))
		if err != nil {
			t.Fatal(err)
		}
		got = []byte(strings.ReplaceAll(string(got), string(id), goldenID))
		if *update {
			if err := os.MkdirAll(golden, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(golden, name), got, 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(filepath.Join(golden, name))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != string(want) {
			t.Errorf("%s changed: bump formatVersion and run with -update\ngot:\n%s\nwant:\n%s", name, got, want)
		}
	}

	r := newStore(t, filepath.Join(mustAbs(t, "testdata"), "golden"))
	header, steps, values, result := sampleTrace()
	got, err := r.Get(context.Background(), goldenID)
	if err != nil {
		t.Fatal(err)
	}
	want := domain.Trace{ID: goldenID, Header: header, Steps: steps, Snapshots: sampleMarks(), Restarts: sampleRestarts(), Accesses: sampleAccesses(), Losses: sampleLosses(), CaptureDeletions: sampleCaptureDeletions(), Result: &result}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Get(golden) = %+v, want %+v", got, want)
	}
	v, err := r.LoadValues(context.Background(), goldenID, "s2")
	if err != nil || !reflect.DeepEqual(v, values[1]) {
		t.Errorf("LoadValues(golden, s2) = %+v, %v, want %+v", v, err, values[1])
	}
}

// TestReadsVersion6 は、バージョン 6 のトレースを読めることを確かめる。testdata/v6 はバージョン 6 のときの testdata/golden のコピーで、
// Header にコンポーネントごとの参照先（sources）がない。
func TestReadsVersion6(t *testing.T) {
	const id = "20261206T100000.000Z-000000000000"
	r := newStore(t, filepath.Join(mustAbs(t, "testdata"), "v6"))
	header, steps, values, result := sampleTrace()
	header.Sources = nil // バージョン 6 にはコンポーネントごとの参照先がない
	got, err := r.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	want := domain.Trace{ID: id, Header: header, Steps: steps, Snapshots: sampleMarks(), Restarts: sampleRestarts(), Accesses: sampleAccesses(), Losses: sampleLosses(), CaptureDeletions: sampleCaptureDeletions(), Result: &result}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Get(v6) = %+v, want %+v", got, want)
	}
	for i, st := range steps {
		v, err := r.LoadValues(context.Background(), id, st.ID)
		if err != nil || !reflect.DeepEqual(v, values[i]) {
			t.Errorf("LoadValues(v6, %s) = %+v, %v, want %+v", st.ID, v, err, values[i])
		}
	}
}

// TestReadsVersion5 は、バージョン 5 のトレースを読めることを確かめる。testdata/v5 はバージョン 5 のときの testdata/golden のコピーで、
// Header に置けなかった定義（unplaced）がない。
func TestReadsVersion5(t *testing.T) {
	const id = "20261206T100000.000Z-000000000000"
	r := newStore(t, filepath.Join(mustAbs(t, "testdata"), "v5"))
	header, steps, values, result := sampleTrace()
	header.Sources = nil  // バージョン 5 にはコンポーネントごとの参照先がない
	header.Unplaced = nil // バージョン 5 には置けなかった定義がない
	got, err := r.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	want := domain.Trace{ID: id, Header: header, Steps: steps, Snapshots: sampleMarks(), Restarts: sampleRestarts(), Accesses: sampleAccesses(), Losses: sampleLosses(), CaptureDeletions: sampleCaptureDeletions(), Result: &result}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Get(v5) = %+v, want %+v", got, want)
	}
	for i, st := range steps {
		v, err := r.LoadValues(context.Background(), id, st.ID)
		if err != nil || !reflect.DeepEqual(v, values[i]) {
			t.Errorf("LoadValues(v5, %s) = %+v, %v, want %+v", st.ID, v, err, values[i])
		}
	}
}

// TestReadsVersion4 は、バージョン 4 のトレースを読めることを確かめる。testdata/v4 はバージョン 4 のときの testdata/golden のコピーに、
// バージョン 4 の書き方で捨てた数のステップ（steps.jsonl の lost、values.jsonl の空の値、result.json の uncorrelated）を
// 1つ足したもの。捨てた数のステップは捨てた数の通知に移り、関連付けられなかった処理から外れる（0032）。
func TestReadsVersion4(t *testing.T) {
	const id = "20261206T100000.000Z-000000000000"
	r := newStore(t, filepath.Join(mustAbs(t, "testdata"), "v4"))
	header, steps, values, result := sampleTrace()
	header.Sources = nil  // バージョン 4 にはコンポーネントごとの参照先がない
	header.Unplaced = nil // バージョン 4 には置けなかった定義がない
	got, err := r.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	want := domain.Trace{ID: id, Header: header, Steps: steps, Snapshots: sampleMarks(), Restarts: sampleRestarts(), Accesses: sampleAccesses(), Losses: sampleLosses(), Result: &result}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Get(v4) = %+v, want %+v", got, want)
	}
	if err := got.Validate(); err != nil {
		t.Errorf("Get(v4) is invalid: %v", err)
	}
	for i, st := range steps {
		v, err := r.LoadValues(context.Background(), id, st.ID)
		if err != nil || !reflect.DeepEqual(v, values[i]) {
			t.Errorf("LoadValues(v4, %s) = %+v, %v, want %+v", st.ID, v, err, values[i])
		}
	}
}

// TestReadsVersion3 は、バージョン 3 のトレース（domain の構造体をそのまま書いた形で、マークがないバージョン）を読めることを
// 確かめる。testdata/v3 はバージョン 3 のときの testdata/golden のコピー。
func TestReadsVersion3(t *testing.T) {
	const id = "20261206T100000.000Z-000000000000"
	r := newStore(t, filepath.Join(mustAbs(t, "testdata"), "v3"))
	header, steps, values, result := sampleTrace()
	header.Edits = nil // バージョン 3 には書き換えのバージョンがない
	header.Unplaced = nil
	header.Sources = nil
	got, err := r.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	want := domain.Trace{ID: id, Header: header, Steps: steps, Result: &result}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Get(v3) = %+v, want %+v", got, want)
	}
	for i, st := range steps {
		v, err := r.LoadValues(context.Background(), id, st.ID)
		if err != nil || !reflect.DeepEqual(v, values[i]) {
			t.Errorf("LoadValues(v3, %s) = %+v, %v, want %+v", st.ID, v, err, values[i])
		}
	}
	list, err := r.List(context.Background(), domain.TraceFilter{})
	if err != nil || len(list) != 1 || !reflect.DeepEqual(list[0], want.Summarize()) {
		t.Errorf("List(v3) = %+v, %v, want [%+v]", list, err, want.Summarize())
	}
}

// TestOlderVersionsAreReadOnly は、古いバージョンのトレースに書き足そうとすると、バージョンの違う行を混ぜずに
// domain.ErrTraceFinished を返すことを確かめる。
func TestOlderVersionsAreReadOnly(t *testing.T) {
	const id = "20261206T100000.000Z-000000000000"
	root := t.TempDir()
	src := filepath.Join("testdata", "v3", id)
	if err := os.Mkdir(filepath.Join(root, id), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{metaFile, stepsFile, valuesFile} { // result.json はコピーせず、記録の途中にする
		data, err := os.ReadFile(filepath.Join(src, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, id, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s := newStore(t, root)
	ctx := context.Background()
	_, steps, values, _ := sampleTrace()
	if err := s.AppendStep(ctx, id, steps[0], values[0]); !errors.Is(err, domain.ErrTraceFinished) {
		t.Errorf("AppendStep to a version 3 trace = %v, want ErrTraceFinished", err)
	}
	if err := s.AppendSnapshot(ctx, id, sampleMarks()[0]); !errors.Is(err, domain.ErrTraceFinished) {
		t.Errorf("AppendSnapshot to a version 3 trace = %v, want ErrTraceFinished", err)
	}
	if err := s.Finish(ctx, id, domain.TraceResult{}); !errors.Is(err, domain.ErrTraceFinished) {
		t.Errorf("Finish a version 3 trace = %v, want ErrTraceFinished", err)
	}
	if err := s.AppendCaptureDeletion(ctx, id, sampleCaptureDeletions()[0]); !errors.Is(err, domain.ErrTraceFinished) {
		t.Errorf("AppendCaptureDeletion to a version 3 trace = %v, want ErrTraceFinished", err)
	}
	got, err := s.Get(ctx, id)
	if err != nil || len(got.Steps) != len(steps) {
		t.Errorf("Get after refused writes = %d steps, %v; want the trace unchanged", len(got.Steps), err)
	}
	// 書き足せないので、記録の途中ではなく、途中で終わったトレースとして読む。
	if want := (&domain.TraceResult{Interrupted: true}); !reflect.DeepEqual(got.Result, want) {
		t.Errorf("result = %+v, want %+v", got.Result, want)
	}
	if list, err := s.List(ctx, domain.TraceFilter{}); err != nil || len(list) != 1 || !list[0].Finished || !list[0].Interrupted {
		t.Errorf("List = %+v, %v, want one interrupted trace", list, err)
	}
}

// TestReadsVersion2 は、バージョン 2 のトレース（読めなかった値のフラグがないバージョン）を読めることを確かめる。バージョン 2 には
// Value.Unreadable がないので、すべての値を読めた値として読む。testdata/v2 はバージョン 2 のときの testdata/golden のコピー。
func TestReadsVersion2(t *testing.T) {
	const id = "20261206T100000.000Z-000000000000"
	r := newStore(t, filepath.Join(mustAbs(t, "testdata"), "v2"))
	header, steps, values, result := sampleTrace()
	header.Edits = nil // バージョン 2 には書き換えのバージョンがない
	header.Unplaced = nil
	header.Sources = nil
	got, err := r.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	want := domain.Trace{ID: id, Header: header, Steps: steps, Result: &result}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Get(v2) = %+v, want %+v", got, want)
	}
	v, err := r.LoadValues(context.Background(), id, "s1")
	if err != nil || !reflect.DeepEqual(v, values[0]) {
		t.Errorf("LoadValues(v2, s1) = %+v, %v, want %+v", v, err, values[0])
	}
	v, err = r.LoadValues(context.Background(), id, "s2")
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Frames) != 1 || len(v.Frames[0].Locals) != 1 || v.Frames[0].Locals[0].Unreadable != "" {
		t.Errorf("LoadValues(v2, s2) = %+v, want one readable local", v)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func mustAbs(t *testing.T, p string) string {
	t.Helper()
	abs, err := filepath.Abs(p)
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

func TestRejectsUnsafeIDs(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "traces")
	s := newStore(t, root)
	// 保存先の外に、トレースの形をしたディレクトリを置く。ID でそこを指せてはいけない。
	outside := newStore(t, filepath.Join(base, "outside"))
	id := record(t, outside)
	if err := os.Rename(outside.dir(id), filepath.Join(base, "escaped")); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	_, steps, values, _ := sampleTrace()
	for _, bad := range []domain.TraceID{
		"", ".", "..", "../escaped", "..%2fescaped", "a/b", `a\b`, "/etc", "a\x00b", "a\nb", "a b", ".creating-1",
		domain.TraceID(strings.Repeat("a", maxIDLen+1)),
	} {
		_, err := s.Get(ctx, bad)
		if !errors.Is(err, domain.ErrNotFound) || !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("Get(%q) = %v, want ErrNotFound and ErrInvalidArgument", bad, err)
		}
		if err := s.AppendStep(ctx, bad, steps[0], values[0]); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("AppendStep(%q) = %v, want ErrInvalidArgument", bad, err)
		}
		if err := s.Finish(ctx, bad, domain.TraceResult{}); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("Finish(%q) = %v, want ErrInvalidArgument", bad, err)
		}
		if _, err := s.LoadValues(ctx, bad, "s1"); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("LoadValues(%q) = %v, want ErrInvalidArgument", bad, err)
		}
	}
}

// TestTornTail は、追記の途中で落ちて残った書きかけの行を、読むときは無視し、次の追記で切り詰めることを確かめる。
func TestTornTail(t *testing.T) {
	s := newStore(t, t.TempDir())
	ctx := context.Background()
	header, steps, values, _ := sampleTrace()
	id, err := s.Create(ctx, header)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendStep(ctx, id, steps[0], values[0]); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{stepsFile, valuesFile} {
		f, err := os.OpenFile(filepath.Join(s.dir(id), name), os.O_WRONLY|os.O_APPEND, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteString(`{"ID":"s2","Probe":"etcd-wr`); err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	got, err := s.Get(ctx, id)
	if err != nil || !reflect.DeepEqual(got.Steps, steps[:1]) {
		t.Fatalf("Get with a torn tail = %+v, %v, want steps %+v", got.Steps, err, steps[:1])
	}
	list, err := s.List(ctx, domain.TraceFilter{})
	if err != nil || len(list) != 1 || list[0].StepCount != 1 {
		t.Fatalf("List with a torn tail = %+v, %v, want 1 step", list, err)
	}
	if err := s.AppendStep(ctx, id, steps[1], values[1]); err != nil {
		t.Fatal(err)
	}
	got, err = s.Get(ctx, id)
	if err != nil || !reflect.DeepEqual(got.Steps, steps) {
		t.Fatalf("Get after appending past a torn tail = %+v, %v, want %+v", got.Steps, err, steps)
	}
	v, err := s.LoadValues(ctx, id, "s2")
	if err != nil || !reflect.DeepEqual(v, values[1]) {
		t.Fatalf("LoadValues after appending past a torn tail = %+v, %v", v, err)
	}
}

// TestConcurrentWriters は、同じ保存先を指す2つの Store から同時に書いても、完了したあとにステップが
// 足されず、すべての行が読めることを確かめる。
func TestConcurrentWriters(t *testing.T) {
	root := t.TempDir()
	stores := []*Store{newStore(t, root), newStore(t, root)}
	ctx := context.Background()
	header, steps, values, result := sampleTrace()

	ids := make([]domain.TraceID, 20)
	var wg sync.WaitGroup
	for i := range ids {
		wg.Go(func() {
			id, err := stores[i%2].Create(ctx, header)
			if err != nil {
				t.Error(err)
			}
			ids[i] = id
		})
	}
	wg.Wait()
	seen := map[domain.TraceID]bool{}
	for _, id := range ids {
		if seen[id] {
			t.Fatalf("Create returned %q twice", id)
		}
		seen[id] = true
	}

	id := ids[0]
	const writers = 50
	var mu sync.Mutex
	var appended []domain.StepID
	for i := range writers {
		wg.Go(func() {
			st := steps[0]
			st.ID = domain.StepID(fmt.Sprintf("w%d", i))
			err := stores[i%2].AppendStep(ctx, id, st, values[0])
			switch {
			case err == nil:
				mu.Lock()
				appended = append(appended, st.ID)
				mu.Unlock()
			case !errors.Is(err, domain.ErrTraceFinished):
				t.Error(err)
			}
			if _, err := stores[(i+1)%2].Get(ctx, id); err != nil {
				t.Error(err)
			}
		})
		if i == writers/2 {
			wg.Go(func() {
				if err := stores[1].Finish(ctx, id, result); err != nil {
					t.Error(err)
				}
			})
		}
	}
	wg.Wait()
	got, err := stores[0].Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Result == nil || len(got.Steps) != len(appended) {
		t.Fatalf("after concurrent writes: %d steps, finished %v; %d appends succeeded", len(got.Steps), got.Result != nil, len(appended))
	}
	for _, sid := range appended {
		if _, err := stores[1].LoadValues(ctx, id, sid); err != nil {
			t.Errorf("LoadValues(%s): %v", sid, err)
		}
	}
}

func TestListSkipsNonTraces(t *testing.T) {
	root := t.TempDir()
	s := newStore(t, root)
	id := record(t, s)
	if err := os.Mkdir(filepath.Join(root, ".creating-123"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "stray"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "notes.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	list, err := s.List(context.Background(), domain.TraceFilter{})
	if err != nil || len(list) != 1 || list[0].ID != id {
		t.Fatalf("List = %+v, %v, want only %q", list, err, id)
	}
}

func TestRejectsUnknownFormatVersion(t *testing.T) {
	s := newStore(t, t.TempDir())
	id := record(t, s)
	setFormatVersion(t, filepath.Join(s.dir(id), metaFile), formatVersion+1)
	_, err := s.Get(context.Background(), id)
	if err == nil || errors.Is(err, domain.ErrNotFound) || !strings.Contains(err.Error(), "unsupported format") {
		t.Fatalf("Get of a newer format = %v, want an unsupported format error", err)
	}
}

// TestOldValuesHaveUnknownSpaces は、空間の項目がない記録（バージョン 2、バージョン 3、空間を足す前のバージョン 4 の testdata/v4）の
// 値を、空間が分からない値として読むことを確かめる（#568 の受入条件）。
func TestOldValuesHaveUnknownSpaces(t *testing.T) {
	const id = "20261206T100000.000Z-000000000000"
	for _, dir := range []string{"v2", "v3", "v4"} {
		r := newStore(t, filepath.Join(mustAbs(t, "testdata"), dir))
		for _, step := range []domain.StepID{"s1", "s2"} {
			v, err := r.LoadValues(context.Background(), id, step)
			if err != nil {
				t.Fatalf("LoadValues(%s, %s): %v", dir, step, err)
			}
			n := 0
			for _, f := range v.Frames {
				for _, x := range append(append([]domain.Value(nil), f.Args...), f.Locals...) {
					n += unknownSpaces(t, dir, x)
				}
			}
			if n == 0 {
				t.Errorf("LoadValues(%s, %s) read no values", dir, step)
			}
		}
	}
}

// unknownSpaces は、v とその中の値の空間が分からないことを確かめ、確かめた値の数を返す。
func unknownSpaces(t *testing.T, dir string, v domain.Value) int {
	t.Helper()
	if v.Space != domain.SpaceUnknown || v.PointsTo != domain.SpaceUnknown || v.Address != 0 {
		t.Errorf("%s: %q is in %q at %#x and points to %q, want all unknown", dir, v.Name, v.Space, v.Address, v.PointsTo)
	}
	n := 1
	for _, c := range v.Children {
		n += unknownSpaces(t, dir, c)
	}
	return n
}
