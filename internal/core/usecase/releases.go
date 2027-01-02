package usecase

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// 正式リリースの一覧（docs/decisions/0039-release-list-and-default.md）。リポジトリのタグを、前に確かめてから
// ReleaseListConfig.Interval の時間がたったときか、求められたときだけ確かめ直し、それ以外は前の一覧を返す。

const (
	// ReleaseCheckInterval は、タグを確かめ直すまでの時間のデフォルト。
	ReleaseCheckInterval = 24 * time.Hour
	// releaseRetryInterval は、確かめるのに失敗したあと、求められなくてもまた試すまでの時間。つながらないあいだ、画面を開く
	// たびに待たせないため。
	releaseRetryInterval = 5 * time.Minute
	// releaseCheckTimeout は、1回の確かめ（すべてのリポジトリ）にかける時間。
	releaseCheckTimeout = 15 * time.Second
)

// ReleaseTags は、1つのリポジトリの正式リリースのタグと、それを確かめた時刻。
type ReleaseTags struct {
	// Location はリポジトリ（domain.SourceSpec.Location）。
	Location  string
	CheckedAt time.Time
	Tags      []domain.SourceTag
}

// SourceReleases は、ソース1つの正式リリースの一覧。
type SourceReleases struct {
	Source domain.SourceName
	// Components は、このソースからビルドするコンポーネント。定義の順。
	Components []domain.ComponentName
	// Default は、起動するときに指定しなければ使う参照先の名前。一覧を確かめたあとのもの。ほかのソースの依存の情報に従うソースと、
	// デフォルトのないソースでは空。
	Default string
	// Checked は、ツールの定義を確かめたバージョンの範囲。
	Checked domain.CheckedVersions
	// Releases は、バージョンの新しいものから順に並ぶ。先頭が最新の正式リリース。
	Releases []domain.Release
	// CheckedAt は、Releases を確かめた時刻。一度も確かめられていなければゼロ値。
	CheckedAt time.Time
	// Problem は、最後の確かめが失敗した理由。成功していれば空。空でないとき、Releases は前に確かめたもの。
	Problem string
}

// KnownReleases は、リポジトリごとの、最後に確かめた正式リリースのタグを持つ。複数の goroutine から使ってよい。
type KnownReleases struct {
	mu    sync.Mutex
	known map[string]releaseCheck // リポジトリごと
}

// releaseCheck は、リポジトリ1つを確かめた結果。作ったあとは書き換えない。
type releaseCheck struct {
	// tags は、最後に確かめられたもの。
	tags ReleaseTags
	// problem は、最後の確かめが失敗した理由、triedAt はその時刻。成功していればゼロ値。
	problem string
	triedAt time.Time
}

// NewKnownReleases は、前に確かめた saved を覚えた KnownReleases を返す。
func NewKnownReleases(saved []ReleaseTags) *KnownReleases {
	known := make(map[string]releaseCheck, len(saved))
	for _, tags := range saved {
		known[tags.Location] = releaseCheck{tags: tags}
	}
	return &KnownReleases{known: known}
}

// WithLatest は、defs のうち最新の正式リリースを使うもの（domain.SourceDefinition.LatestRelease）のデフォルトを、覚えているうちで
// いちばん新しい正式リリースにしたものを返す。リモートには聞かないので、すぐに答える。defs は書き換えない。
func (k *KnownReleases) WithLatest(defs []domain.SourceDefinition) []domain.SourceDefinition {
	out := make([]domain.SourceDefinition, 0, len(defs))
	for _, d := range defs {
		out = append(out, d.WithLatest(domain.Releases(k.of(d.Default.Location).tags.Tags)))
	}
	return out
}

func (k *KnownReleases) of(location string) releaseCheck {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.known[location]
}

func (k *KnownReleases) set(location string, c releaseCheck) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.known[location] = c
}

