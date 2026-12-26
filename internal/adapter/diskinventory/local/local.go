// Package local は port.DiskInventory の実装。バックエンドから見えるディレクトリを読み、中のファイルが使っている大きさを
// 数え、取り出したソースのバージョンを消す（docs/decisions/0036-dynamic-capabilities.md の「ディスク管理」）。
//
// 取り出したソースは <Sources>/<ソースの名前>/<コミット>（usecase.Cluster の取り出し先）にあり、ビルドの出力とキャッシュは
// その直下の決まった名前のディレクトリ（Config.BuildOutputs）にある。ソースの最後に使った時刻は、ディレクトリの更新時刻に
// する。クラスタを起動するたびにソースを取り出し直し、直下のファイルを作り直すため（sourcefetcher/git）。
package local

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/gitrepo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Dir は、ディレクトリ1つ。
type Dir struct {
	Kind domain.DiskKind
	// Path は絶対パス。なければ飛ばす。
	Path string
	// Each が true なら、直下のディレクトリを1つずつ、その名前（DiskEntry.Name）で返す。シンボリックリンクは飛ばす。
	Each bool
	// Name は、Each が false のときの DiskEntry.Name。
	Name string
}

// Config は Inventory の設定。
type Config struct {
	// Root は、大きさと空きを調べるディスクにあるディレクトリ（絶対パス）。
	Root string
	// Sources は、取り出したソースのディレクトリ（絶対パス）。
	Sources string
	// BuildOutputs は、取り出したソースの直下で、ビルドの出力とキャッシュを置くディレクトリの名前。
	BuildOutputs []string
	// GitCache は、ソースの取得（sourcefetcher/git）に渡す git の履歴のディレクトリ（絶対パス）。その中のクローン
	// （gitrepo.ClonesDir）からコミットのタグを読む。空ならタグを付けない。
	GitCache string
	// Dirs は、ソースのほかのディレクトリ。
	Dirs []Dir
}

// Inventory は port.DiskInventory の実装。
type Inventory struct {
	cfg Config
	// removing は、消すのを1つずつにする。
	removing sync.Mutex
}

var _ port.DiskInventory = (*Inventory)(nil)

// New は Inventory を返す。パスが絶対パスでないとき、BuildOutputs が直下の名前でないときは domain.ErrInvalidArgument を返す。
func New(cfg Config) (*Inventory, error) {
	paths := []string{cfg.Root, cfg.Sources}
	if cfg.GitCache != "" {
		paths = append(paths, cfg.GitCache)
	}
	for _, d := range cfg.Dirs {
		paths = append(paths, d.Path)
	}
	for _, p := range paths {
		if !filepath.IsAbs(p) {
			return nil, fmt.Errorf("disk inventory: %q is not an absolute path: %w", p, domain.ErrInvalidArgument)
		}
	}
	for _, name := range cfg.BuildOutputs {
		if name == "" || name == "." || name == ".." || filepath.Base(name) != name {
			return nil, fmt.Errorf("disk inventory: build output %q is not a plain name: %w", name, domain.ErrInvalidArgument)
		}
	}
	cfg.BuildOutputs, cfg.Dirs = slices.Clone(cfg.BuildOutputs), slices.Clone(cfg.Dirs)
	return &Inventory{cfg: cfg}, nil
}

// Space は port.DiskInventory を満たす。
func (i *Inventory) Space(ctx context.Context) (domain.DiskSpace, error) {
	if err := ctx.Err(); err != nil {
		return domain.DiskSpace{}, err
	}
	s, err := statSpace(i.cfg.Root)
	if err != nil {
		return domain.DiskSpace{}, fmt.Errorf("disk inventory: space of %s: %w", i.cfg.Root, err)
	}
	return s, nil
}

// target は、大きさを数えるもの1つ。entry の Bytes のほかは、数える前に決まる。
type target struct {
	entry domain.DiskEntry
	path  string
	// only と skip は、path の直下の名前。only が nil でなければそれだけを、そうでなければ skip のほかを数える。
	only, skip []string
}

// Entries は port.DiskInventory を満たす。
func (i *Inventory) Entries(ctx context.Context) ([]domain.DiskEntry, error) {
	targets, err := i.targets(ctx)
	if err != nil {
		return nil, fmt.Errorf("disk inventory: %w", err)
	}
	out := make([]domain.DiskEntry, len(targets))
	errs := make([]error, len(targets))
	// ディスクを待つ時間が長いので、いくつかを並べて数える。
	slots := make(chan struct{}, runtime.GOMAXPROCS(0))
	var wg sync.WaitGroup
	for n, t := range targets {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			out[n] = t.entry
			out[n].Bytes, errs[n] = measure(ctx, t)
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		// ctx が終わったら、どのエラーも同じになるので1つだけにする。
		return nil, fmt.Errorf("disk inventory: %w", cmp.Or(ctx.Err(), err))
	}
	return out, nil
}

