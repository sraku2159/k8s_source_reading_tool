package contract

import (
	"context"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// RunDataVersions は DataVersions の契約テスト。ComponentRuntimeFixture の Good は、起動するとデータを書くものにする。
func RunDataVersions(t *testing.T, newFixture func(t *testing.T) ComponentRuntimeFixture) {
	at := time.Date(2026, 12, 22, 6, 0, 0, 0, time.UTC)
	newer := domain.DataWriter{Source: "kubernetes", Ref: "v1.36.0", Commit: "aaa", Time: at}
	older := domain.DataWriter{Source: "kubernetes", Ref: "v1.35.0", Commit: "bbb", Time: at.Add(time.Minute)}

	t.Run("UnknownComponent", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		expectErrorIs(t, f.Runtime.RecordDataWriter(ctx, f.Missing, newer), domain.ErrNotFound, "RecordDataWriter of an unknown component")
		_, err := f.Runtime.DataHistory(ctx, f.Missing)
		expectErrorIs(t, err, domain.ErrNotFound, "DataHistory of an unknown component")
	})

	t.Run("RecordedBeforeStart", func(t *testing.T) {
		f := newFixture(t)
		ctx := testContext(t)
		expectDataHistory(t, f, domain.DataHistory{}, "before the first start")
		must(t, f.Runtime.RecordDataWriter(ctx, f.Good, newer), "RecordDataWriter")
		expectDataHistory(t, f, domain.DataHistory{}, "recorded but not started")
		startGood(t, f)
		expectDataHistory(t, f, domain.DataHistory{Present: true, Writers: []domain.DataWriter{newer}}, "after the start")

		// 動いているあいだも残せる。古いバージョンを足しても、新しいバージョンは消えない。
		must(t, f.Runtime.RecordDataWriter(ctx, f.Good, older), "RecordDataWriter while running")
		expectDataHistory(t, f, domain.DataHistory{Present: true, Writers: []domain.DataWriter{newer, older}}, "after another version")

		must(t, f.Runtime.Stop(ctx, f.Good), "Stop")
		must(t, f.Runtime.ResetData(ctx, f.Good), "ResetData")
		expectDataHistory(t, f, domain.DataHistory{}, "after ResetData")
	})

	t.Run("DataWithoutARecord", func(t *testing.T) {
		f := newFixture(t)
		startGood(t, f)
		expectDataHistory(t, f, domain.DataHistory{Present: true, Incomplete: true}, "started without a record")
		must(t, f.Runtime.RecordDataWriter(testContext(t), f.Good, newer), "RecordDataWriter")
		expectDataHistory(t, f, domain.DataHistory{Present: true, Incomplete: true, Writers: []domain.DataWriter{newer}}, "recorded afterwards")
	})
}

// startGood は、Good をビルドして起動し、テストの終わりに止める。
func startGood(t *testing.T, f ComponentRuntimeFixture) {
	t.Helper()
	ctx := testContext(t)
	must(t, f.Runtime.Build(ctx, f.Good, f.Plan(f.Good, f.Source), f.Settings), "Build")
	_, err := f.Runtime.Start(ctx, f.Good)
	must(t, err, "Start")
	t.Cleanup(func() { _ = f.Runtime.Stop(context.Background(), f.Good) })
}

func expectDataHistory(t *testing.T, f ComponentRuntimeFixture, want domain.DataHistory, when string) {
	t.Helper()
	got, err := f.Runtime.DataHistory(testContext(t), f.Good)
	must(t, err, "DataHistory "+when)
	same := got.Present == want.Present && got.Incomplete == want.Incomplete && len(got.Writers) == len(want.Writers)
	for i := 0; same && i < len(want.Writers); i++ {
		g, w := got.Writers[i], want.Writers[i]
		same = g.Source == w.Source && g.Ref == w.Ref && g.Commit == w.Commit && g.Time.Equal(w.Time)
	}
	if !same {
		t.Errorf("DataHistory %s: got %+v, want %+v", when, got, want)
	}
}
