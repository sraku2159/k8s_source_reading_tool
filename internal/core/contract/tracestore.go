package contract

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// TraceStoreFixture は TraceStore の契約テストの入力。
type TraceStoreFixture struct {
	Store port.TraceStore
	// Reopen は、Store と同じ保存先を読む新しいインスタンスを返す。
	Reopen func(t *testing.T) port.TraceStore
	// SkipRestartMarks が空でなければ、起動し直したマークの検査をその理由で飛ばす。マークを書く場所をまだ持たない実装が
	// interface の変更に追いつくまでのあいだだけ使う。
	SkipRestartMarks string
	// Break は、残してあるトレース id を読めなくする（ファイルを壊すなど）。
	Break func(t *testing.T, id domain.TraceID)
}

// RunTraceStore は TraceStore の契約テスト。
// 要件の「トレースの保存先をフェイク実装に差し替えて、トレースを保存してから開き直す」行を確かめる。
func RunTraceStore(t *testing.T, newFixture func(t *testing.T) TraceStoreFixture) {
	t.Run("SaveAndReopen", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		header := sampleHeader("Deployment", "c0ffee", 0)
		id, err := f.Store.Create(ctx, header)
		must(t, err, "Create")
		if id == "" {
			t.Fatal("Create returned an empty ID")
		}
		steps, values := sampleSteps()
		for i := range steps {
			must(t, f.Store.AppendStep(ctx, id, steps[i], values[i]), "AppendStep")
		}

		inProgress, err := f.Store.Get(ctx, id)
		must(t, err, "Get while recording")
		want := domain.Trace{ID: id, Header: header, Steps: steps}
		if !reflect.DeepEqual(inProgress, want) {
			t.Fatalf("Get while recording = %+v, want %+v", inProgress, want)
		}

		result := sampleResult(steps)
		must(t, f.Store.Finish(ctx, id, result), "Finish")
		want.Result = &result

		for name, s := range map[string]port.TraceStore{"same instance": f.Store, "reopened": f.Reopen(t)} {
			got, err := s.Get(ctx, id)
			must(t, err, name+": Get")
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s: Get = %+v, want %+v", name, got, want)
			}
			for i, st := range steps {
				v, err := s.LoadValues(ctx, id, st.ID)
				must(t, err, name+": LoadValues")
				if !reflect.DeepEqual(v, values[i]) {
					t.Errorf("%s: LoadValues(%s) = %+v, want %+v", name, st.ID, v, values[i])
				}
			}
			list, err := s.List(ctx, domain.TraceFilter{})
			must(t, err, name+": List")
			if len(list) != 1 || !reflect.DeepEqual(list[0], want.Summarize()) {
				t.Errorf("%s: List = %+v, want [%+v]", name, list, want.Summarize())
			}
		}
	})

	t.Run("Errors", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		steps, values := sampleSteps()
		const unknown = domain.TraceID("kaidoku-contract-unknown")
		expectErrorIs(t, f.Store.AppendStep(ctx, unknown, steps[0], values[0]), domain.ErrNotFound, "AppendStep to an unknown trace")
		expectErrorIs(t, f.Store.Finish(ctx, unknown, domain.TraceResult{}), domain.ErrNotFound, "Finish an unknown trace")
		_, err := f.Store.Get(ctx, unknown)
		expectErrorIs(t, err, domain.ErrNotFound, "Get an unknown trace")
		_, err = f.Store.LoadValues(ctx, unknown, steps[0].ID)
		expectErrorIs(t, err, domain.ErrNotFound, "LoadValues of an unknown trace")

		id, err := f.Store.Create(ctx, sampleHeader("Deployment", "c0ffee", 0))
		must(t, err, "Create")
		must(t, f.Store.AppendStep(ctx, id, steps[0], values[0]), "AppendStep")
		_, err = f.Store.LoadValues(ctx, id, "kaidoku-contract-unknown-step")
		expectErrorIs(t, err, domain.ErrNotFound, "LoadValues of an unknown step")
		must(t, f.Store.Finish(ctx, id, domain.TraceResult{FinishedAt: sampleTime(1)}), "Finish")
		expectErrorIs(t, f.Store.AppendStep(ctx, id, steps[1], values[1]), domain.ErrTraceFinished, "AppendStep after Finish")
		expectErrorIs(t, f.Store.Finish(ctx, id, domain.TraceResult{FinishedAt: sampleTime(2)}), domain.ErrTraceFinished, "second Finish")
	})

	t.Run("SnapshotMarks", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		header := sampleHeader("Deployment", "c0ffee", 0)
		id, err := f.Store.Create(ctx, header)
		must(t, err, "Create")
		steps, values := sampleSteps()
		marks := []domain.SnapshotMark{
			{ID: "kaidoku-contract-snap-2", TakenAt: sampleTime(2)},
			// 足した順に返すことを確かめるため、時刻の古いマークを後に足す。
			{ID: "kaidoku-contract-snap-1", TakenAt: sampleTime(1)},
		}
		must(t, f.Store.AppendStep(ctx, id, steps[0], values[0]), "AppendStep")
		must(t, f.Store.AppendSnapshot(ctx, id, marks[0]), "AppendSnapshot")
		must(t, f.Store.AppendStep(ctx, id, steps[1], values[1]), "AppendStep")
		must(t, f.Store.AppendSnapshot(ctx, id, marks[1]), "AppendSnapshot")

		want := domain.Trace{ID: id, Header: header, Steps: steps[:2], Snapshots: marks}
		got, err := f.Store.Get(ctx, id)
		must(t, err, "Get while recording")
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Get while recording = %+v, want %+v", got, want)
		}

		result := domain.TraceResult{FinishedAt: sampleTime(3)}
		must(t, f.Store.Finish(ctx, id, result), "Finish")
		want.Result = &result
		for name, s := range map[string]port.TraceStore{"same instance": f.Store, "reopened": f.Reopen(t)} {
			got, err := s.Get(ctx, id)
			must(t, err, name+": Get")
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s: Get = %+v, want %+v", name, got, want)
			}
		}

		const unknown = domain.TraceID("kaidoku-contract-unknown")
		expectErrorIs(t, f.Store.AppendSnapshot(ctx, unknown, marks[0]), domain.ErrNotFound, "AppendSnapshot to an unknown trace")
		expectErrorIs(t, f.Store.AppendSnapshot(ctx, id, marks[0]), domain.ErrTraceFinished, "AppendSnapshot after Finish")
	})

	t.Run("Startup", func(t *testing.T) {
		// 起動の記録（domain.TraceHeader.Startup）。送信したオブジェクトがなく、起動したコンポーネントと失敗の理由を持つ。
		f := newFixture(t)
		ctx := testContext(t)
		header := sampleHeader("", "c0ffee", 0)
		header.Object = domain.SubmittedObject{}
		header.Startup = []domain.ComponentName{"etcd", "kube-controller-manager"}
		id, err := f.Store.Create(ctx, header)
		must(t, err, "Create")
		result := domain.TraceResult{StartError: "start kube-controller-manager: exited with code 1", Interrupted: true, FinishedAt: sampleTime(1)}
		must(t, f.Store.Finish(ctx, id, result), "Finish")
		want := domain.Trace{ID: id, Header: header, Result: &result}
		for name, s := range map[string]port.TraceStore{"same instance": f.Store, "reopened": f.Reopen(t)} {
			got, err := s.Get(ctx, id)
			must(t, err, name+": Get")
			if !reflect.DeepEqual(got.Header, want.Header) || !reflect.DeepEqual(got.Result, want.Result) {
				t.Errorf("%s: Get = %+v, want %+v", name, got, want)
			}
			list, err := s.List(ctx, domain.TraceFilter{})
			must(t, err, name+": List")
			if want := []domain.TraceSummary{want.Summarize()}; !reflect.DeepEqual(list, want) {
				t.Errorf("%s: List = %+v, want %+v", name, list, want)
			}
			if len(list) != 1 || !list[0].StartFailed {
				t.Errorf("%s: List = %+v, want one summary of a failed start", name, list)
			}
		}
	})

	t.Run("Exited", func(t *testing.T) {
		// 記録を始めたときに終わっていたコンポーネント（domain.TraceHeader.Exited）。
		f := newFixture(t)
		ctx := testContext(t)
		header := sampleHeader("Deployment", "c0ffee", 0)
		header.Exited = []domain.ComponentName{"kube-controller-manager", "kube-proxy"}
		id, err := f.Store.Create(ctx, header)
		must(t, err, "Create")
		for name, s := range map[string]port.TraceStore{"same instance": f.Store, "reopened": f.Reopen(t)} {
			got, err := s.Get(ctx, id)
			must(t, err, name+": Get")
			if !reflect.DeepEqual(got.Header, header) {
				t.Errorf("%s: Get = %+v, want the header %+v", name, got.Header, header)
			}
		}
	})

	t.Run("FailedSubmission", func(t *testing.T) {
		// 失敗した送信の記録（#969）。
		f := newFixture(t)
		ctx := testContext(t)
		id, err := f.Store.Create(ctx, sampleHeader("Deployment", "c0ffee", 0))
		must(t, err, "Create")
		want := &domain.SubmitFailure{Reason: "create: context deadline exceeded", OutcomeUnknown: true}
		must(t, f.Store.Finish(ctx, id, domain.TraceResult{SubmitFailure: want, FinishedAt: sampleTime(1)}), "Finish")
		for name, s := range map[string]port.TraceStore{"same instance": f.Store, "reopened": f.Reopen(t)} {
			got, err := s.Get(ctx, id)
			must(t, err, name+": Get")
			if got.Result == nil || !reflect.DeepEqual(got.Result.SubmitFailure, want) {
				t.Errorf("%s: Get = %+v, want the failure %+v", name, got.Result, want)
			}
			list, err := s.List(ctx, domain.TraceFilter{})
			must(t, err, name+": List")
			if len(list) != 1 || !list[0].SubmitFailed {
				t.Errorf("%s: List = %+v, want one summary of a failed submission", name, list)
			}
		}
	})

	t.Run("RestartMarks", func(t *testing.T) {
		f := newFixture(t)
		if f.SkipRestartMarks != "" {
			t.Skip(f.SkipRestartMarks)
		}
		ctx := testContext(t)
		header := sampleHeader("Deployment", "c0ffee", 0)
		id, err := f.Store.Create(ctx, header)
		must(t, err, "Create")
		steps, values := sampleSteps()
		marks := []domain.RestartMark{
			{Component: "kube-controller-manager", At: sampleTime(2), Reason: domain.RestartLeaderLost},
			// 足した順に返すことを確かめるため、時刻の古いマークを後に足す。
			{Component: "kube-scheduler", At: sampleTime(1), Reason: domain.RestartLeaderLost},
		}
		snapshot := domain.SnapshotMark{ID: "kaidoku-contract-snap-1", TakenAt: sampleTime(1)}
		must(t, f.Store.AppendStep(ctx, id, steps[0], values[0]), "AppendStep")
		must(t, f.Store.AppendRestart(ctx, id, marks[0]), "AppendRestart")
		// 起動し直したマークとスナップショットのマークは、別々に足した順を保つ。
		must(t, f.Store.AppendSnapshot(ctx, id, snapshot), "AppendSnapshot")
		must(t, f.Store.AppendStep(ctx, id, steps[1], values[1]), "AppendStep")
		must(t, f.Store.AppendRestart(ctx, id, marks[1]), "AppendRestart")

		want := domain.Trace{ID: id, Header: header, Steps: steps[:2], Snapshots: []domain.SnapshotMark{snapshot}, Restarts: marks}
		got, err := f.Store.Get(ctx, id)
		must(t, err, "Get while recording")
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Get while recording = %+v, want %+v", got, want)
		}

		result := domain.TraceResult{FinishedAt: sampleTime(3)}
		must(t, f.Store.Finish(ctx, id, result), "Finish")
		want.Result = &result
		for name, s := range map[string]port.TraceStore{"same instance": f.Store, "reopened": f.Reopen(t)} {
			got, err := s.Get(ctx, id)
			must(t, err, name+": Get")
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s: Get = %+v, want %+v", name, got, want)
			}
		}

		const unknown = domain.TraceID("kaidoku-contract-unknown")
		expectErrorIs(t, f.Store.AppendRestart(ctx, unknown, marks[0]), domain.ErrNotFound, "AppendRestart to an unknown trace")
		expectErrorIs(t, f.Store.AppendRestart(ctx, id, marks[0]), domain.ErrTraceFinished, "AppendRestart after Finish")
	})

	t.Run("Accesses", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		header := sampleHeader("Deployment", "c0ffee", 0)
		id, err := f.Store.Create(ctx, header)
		must(t, err, "Create")
		steps, values := sampleSteps()
		accesses := sampleAccesses()
		restart := domain.RestartMark{Component: "kube-controller-manager", At: sampleTime(1), Reason: domain.RestartLeaderLost}
		must(t, f.Store.AppendStep(ctx, id, steps[0], values[0]), "AppendStep")
		must(t, f.Store.AppendAccess(ctx, id, accesses[0]), "AppendAccess")
		// アクセスは、ステップや起動し直したマークとは別々に足した順を保つ。
		must(t, f.Store.AppendRestart(ctx, id, restart), "AppendRestart")
		must(t, f.Store.AppendStep(ctx, id, steps[1], values[1]), "AppendStep")
		must(t, f.Store.AppendAccess(ctx, id, accesses[1]), "AppendAccess")

		want := domain.Trace{ID: id, Header: header, Steps: steps[:2], Restarts: []domain.RestartMark{restart}, Accesses: accesses}
		got, err := f.Store.Get(ctx, id)
		must(t, err, "Get while recording")
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Get while recording = %+v, want %+v", got, want)
		}

		// 関連付けと関連付けられなかった処理は、アクセスもステップと同じ ID で指す。
		result := domain.TraceResult{
			Links:        []domain.Link{{From: accesses[0].ID, To: steps[1].ID, Rule: "service-access", Basis: accesses[0].Access.Flow.Keys()[:1]}},
			Uncorrelated: []domain.StepID{steps[0].ID, accesses[1].ID},
			FinishedAt:   sampleTime(3),
		}
		must(t, f.Store.Finish(ctx, id, result), "Finish")
		want.Result = &result
		for name, s := range map[string]port.TraceStore{"same instance": f.Store, "reopened": f.Reopen(t)} {
			got, err := s.Get(ctx, id)
			must(t, err, name+": Get")
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s: Get = %+v, want %+v", name, got, want)
			}
		}

		const unknown = domain.TraceID("kaidoku-contract-unknown")
		expectErrorIs(t, f.Store.AppendAccess(ctx, unknown, accesses[0]), domain.ErrNotFound, "AppendAccess to an unknown trace")
		expectErrorIs(t, f.Store.AppendAccess(ctx, id, accesses[0]), domain.ErrTraceFinished, "AppendAccess after Finish")
	})

	t.Run("Losses", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		header := sampleHeader("Deployment", "c0ffee", 0)
		id, err := f.Store.Create(ctx, header)
		must(t, err, "Create")
		steps, values := sampleSteps()
		accesses := sampleAccesses()
		losses := sampleLosses()
		must(t, f.Store.AppendStep(ctx, id, steps[0], values[0]), "AppendStep")
		must(t, f.Store.AppendLoss(ctx, id, losses[0]), "AppendLoss")
		// 捨てた数の通知は、ステップやアクセスとは別々に足した順を保つ。
		must(t, f.Store.AppendAccess(ctx, id, accesses[0]), "AppendAccess")
		must(t, f.Store.AppendStep(ctx, id, steps[1], values[1]), "AppendStep")
		must(t, f.Store.AppendLoss(ctx, id, losses[1]), "AppendLoss")

		want := domain.Trace{ID: id, Header: header, Steps: steps[:2], Accesses: accesses[:1], Losses: losses}
		got, err := f.Store.Get(ctx, id)
		must(t, err, "Get while recording")
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Get while recording = %+v, want %+v", got, want)
		}
		if n, want := got.Summarize().StepCount, 2; n != want {
			t.Errorf("StepCount = %d, want %d (the lost events are not steps)", n, want)
		}

		result := domain.TraceResult{Uncorrelated: []domain.StepID{steps[0].ID, steps[1].ID, accesses[0].ID}, FinishedAt: sampleTime(3)}
		must(t, f.Store.Finish(ctx, id, result), "Finish")
		want.Result = &result
		for name, s := range map[string]port.TraceStore{"same instance": f.Store, "reopened": f.Reopen(t)} {
			got, err := s.Get(ctx, id)
			must(t, err, name+": Get")
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s: Get = %+v, want %+v", name, got, want)
			}
		}

		const unknown = domain.TraceID("kaidoku-contract-unknown")
		expectErrorIs(t, f.Store.AppendLoss(ctx, unknown, losses[0]), domain.ErrNotFound, "AppendLoss to an unknown trace")
		expectErrorIs(t, f.Store.AppendLoss(ctx, id, losses[0]), domain.ErrTraceFinished, "AppendLoss after Finish")
	})

	t.Run("CaptureDeletions", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		header := sampleHeader("Deployment", "c0ffee", 0)
		id, err := f.Store.Create(ctx, header)
		must(t, err, "Create")
		steps, values := sampleSteps()
		must(t, f.Store.AppendStep(ctx, id, steps[0], values[0]), "AppendStep")
		deletions := []domain.CaptureDeletion{
			{Capture: "kaidoku-contract-capture-2", At: sampleTime(4), Reason: domain.CaptureDeletedForSpace},
			// 足した順に返すことを確かめるため、時刻の古い記録を後に足す。マークにないスナップショットの記録も受け付ける。
			{Capture: "kaidoku-contract-capture-1", At: sampleTime(3), Reason: domain.CaptureDeletedForSpace},
		}
		// 記録の途中にも足せる。
		must(t, f.Store.AppendCaptureDeletion(ctx, id, deletions[0]), "AppendCaptureDeletion while recording")
		result := domain.TraceResult{
			FinishedAt: sampleTime(2),
			Captures: []domain.CaptureMark{
				{Capture: "kaidoku-contract-capture-2", Component: "kube-controller-manager", Function: "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment", Goroutine: 7, At: sampleTime(1), Paused: time.Millisecond},
			},
		}
		must(t, f.Store.Finish(ctx, id, result), "Finish")
		// 完了したあとにも足せる（マークは完了したときに決まるため）。
		must(t, f.Store.AppendCaptureDeletion(ctx, id, deletions[1]), "AppendCaptureDeletion after Finish")

		want := domain.Trace{ID: id, Header: header, Steps: steps[:1], CaptureDeletions: deletions, Result: &result}
		for name, s := range map[string]port.TraceStore{"same instance": f.Store, "reopened": f.Reopen(t)} {
			got, err := s.Get(ctx, id)
			must(t, err, name+": Get")
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s: Get = %+v, want %+v", name, got, want)
			}
		}

		const unknown = domain.TraceID("kaidoku-contract-unknown")
		expectErrorIs(t, f.Store.AppendCaptureDeletion(ctx, unknown, deletions[0]), domain.ErrNotFound, "AppendCaptureDeletion to an unknown trace")
		must(t, f.Store.Delete(ctx, id), "Delete")
		expectErrorIs(t, f.Store.AppendCaptureDeletion(ctx, id, deletions[0]), domain.ErrNotFound, "AppendCaptureDeletion after Delete")
	})

	t.Run("Delete", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		steps, values := sampleSteps()
		finished, err := f.Store.Create(ctx, sampleHeader("Deployment", "c0ffee", 0))
		must(t, err, "Create")
		for i := range steps {
			must(t, f.Store.AppendStep(ctx, finished, steps[i], values[i]), "AppendStep")
		}
		must(t, f.Store.AppendSnapshot(ctx, finished, domain.SnapshotMark{ID: "kaidoku-contract-snap-1", TakenAt: sampleTime(1)}), "AppendSnapshot")
		must(t, f.Store.Finish(ctx, finished, sampleResult(steps)), "Finish")
		recording, err := f.Store.Create(ctx, sampleHeader("Deployment", "c0ffee", 1))
		must(t, err, "Create")
		must(t, f.Store.AppendStep(ctx, recording, steps[0], values[0]), "AppendStep")
		kept, err := f.Store.Create(ctx, sampleHeader("ReplicaSet", "c0ffee", 2))
		must(t, err, "Create")

		must(t, f.Store.Delete(ctx, finished), "Delete a finished trace")
		// 記録の途中のトレースも消せ、消したあとは書き足せない。
		must(t, f.Store.Delete(ctx, recording), "Delete a trace in progress")
		expectErrorIs(t, f.Store.AppendStep(ctx, recording, steps[1], values[1]), domain.ErrNotFound, "AppendStep after Delete")
		expectErrorIs(t, f.Store.Finish(ctx, recording, domain.TraceResult{FinishedAt: sampleTime(3)}), domain.ErrNotFound, "Finish after Delete")

		for name, s := range map[string]port.TraceStore{"same instance": f.Store, "reopened": f.Reopen(t)} {
			for _, id := range []domain.TraceID{finished, recording} {
				_, err := s.Get(ctx, id)
				expectErrorIs(t, err, domain.ErrNotFound, name+": Get a deleted trace")
				_, err = s.LoadValues(ctx, id, steps[0].ID)
				expectErrorIs(t, err, domain.ErrNotFound, name+": LoadValues of a deleted trace")
			}
			list, err := s.List(ctx, domain.TraceFilter{})
			must(t, err, name+": List")
			if len(list) != 1 || list[0].ID != kept {
				t.Errorf("%s: List after Delete = %+v, want only %s", name, list, kept)
			}
		}
		// 消していないトレースは、消したあとも書き足せる。
		must(t, f.Store.AppendStep(ctx, kept, steps[0], values[0]), "AppendStep to a kept trace")

		expectErrorIs(t, f.Store.Delete(ctx, finished), domain.ErrNotFound, "second Delete")
		expectErrorIs(t, f.Store.Delete(ctx, "kaidoku-contract-unknown"), domain.ErrNotFound, "Delete an unknown trace")
	})

	t.Run("ListWithAnUnreadableTrace", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		var ids []domain.TraceID
		for i := range 3 {
			id, err := f.Store.Create(ctx, sampleHeader("Deployment", "aaa", i))
			must(t, err, "Create")
			ids = append(ids, id)
		}
		f.Break(t, ids[1])
		for name, s := range map[string]port.TraceStore{"same instance": f.Store, "reopened": f.Reopen(t)} {
			// 読めないトレースは条件に合うかが分からないので、どの条件でも知らせる。
			for _, filter := range []domain.TraceFilter{{}, {Kind: "Deployment"}} {
				list, err := s.List(ctx, filter)
				expectUnreadable(t, err, domain.UnreadableTrace, ids[1], name+": List")
				if len(list) != 2 || list[0].ID != ids[2] || list[1].ID != ids[0] {
					t.Errorf("%s: List(%+v) = %+v, want the readable traces %s and %s", name, filter, list, ids[2], ids[0])
				}
			}
			_, err := s.Get(ctx, ids[1])
			expectUnreadable(t, err, domain.UnreadableTrace, ids[1], name+": Get")
			expectErrorIs(t, func() error { _, err := s.Get(ctx, "kaidoku-contract-unknown"); return err }(), domain.ErrNotFound, name+": Get an unknown trace")
		}
	})

	t.Run("ListOrderAndFilter", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		headers := []domain.TraceHeader{
			sampleHeader("Deployment", "aaa", 0),
			sampleHeader("ReplicaSet", "aaa", 1),
			sampleHeader("Deployment", "bbb", 2),
		}
		ids := make([]domain.TraceID, len(headers))
		for i, h := range headers {
			id, err := f.Store.Create(ctx, h)
			must(t, err, "Create")
			ids[i] = id
		}
		if ids[0] == ids[1] || ids[1] == ids[2] || ids[0] == ids[2] {
			t.Fatalf("Create returned duplicated IDs %v", ids)
		}
		cases := []struct {
			filter domain.TraceFilter
			want   []domain.TraceID
		}{
			{domain.TraceFilter{}, []domain.TraceID{ids[2], ids[1], ids[0]}},
			{domain.TraceFilter{Kind: "Deployment"}, []domain.TraceID{ids[2], ids[0]}},
			{domain.TraceFilter{Commit: "aaa"}, []domain.TraceID{ids[1], ids[0]}},
			{domain.TraceFilter{Commit: "etcd-bbb"}, []domain.TraceID{ids[2]}},
			{domain.TraceFilter{Since: sampleTime(1)}, []domain.TraceID{ids[2], ids[1]}},
		}
		for _, c := range cases {
			list, err := f.Store.List(ctx, c.filter)
			must(t, err, "List")
			var got []domain.TraceID
			for _, s := range list {
				got = append(got, s.ID)
				if s.Finished || s.StepCount != 0 {
					t.Errorf("summary %+v of an empty trace in progress", s)
				}
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("List(%+v) = %v, want %v", c.filter, got, c.want)
			}
		}
	})
}

