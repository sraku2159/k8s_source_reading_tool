package usecasetest_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	componentfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/fake"
	sourcebuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcecatalog/builtin"
	sourcefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcecatalog/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// remoteTags は、タグを聞かれるリモート。時計は、聞かれるたびに1秒進む。
type remoteTags struct {
	mu    sync.Mutex // now を、同時に呼ばれるテストで守る
	tags  map[string][]domain.SourceTag
	err   error
	asked []string
	now   time.Time
	saved [][]usecase.ReleaseTags
	// before があれば、リポジトリの答えを返す前に呼ぶ。
	before func(location string)
	// silent は、答えないリポジトリ。ctx が終わるまで返さない。
	silent string
}

func newRemoteTags() *remoteTags {
	return &remoteTags{now: time.Date(2026, 12, 24, 4, 0, 0, 0, time.UTC), tags: map[string][]domain.SourceTag{
		"k8s":  {{Name: "v1.36.0", Commit: "a"}, {Name: "v1.38.0", Commit: "b"}, {Name: "v1.39.0-alpha.0", Commit: "c"}},
		"etcd": {{Name: "v3.7.3", Commit: "e"}},
	}}
}

func (r *remoteTags) list(ctx context.Context, location string) ([]domain.SourceTag, error) {
	if r.before != nil {
		r.before(location)
	}
	if location == r.silent {
		<-ctx.Done()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.asked = append(r.asked, location)
	r.now = r.now.Add(time.Second)
	return r.tags[location], r.err
}

func (r *remoteTags) clock() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.now
}

// releaseList は、kube-apiserver と etcd と、どのコンポーネントも使わないソースのある ReleaseList を作る。
func releaseList(t *testing.T, r *remoteTags, saved ...usecase.ReleaseTags) *usecase.ReleaseList {
	t.Helper()
	return releaseListEvery(t, r, nil, saved...)
}

