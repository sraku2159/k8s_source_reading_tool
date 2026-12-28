package usecase

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 取り出したソースのバージョンを消す（docs/decisions/0036-dynamic-capabilities.md の「ディスク管理」の 3 と 4）。消せるのは、
// ビルドのキャッシュと、取り出したソースだけ。git の履歴、トレース、スナップショット、etcd のデータは、ここからは消せない。

// DiskKeep は、バージョンのうち消さずに残すものと、その理由。空なら、ビルドのキャッシュも取り出したソースも消せる。
type DiskKeep string

const (
	// KeepInUse は、コンポーネントが使っているので、何も消さないこと。
	KeepInUse DiskKeep = "in-use"
	// KeepUnknown は、どのバージョンを使っているか分からないコンポーネントが動いているので、何も消さないこと（バックエンドを
	// 起動し直す前から動いているものがあるときや、コンテナに聞けないとき）。
	KeepUnknown DiskKeep = "unknown"
	// KeepGoalSource は、ゴールに結んだトレースのソースなので、取り出したソースを残すこと。ビルドのキャッシュは消せる。
	KeepGoalSource DiskKeep = "goal-source"
	// KeepUnreadable は、読めないゴールかトレースがあり、ゴールに結んだトレースのソースかを確かめられないので、取り出したソースを
	// 残すこと。ビルドのキャッシュは消せる。
	KeepUnreadable DiskKeep = "unreadable"
)

// keepOf は、v の消さずに残すものを決める（純粋な関数）。known は DiskReport.ComponentsKnown、readable は、
// ゴールとトレースをすべて読めたこと。
func keepOf(v DiskVersion, known, readable bool) DiskKeep {
	switch {
	case len(v.Components) > 0:
		return KeepInUse
	case !known:
		return KeepUnknown
	case len(v.Goals) > 0:
		return KeepGoalSource
	case !readable:
		return KeepUnreadable
	default:
		return ""
	}
}

// Allows は、kind のもの（domain.DiskBuildCache か domain.DiskSource）を消してよいかを返す。
func (k DiskKeep) Allows(kind domain.DiskKind) bool {
	return k == "" || (k == KeepGoalSource || k == KeepUnreadable) && kind == domain.DiskBuildCache
}

// DiskCluster は、バージョンを使っているコンポーネントを返し、クラスタの操作と重ならないようにする（Cluster が満たす）。
type DiskCluster interface {
	SelectedSourceLister
	// RunningSources は、止まっていないコンポーネントと、起動したときのソースを返す。known は、すべて分かること。
	RunningSources(ctx context.Context) (sources []ComponentSource, known bool, err error)
	// WhileIdle は、クラスタの操作が動いていないあいだに fn を動かす。操作の途中なら domain.ErrConflict を返す。
	WhileIdle(fn func() error) error
}

var _ DiskCluster = (*Cluster)(nil)

// DiskRemoval は、消すもの1つ。Kind は domain.DiskBuildCache（ビルドのキャッシュだけ）か domain.DiskSource（取り出したソースを、
// 中のビルドのキャッシュごと）。
type DiskRemoval struct {
	Kind   domain.DiskKind
	Source domain.SourceName
	Commit string
}

// Remove は、removals を消す。作り直せるビルドのキャッシュを先に、取り出したソースをあとに消す。
//
// 画面に一覧を出したあとで使われ始めたものを消さないよう、使っているかをここでもう一度調べる。1つでも残すもの
// （DiskKeep）が入っていれば、何も消さずに domain.ErrNotReady を返す。クラスタの操作の途中なら、何も消さずに
// domain.ErrConflict を返す。消しているあいだは、次の操作は始まらない。消すものがないか、指し方が正しくなければ
// domain.ErrInvalidArgument を返す。途中で失敗したら、そこで止めて error を返す（それまでに消したものは戻らない）。
func (d *DiskReports) Remove(ctx context.Context, removals []DiskRemoval) error {
	if len(removals) == 0 {
		return fmt.Errorf("remove from the disk: nothing was chosen: %w", domain.ErrInvalidArgument)
	}
	for _, r := range removals {
		if err := domain.CheckDiskRemoval(r.Kind, r.Source, r.Commit); err != nil {
			return fmt.Errorf("remove from the disk: %w", err)
		}
	}
	if err := d.cfg.Cluster.WhileIdle(func() error { return d.remove(ctx, removals) }); err != nil {
		return fmt.Errorf("remove from the disk: %w", err)
	}
	return nil
}

// remove は Remove の中身。クラスタの操作が動いていないあいだに呼ぶ。
func (d *DiskReports) remove(ctx context.Context, removals []DiskRemoval) error {
	in, err := d.usage(ctx)
	if err != nil {
		return err
	}
	for _, r := range removals {
		in.entries = append(in.entries, domain.DiskEntry{Kind: domain.DiskSource, Source: r.Source, Commit: r.Commit})
	}
	var kept []error
	versions := newDiskReport(in).Versions
	for _, r := range removals {
		i := slices.IndexFunc(versions, func(v DiskVersion) bool { return v.Source == r.Source && v.Commit == r.Commit })
		if keep := versions[i].Keep; !keep.Allows(r.Kind) {
			kept = append(kept, fmt.Errorf("the %s of %s at %s is kept (%s)", r.Kind, r.Source, r.Commit, keep))
		}
	}
	if len(kept) > 0 {
		return fmt.Errorf("nothing was removed: %w: %w", errors.Join(kept...), domain.ErrNotReady)
	}
	for _, r := range inRemovalOrder(removals) {
		if err := d.cfg.Inventory.Remove(ctx, r.Kind, r.Source, r.Commit); err != nil {
			return err
		}
	}
	return nil
}

// inRemovalOrder は、ビルドのキャッシュを先に、取り出したソースをあとに並べる。同じ種類の中の順は変えない（純粋な関数）。
func inRemovalOrder(removals []DiskRemoval) []DiskRemoval {
	rank := func(r DiskRemoval) int {
		if r.Kind == domain.DiskBuildCache {
			return 0
		}
		return 1
	}
	return slices.SortedStableFunc(slices.Values(removals), func(a, b DiskRemoval) int { return cmp.Compare(rank(a), rank(b)) })
}
