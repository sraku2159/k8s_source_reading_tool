package domain

import (
	"errors"
	"strings"
)

// UnreadableKind は、保存先にあるのに読めないものの種類。
type UnreadableKind string

const (
	UnreadableGoal  UnreadableKind = "goal"
	UnreadableNote  UnreadableKind = "note"
	UnreadableTrace UnreadableKind = "trace"
	UnreadableEdit  UnreadableKind = "edit"
	// UnreadableCapture は、関数の入口で取ったスナップショットの目録。コアダンプは読めるので、分かる分だけで一覧にも入れる
	// （port.CaptureStore.List）。
	UnreadableCapture UnreadableKind = "capture"
)

// Unreadable は、保存先にあるのに読めないもの1つ（壊れている、知らないバージョンの形式、読む権限がないなど）。
type Unreadable struct {
	Kind UnreadableKind
	ID   string
	// Path は、それを置いた場所。ファイルに保存しない実装では空。
	Path string
	// Err は、読めなかった理由。
	Err error
}

// UnreadableError は、保存先の一部を読めなかったこと。一覧（List）は、これを読めたものと一緒に返す。err だけを見る呼び出し側は
// 今までどおり失敗として扱うので、消してよいかを決める処理が、足りない一覧で決めることはない。読めた分を使う呼び出し側は
// SplitUnreadable で分け、読めなかったものがあったことを知らせる。
//
// errors.Is で Items の理由とは一致しない（1つの理由を、一覧全体の理由と取り違えないように）。
type UnreadableError struct{ Items []Unreadable }

func (e *UnreadableError) Error() string {
	reasons := make([]string, len(e.Items))
	for i, u := range e.Items {
		reasons[i] = u.Err.Error()
	}
	return strings.Join(reasons, "; ")
}

// NewUnreadableError は、items を持つ *UnreadableError を返す。items が空なら nil を返す。
func NewUnreadableError(items []Unreadable) error {
	if len(items) == 0 {
		return nil
	}
	return &UnreadableError{Items: items}
}

// SplitUnreadable は、一覧などの答え v と err を、読めた分、読めなかったもの、ほかのエラーに分ける。
func SplitUnreadable[T any](v T, err error) (T, []Unreadable, error) {
	if u, ok := errors.AsType[*UnreadableError](err); ok {
		return v, u.Items, nil
	}
	return v, nil, err
}
