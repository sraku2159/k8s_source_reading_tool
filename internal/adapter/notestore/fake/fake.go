// Package fake は port.NoteStore のフェイク実装。メモをメモリに持つ。
package fake

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

var _ port.NoteStore = (*Store)(nil)

// Store はメモをメモリに持つ。ゼロ値で使える。
type Store struct {
	mu    sync.Mutex
	notes map[domain.NoteID]domain.Note
	ids   int
	// broken は Break で読めなくしたメモと、その理由。
	broken map[domain.NoteID]error
	// Now は Create と Update が使う時刻。nil なら time.Now。
	Now func() time.Time
}

// New は空の保存先を返す。
func New() *Store { return &Store{} }

// Break は残してあるメモ id を、理由 err で読めないものにする（テスト用。ファイルが壊れたときの代わり）。
func (s *Store) Break(id domain.NoteID, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.broken == nil {
		s.broken = map[domain.NoteID]error{}
	}
	s.broken[id] = err
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Store) Create(_ context.Context, n domain.Note) (domain.NoteID, error) {
	if err := n.Validate(); err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	n = n.Clone()
	if n.ID == "" {
		s.ids++
		n.ID = domain.NoteID("note-" + strconv.Itoa(s.ids))
	}
	if !n.ID.Valid() {
		return "", fmt.Errorf("note ID %q: %w", n.ID, domain.ErrInvalidArgument)
	}
	if _, ok := s.notes[n.ID]; ok {
		return "", fmt.Errorf("note %s: %w", n.ID, domain.ErrAlreadyExists)
	}
	n.CreatedAt = s.now()
	n.UpdatedAt = n.CreatedAt
	if s.notes == nil {
		s.notes = map[domain.NoteID]domain.Note{}
	}
	s.notes[n.ID] = n
	return n.ID, nil
}

func (s *Store) Get(_ context.Context, id domain.NoteID) (domain.Note, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, err := s.find(id)
	return n.Clone(), err
}

func (s *Store) List(context.Context) ([]domain.Note, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]domain.Note, 0, len(s.notes))
	var unreadable []domain.Unreadable
	for id, n := range s.notes {
		if err := s.broken[id]; err != nil {
			unreadable = append(unreadable, domain.Unreadable{Kind: domain.UnreadableNote, ID: string(id), Err: err})
			continue
		}
		out = append(out, n.Clone())
	}
	slices.SortFunc(out, func(a, b domain.Note) int {
		return cmp.Or(b.UpdatedAt.Compare(a.UpdatedAt), cmp.Compare(a.ID, b.ID))
	})
	return out, domain.NewUnreadableError(unreadable)
}

func (s *Store) Update(_ context.Context, n domain.Note) error {
	if err := n.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old, err := s.find(n.ID)
	if err != nil {
		return err
	}
	n = n.Clone()
	n.CreatedAt, n.UpdatedAt = old.CreatedAt, s.now()
	s.notes[n.ID] = n
	return nil
}

func (s *Store) Delete(_ context.Context, id domain.NoteID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.notes[id]; !ok {
		return fmt.Errorf("note %s: %w", id, domain.ErrNotFound)
	}
	delete(s.notes, id)
	delete(s.broken, id)
	return nil
}

// find は読めるメモ id を返す。s.mu を持って呼ぶ。
func (s *Store) find(id domain.NoteID) (domain.Note, error) {
	n, ok := s.notes[id]
	if !ok {
		return domain.Note{}, fmt.Errorf("note %s: %w", id, domain.ErrNotFound)
	}
	if err := s.broken[id]; err != nil {
		return domain.Note{}, err
	}
	return n, nil
}