func sampleTime(minute int) time.Time {
	return time.Date(2026, 12, 6, 10, minute, 0, 0, time.UTC)
}

func sampleHeader(kind, commit string, minute int) domain.TraceHeader {
	return domain.TraceHeader{
		Object: domain.SubmittedObject{
			GVK:       domain.GroupVersionKind{Group: "apps", Version: "v1", Kind: kind},
			Namespace: "default",
			Name:      fmt.Sprintf("sample-%d", minute),
			Operation: domain.OperationCreate,
		},
		Source: domain.ResolvedSource{
			Spec:      domain.SourceSpec{Location: "https://github.com/kubernetes/kubernetes", Ref: "v1.36.0"},
			Commit:    commit,
			RemoteURL: "https://github.com/kubernetes/kubernetes",
		},
		Sources: map[domain.ComponentName]domain.ResolvedSource{
			"etcd":                    {Spec: domain.SourceSpec{Location: "https://github.com/etcd-io/etcd", Ref: "v3.6.8"}, Commit: "etcd-" + commit},
			"kube-controller-manager": {Spec: domain.SourceSpec{Location: "https://github.com/kubernetes/kubernetes", Ref: "v1.36.0"}, Commit: commit},
		},
		Settings: map[domain.ComponentName]domain.Settings{
			"kube-controller-manager": {
				Flags:        map[string]string{"concurrent-deployment-syncs": "5"},
				FeatureGates: map[string]bool{"SampleGate": true},
			},
		},
		Edits: map[domain.ComponentName]domain.EditVersionID{
			"kube-controller-manager": "5d41402abc4b2a76b9719d911017c592ec4fd3b4a9a4b4f1e2f6c3d8e0a1b2c3",
		},
		StartedAt: sampleTime(minute),
	}
}

