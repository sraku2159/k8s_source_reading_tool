// Package file は port.NoteStore を、メモごとのディレクトリとファイルで満たす実装（docs/decisions/0043-notes.md）。
//
// 保存先のディレクトリの形は次のとおり。形式は api/note/v1/note.proto に書いてある。
//
//	<root>/
//	  .lock                   Create、Update、Delete の排他に使う空のファイル（flock）
//	  <メモの ID>/note.json    メモ。Create と Update のたびに、ファイル全体を書き直す
//
// 保存先が決める ID は note-<作った時刻（UTC）>-<乱数> で、消したメモの ID も使い回さない。
//
// 壊れたメモを残さないために、次のように書く。
//   - note.json は一時ファイルに書いて fsync してから rename する（atomicfile）。読み出しは、前か後の中身のどちらかを読む。
//   - Create、Update、Delete は .lock の flock で排他にする。別の Store や別のプロセスが同じ保存先に書いても、前からある
//     メモを Create が上書きすることも、Update が Delete の消したメモを書き戻すこともない。
//   - 読み出し（Get、List）はロックを取らない。
//   - note.json の id がそれを置いたディレクトリの名前と違えば、そのメモは読まずにエラーを返す。
//   - 読めないメモは消さず、書き換えもしない。List は、読めるメモを domain.UnreadableError と一緒に返す。
//
// 形式を変えるときは formatVersion を上げる。知らないバージョンのファイルは、読まずにエラーを返す。
package file

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"google.golang.org/protobuf/encoding/protojson"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/atomicfile"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/filelock"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	notev1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/note/v1"
)

const (
	formatName    = "kaidoku-dev/note"
	formatVersion = 1
	lockFileName  = ".lock"
	noteFileName  = "note.json"
)

// Store は port.NoteStore のファイルによる実装。同じ root を指す Store どうしは、同じメモを読み書きする。
type Store struct {
	root string
	now  func() time.Time
}

var _ port.NoteStore = (*Store)(nil)

// New は root（絶対パス）の下にメモを保存する Store を返す。root がなければ作る。
func New(root string) (*Store, error) {
	if !filepath.IsAbs(root) {
		return nil, fmt.Errorf("file note store: root %q is not an absolute path: %w", root, domain.ErrInvalidPath)
	}
	root = filepath.Clean(root)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, fmt.Errorf("file note store: create root: %w", err)
	}
	return &Store{root: root, now: time.Now}, nil
}

func (s *Store) notePath(id domain.NoteID) string {
	return filepath.Join(s.root, string(id), noteFileName)
}

func notFound(id domain.NoteID) error {
	return fmt.Errorf("file note store: note %q: %w", id, domain.ErrNotFound)
}

// newID は時刻 now と乱数 random から、新しいメモの ID を作る。
func newID(now time.Time, random io.Reader) (domain.NoteID, error) {
	var b [6]byte
	if _, err := io.ReadFull(random, b[:]); err != nil {
		return "", fmt.Errorf("file note store: make an ID: %w", err)
	}
	return domain.NoteID("note-" + now.UTC().Format("20060102-150405") + "-" + hex.EncodeToString(b[:])), nil
}

// Create は port.NoteStore.Create を満たす。
func (s *Store) Create(ctx context.Context, n domain.Note) (domain.NoteID, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := n.Validate(); err != nil {
		return "", err
	}
	now := s.now()
	n = n.Clone()
	if n.ID == "" {
		id, err := newID(now, rand.Reader)
		if err != nil {
			return "", err
		}
		n.ID = id
	}
	if !n.ID.Valid() {
		return "", fmt.Errorf("file note store: note ID %q: %w", n.ID, domain.ErrInvalidArgument)
	}
	unlock, err := lock(s.root)
	if err != nil {
		return "", err
	}
	defer unlock()
	switch _, err := os.Lstat(s.notePath(n.ID)); {
	case err == nil:
		return "", fmt.Errorf("file note store: note %s: %w", n.ID, domain.ErrAlreadyExists)
	case !errors.Is(err, fs.ErrNotExist):
		return "", fmt.Errorf("file note store: create %s: %w", n.ID, err)
	}
	// ディレクトリだけがあるのは、前の Create か Delete が途中で止まったとき。中にメモはないので、そのまま使う。
	if err := os.MkdirAll(filepath.Join(s.root, string(n.ID)), 0o700); err != nil {
		return "", fmt.Errorf("file note store: create %s: %w", n.ID, err)
	}
	n.CreatedAt, n.UpdatedAt = now, now
	if err := s.write(n); err != nil {
		return "", err
	}
	return n.ID, nil
}

// Get は port.NoteStore.Get を満たす。
func (s *Store) Get(ctx context.Context, id domain.NoteID) (domain.Note, error) {
	if err := ctx.Err(); err != nil {
		return domain.Note{}, err
	}
	return s.find(id)
}

