package usecase

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// ディスクの使用量の一覧と、ビルドの前の見込み（docs/decisions/0036-dynamic-capabilities.md の「ディスク管理」）。
// 消すのは diskremoval.go。

// DiskGoal は、バージョンを使っているゴール。
type DiskGoal struct {
	ID    domain.GoalID
	Title string
}

// DiskVersion は、取り出したソースのバージョン1つの使用量と、使っているか。
type DiskVersion struct {
	Source domain.SourceName
	Commit string
	// Tags は、Commit に付いたタグ。
	Tags []string
	// SourceBytes は取り出したソース、CacheBytes はビルドの出力とキャッシュの大きさ。
	SourceBytes int64
	CacheBytes  int64
	// UsedAt は、最後に使った時刻。ソースを最後に取り出した時刻と、最後に記録を始めた時刻の新しいほう。
	UsedAt time.Time
	// Components は、いまこのバージョンを使っているコンポーネント（最後に選んだソースか、最後に成功したビルドのソース）。
	// 名前の順。
	Components []domain.ComponentName
	// Goals は、このバージョンで記録したトレースを結んだゴール（閉じたゴールを含む）。作った順。
	Goals []DiskGoal
	// Keep は、消さずに残すものと、その理由。
	Keep DiskKeep
}

// Bytes は、このバージョンが使っている大きさ。
func (v DiskVersion) Bytes() int64 { return v.SourceBytes + v.CacheBytes }

// DiskReport は、ディスクの使用量の一覧。
type DiskReport struct {
	Space domain.DiskSpace
	// Versions は、最後に使った新しいものから並べる。
	Versions []DiskVersion
	// Others は、バージョンのほかのもの。port.DiskInventory の順で、最後にスナップショットを置く。
	Others []domain.DiskEntry
	// ComponentsKnown は、動いているコンポーネントがどのバージョンを使っているかが、すべて分かること。バックエンドを起動し
	// 直す前から動いているものがあるときや、コンテナに聞けないときは false。
	ComponentsKnown bool
	// SnapshotsErr は、スナップショットの大きさを数えられなかった理由。そのとき、Others にスナップショットはない。
	SnapshotsErr error
	// Unreadable は、読めないゴールとトレース。1つでもあれば、DiskVersion.Goals に入らないゴールがありうるので、取り出した
	// ソースは消さない（KeepUnreadable）。
	Unreadable []domain.Unreadable
	// MeasuredAt は、数え終えた時刻。
	MeasuredAt time.Time
}

// Used は、一覧にあるものの大きさの合計。
func (r DiskReport) Used() int64 {
	var sum int64
	for _, v := range r.Versions {
		sum += v.Bytes()
	}
	for _, e := range r.Others {
		sum += e.Bytes
	}
	return sum
}

// diskReportInput は newDiskReport の入力。
type diskReportInput struct {
	space   domain.DiskSpace
	entries []domain.DiskEntry
	// selected は、コンポーネントがいま使っているソース。同じコンポーネントがいくつ（動いているもの、選んだもの、ビルドしたもの）あってもよい。
	selected []ComponentSource
	// known は、selected に、動いているコンポーネントがすべて入っていること。
	known  bool
	goals  []domain.Goal
	traces []domain.TraceSummary
	// unreadable は、goals と traces に入っていない、読めないゴールとトレース。
	unreadable []domain.Unreadable
	// snapshots は、スナップショットの大きさの合計。
	snapshots    int64
	snapshotsErr error
	at           time.Time
}

// newDiskReport は、調べたものから一覧を作る（純粋な関数）。
func newDiskReport(in diskReportInput) DiskReport {
	r := DiskReport{Space: in.space, ComponentsKnown: in.known, SnapshotsErr: in.snapshotsErr, Unreadable: in.unreadable, MeasuredAt: in.at}
	for _, e := range in.entries {
		switch e.Kind {
		case domain.DiskSource:
			r.Versions = append(r.Versions, DiskVersion{Source: e.Source, Commit: e.Commit, Tags: e.Tags, SourceBytes: e.Bytes, UsedAt: e.UsedAt})
		case domain.DiskBuildCache:
			// port.DiskInventory の決まりで、同じバージョンのソースのすぐあとに来る。
			if n := len(r.Versions); n > 0 && r.Versions[n-1].Source == e.Source && r.Versions[n-1].Commit == e.Commit {
				r.Versions[n-1].CacheBytes = e.Bytes
			}
		default:
			r.Others = append(r.Others, e)
		}
	}
	if in.snapshotsErr == nil {
		r.Others = append(r.Others, domain.DiskEntry{Kind: domain.DiskSnapshots, Bytes: in.snapshots})
	}
	used := lastRecorded(in.traces)
	goals := goalsByCommit(in.goals, in.traces)
	for i, v := range r.Versions {
		v.Components = componentsUsing(v, in.selected)
		v.Goals = goals[v.Commit]
		v.Keep = keepOf(v, r.ComponentsKnown, len(r.Unreadable) == 0)
		if at := used[v.Commit]; at.After(v.UsedAt) {
			v.UsedAt = at
		}
		r.Versions[i] = v
	}
	slices.SortStableFunc(r.Versions, func(a, b DiskVersion) int { return b.UsedAt.Compare(a.UsedAt) })
	return r
}