func sampleSteps() ([]domain.Step, []domain.StepValues) {
	steps := []domain.Step{
		{
			ID: "s1", Probe: "apiserver-create", Component: "kube-apiserver", Kind: "apiserver-create",
			Function: "k8s.io/apiserver/pkg/endpoints/handlers.CreateResource", Goroutine: 10, Time: sampleTime(0),
			Stack: []domain.Frame{{Function: "k8s.io/apiserver/pkg/endpoints/handlers.CreateResource", File: "staging/src/k8s.io/apiserver/pkg/endpoints/handlers/create.go", Line: 52}},
			Keys:  []domain.CorrelationKey{{Kind: domain.KeyAuditID, Value: "audit-1"}},
		},
		{
			ID: "s2", Probe: "etcd-write", Component: "kube-apiserver", Kind: "etcd-write",
			Function: "k8s.io/apiserver/pkg/storage/etcd3.(*store).Create", Goroutine: 10, Time: sampleTime(0).Add(time.Millisecond),
			Stack: []domain.Frame{
				{Function: "k8s.io/apiserver/pkg/storage/etcd3.(*store).Create", File: "staging/src/k8s.io/apiserver/pkg/storage/etcd3/store.go", Line: 240},
				{Function: "k8s.io/apiserver/pkg/endpoints/handlers.CreateResource", File: "staging/src/k8s.io/apiserver/pkg/endpoints/handlers/create.go", Line: 52},
			},
			Keys: []domain.CorrelationKey{{Kind: domain.KeyAuditID, Value: "audit-1"}, {Kind: domain.KeyResourceVersion, Value: "101"}},
			// 読めなかった値は空の文字列のまま残る。
			Extracted: map[string]string{"key": "/registry/deployments/default/sample-0", "revision": "101", "requester": ""},
		},
		{
			ID: "s3", Probe: "deployment-sync", Component: "kube-controller-manager", Kind: "controller-sync",
			Function: "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment", Goroutine: 77, Time: sampleTime(0).Add(5 * time.Millisecond),
			Stack: []domain.Frame{{Function: "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment", File: "pkg/controller/deployment/deployment_controller.go", Line: 590}},
			Keys:  []domain.CorrelationKey{{Kind: domain.KeyWorkqueueKey, Value: "default/sample-0"}},
		},
	}
	// 値の空間とアドレス（docs/experiments/0027-memory-space.md）も保存して読み出せる。
	values := []domain.StepValues{
		{Frames: []domain.FrameValues{{Args: []domain.Value{{Name: "scope", Type: "*handlers.RequestScope", Text: "0xc000123456", Ref: "ref-1", Space: domain.SpaceRegister, PointsTo: domain.SpaceHeap}}}}},
		{Frames: []domain.FrameValues{
			{Args: []domain.Value{{Name: "key", Type: "string", Text: `"/registry/deployments/default/sample-0"`, Space: domain.SpaceStack, Address: 0xc000010f00, PointsTo: domain.SpaceHeap}}},
			{Locals: []domain.Value{{Name: "obj", Type: "runtime.Object", ConcreteType: "*apps.Deployment", Text: "*apps.Deployment{...}", Space: domain.SpaceStack, Address: 0xc000011a20, PointsTo: domain.SpaceHeap,
				Children: []domain.Value{{Name: "Name", Type: "string", Text: `"sample-0"`, Space: domain.SpaceHeap, Address: 0xc0001234a0, PointsTo: domain.SpaceHeap}}}}},
		}},
		{Frames: []domain.FrameValues{{Point: domain.ProbeLine, Args: []domain.Value{
			{Name: "key", Type: "string", Text: `"default/sample-0"`, Space: domain.SpaceRegister, PointsTo: domain.SpaceRodata},
			// 読めなかった値も、マークと理由を保存して読み出せる。
			{Name: "dc", Type: "*deployment.DeploymentController", Unreadable: "no location in the debug information"},
			// 代入する前かもしれない値の理由と、観測した場所も保存して読み出せる。
			{Name: "err", Type: "error", Text: "nil", Doubt: domain.DoubtSameName},
		}}}},
	}
	return steps, values
}

