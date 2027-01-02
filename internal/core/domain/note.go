package domain

import (
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"time"
)

// NoteID はメモの ID。英小文字、数字、ハイフンだけで書く。
type NoteID string

// maxNoteID はメモの ID の長さの上限。保存先がファイルの名前に使うので、短く抑える。
const maxNoteID = 200

// Valid はメモの ID に使える文字列かを返す（英小文字か数字で始まり、英小文字、数字、ハイフンだけ）。
func (id NoteID) Valid() bool {
	if id == "" || len(id) > maxNoteID || id[0] == '-' {
		return false
	}
	return !strings.ContainsFunc(string(id), func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-'
	})
}

// Note は、読みながら書いたメモ（docs/decisions/0043-notes.md）。ゴールから独立していて、ゴール、サブゴール、トレースのステップ、
// ソースコードの行のどれにも付けられる。
type Note struct {
	ID NoteID
	// Body は本文（Markdown）。空白だけにはできない。
	Body string
	// Links は付いている先。付けた順に持つ。どこにも付いていなくてもよい。
	Links []NoteLink
	// CreatedAt と UpdatedAt は保存先が決める。
	CreatedAt time.Time
	UpdatedAt time.Time
}

// NoteLink はメモの付いている先。GoalLink、SubgoalLink、StepLink、CodeLink のどれか。どれも値で比べられる。
type NoteLink interface {
	// validate は、指すのに要る項目がそろっていることを確かめる。
	validate() error
}

// GoalLink はゴール。
type GoalLink struct{ Goal GoalID }

// SubgoalLink はゴールの中のサブゴール。
type SubgoalLink struct {
	Goal    GoalID
	Subgoal SubgoalID
}

// StepLink はトレースのステップ。
type StepLink struct {
	Trace TraceID
	Step  StepID
}

// CodeLink は1つのバージョンのソースコードの行。別のバージョンの行にも付けるときは、CodeLink をもう1つ足す。
type CodeLink struct {
	Source SourceName
	// Commit はコミット。画面は、このコミットを開いたときだけ、行の下にメモを出す。
	Commit string
	// Ref は付けたときのバージョンの名前（v1.38.0 など）。一覧に出すのに使う。分からなければ空。
	Ref string
	// File はリポジトリからの相対パス、Line は1から数える。
	File string
	Line int
	// Function は行を含む関数のシンボル。関数の外の行では空。
	Function string
	// Text は付けたときの行の中身。別のバージョンで同じ行を探すのに使う。
	Text string
}

func (l GoalLink) validate() error { return needsAll("goal link", string(l.Goal)) }

func (l SubgoalLink) validate() error {
	return needsAll("subgoal link", string(l.Goal), string(l.Subgoal))
}

func (l StepLink) validate() error { return needsAll("step link", string(l.Trace), string(l.Step)) }

func (l CodeLink) validate() error {
	if err := needsAll("code link", string(l.Source), l.Commit, l.File); err != nil {
		return err
	}
	if !fs.ValidPath(l.File) || l.File == "." {
		return fmt.Errorf("code link: %q is not a path in the repository: %w", l.File, ErrInvalidArgument)
	}
	if l.Line < 1 {
		return fmt.Errorf("code link: line %d of %s: %w", l.Line, l.File, ErrInvalidArgument)
	}
	return nil
}

// needsAll は ids のどれも空でないことを確かめる。
func needsAll(what string, ids ...string) error {
	if slices.Contains(ids, "") {
		return fmt.Errorf("%s does not say where it points: %w", what, ErrInvalidArgument)
	}
	return nil
}

// Clone はスライスまでコピーしたメモを返す。
func (n Note) Clone() Note {
	n.Links = slices.Clone(n.Links)
	return n
}

// Validate は、保存先が残せるメモかを確かめる。本文があり、同じ先に2回付いていないこと。ID と時刻は見ない。
// 受け付けないときは ErrInvalidArgument を包んで返す。
func (n Note) Validate() error {
	if strings.TrimSpace(n.Body) == "" {
		return fmt.Errorf("note needs a body: %w", ErrInvalidArgument)
	}
	seen := make(map[NoteLink]bool, len(n.Links))
	for i, l := range n.Links {
		if l == nil {
			return fmt.Errorf("note link %d is empty: %w", i, ErrInvalidArgument)
		}
		if err := l.validate(); err != nil {
			return fmt.Errorf("note link %d: %w", i, err)
		}
		if seen[l] {
			return fmt.Errorf("note has the link %+v twice: %w", l, ErrInvalidArgument)
		}
		seen[l] = true
	}
	return nil
}
