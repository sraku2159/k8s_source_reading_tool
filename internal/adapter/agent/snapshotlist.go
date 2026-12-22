package agent

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// ダンプの隣に置く目録（docs/decisions/0011-snapshot-storage.md の 2026-12-22 の追記）。バックエンドを起動し直しても、
// ここから一覧を作り直せる。

const (
	coreSuffix = ".core"
	binSuffix  = ".bin"
	// recordFile は、<Dir>/<スナップショットの ID> の中の目録のファイル。ダンプのファイルの名前とは重ならない。
	recordFile = "snapshot.json"
)

// StoredSnapshot は、Box に残っているスナップショット1つ。
type StoredSnapshot struct {
	ID domain.SnapshotID
	// Record は、取り終えたときに残した目録（RecordSnapshot）。ほかの Box のダンプも入っている。残っていないか、読めなければ
	// nil。目録を残すようになる前に取ったものと、取る途中で終わったものにはない。
	Record *domain.Snapshot
	// Dumps は、この Box にあるダンプのファイル。コンポーネントの名前の順。PID は分からないので 0。
	Dumps []domain.ComponentDump
	// ModifiedAt は、ダンプのファイル（なければディレクトリ）の時刻のうち、最も古いもの。
	ModifiedAt time.Time
}

// snapshotRecord は、目録のファイルの中身。
type snapshotRecord struct {
	ID          string       `json:"id"`
	TakenAt     time.Time    `json:"takenAt"`
	PausedNanos int64        `json:"pausedNanos"`
	Dumps       []dumpRecord `json:"dumps"`
}

type dumpRecord struct {
	Component string `json:"component"`
	PID       int    `json:"pid"`
	Size      int64  `json:"size"`
	DiskUsage int64  `json:"diskUsage"`
}

func newSnapshotRecord(s domain.Snapshot) snapshotRecord {
	r := snapshotRecord{ID: string(s.ID), TakenAt: s.TakenAt, PausedNanos: int64(s.Paused)}
	for _, d := range s.Dumps {
		r.Dumps = append(r.Dumps, dumpRecord{Component: string(d.Component), PID: d.PID, Size: d.Size, DiskUsage: d.DiskUsage})
	}
	return r
}

func (r snapshotRecord) snapshot() domain.Snapshot {
	s := domain.Snapshot{ID: domain.SnapshotID(r.ID), TakenAt: r.TakenAt, Paused: time.Duration(r.PausedNanos)}
	for _, d := range r.Dumps {
		s.Dumps = append(s.Dumps, domain.ComponentDump{Component: domain.ComponentName(d.Component), PID: d.PID, Size: d.Size, DiskUsage: d.DiskUsage})
	}
	return s
}

// RecordSnapshot は SnapshotAPI を満たす。一時ファイルに書いてから名前を変える（読み手が書きかけを見ないように）。
func (a *Agent) RecordSnapshot(_ context.Context, snap domain.Snapshot) error {
	s := a.snap
	if err := s.ready(); err != nil {
		return err
	}
	if err := snap.Validate(); err != nil {
		return fmt.Errorf("agent: record snapshot: %w", err)
	}
	dir, err := s.dir(snap.ID)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("agent: snapshot %s: %w", snap.ID, domain.ErrNotFound)
	}
	b, err := json.Marshal(newSnapshotRecord(snap))
	if err != nil {
		return fmt.Errorf("agent: record snapshot %s: %w", snap.ID, err)
	}
	path := filepath.Join(dir, recordFile)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return fmt.Errorf("agent: record snapshot %s: %w", snap.ID, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("agent: record snapshot %s: %w", snap.ID, err)
	}
	return nil
}

// ListSnapshots は SnapshotAPI を満たす。
func (a *Agent) ListSnapshots(ctx context.Context) ([]StoredSnapshot, error) {
	s := a.snap
	if err := s.ready(); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(s.cfg.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil // まだ1つも取っていない。
	}
	if err != nil {
		return nil, fmt.Errorf("agent: list snapshots: %w", err)
	}
	var out []StoredSnapshot
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !e.IsDir() {
			continue
		}
		st, err := readStoredSnapshot(filepath.Join(s.cfg.Dir, e.Name()), domain.SnapshotID(e.Name()))
		if errors.Is(err, fs.ErrNotExist) {
			continue // 一覧を読むあいだに消された。
		}
		if err != nil {
			return nil, fmt.Errorf("agent: list snapshots: %w", err)
		}
		out = append(out, st)
	}
	return out, nil
}

// readStoredSnapshot は、スナップショット id のディレクトリ dir を読む。目録が読めないことは誤りにせず、目録のないものとして
// 返す（ダンプは開けるので、隠さない）。
func readStoredSnapshot(dir string, id domain.SnapshotID) (StoredSnapshot, error) {
	at, err := os.Stat(dir)
	if err != nil {
		return StoredSnapshot{}, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return StoredSnapshot{}, err
	}
	files := map[string]fs.FileInfo{}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			return StoredSnapshot{}, err
		}
		if info.Mode().IsRegular() {
			files[e.Name()] = info
		}
	}
	st := StoredSnapshot{ID: id, Dumps: dumpsOf(files), ModifiedAt: at.ModTime()}
	if t, ok := oldestDump(files); ok {
		st.ModifiedAt = t
	}
	if r, ok := readSnapshotRecord(filepath.Join(dir, recordFile), id); ok {
		st.Record = &r
	}
	return st, nil
}

// dumpsOf は、ディレクトリの中のファイル files（名前から）から、コンポーネントごとのダンプを、名前の順に作る。ダンプと
// バイナリの複製の片方しかないものは Missing にする。
func dumpsOf(files map[string]fs.FileInfo) []domain.ComponentDump {
	byName := map[string]domain.ComponentDump{}
	for name, info := range files {
		if c, ok := strings.CutSuffix(name, coreSuffix); ok {
			_, hasBin := files[c+binSuffix]
			byName[c] = domain.ComponentDump{Component: domain.ComponentName(c), Size: info.Size(), DiskUsage: DiskUsage(info), Missing: !hasBin}
		} else if c, ok := strings.CutSuffix(name, binSuffix); ok && files[c+coreSuffix] == nil {
			byName[c] = domain.ComponentDump{Component: domain.ComponentName(c), Missing: true}
		}
	}
	return slices.SortedFunc(maps.Values(byName), func(a, b domain.ComponentDump) int { return cmp.Compare(a.Component, b.Component) })
}

// oldestDump は、ダンプのファイルの時刻のうち、最も古いものを返す。バイナリの複製はハードリンクのことがあり、時刻が
// ビルドのときのものになるので使わない。ダンプがなければ false。
func oldestDump(files map[string]fs.FileInfo) (time.Time, bool) {
	var oldest time.Time
	for name, info := range files {
		if t := info.ModTime(); strings.HasSuffix(name, coreSuffix) && (oldest.IsZero() || t.Before(oldest)) {
			oldest = t
		}
	}
	return oldest, !oldest.IsZero()
}

// readSnapshotRecord は目録を読む。ファイルがない、形が違う、ほかの ID のものなら false。
func readSnapshotRecord(path string, id domain.SnapshotID) (domain.Snapshot, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return domain.Snapshot{}, false
	}
	var r snapshotRecord
	if err := json.Unmarshal(b, &r); err != nil {
		return domain.Snapshot{}, false
	}
	s := r.snapshot()
	return s, s.ID == id && s.Validate() == nil
}