// targets は、数えるものを並べる。ソースのバージョン（最後に使った新しいものから）、Dirs の順。
func (i *Inventory) targets(ctx context.Context) ([]target, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	versions, err := i.versions(ctx)
	if err != nil {
		return nil, err
	}
	var out []target
	for _, v := range versions {
		cache := domain.DiskEntry{Kind: domain.DiskBuildCache, Source: v.entry.Source, Commit: v.entry.Commit, UsedAt: v.entry.UsedAt}
		out = append(out,
			target{entry: v.entry, path: v.path, skip: i.cfg.BuildOutputs},
			target{entry: cache, path: v.path, only: append([]string{}, i.cfg.BuildOutputs...)})
	}
	for _, d := range i.cfg.Dirs {
		if !d.Each {
			if _, err := os.Lstat(d.Path); errors.Is(err, fs.ErrNotExist) {
				continue
			} else if err != nil {
				return nil, err
			}
			out = append(out, target{entry: domain.DiskEntry{Kind: d.Kind, Name: d.Name}, path: d.Path})
			continue
		}
		dirs, err := subdirs(d.Path)
		if err != nil {
			return nil, err
		}
		for _, c := range dirs {
			out = append(out, target{entry: domain.DiskEntry{Kind: d.Kind, Name: c.name}, path: filepath.Join(d.Path, c.name)})
		}
	}
	return out, nil
}

// versions は、取り出したソースのバージョンを、最後に使った新しいものから返す。
func (i *Inventory) versions(ctx context.Context) ([]target, error) {
	sources, err := subdirs(i.cfg.Sources)
	if err != nil {
		return nil, err
	}
	sources = slices.DeleteFunc(sources, func(s subdir) bool { return s.name == removingDir })
	var out []target
	for _, s := range sources {
		commits, err := subdirs(filepath.Join(i.cfg.Sources, s.name))
		if err != nil {
			return nil, err
		}
		for _, c := range commits {
			tags, err := i.tags(ctx, c.name)
			if err != nil {
				return nil, err
			}
			out = append(out, target{
				entry: domain.DiskEntry{Kind: domain.DiskSource, Source: domain.SourceName(s.name), Commit: c.name, Tags: tags, UsedAt: c.modified},
				path:  filepath.Join(i.cfg.Sources, s.name, c.name),
			})
		}
	}
	slices.SortStableFunc(out, func(a, b target) int { return b.entry.UsedAt.Compare(a.entry.UsedAt) })
	return out, nil
}

// tags は、commit に付いたタグを、git の履歴のディレクトリにあるリポジトリから読む。/ を含むタグ（etcd の api/v3.6.8 など、
// リポジトリの中のモジュールのもの）は除く。読めないリポジトリは飛ばす（タグは画面に出すだけなので、一覧は止めない）。
func (i *Inventory) tags(ctx context.Context, commit string) ([]string, error) {
	if i.cfg.GitCache == "" || !gitrepo.IsCommitHash(commit) {
		return nil, nil
	}
	clones := gitrepo.ClonesDir(i.cfg.GitCache)
	repos, err := subdirs(clones)
	if err != nil {
		return nil, err
	}
	for _, r := range repos {
		out, err := gitrepo.Git(ctx, filepath.Join(clones, r.name), "tag", "--points-at", commit)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			continue
		}
		tags := slices.DeleteFunc(strings.Fields(string(out)), func(t string) bool { return strings.Contains(t, "/") })
		if len(tags) > 0 {
			return tags, nil
		}
	}
	return nil, nil
}

type subdir struct {
	name     string
	modified time.Time
}

// subdirs は、dir の直下のディレクトリを名前の順に返す。シンボリックリンクは入れない。dir がなければ空。
func subdirs(dir string) ([]subdir, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []subdir
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		info, err := e.Info()
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, subdir{name: e.Name(), modified: info.ModTime()})
	}
	return out, nil
}

// fileID は、ハードリンクのあるファイルを1回だけ数えるための番号。
type fileID struct{ dev, ino uint64 }

// measure は、t のファイルとディレクトリが使っている大きさを数える。シンボリックリンクはたどらない。
func measure(ctx context.Context, t target) (int64, error) {
	var total int64
	seen := map[fileID]bool{}
	err := filepath.WalkDir(t.path, func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, fs.ErrNotExist) {
			return nil // 数えている途中で消えた。
		}
		if err != nil {
			return err
		}
		if filepath.Dir(path) == t.path && !t.counts(d.Name()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if path == t.path && t.only != nil {
			return nil // ソースのディレクトリ自身は、ソースの側で数える。
		}
		info, err := d.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		bytes, id, linked := usageOf(info)
		if linked {
			if seen[id] {
				return nil
			}
			seen[id] = true
		}
		total += bytes
		return nil
	})
	return total, err
}

// counts は、t.path の直下の name を数えるかを返す。
func (t target) counts(name string) bool {
	if t.only != nil {
		return slices.Contains(t.only, name)
	}
	return !slices.Contains(t.skip, name)
}
