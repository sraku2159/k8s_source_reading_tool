package usecase

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// MoveNotes はゴールの中に保存してあるメモ（Goal.Note と StepNotes）を、独立したメモにコピーする
// （docs/decisions/0043-notes.md の「ゴールの中にあるメモの引き継ぎ」）。元の本文は消さず、コピーし終えたゴールに
// Goal.NotesMoved を付ける。ID のないサブゴールには、メモを付けられるように ID を付ける。どちらもすることのないゴールは書き換えない。
// コピーしたメモの数を返す。Subgoal.Note は下書きの説明なので、コピーしない。
//
// 途中で止まっても、もう一度呼べば続きからコピーする。メモの ID を中身から決めるので、止まる前にコピーしたメモは2件にならない。
// あるゴールで失敗しても、ほかのゴールは続け、エラーをまとめて返す。読めないゴールは書き換えず、そのこともエラーに含める。
func (s *Goals) MoveNotes(ctx context.Context) (moved int, err error) {
	if s.notes == nil {
		return 0, errors.New("goals: notes are not configured")
	}
	gs, unreadable, err := domain.SplitUnreadable(s.List(ctx))
	if err != nil {
		return 0, err
	}
	errs := []error{domain.NewUnreadableError(unreadable)}
	// 古いものから進めると、書き換えた時刻が変わっても、一覧の順番は変わらない。
	for _, g := range slices.Backward(gs) {
		n, err := s.moveNotes(ctx, g.ID)
		moved += n
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			errs = append(errs, err)
		}
	}
	return moved, errors.Join(errs...)
}

// moveNotes はゴール id のメモをコピーする。ほかの書き換えが混ざらないように、終わるまで排他を持つ。
func (s *Goals) moveNotes(ctx context.Context, id domain.GoalID) (moved int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, err := s.store.Get(ctx, id)
	if err != nil {
		return 0, fmt.Errorf("goals: goal %s: %w", id, err)
	}
	notes := notesIn(g)
	if g.NotesMoved {
		notes = nil
	}
	if len(notes) == 0 && !slices.ContainsFunc(g.Subgoals, func(s domain.Subgoal) bool { return s.ID == "" }) {
		return 0, nil
	}
	for _, n := range notes {
		switch err := s.notes.keep(ctx, n); {
		case err == nil:
			moved++
		case !errors.Is(err, domain.ErrAlreadyExists):
			return moved, fmt.Errorf("goals: move the notes of %s: %w", id, err)
		}
	}
	if g, err = s.withSubgoalIDs(g); err != nil {
		return moved, fmt.Errorf("goals: move the notes of %s: %w", id, err)
	}
	g.NotesMoved = g.NotesMoved || len(notes) > 0
	if err := s.store.Update(ctx, g); err != nil {
		return moved, fmt.Errorf("goals: move the notes of %s: %w", id, err)
	}
	return moved, nil
}

// keep は ID を決めたメモ n を残す。前からあれば domain.ErrAlreadyExists を返す。
func (s *Notes) keep(ctx context.Context, n domain.Note) error {
	if _, err := s.store.Create(ctx, n); err != nil {
		return fmt.Errorf("notes: create %s: %w", n.ID, err)
	}
	return nil
}

// notesIn は g の中に保存してあるメモを、独立したメモにしたものを返す。空白だけのメモは除く。ステップのメモは、ゴールにも付ける。
func notesIn(g domain.Goal) []domain.Note {
	var out []domain.Note
	add := func(body string, links ...domain.NoteLink) {
		if strings.TrimSpace(body) != "" {
			out = append(out, domain.Note{ID: movedNoteID(body, links), Body: body, Links: links})
		}
	}
	add(g.Note, domain.GoalLink{Goal: g.ID})
	for _, n := range g.StepNotes {
		add(n.Note, domain.StepLink{Trace: n.Trace, Step: n.Step}, domain.GoalLink{Goal: g.ID})
	}
	return out
}

// movedNoteID はコピーするメモの ID を、付いている先と本文から決める。
func movedNoteID(body string, links []domain.NoteLink) domain.NoteID {
	h := sha256.New()
	for _, l := range links {
		for _, part := range linkParts(l) {
			writeString(h, part)
		}
	}
	writeString(h, body)
	return domain.NoteID("goal-note-" + hex.EncodeToString(h.Sum(nil))[:32])
}
