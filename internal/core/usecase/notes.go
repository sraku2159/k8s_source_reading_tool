package usecase

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// NoteRevision は、読み手が読んだメモのバージョン。使う側は中身を読んだり比べたりせず、読んだときの値をそのまま書き換えに添える
// （GoalRevision と同じ）。
type NoteRevision string

// Notes はメモを作り、読み、書き換え、消す（docs/decisions/0043-notes.md）。同じメモを2つのタブから書き換えたときは、ゴールと
// 同じ楽観ロックで、あとの書き換えを断る。
type Notes struct {
	store port.NoteStore
	// mu はメモを読み、バージョンを比べて置き換えるまでを、ほかの書き換えと混ぜないようにする。
	mu sync.Mutex
}

// NewNotes は Notes を作る。store は要る。
func NewNotes(store port.NoteStore) (*Notes, error) {
	if store == nil {
		return nil, errors.New("notes: store is required")
	}
	return &Notes{store: store}, nil
}

// Create は本文 body と付いている先 links を持つメモを残し、残したメモを返す。domain.Note.Validate を満たさないときは
// domain.ErrInvalidArgument を返す。
func (s *Notes) Create(ctx context.Context, body string, links []domain.NoteLink) (domain.Note, error) {
	id, err := s.store.Create(ctx, domain.Note{Body: body, Links: links})
	if err != nil {
		return domain.Note{}, fmt.Errorf("notes: create: %w", err)
	}
	return s.get(ctx, id)
}

// List はすべてのメモを書き換えた時刻の新しいものから順に返す（port.NoteStore.List）。読めないメモがあれば、読めたメモを
// *domain.UnreadableError と一緒に返す。
func (s *Notes) List(ctx context.Context) ([]domain.Note, error) {
	ns, err := s.store.List(ctx)
	if err != nil {
		return ns, fmt.Errorf("notes: list: %w", err)
	}
	return ns, nil
}

// Update は base のバージョンを読んで作った本文 body と付いている先 links で、メモ id を置き換え、置き換えたメモを返す。base の
// あとでほかの書き換えが入っていれば、書き換えずに domain.ErrConflict を返す。知らない ID には domain.ErrNotFound を、
// domain.Note.Validate を満たさないときは domain.ErrInvalidArgument を返す。
func (s *Notes) Update(ctx context.Context, id domain.NoteID, base NoteRevision, body string, links []domain.NoteLink) (domain.Note, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev, err := s.get(ctx, id)
	if err != nil {
		return domain.Note{}, err
	}
	if base != s.Revision(prev) {
		return domain.Note{}, fmt.Errorf("notes: %s was changed after revision %q was read: %w", id, base, domain.ErrConflict)
	}
	if err := s.store.Update(ctx, domain.Note{ID: id, Body: body, Links: links}); err != nil {
		return domain.Note{}, fmt.Errorf("notes: update %s: %w", id, err)
	}
	return s.get(ctx, id)
}

// Delete はメモを消す。知らない ID には domain.ErrNotFound を返す。
func (s *Notes) Delete(ctx context.Context, id domain.NoteID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.store.Delete(ctx, id); err != nil {
		return fmt.Errorf("notes: delete %s: %w", id, err)
	}
	return nil
}

// Revision は n を読んだ読み手に渡すバージョンを返す。本文と付いている先のハッシュなので、中身が同じならバージョンも同じ。
func (s *Notes) Revision(n domain.Note) NoteRevision {
	h := sha256.New()
	writeString(h, n.Body)
	writeCount(h, len(n.Links))
	for _, l := range n.Links {
		for _, part := range linkParts(l) {
			writeString(h, part)
		}
	}
	return NoteRevision(hex.EncodeToString(h.Sum(nil)))
}

// linkParts は付いている先を、種類と中身の並びにする。種類ごとに数が決まっているので、続けて書いても紛れない。
func linkParts(l domain.NoteLink) []string {
	switch l := l.(type) {
	case domain.GoalLink:
		return []string{"goal", string(l.Goal)}
	case domain.SubgoalLink:
		return []string{"subgoal", string(l.Goal), string(l.Subgoal)}
	case domain.StepLink:
		return []string{"step", string(l.Trace), string(l.Step)}
	case domain.CodeLink:
		return []string{"code", string(l.Source), l.Commit, l.Ref, l.File, strconv.Itoa(l.Line), l.Function, l.Text}
	default:
		// 保存先から読んだメモに、ほかの種類はない（domain.NoteLink を満たす型は domain にしかない）。
		return []string{fmt.Sprintf("%T%+v", l, l)}
	}
}

func (s *Notes) get(ctx context.Context, id domain.NoteID) (domain.Note, error) {
	n, err := s.store.Get(ctx, id)
	if err != nil {
		return domain.Note{}, fmt.Errorf("notes: note %s: %w", id, err)
	}
	return n, nil
}

// forgetGoal はゴール goal とそのサブゴールに付いているすべてのメモから、その先だけを外す（Goals がゴールを消したあとに使う）。メモは
// 残る。途中でほかに消されたメモは飛ばす。読めないメモは書き換えない（消えたゴールを指していても、付いていないものとして読む）。
// 外せなかったメモがあれば、ほかのメモは外したうえで、そのエラーをまとめて返す。
func (s *Notes) forgetGoal(ctx context.Context, goal domain.GoalID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ns, _, err := domain.SplitUnreadable(s.store.List(ctx))
	if err != nil {
		return fmt.Errorf("notes: list: %w", err)
	}
	var errs []error
	for _, n := range ns {
		links := withoutGoal(n.Links, goal)
		if len(links) == len(n.Links) {
			continue
		}
		n.Links = links
		if err := s.store.Update(ctx, n); err != nil && !errors.Is(err, domain.ErrNotFound) {
			errs = append(errs, fmt.Errorf("notes: take goal %s off %s: %w", goal, n.ID, err))
		}
	}
	return errors.Join(errs...)
}

// withoutGoal は links から、ゴール goal とそのサブゴールを除いたものを返す。links は書き換えない。
func withoutGoal(links []domain.NoteLink, goal domain.GoalID) []domain.NoteLink {
	return slices.DeleteFunc(slices.Clone(links), func(l domain.NoteLink) bool {
		switch l := l.(type) {
		case domain.GoalLink:
			return l.Goal == goal
		case domain.SubgoalLink:
			return l.Goal == goal
		default:
			return false
		}
	})
}