// List は port.NoteStore.List を満たす。
func (s *Store) List(ctx context.Context) ([]domain.Note, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(s.root)
	if err != nil {
		return nil, fmt.Errorf("file note store: %w", err)
	}
	notes := []domain.Note{}
	var unreadable []domain.Unreadable
	for _, e := range entries {
		id := domain.NoteID(e.Name())
		if !e.IsDir() || !id.Valid() {
			continue
		}
		n, err := s.find(id)
		if errors.Is(err, domain.ErrNotFound) {
			continue // 作っている途中か、消している途中
		}
		if err != nil {
			unreadable = append(unreadable, domain.Unreadable{
				Kind: domain.UnreadableNote, ID: string(id), Path: filepath.Join(s.root, string(id)), Err: err,
			})
			continue
		}
		notes = append(notes, n)
	}
	slices.SortFunc(notes, func(a, b domain.Note) int {
		return cmp.Or(b.UpdatedAt.Compare(a.UpdatedAt), cmp.Compare(a.ID, b.ID))
	})
	return notes, domain.NewUnreadableError(unreadable)
}

// Update は port.NoteStore.Update を満たす。
func (s *Store) Update(ctx context.Context, n domain.Note) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := n.Validate(); err != nil {
		return err
	}
	unlock, err := lock(s.root)
	if err != nil {
		return err
	}
	defer unlock()
	old, err := s.find(n.ID)
	if err != nil {
		return err
	}
	n = n.Clone()
	n.CreatedAt, n.UpdatedAt = old.CreatedAt, s.now()
	return s.write(n)
}

// Delete は port.NoteStore.Delete を満たす。
func (s *Store) Delete(ctx context.Context, id domain.NoteID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !id.Valid() {
		return notFound(id)
	}
	unlock, err := lock(s.root)
	if err != nil {
		return err
	}
	defer unlock()
	// note.json を先に消すと、そのあとで落ちても、読み出しには消したメモが出ない。
	if err := os.Remove(s.notePath(id)); errors.Is(err, fs.ErrNotExist) {
		return notFound(id)
	} else if err != nil {
		return fmt.Errorf("file note store: delete %s: %w", id, err)
	}
	if err := os.RemoveAll(filepath.Join(s.root, string(id))); err != nil {
		return fmt.Errorf("file note store: delete %s: %w", id, err)
	}
	return nil
}

// write は n を note.json に書く。ロックを持って呼ぶ。
func (s *Store) write(n domain.Note) error {
	m, err := toProto(n)
	if err != nil {
		return fmt.Errorf("file note store: encode %s: %w", n.ID, err)
	}
	data, err := protojson.MarshalOptions{Multiline: true}.Marshal(m)
	if err != nil {
		return fmt.Errorf("file note store: encode %s: %w", n.ID, err)
	}
	if err := atomicfile.Write(s.notePath(n.ID), data); err != nil {
		return fmt.Errorf("file note store: write %s: %w", n.ID, err)
	}
	return nil
}

// find は note.json を読み、形式とバージョン、ID、付いている先を確かめる。メモがなければ domain.ErrNotFound を包んで返す。
func (s *Store) find(id domain.NoteID) (domain.Note, error) {
	if !id.Valid() {
		return domain.Note{}, notFound(id)
	}
	path := s.notePath(id)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return domain.Note{}, notFound(id)
	}
	if err != nil {
		return domain.Note{}, fmt.Errorf("file note store: %w", err)
	}
	m := new(notev1.Note)
	if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(data, m); err != nil {
		return domain.Note{}, fmt.Errorf("file note store: decode %s: %w", path, err)
	}
	if m.GetFormat() != formatName || m.GetVersion() != formatVersion {
		return domain.Note{}, fmt.Errorf("file note store: %s has format %q version %d, want %q version %d",
			path, m.GetFormat(), m.GetVersion(), formatName, formatVersion)
	}
	if m.GetId() != string(id) {
		return domain.Note{}, fmt.Errorf("file note store: %s has id %q", path, m.GetId())
	}
	n, err := fromProto(m)
	if err != nil {
		return domain.Note{}, fmt.Errorf("file note store: %s: %w", path, err)
	}
	return n, nil
}

// lock はディレクトリ dir の .lock に flock の排他ロックを取り、外す関数を返す。.lock がなければ作る。
func lock(dir string) (func(), error) {
	f, err := os.OpenFile(filepath.Join(dir, lockFileName), os.O_RDONLY|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("file note store: open lock: %w", err)
	}
	unlock, err := filelock.Lock(f)
	if err != nil {
		return nil, fmt.Errorf("file note store: lock: %w", err)
	}
	return unlock, nil
}