// releaseListEvery は、interval の間隔で確かめ直す、releaseList と同じ ReleaseList を作る。
func releaseListEvery(t *testing.T, r *remoteTags, interval func() time.Duration, saved ...usecase.ReleaseTags) *usecase.ReleaseList {
	t.Helper()
	catalog, err := componentfake.New(domain.ComponentDefinition{Name: "etcd", Source: "etcd"}, domain.ComponentDefinition{Name: "kube-apiserver", Source: "kubernetes"})
	if err != nil {
		t.Fatal(err)
	}
	sources, err := sourcefake.New(
		domain.SourceDefinition{Name: "kubernetes", Default: domain.SourceSpec{Location: "k8s", Ref: "v1.36.0"}},
		domain.SourceDefinition{Name: "etcd", Follow: &domain.DependencyRule{From: "kubernetes", Reader: "kubernetes", Name: "etcd", Location: "etcd"}},
		domain.SourceDefinition{Name: "unused", Default: domain.SourceSpec{Location: "unused", Ref: "main"}},
	)
	if err != nil {
		t.Fatal(err)
	}
	list, err := usecase.NewReleaseList(usecase.ReleaseListConfig{
		Catalog: catalog, Sources: sources, Known: usecase.NewKnownReleases(saved), Tags: r.list, Now: r.clock, Interval: interval,
		Save: func(all []usecase.ReleaseTags) { r.saved = append(r.saved, all) },
	})
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// 一覧を確かめると、同じ答えの中のデフォルトも最新の正式リリースになる。
func TestReleaseListTellsTheNewDefault(t *testing.T) {
	r := newRemoteTags()
	known := usecase.NewKnownReleases(nil)
	defs := []domain.SourceDefinition{{
		Name: "kubernetes", Default: domain.SourceSpec{Location: "k8s", Ref: "v1.36.0"}, LatestRelease: true,
		Checked: domain.CheckedVersions{Oldest: domain.KubeVersion{Major: 1, Minor: 6}, Newest: domain.KubeVersion{Major: 1, Minor: 37}},
	}}
	catalog, err := componentfake.New(domain.ComponentDefinition{Name: "kube-apiserver", Source: "kubernetes"})
	if err != nil {
		t.Fatal(err)
	}
	sources := sourcebuiltin.NewFrom(func() []domain.SourceDefinition { return known.WithLatest(defs) })
	list, err := usecase.NewReleaseList(usecase.ReleaseListConfig{Catalog: catalog, Sources: sources, Known: known, Tags: r.list, Now: r.clock})
	if err != nil {
		t.Fatal(err)
	}
	r.err = errors.New("no route")
	for _, want := range []string{"v1.36.0", "v1.38.0"} { // 確かめられなかったときは、定義に書いた参照先のまま。
		got, err := list.List(t.Context(), true)
		if err != nil || got[0].Default != want || got[0].Checked != defs[0].Checked {
			t.Errorf("List = %+v, %v, want the default %s and the checked range of the definition", got, err, want)
		}
		r.err = nil
	}
	if defs[0].Default.Ref != "v1.36.0" {
		t.Errorf("the definition was changed to %s", defs[0].Default.Ref)
	}
}

func tagNames(releases []domain.Release) string {
	var names []string
	for _, r := range releases {
		names = append(names, r.Tag.Name)
	}
	return strings.Join(names, " ")
}

func TestReleaseListOfEverySource(t *testing.T) {
	r := newRemoteTags()
	got, err := releaseList(t, r).List(t.Context(), false)
	if err != nil || len(got) != 2 {
		t.Fatalf("List = %+v, %v, want kubernetes and etcd", got, err)
	}
	k8s, etcd := got[0], got[1]
	if k8s.Source != "kubernetes" || !slices.Equal(k8s.Components, []domain.ComponentName{"kube-apiserver"}) || tagNames(k8s.Releases) != "v1.38.0 v1.36.0" {
		t.Errorf("kubernetes = %+v, want the official releases from the newest", k8s)
	}
	if etcd.Source != "etcd" || !slices.Equal(etcd.Components, []domain.ComponentName{"etcd"}) || tagNames(etcd.Releases) != "v3.7.3" {
		t.Errorf("etcd = %+v, want v3.7.3", etcd)
	}
	if k8s.CheckedAt.IsZero() || k8s.Problem != "" {
		t.Errorf("checked at %v with the problem %q, want a time and no problem", k8s.CheckedAt, k8s.Problem)
	}
	// 正式リリースだけを、リポジトリの名前の順に残す。
	want := []usecase.ReleaseTags{
		{Location: "etcd", CheckedAt: etcd.CheckedAt, Tags: r.tags["etcd"]},
		{Location: "k8s", CheckedAt: k8s.CheckedAt, Tags: []domain.SourceTag{{Name: "v1.38.0", Commit: "b"}, {Name: "v1.36.0", Commit: "a"}}},
	}
	if len(r.saved) != 1 || !reflect.DeepEqual(r.saved[0], want) {
		t.Errorf("saved %+v, want %+v once", r.saved, want)
	}
}

// リモートに聞くのは、前に確かめてから1日たったとき、求められたとき、失敗してから5分たったときだけ。
func TestReleaseListAsksOnlyWhenDue(t *testing.T) {
	r := newRemoteTags()
	saved := []usecase.ReleaseTags{
		{Location: "k8s", CheckedAt: r.now, Tags: []domain.SourceTag{{Name: "v1.36.0", Commit: "a"}}},
		{Location: "etcd", CheckedAt: r.now, Tags: []domain.SourceTag{{Name: "v3.6.8", Commit: "d"}}},
	}
	list := releaseList(t, r, saved...)
	offline := errors.New("no route")
	for _, step := range []struct {
		name    string
		after   time.Duration
		refresh bool
		err     error
		asked   int
		k8s     string
		problem string
	}{
		{"the saved list is new enough", 23 * time.Hour, false, nil, 0, "v1.36.0", ""},
		{"a day has passed, but the remote cannot be reached", time.Hour, false, offline, 2, "v1.36.0", "no route"},
		{"soon after the failure", time.Minute, false, nil, 0, "v1.36.0", "no route"},
		{"asked to check now", time.Second, true, offline, 2, "v1.36.0", "no route"},
		{"five minutes after the failure", 5 * time.Minute, false, nil, 2, "v1.38.0 v1.36.0", ""},
		{"just checked", time.Hour, false, nil, 0, "v1.38.0 v1.36.0", ""},
		{"asked to check a new list now", time.Second, true, nil, 2, "v1.38.0 v1.36.0", ""},
	} {
		r.now, r.err, r.asked = r.now.Add(step.after), step.err, nil
		got, err := list.List(t.Context(), step.refresh)
		if err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		if len(r.asked) != step.asked || tagNames(got[0].Releases) != step.k8s || got[0].Problem != step.problem {
			t.Errorf("%s: asked %v, got %q with the problem %q, want %d questions, %q and %q",
				step.name, r.asked, tagNames(got[0].Releases), got[0].Problem, step.asked, step.k8s, step.problem)
		}
	}
}

// 同時に求められたら、待っていた側は、先の確かめの結果を使う。
func TestReleaseListChecksOnceForWaitingCallers(t *testing.T) {
	r := newRemoteTags()
	list := releaseList(t, r)
	var done sync.WaitGroup
	for range 4 {
		done.Go(func() {
			if got, err := list.List(t.Context(), false); err != nil || tagNames(got[0].Releases) != "v1.38.0 v1.36.0" {
				t.Errorf("List = %+v, %v", got, err)
			}
		})
	}
	done.Wait()
	if len(r.asked) != 2 {
		t.Errorf("asked %v, want each repository once", r.asked)
	}
}

// 1つのリポジトリが答えなくても、ほかのリポジトリの一覧は確かめられる。
func TestReleaseListWithASilentRepository(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRemoteTags()
		r.silent = "k8s"
		got, err := releaseList(t, r).List(t.Context(), false)
		if err != nil {
			t.Fatal(err)
		}
		if k8s := got[0]; k8s.Problem == "" {
			t.Errorf("k8s = %+v, want a problem", k8s)
		}
		if etcd := got[1]; etcd.Problem != "" || tagNames(etcd.Releases) != "v3.7.3" {
			t.Errorf("etcd = %+v, want v3.7.3 without a problem", etcd)
		}
	})
}

