// Package file は port.GoalStore を、ゴールごとのディレクトリとファイルで満たす実装
// （docs/decisions/0031-goal-store.md の PR の分け方の 2）。
//
// 保存先のディレクトリの形は次のとおり。形式は api/goal/v1/goal.proto に書いてある。
//
//	<root>/
//	  .lock                 Create、Update、Delete の排他に使う空のファイル（flock）
//	  .seq                  最後に使った番号（10進数）。ID と、同じ時刻のゴールの並びに使う
//	  goal-<番号>/goal.json  ゴール。Create と Update のたびに、ファイル全体を書き直す
//
// 壊れたゴールを残さないために、次のように書く。
//   - goal.json は一時ファイルに書いて fsync してから rename する（atomicfile）。読み出しは、前か後の中身の
//     どちらかを読む。
//   - Create、Update、Delete は .lock の flock で排他にする。別の Store や別のプロセスが同じ保存先に書いても、
//     番号は重ならず、Update が Delete の消したゴールを書き戻すこともない。
//   - 読み出し（Get、List）はロックを取らない。
//   - goal.json の id がそれを置いたディレクトリの名前と違えば、そのゴールは読まずに誤りを返す。
//
// 形式を変えるときは formatVersion を上げる。知らない版のファイルは、読まずに誤りを返す。
package file

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/encoding/protojson"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/atomicfile"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	goalv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/goal/v1"
)

const (
	formatName    = "kaidoku-dev/goal"
	formatVersion = 1
	lockFileName  = ".lock"
	seqFileName   = ".seq"
	goalFileName  = "goal.json"
	idPrefix      = "goal-"
)

// Store は port.GoalStore のファイルによる実装。同じ root を指す Store どうしは、同じゴールを読み書きする。
type Store struct {
	root string
	now  func() time.Time
}

var _ port.GoalStore = (*Store)(nil)

// New は、root（絶対パス）の下にゴールを保存する Store を返す。root がなければ作る。
func New(root string) (*Store, error) {
	if !filepath.IsAbs(root) {
		return nil, fmt.Errorf("file goal store: root %q is not an absolute path: %w", root, domain.ErrInvalidPath)
	}
	root = filepath.Clean(root)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, fmt.Errorf("file goal store: create root: %w", err)
	}
	return &Store{root: root, now: time.Now}, nil
}

// validID は、id が goal-<番号> の形かを返す。そうでない ID のゴールは存在しえないので、パスにも使わない。
func validID(id domain.GoalID) bool {
	n, ok := strings.CutPrefix(string(id), idPrefix)
	if !ok || n == "" || n[0] == '0' {
		return false
	}
	return !strings.ContainsFunc(n, func(r rune) bool { return r < '0' || r > '9' })
}

func (s *Store) goalPath(id domain.GoalID) string {
	return filepath.Join(s.root, string(id), goalFileName)
}

func notFound(id domain.GoalID) error {
	return fmt.Errorf("file goal store: goal %q: %w", id, domain.ErrNotFound)
}

// Create は port.GoalStore.Create を満たす。
func (s *Store) Create(ctx context.Context, g domain.Goal) (domain.GoalID, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := g.Validate(); err != nil {
		return "", err
	}
	unlock, err := lock(s.root)
	if err != nil {
		return "", err
	}
	defer unlock()
	seq, err := nextSeq(s.root)
	if err != nil {
		return "", err
	}
	now := s.now()
	g = g.Clone()
	g.ID = domain.GoalID(idPrefix + strconv.FormatInt(seq, 10))
	g.CreatedAt, g.UpdatedAt = now, now
	if err := os.MkdirAll(filepath.Join(s.root, string(g.ID)), 0o700); err != nil {
		return "", fmt.Errorf("file goal store: create %s: %w", g.ID, err)
	}
	if err := s.write(g, seq); err != nil {
		return "", err
	}
	return g.ID, nil
}

// Get は port.GoalStore.Get を満たす。
func (s *Store) Get(ctx context.Context, id domain.GoalID) (domain.Goal, error) {
	if err := ctx.Err(); err != nil {
		return domain.Goal{}, err
	}
	if !validID(id) {
		return domain.Goal{}, notFound(id)
	}
	m, err := s.read(id)
	if errors.Is(err, fs.ErrNotExist) {
		return domain.Goal{}, notFound(id)
	}
	if err != nil {
		return domain.Goal{}, err
	}
	return fromProto(m), nil
}

