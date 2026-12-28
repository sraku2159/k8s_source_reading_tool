package agent

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/encoding/protojson"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/atomicfile"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/snapshotproto"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	agentv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/agent/v1"
)

// ダンプの隣に置く目録（docs/decisions/0011-snapshot-storage.md の 2026-12-22 の追記）。バックエンドを起動し直しても、
// ここから一覧を作り直せる。

const (
	coreSuffix = ".core"
	binSuffix  = ".bin"
	// recordFile は、<Dir>/<スナップショットの ID> の中の目録のファイル。ダンプのファイルの名前とは重ならない。
	recordFile = "snapshot.json"
)

// removeUnfinished は、前のエージェントがダンプの途中で終わって dir のスナップショットの中に残した、一時的なもの（. で始まる名前）を
// 消す。圧縮していないダンプ（約 1.4 GB）が入っていることがあり、スナップショットの一覧にも使用量にも出ない。dir を使うエージェントは
// 1つだけなので、起動したときにあるものは、どれも使われていない。ほかに何もなくなったスナップショットは、ディレクトリも消す。
// 1つが消せなくても、ほかを消す。
func removeUnfinished(dir string) error {
	snapshots, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil // まだ1つも取っていない。
	}
	if err != nil {
		return fmt.Errorf("agent: %w", err)
	}
	var errs []error
	for _, snapshot := range snapshots {
		if !snapshot.IsDir() {
			continue
		}
		in := filepath.Join(dir, snapshot.Name())
		files, err := os.ReadDir(in)
		if err != nil {
			errs = append(errs, fmt.Errorf("agent: %w", err))
			continue
		}
		kept := slices.ContainsFunc(files, func(e fs.DirEntry) bool { return !strings.HasPrefix(e.Name(), ".") })
		if !kept {
			errs = append(errs, os.RemoveAll(in))
			continue
		}
		for _, e := range files {
			if strings.HasPrefix(e.Name(), ".") {
				errs = append(errs, os.RemoveAll(filepath.Join(in, e.Name())))
			}
		}
	}
	return errors.Join(errs...)
}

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

// RecordSnapshot は SnapshotAPI を満たす。中身は api/agent/v1 の SnapshotRecord を protojson で書いたもの。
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
	b, err := protojson.Marshal(snapshotproto.RecordToProto(snap))
	if err != nil {
		return fmt.Errorf("agent: record snapshot %s: %w", snap.ID, err)
	}
	if err := atomicfile.Write(filepath.Join(dir, recordFile), b); err != nil {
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

// readStoredSnapshot は、スナップショット id のディレクトリ dir を読む。目録が読めないことはエラーにせず、目録のないものとして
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
	var r agentv1.SnapshotRecord
	if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(b, &r); err != nil {
		return domain.Snapshot{}, false
	}
	s := snapshotproto.RecordFromProto(&r)
	return s, s.ID == id && s.Validate() == nil
}
