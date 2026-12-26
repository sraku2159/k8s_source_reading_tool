package usecasetest_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// dataVersions は、Cluster に渡す port.DataVersions。err があれば、記録に失敗する。
type dataVersions struct {
	port.DataVersions
	err error
}

func (d *dataVersions) RecordDataWriter(ctx context.Context, name domain.ComponentName, w domain.DataWriter) error {
	if d.err != nil {
		return d.err
	}
	return d.DataVersions.RecordDataWriter(ctx, name, w)
}

// expectWriters は、etcd のデータに書いたバージョンを、want（ソースの名前と参照先とコミット）と比べる。
func (h *harness) expectWriters(ctx context.Context, want ...[3]string) {
	h.t.Helper()
	got, err := h.runtime.DataHistory(ctx, etcd)
	if err != nil {
		h.t.Fatalf("DataHistory: %v", err)
	}
	var writers [][3]string
	for _, w := range got.Writers {
		if !w.Time.Equal(statusTime) {
			h.t.Errorf("writer %+v: got time %v, want %v", w, w.Time, statusTime)
		}
		writers = append(writers, [3]string{string(w.Source), w.Ref, w.Commit})
	}
	if !got.Present || got.Incomplete || !slices.Equal(writers, want) {
		h.t.Errorf("data of etcd: got %+v, want complete data written by %q", got, want)
	}
}

// etcd のデータには、etcd と、etcd に書く kube-apiserver のソースのバージョンが残る。前に書いたバージョンも残る。
func TestStartRecordsTheVersionsThatWriteToTheData(t *testing.T) {
	h := newHarness(t)
	ctx := testContext(t)
	etcd368, etcd369 := [3]string{"etcd", "v3.6.8", commitEtcd368}, [3]string{"etcd", "v3.6.9", commitEtcd369}
	kube136, kube137 := [3]string{"kubernetes", "v1.36.0", commit136}, [3]string{"kubernetes", "v1.37.0", commit137}
	for _, tt := range []struct {
		ref  string
		want [][3]string
	}{
		{"v1.36.0", [][3]string{etcd368, kube136}},
		{"v1.37.0", [][3]string{etcd368, kube136, etcd369, kube137}},
		{"v1.36.0", [][3]string{etcd369, kube137, etcd368, kube136}},
	} {
		if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: tt.ref}); err != nil {
			t.Fatalf("Start %s: %v", tt.ref, err)
		}
		h.expectWriters(ctx, tt.want...)
	}
}

// バージョンを残せないときは、起動し直さずにエラーを返す（バージョンを残すのは、起動の前）。前のプロセスは動いた
// ままだが、Sources は新しいビルドのソースを返すので、追跡の対象からは外す。
func TestRebuildDoesNotRestartWhenTheVersionCannotBeRecorded(t *testing.T) {
	h := newHarness(t)
	ctx := testContext(t)
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "v1.36.0"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	// フェイクの実行環境の Start は、動いていれば、動いているプロセスを返す。
	const apiserver = domain.ComponentName("kube-apiserver")
	before, err := h.runtime.Start(ctx, apiserver)
	if err != nil {
		t.Fatalf("running process: %v", err)
	}
	h.versions.err = errors.New("disk full")
	if _, err := h.cluster.Rebuild(ctx, apiserver, domain.Settings{}); !errors.Is(err, h.versions.err) {
		t.Errorf("Rebuild: got %v, want %v", err, h.versions.err)
	}
	h.expectAll(ctx, domain.StateRunning)
	if after, err := h.runtime.Start(ctx, apiserver); err != nil || after.PID != before.PID {
		t.Errorf("process after the failed record: got %+v, %v, want PID %d", after, err, before.PID)
	}
	for _, target := range h.cluster.Targets() {
		if target.Process.Component == apiserver {
			t.Errorf("Targets still has %+v, want it removed", target)
		}
	}
}

// データを消して起動すると、すべてのビルドが成功してから消し、書いたバージョンも新しいものだけになる。ビルドに失敗したら消さない。
func TestStartResetsTheDataOnlyWhenAsked(t *testing.T) {
	h := newHarness(t, failBuildOf(kcm, commit136))
	ctx := testContext(t)
	etcd369, kube137 := [3]string{"etcd", "v3.6.9", commitEtcd369}, [3]string{"kubernetes", "v1.37.0", commit137}
	start := func(ref string, reset bool) error {
		_, err := h.cluster.Start(ctx, domain.StartSpec{Pins: kubernetesAt(ref), ResetData: reset})
		return err
	}
	for range 2 {
		if err := start("v1.37.0", false); err != nil {
			t.Fatal(err)
		}
	}
	if n := h.runtime.DataResets(etcd); n != 0 {
		t.Errorf("the data was reset %d times without asking", n)
	}
	if err := start("v1.36.0", true); err == nil {
		t.Fatal("Start succeeded, want the build of kube-controller-manager to fail")
	}
	if n := h.runtime.DataResets(etcd); n != 0 {
		t.Errorf("the data was reset %d times though the build failed", n)
	}
	// 前に書いたものが、消して起動したあとに残らないことを見分けられるように、別のバージョンの記録を足しておく。
	if err := h.runtime.RecordDataWriter(ctx, etcd, domain.DataWriter{Source: "kubernetes", Ref: "v1.35.0", Commit: "old", Time: statusTime}); err != nil {
		t.Fatal(err)
	}
	if err := start("v1.37.0", true); err != nil {
		t.Fatal(err)
	}
	if n := h.runtime.DataResets(etcd); n != 1 {
		t.Errorf("the data of etcd was reset %d times, want once", n)
	}
	h.expectWriters(ctx, etcd369, kube137)
}