// List は port.GoalStore.List を満たす。
func (s *Store) List(ctx context.Context) ([]domain.Goal, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(s.root)
	if err != nil {
		return nil, fmt.Errorf("file goal store: %w", err)
	}
	var ms []*goalv1.Goal
	for _, e := range entries {
		id := domain.GoalID(e.Name())
		if !e.IsDir() || !validID(id) {
			continue
		}
		m, err := s.read(id)
		if errors.Is(err, fs.ErrNotExist) {
			continue // 作っている途中か、消している途中
		}
		if err != nil {
			return nil, err
		}
		ms = append(ms, m)
	}
	slices.SortFunc(ms, func(a, b *goalv1.Goal) int {
		return cmp.Or(b.GetUpdatedAt().AsTime().Compare(a.GetUpdatedAt().AsTime()), cmp.Compare(b.GetSeq(), a.GetSeq()))
	})
	out := make([]domain.Goal, len(ms))
	for i, m := range ms {
		out[i] = fromProto(m)
	}
	return out, nil
}

// Update は port.GoalStore.Update を満たす。
func (s *Store) Update(ctx context.Context, g domain.Goal) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := g.Validate(); err != nil {
		return err
	}
	if !validID(g.ID) {
		return notFound(g.ID)
	}
	unlock, err := lock(s.root)
	if err != nil {
		return err
	}
	defer unlock()
	old, err := s.read(g.ID)
	if errors.Is(err, fs.ErrNotExist) {
		return notFound(g.ID)
	}
	if err != nil {
		return err
	}
	seq, err := nextSeq(s.root)
	if err != nil {
		return err
	}
	g = g.Clone()
	g.CreatedAt, g.UpdatedAt = old.GetCreatedAt().AsTime(), s.now()
	return s.write(g, seq)
}

// Delete は port.GoalStore.Delete を満たす。
func (s *Store) Delete(ctx context.Context, id domain.GoalID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !validID(id) {
		return notFound(id)
	}
	unlock, err := lock(s.root)
	if err != nil {
		return err
	}
	defer unlock()
	// goal.json を先に消すと、そのあとで落ちても、読み出しには消したゴールが出ない。
	if err := os.Remove(s.goalPath(id)); errors.Is(err, fs.ErrNotExist) {
		return notFound(id)
	} else if err != nil {
		return fmt.Errorf("file goal store: delete %s: %w", id, err)
	}
	if err := os.RemoveAll(filepath.Join(s.root, string(id))); err != nil {
		return fmt.Errorf("file goal store: delete %s: %w", id, err)
	}
	return nil
}

// write は g を goal.json に書く。ロックを持って呼ぶ。
func (s *Store) write(g domain.Goal, seq int64) error {
	data, err := protojson.MarshalOptions{Multiline: true}.Marshal(toProto(g, seq))
	if err != nil {
		return fmt.Errorf("file goal store: encode %s: %w", g.ID, err)
	}
	if err := atomicfile.Write(s.goalPath(g.ID), data); err != nil {
		return fmt.Errorf("file goal store: write %s: %w", g.ID, err)
	}
	return nil
}

// read は goal.json を読み、形式と版、ID を確かめる。ファイルがなければ fs.ErrNotExist を包んで返す。
func (s *Store) read(id domain.GoalID) (*goalv1.Goal, error) {
	path := s.goalPath(id)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	m := new(goalv1.Goal)
	if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(data, m); err != nil {
		return nil, fmt.Errorf("file goal store: decode %s: %w", path, err)
	}
	if m.GetFormat() != formatName || m.GetVersion() != formatVersion {
		return nil, fmt.Errorf("file goal store: %s has format %q version %d, want %q version %d",
			path, m.GetFormat(), m.GetVersion(), formatName, formatVersion)
	}
	if m.GetId() != string(id) {
		return nil, fmt.Errorf("file goal store: %s has id %q", path, m.GetId())
	}
	return m, nil
}

// nextSeq は .seq の数に1を足して書き、その数を返す。ロックを持って呼ぶ。.seq がなければ 0 から数える。
func nextSeq(root string) (int64, error) {
	path := filepath.Join(root, seqFileName)
	var seq int64
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		if seq, err = strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64); err != nil {
			return 0, fmt.Errorf("file goal store: %s: %w", path, err)
		}
	case !errors.Is(err, fs.ErrNotExist):
		return 0, fmt.Errorf("file goal store: %w", err)
	}
	seq++
	if err := atomicfile.Write(path, []byte(strconv.FormatInt(seq, 10)+"\n")); err != nil {
		return 0, fmt.Errorf("file goal store: write %s: %w", path, err)
	}
	return seq, nil
}