// 画面を離れて途中でやめた確かめは、失敗として覚えない。
func TestReleaseListForgetsACancelledCheck(t *testing.T) {
	r := newRemoteTags()
	list := releaseList(t, r)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	r.err = context.Canceled
	if _, err := list.List(ctx, false); !errors.Is(err, context.Canceled) {
		t.Errorf("List of a cancelled request = %v, want context.Canceled", err)
	}
	r.err = nil
	if got, err := list.List(t.Context(), false); err != nil || got[0].Problem != "" || len(got[0].Releases) != 2 {
		t.Errorf("List after it = %+v, %v, want the releases without a problem", got, err)
	}
}

// 途中でやめても、それまでに確かめられたものは残す。
func TestReleaseListSavesWhatItCheckedBeforeACancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRemoteTags()
		ctx, cancel := context.WithCancel(t.Context())
		r.before = func(location string) {
			if location == "etcd" {
				synctest.Wait() // 同時に確かめている k8s が終わるのを待つ
				cancel()
			}
		}
		if _, err := releaseList(t, r).List(ctx, false); !errors.Is(err, context.Canceled) {
			t.Errorf("List = %v, want context.Canceled", err)
		}
		if len(r.saved) != 1 || len(r.saved[0]) != 1 || r.saved[0][0].Location != "k8s" {
			t.Errorf("saved %+v, want only k8s once", r.saved)
		}
	})
}

// 確かめの途中でも、確かめ直すもののない呼び出しは待たず、待っている呼び出しは取り消せる。
func TestReleaseListDuringACheck(t *testing.T) {
	r := newRemoteTags()
	saved := []usecase.ReleaseTags{{Location: "k8s", CheckedAt: r.now}, {Location: "etcd", CheckedAt: r.now}}
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	r.before = func(location string) {
		if location == "k8s" {
			close(entered)
			<-release
		}
	}
	list := releaseList(t, r, saved...)
	go func() {
		defer close(done)
		if _, err := list.List(t.Context(), true); err != nil {
			t.Errorf("the check = %v", err)
		}
	}()
	<-entered
	// どちらかが待ち続けたら、テストの制限時間で落ちる。
	if _, err := list.List(t.Context(), false); err != nil {
		t.Errorf("List with nothing to check = %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if _, err := list.List(ctx, true); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("List that waits for the check = %v, want context.DeadlineExceeded", err)
	}
	close(release)
	<-done
}

func TestNewReleaseListRequiresItsParts(t *testing.T) {
	if _, err := usecase.NewReleaseList(usecase.ReleaseListConfig{}); err == nil {
		t.Error("NewReleaseList without its parts succeeded")
	}
}