// commitsOf は、トレース s を記録したときに動いていたコミットを返す。
func commitsOf(s domain.TraceSummary) map[string]bool {
	out := map[string]bool{}
	if s.Commit != "" {
		out[s.Commit] = true
	}
	for _, c := range s.Commits {
		out[c] = true
	}
	return out
}

// lastRecorded は、コミットごとに、最後に記録を始めた時刻を返す。
func lastRecorded(traces []domain.TraceSummary) map[string]time.Time {
	out := map[string]time.Time{}
	for _, s := range traces {
		for c := range commitsOf(s) {
			if s.StartedAt.After(out[c]) {
				out[c] = s.StartedAt
			}
		}
	}
	return out
}

// goalsByCommit は、コミットごとに、そのコミットで記録したトレースを結んだゴールを、goals の順に返す。
func goalsByCommit(goals []domain.Goal, traces []domain.TraceSummary) map[string][]DiskGoal {
	commits := make(map[domain.TraceID]map[string]bool, len(traces))
	for _, s := range traces {
		commits[s.ID] = commitsOf(s)
	}
	out := map[string][]DiskGoal{}
	for _, g := range goals {
		linked := map[string]bool{}
		for _, id := range g.Traces {
			maps.Copy(linked, commits[id])
		}
		for c := range linked {
			out[c] = append(out[c], DiskGoal{ID: g.ID, Title: g.Title})
		}
	}
	return out
}