// checked は、確かめられたことのあるリポジトリのタグを、リポジトリの名前の順に返す。
func (k *KnownReleases) checked() []ReleaseTags {
	k.mu.Lock()
	defer k.mu.Unlock()
	var all []ReleaseTags
	for _, c := range k.known {
		if !c.tags.CheckedAt.IsZero() {
			all = append(all, c.tags)
		}
	}
	slices.SortFunc(all, func(a, b ReleaseTags) int { return strings.Compare(a.Location, b.Location) })
	return all
}

// ReleaseListConfig は ReleaseList の入力。Save のほかは必須。
type ReleaseListConfig struct {
	Catalog port.ComponentCatalog
	Sources port.SourceCatalog
	// Known は、確かめた結果の保存先。
	Known *KnownReleases
	// Tags は、リポジトリ location のタグを、リモートに聞いて返す。ほかのリポジトリの分と同時に呼ぶ。
	Tags func(ctx context.Context, location string) ([]domain.SourceTag, error)
	Now  func() time.Time
	// Interval は、確かめ直すまでの時間を返す。nil なら ReleaseCheckInterval。
	Interval func() time.Duration
	// Save は、確かめるたびに、確かめたことのあるリポジトリすべてのタグを残す。残せなくても一覧は返せるので、失敗は呼ばれた側で
	// 知らせる。nil なら残さない。
	Save func([]ReleaseTags)
}

// ReleaseList は、ソースごとの正式リリースの一覧を返す。
type ReleaseList struct {
	cfg ReleaseListConfig
	// checking は、リモートへの確かめを1つずつにする（1つだけ入る）。待っていた側は、先の確かめの結果を使う。待つのを ctx で
	// やめられるように、sync.Mutex にしない。
	checking chan struct{}
}

// NewReleaseList は ReleaseList を返す。入力に欠けがあれば error を返す。
func NewReleaseList(cfg ReleaseListConfig) (*ReleaseList, error) {
	if cfg.Catalog == nil || cfg.Sources == nil || cfg.Known == nil || cfg.Tags == nil || cfg.Now == nil {
		return nil, errors.New("release list: Catalog, Sources, Known, Tags and Now are required")
	}
	if cfg.Interval == nil {
		cfg.Interval = func() time.Duration { return ReleaseCheckInterval }
	}
	return &ReleaseList{cfg: cfg, checking: make(chan struct{}, 1)}, nil
}

// Interval は、確かめ直すまでの、いまの時間を返す。
func (l *ReleaseList) Interval() time.Duration { return l.cfg.Interval() }

// List は、コンポーネントのビルドに使うソースごとの、正式リリースの一覧を、ソースの定義の順に返す。refresh が true か、前に確かめて
// から Interval の時間がたっていれば、リモートに確かめてから返す。確かめるのに失敗したら、前の一覧に理由を添えて返す。
func (l *ReleaseList) List(ctx context.Context, refresh bool) ([]SourceReleases, error) {
	defs, err := l.cfg.Catalog.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("release list: %w", err)
	}
	before, err := l.cfg.Sources.Sources(ctx)
	if err != nil {
		return nil, fmt.Errorf("release list: %w", err)
	}
	var locations []string
	for _, s := range before {
		if location := releaseLocation(s, defs); location != "" {
			locations = append(locations, location)
		}
	}
	if err := l.check(ctx, locations, refresh); err != nil {
		return nil, fmt.Errorf("release list: %w", err)
	}
	// 確かめた結果で、最新の正式リリースを使う定義のデフォルトが変わるので、読み直す。
	sources, err := l.cfg.Sources.Sources(ctx)
	if err != nil {
		return nil, fmt.Errorf("release list: %w", err)
	}
	var out []SourceReleases
	for _, s := range sources {
		location := releaseLocation(s, defs)
		if location == "" {
			continue
		}
		c := l.cfg.Known.of(location)
		out = append(out, SourceReleases{
			Source: s.Name, Components: builtFrom(s.Name, defs), Default: s.Default.Ref, Checked: s.Checked,
			Releases: domain.Releases(c.tags.Tags), CheckedAt: c.tags.CheckedAt, Problem: c.problem,
		})
	}
	return out, nil
}

