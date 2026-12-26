package domain

import "errors"

// UnknownCause は、事実を調べられなかった原因の種類。画面が、原因を日本語の文で知らせるのに使う。どれにも当たらない原因は
// 空にし、理由の文（元のエラーの文）だけで表す。
type UnknownCause string

const (
	// UnknownNotBuilt は、調べるバイナリをまだビルドしていないこと。
	UnknownNotBuilt UnknownCause = "not-built"
	// UnknownNotRun は、調べるためにバイナリを実行しようとしたが、プロセスを作れなかったこと。
	UnknownNotRun UnknownCause = "not-run"
	// UnknownTimedOut は、調べるために実行したバイナリが、決めた時間のうちに終わらなかったこと。
	UnknownTimedOut UnknownCause = "timed-out"
	// UnknownUnreadableAnswer は、調べるために実行したバイナリの答えから、事実を読み取れなかったこと。
	UnknownUnreadableAnswer UnknownCause = "unreadable-answer"
)

// UnknownError は、事実を調べられないエラー Err に、原因の種類を付けたもの。事実の出どころが、原因が分かったところで包む。
type UnknownError struct {
	Cause UnknownCause
	Err   error
}

func (e *UnknownError) Error() string { return e.Err.Error() }
func (e *UnknownError) Unwrap() error { return e.Err }

// unknownFact は、調べられなかった事実の、理由の文と原因の種類。
type unknownFact struct {
	reason string
	cause  UnknownCause
}

// newUnknownFact は、事実を調べられないエラー err から、理由の文と原因の種類を作る。
func newUnknownFact(err error) unknownFact {
	u := unknownFact{reason: err.Error()}
	var known *UnknownError
	if errors.As(err, &known) {
		u.cause = known.Cause
	}
	return u
}