func sampleResult(steps []domain.Step) domain.TraceResult {
	return domain.TraceResult{
		Links: []domain.Link{{
			From: steps[0].ID, To: steps[1].ID, Rule: "audit-id",
			Basis: []domain.CorrelationKey{{Kind: domain.KeyAuditID, Value: "audit-1"}},
		}},
		Merges:       []domain.MergeGroup{{Steps: []domain.StepID{steps[1].ID, steps[2].ID}, Key: domain.CorrelationKey{Kind: domain.KeyWorkqueueKey, Value: "default/sample-0"}}},
		Uncorrelated: []domain.StepID{steps[2].ID},
		Unrelated:    []domain.StepID{steps[0].ID},
		Origin:       &domain.TraceOrigin{Step: steps[1].ID, Namespace: "default", Name: "sample-0"},
		Overhead: &domain.Overhead{
			WithTracing: 1500 * time.Millisecond, WithoutTracing: 200 * time.Millisecond,
			Runs: []domain.OverheadRun{{WithTracing: 1500 * time.Millisecond, WithoutTracing: 200 * time.Millisecond}},
		},
		Unplaced: map[domain.ComponentName][]domain.UnplacedProbe{"kube-scheduler": {{
			Probe: domain.Probe{ID: "scheduler-bind", Component: "kube-scheduler", Function: "scheduler.(*Scheduler).bind", StepKind: "bind"},
			Point: domain.ProbeEntry, Reason: domain.UnplacedRejected, Detail: "no variable pdo",
			Cause: domain.RejectVariableMissing, Variables: []string{"pdo"}, Since: sampleTime(1), Until: sampleTime(2), Removed: true,
		}}, "etcd": nil}, // 前に記録したトレースは、途中で直したコンポーネントを空で残している
		FinishedAt: sampleTime(0).Add(time.Second),
	}
}