// releaseLocation は、ソース s のリポジトリを返す。リポジトリが決まっていないか、どのコンポーネントのビルドにも使わなければ空。
func releaseLocation(s domain.SourceDefinition, defs []domain.ComponentDefinition) string {
	if len(builtFrom(s.Name, defs)) == 0 {
		return ""
	}
	return withDefaultLocation(domain.SourceSpec{}, s).Location
}

// builtFrom は、ソース name からビルドするコンポーネントを、定義の順に返す。
func builtFrom(name domain.SourceName, defs []domain.ComponentDefinition) []domain.ComponentName {
	var out []domain.ComponentName
	for _, d := range defs {
		if d.Source == name {
			out = append(out, d.Name)
		}
	}
	return out
}

// check は、locations のうち確かめ直すもの（releaseCheck.due）をリモートに確かめ、結果を覚えて残す。確かめ直すものがなければ、
// ほかの確かめの途中でも待たない。確かめの失敗は、覚えるだけでエラーにしない。error を返すのは ctx が終わったときだけで、それまでに
// 確かめられたものは残す。
func (l *ReleaseList) check(ctx context.Context, locations []string, refresh bool) error {
	asked := l.cfg.Now()
	due := func() []string {
		now := l.cfg.Now()
		return slices.DeleteFunc(slices.Clone(locations), func(location string) bool {
			return !l.cfg.Known.of(location).due(now, asked, refresh, l.cfg.Interval())
		})
	}
	if len(due()) == 0 {
		return ctx.Err()
	}
	select {
	case l.checking <- struct{}{}:
		defer func() { <-l.checking }()
	case <-ctx.Done():
		return ctx.Err()
	}
	// 待っているあいだに、ほかの確かめが済んでいることがあるので、選び直す。
	return l.ask(ctx, due())
}

// ask は、locations を同時にリモートに確かめ、結果を覚える。順番に確かめると、答えない1つを待つうちに releaseCheckTimeout を
// 使い切り、答えるはずのほかのリポジトリも確かめられない。1つでも結果が出たら、終わるときに残す。
func (l *ReleaseList) ask(ctx context.Context, locations []string) error {
	asking, cancel := context.WithTimeout(ctx, releaseCheckTimeout)
	defer cancel()
	var checking sync.WaitGroup
	var checked atomic.Bool
	for _, location := range locations {
		checking.Go(func() {
			tags, err := l.cfg.Tags(asking, location)
			if err != nil && ctx.Err() != nil {
				return // 画面を離れてやめた確かめは、失敗として覚えない。
			}
			l.cfg.Known.set(location, l.cfg.Known.of(location).after(location, tags, err, l.cfg.Now()))
			checked.Store(true)
		})
	}
	checking.Wait()
	if checked.Load() && l.cfg.Save != nil {
		l.cfg.Save(l.cfg.Known.checked())
	}
	return ctx.Err()
}

// due は、now に確かめ直すかを返す。refresh は、asked の時刻に、いま確かめるよう求められたこと。そのあとで、待っているあいだに別の
// 確かめが済んでいれば、確かめ直さない。
func (c releaseCheck) due(now, asked time.Time, refresh bool, interval time.Duration) bool {
	last := c.tags.CheckedAt
	if c.problem != "" {
		last = c.triedAt
	}
	switch {
	case refresh:
		return !last.After(asked)
	case c.problem != "":
		return now.Sub(last) >= releaseRetryInterval
	default:
		return now.Sub(last) >= interval
	}
}

// after は、c のあとで location を now に確かめた結果 tags と err を合わせたものを返す。失敗したら、前のタグを残す。
func (c releaseCheck) after(location string, tags []domain.SourceTag, err error, now time.Time) releaseCheck {
	if err != nil {
		return releaseCheck{tags: c.tags, problem: err.Error(), triedAt: now}
	}
	official := []domain.SourceTag{}
	for _, r := range domain.Releases(tags) {
		official = append(official, r.Tag)
	}
	return releaseCheck{tags: ReleaseTags{Location: location, CheckedAt: now, Tags: official}}
}
