// Package fake は port.SourceEdits のフェイク実装。バージョンをメモリに持ち、Export だけはファイルに書き出す。
package fake

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

var _ port.SourceEdits = (*Edits)(nil)

// Edits はバージョンをメモリに持つ。ゼロ値で使える。
type Edits struct {
	mu       sync.Mutex
	versions map[domain.EditVersionID]saved
	seq      int
	// broken は、Break で読めなくしたバージョンと、その理由。
	broken map[domain.EditVersionID]error
	// Now は Save が使う時刻。nil なら time.Now。
	Now func() time.Time
}

// saved は残したバージョンと、残した順（同じ時刻のバージョンを並べるため）。
type saved struct {
	version domain.EditVersion
	seq     int
}

// New は空の保存先を返す。
func New() *Edits { return &Edits{} }

// Break は、残してあるバージョン id を、理由 err で読めないものにする（テスト用。ファイルが壊れたときの代わり）。
func (e *Edits) Break(id domain.EditVersionID, err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.broken == nil {
		e.broken = map[domain.EditVersionID]error{}
	}
	e.broken[id] = err
}

func (e *Edits) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

// clone は、バージョンのファイルの中身までコピーする。
func clone(v domain.EditVersion) domain.EditVersion {
	v.Files = slices.Clone(v.Files)
	for i := range v.Files {
		v.Files[i].Content = slices.Clone(v.Files[i].Content)
	}
	return v
}

func (e *Edits) Save(_ context.Context, v domain.EditVersion) (domain.EditVersionID, error) {
	if err := v.ValidateContent(); err != nil {
		return "", err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if v.Parent != "" {
		p, ok := e.versions[v.Parent]
		if !ok {
			return "", fmt.Errorf("parent %s: %w", v.Parent, domain.ErrNotFound)
		}
		if p.version.Source != v.Source || p.version.Commit != v.Commit {
			return "", fmt.Errorf("%w: parent %s is a version of %s at %s", domain.ErrInvalidArgument, v.Parent, p.version.Source, p.version.Commit)
		}
	}
	id := domain.NewEditVersionID(v.Source, v.Commit, v.Files)
	if _, ok := e.versions[id]; ok {
		return id, nil
	}
	v = clone(v)
	v.ID, v.CreatedAt = id, e.now()
	if e.versions == nil {
		e.versions = map[domain.EditVersionID]saved{}
	}
	e.seq++
	e.versions[id] = saved{version: v, seq: e.seq}
	return id, nil
}

func (e *Edits) Get(_ context.Context, id domain.EditVersionID) (domain.EditVersion, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, ok := e.versions[id]
	if !ok {
		return domain.EditVersion{}, fmt.Errorf("edit version %s: %w", id, domain.ErrNotFound)
	}
	if err := e.broken[id]; err != nil {
		return domain.EditVersion{}, err
	}
	return clone(s.version), nil
}

func (e *Edits) List(_ context.Context, source domain.SourceName) ([]domain.EditVersion, error) {
	e.mu.Lock()
	var found []saved
	var unreadable []domain.Unreadable
	for id, s := range e.versions {
		switch err := e.broken[id]; {
		case s.version.Source != source:
		case err != nil:
			unreadable = append(unreadable, domain.Unreadable{Kind: domain.UnreadableEdit, ID: string(id), Err: err})
		default:
			found = append(found, s)
		}
	}
	e.mu.Unlock()
	slices.SortFunc(found, func(a, b saved) int {
		return cmp.Or(b.version.CreatedAt.Compare(a.version.CreatedAt), cmp.Compare(b.seq, a.seq))
	})
	list := make([]domain.EditVersion, len(found))
	for i, s := range found {
		v := s.version
		v.Files = make([]domain.EditedFile, len(s.version.Files))
		for j, f := range s.version.Files {
			v.Files[j] = domain.EditedFile{Path: f.Path}
		}
		list[i] = v
	}
	return list, domain.NewUnreadableError(unreadable)
}

func (e *Edits) Delete(_ context.Context, id domain.EditVersionID) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, ok := e.versions[id]; !ok {
		return fmt.Errorf("edit version %s: %w", id, domain.ErrNotFound)
	}
	delete(e.versions, id)
	return nil
}

func (e *Edits) Export(ctx context.Context, id domain.EditVersionID, dir string) ([]domain.OverlayFile, error) {
	if !filepath.IsAbs(dir) {
		return nil, fmt.Errorf("%w: export directory %q is not absolute", domain.ErrInvalidPath, dir)
	}
	v, err := e.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("export %s: %w", id, err)
	}
	overlay := make([]domain.OverlayFile, len(v.Files))
	for i, f := range v.Files {
		// 元のパスの形は使わず番号で名前を付け、dir の外に書かない。
		file := filepath.Join(dir, strconv.Itoa(i)+filepath.Ext(f.Path))
		if err := os.WriteFile(file, f.Content, 0o644); err != nil {
			return nil, fmt.Errorf("export %s: %w", f.Path, err)
		}
		overlay[i] = domain.OverlayFile{Path: f.Path, File: file}
	}
	return overlay, nil
}