// sampleLosses は、ステップ（sampleSteps）ともアクセス（sampleAccesses）とも重ならない ID の、2つの捨てた数の
// 通知を返す。2つ目は時刻の古いものにして、足した順に返すことを確かめる。
func sampleLosses() []domain.TraceLoss {
	return []domain.TraceLoss{
		{ID: "lost-1", Lost: domain.LostEvents{Component: "kube-apiserver", Time: sampleTime(2), Count: 7}},
		{ID: "lost-2", Lost: domain.LostEvents{Component: "kube-proxy-0", Time: sampleTime(1), Count: 1}},
	}
}

// sampleAccesses は、ステップ（sampleSteps）と重ならない ID の2つのアクセスを返す。2つ目は時刻の古いものにして、
// 足した順に返すことを確かめる。
func sampleAccesses() []domain.TraceAccess {
	flow := func(pod string) domain.FlowFacts {
		return domain.FlowFacts{
			Protocol: domain.FlowTCP,
			Hook:     domain.FlowPrerouting,
			Original: domain.FlowTuple{SrcIP: "10.244.0.5", SrcPort: 40000, DstIP: "10.96.0.100", DstPort: 80},
			Reply:    domain.FlowTuple{SrcIP: pod, SrcPort: 8080, DstIP: "10.244.0.5", DstPort: 40000},
		}
	}
	return []domain.TraceAccess{
		{ID: "access-1", Access: domain.Access{Component: "kube-proxy-0", Time: sampleTime(2), Flow: flow("10.244.0.7")}},
		{ID: "access-2", Access: domain.Access{Component: "kube-proxy-0", Time: sampleTime(1), Flow: flow("10.244.0.8")}},
	}
}