func componentsUsing(v DiskVersion, selected []ComponentSource) []domain.ComponentName {
	var out []domain.ComponentName
	for _, s := range selected {
		// 作業ツリーは取り出さずに使うので、同じコミットの取り出したソースは使っていない。
		if s.Source.Name == v.Source && s.Source.Build.Resolved.Commit == v.Commit && s.Source.Build.Resolved.WorkTree == "" {
			out = append(out, s.Component)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// DiskEstimate は、まだビルドしていないバージョンを1つビルドするときに、ソース Source が使う大きさの見込み。
type DiskEstimate struct {
	Source domain.SourceName
	Bytes  int64
	// Measured は、前にビルドしたバージョンの大きさから出したこと。false なら参考値（DiskReportsConfig.References）。
	Measured bool
}

// BuildSpace は、新しいバージョンをビルドする前の、空きと見込み。
type BuildSpace struct {
	Space     domain.DiskSpace
	Estimates []DiskEstimate
}

// Needed は、見込みの合計。
func (b BuildSpace) Needed() int64 {
	var sum int64
	for _, e := range b.Estimates {
		sum += e.Bytes
	}
	return sum
}

// Short は、空きが見込みに足りないかを返す。
func (b BuildSpace) Short() bool { return b.Space.Free < b.Needed() }

// estimateBuild は、references のソースごとに、ビルドしたバージョンのうち一番大きいものを見込みにする。それが参考値より
// 小さければ参考値にする。ビルドの途中のものや失敗したものを測って、見込みが小さくなりすぎないようにするため。
// ソースの名前の順（純粋な関数）。
func estimateBuild(versions []DiskVersion, references map[domain.SourceName]int64) []DiskEstimate {
	out := make([]DiskEstimate, 0, len(references))
	for _, name := range slices.Sorted(maps.Keys(references)) {
		e := DiskEstimate{Source: name, Bytes: references[name]}
		for _, v := range versions {
			if v.Source == name && v.CacheBytes > 0 && v.Bytes() >= e.Bytes {
				e.Bytes, e.Measured = v.Bytes(), true
			}
		}
		out = append(out, e)
	}
	return out
}

// DiskReportsConfig は DiskReports の入力。
type DiskReportsConfig struct {
	// Inventory、Cluster、Traces、Goals は要る。
	Inventory port.DiskInventory
	Cluster   DiskCluster
	Traces    port.TraceStore
	Goals     *Goals
	// Snapshots と Captures は、スナップショットの目録。nil なら数えない。
	Snapshots port.SnapshotStore
	Captures  port.CaptureStore
	// References は、まだ1つもビルドしていないソースの見込みにする参考値（バイト）。見込みは、ここにあるソースだけ出す。
	References map[domain.SourceName]int64
	// Now は今の時刻。nil なら time.Now。
	Now func() time.Time
}

// DiskReports は、ディスクの使用量の一覧と、ビルドの前の見込みを作るユースケース。
type DiskReports struct {
	cfg DiskReportsConfig

	// measuring は、大きさを数えるのを1つずつにする。
	measuring sync.Mutex
	// mu は last を守る。last は、最後に作った一覧のバージョン。見込みに使う（ビルドの前に数え直すと待たせるため）。
	mu   sync.Mutex
	last []DiskVersion
}

// NewDiskReports は DiskReports を返す。入力に欠けがあれば error を返す。
func NewDiskReports(cfg DiskReportsConfig) (*DiskReports, error) {
	switch {
	case cfg.Inventory == nil:
		return nil, errors.New("disk reports: missing Inventory")
	case cfg.Cluster == nil:
		return nil, errors.New("disk reports: missing Cluster")
	case cfg.Traces == nil:
		return nil, errors.New("disk reports: missing Traces")
	case cfg.Goals == nil:
		return nil, errors.New("disk reports: missing Goals")
	}
	cfg.References = maps.Clone(cfg.References)
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &DiskReports{cfg: cfg}, nil
}

// Report は、大きさを数え直して、一覧を返す。
func (d *DiskReports) Report(ctx context.Context) (DiskReport, error) {
	d.measuring.Lock()
	defer d.measuring.Unlock()
	in, err := d.input(ctx)
	if err != nil {
		return DiskReport{}, fmt.Errorf("disk report: %w", err)
	}
	r := newDiskReport(in)
	d.mu.Lock()
	d.last = r.Versions
	d.mu.Unlock()
	return r, nil
}

func (d *DiskReports) input(ctx context.Context) (diskReportInput, error) {
	entries, err := d.cfg.Inventory.Entries(ctx)
	if err != nil {
		return diskReportInput{}, err
	}
	in, err := d.usage(ctx)
	if err != nil {
		return diskReportInput{}, err
	}
	in.entries = entries
	if in.space, err = d.cfg.Inventory.Space(ctx); err != nil {
		return diskReportInput{}, err
	}
	// スナップショットの目録は、コンポーネントのコンテナに聞く。止まっているコンテナがあっても、ほかの大きさは出す。
	in.snapshots, in.snapshotsErr = d.snapshotBytes(ctx)
	if err := ctx.Err(); err != nil {
		return diskReportInput{}, err
	}
	in.at = d.cfg.Now()
	return in, nil
}

// usage は、バージョンを何に使っているかだけを調べる。大きさは数えないので、すぐに答える。
func (d *DiskReports) usage(ctx context.Context) (diskReportInput, error) {
	traces, brokenTraces, err := domain.SplitUnreadable(d.cfg.Traces.List(ctx, domain.TraceFilter{}))
	if err != nil {
		return diskReportInput{}, err
	}
	goals, brokenGoals, err := domain.SplitUnreadable(d.cfg.Goals.List(ctx))
	if err != nil {
		return diskReportInput{}, err
	}
	in := diskReportInput{traces: traces, goals: goals, unreadable: slices.Concat(brokenTraces, brokenGoals)}
	// 止まっているコンポーネントでも、次に起動するソースは使っているものに入れる。コンテナに聞けないときは、分からないことにする。
	running, known, err := d.cfg.Cluster.RunningSources(ctx)
	in.selected = slices.Concat(running, d.cfg.Cluster.Sources(), d.cfg.Cluster.SelectedSources())
	in.known = known && err == nil
	return in, ctx.Err()
}

func (d *DiskReports) snapshotBytes(ctx context.Context) (int64, error) {
	var sum int64
	if d.cfg.Snapshots != nil {
		list, err := d.cfg.Snapshots.List(ctx)
		if err != nil {
			return 0, err
		}
		for _, s := range list {
			for _, dump := range s.Dumps {
				sum += dump.DiskUsage
			}
		}
	}
	if d.cfg.Captures != nil {
		list, _, err := domain.SplitUnreadable(d.cfg.Captures.List(ctx)) // 目録を読めないものも、大きさは list に入っている。
		if err != nil {
			return 0, err
		}
		sum += domain.CaptureDiskUsage(list)
	}
	return sum, nil
}

// BuildSpace は、まだビルドしていないバージョンをビルドする前の、空きと見込みを返す。大きさは数え直さず、最後に作った
// 一覧から見込みを出すので、すぐに答える。
func (d *DiskReports) BuildSpace(ctx context.Context) (BuildSpace, error) {
	space, err := d.cfg.Inventory.Space(ctx)
	if err != nil {
		return BuildSpace{}, fmt.Errorf("build space: %w", err)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return BuildSpace{Space: space, Estimates: estimateBuild(d.last, d.cfg.References)}, nil
}
