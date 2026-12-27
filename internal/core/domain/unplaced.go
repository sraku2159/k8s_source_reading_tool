package domain

import (
	"errors"
	"slices"
	"time"
)

// UnplacedReason は、観測する箇所の定義を参照先のソースに置けなかったか、追跡の方式が断った理由（#786）。バージョンによっては、関数や
// 処理そのものがない（消えた、名前が変わった、書き直された）。そのときは近い行や別の関数に付けず、理由と一緒に
// 置けなかったことを知らせる。
type UnplacedReason string

const (
	// UnplacedFileMissing は、定義のファイルが参照先にないこと。
	UnplacedFileMissing UnplacedReason = "file-missing"
	// UnplacedFunctionMissing は、定義の関数が参照先のソースにないこと。
	UnplacedFunctionMissing UnplacedReason = "function-missing"
	// UnplacedLineNotFound は、関数はあるが、行を探す手がかりを満たす行が関数の本体にないこと。
	UnplacedLineNotFound UnplacedReason = "line-not-found"
	// UnplacedLineAmbiguous は、行を探す手がかりを満たす行が関数の本体に2つ以上あること。どれか1つを推測しない。
	// UnplacedProbe.Lines に候補の行を持つ。
	UnplacedLineAmbiguous UnplacedReason = "line-ambiguous"
	// UnplacedVariableMissing は、条件か取り出す式が読む変数が、その位置で見えないこと（引数の名前が変わったなど）。
	// UnplacedProbe.Variables に見えない変数の名前を持つ。
	UnplacedVariableMissing UnplacedReason = "variable-missing"
	// UnplacedUncommittedChanges は、作業ツリーにコミットしていない変更があり、ビルドした行とコミットの行がずれうるので、
	// 行を探さなかったこと。
	UnplacedUncommittedChanges UnplacedReason = "uncommitted-changes"
	// UnplacedSourceUnreadable は、参照先のソースを読めなかったこと（読み直せば置けることがある）。
	UnplacedSourceUnreadable UnplacedReason = "source-unreadable"
	// UnplacedRejected は、追跡の方式が定義を観測できないと断ったこと（RejectedProbe）。式のエラーなど、ソースだけを見て
	// 決める ProbeCatalog では分からないもの。UnplacedProbe.Detail に追跡の方式の理由を持つ。
	UnplacedRejected UnplacedReason = "rejected"
)

// Known は、r がこのパッケージの決めた理由か。
func (r UnplacedReason) Known() bool {
	switch r {
	case UnplacedFileMissing, UnplacedFunctionMissing, UnplacedLineNotFound, UnplacedLineAmbiguous,
		UnplacedVariableMissing, UnplacedUncommittedChanges, UnplacedSourceUnreadable, UnplacedRejected:
		return true
	}
	return false
}

// UnplacedProbe は、参照先のソースに置けなかった観測する箇所の定義と、その理由。条件が読む runtime.curg の項目が、ビルドした
// バイナリにないので使わない定義（FitProbes）も UnplacedVariableMissing として、追跡の方式が断った定義も UnplacedRejected
// として表す。
type UnplacedProbe struct {
	// Probe は置けなかった定義。行の定義は、行が決まらないので Line が 0。
	Probe Probe
	// Point は、定義が観測するはずだった位置（行の定義は Line が 0 なので、Probe.Point では分からない）。
	Point  ProbePoint
	Reason UnplacedReason
	// Lines は、Reason が UnplacedLineAmbiguous のときの、手がかりを満たした行（1から数える、昇順）。
	Lines []int
	// Variables は、Reason が UnplacedVariableMissing か、Cause が RejectVariableMissing のときの、見えない変数の名前
	// （式に出てくる順）。
	Variables []string
	// Detail は、Reason が UnplacedRejected のときの、追跡の方式の理由（RejectedProbe.Reason）。
	Detail string
	// Cause は、Reason が UnplacedRejected のときの、断られた原因の種類（RejectedProbe.Cause）。分からなければ空。
	Cause RejectCause
	// Since は、記録の途中に観測しなくなった時刻。記録を始めたときから観測していなければゼロ値。
	Since time.Time
	// Until は、記録の途中に観測を始めたか、定義を外した時刻。どちらもなければゼロ値。
	Until time.Time
	// Removed は、Until が、観測を始めた時刻ではなく、定義を使わなくなった（外した）時刻であること。そのあとも観測していない。
	Removed bool
}

// FollowUnplaced は、記録の途中に1つのコンポーネントの定義を at に置き直したあとの、観測しない定義の移り変わりを返す。prev は
// 置き直す前の移り変わり（はじめは TraceHeader.Unplaced）、now は置き直した結果の観測しない定義、observed は観測する定義。
//
// 観測しないままの定義は、いつからか（Since）を保って理由を now のものにする。now になくなった定義は、消さずに Until を入れる。
// 外した定義（Removed）と同じ ID を足し直したら、外しているあいだも観測していないので、同じ期間の続きとみなし、観測を始めた時刻を
// Until にする（足し直しても断られたら、期間は終わっていない）。観測を始めたあとでまた観測しなくなった定義は、観測しなかった
// 期間ごとに1つ残す。prev と now は書き換えない。純粋な関数。
func FollowUnplaced(prev, now []UnplacedProbe, observed []Probe, at time.Time) []UnplacedProbe {
	out := make([]UnplacedProbe, 0, len(prev)+len(now))
	followed := map[ProbeID]bool{}
	for _, u := range prev {
		if !u.Until.IsZero() && !u.Removed {
			out = append(out, u)
			continue
		}
		id := u.Probe.ID
		if i := slices.IndexFunc(now, func(n UnplacedProbe) bool { return n.Probe.ID == id }); i >= 0 {
			next := now[i]
			next.Since = u.Since
			out, followed[id] = append(out, next), true
			continue
		}
		isObserved := slices.ContainsFunc(observed, func(p Probe) bool { return p.ID == id })
		if isObserved || !u.Removed {
			u.Until, u.Removed = at, !isObserved
		}
		out = append(out, u)
	}
	for _, n := range now {
		if !followed[n.Probe.ID] {
			n.Since = at
			out = append(out, n)
		}
	}
	return out
}

// RejectCause は、追跡の方式が定義を断った原因の種類。読む人に、どこを直せばよいかを知らせるのに使う。どれにも当たらない
// 原因は空にし、RejectedProbe.Reason だけで表す。
type RejectCause string

const (
	// RejectFunctionMissing は、ビルドしたバイナリに関数がないこと。
	RejectFunctionMissing RejectCause = "function-missing"
	// RejectFileMissing は、ビルドしたバイナリのデバッグ情報に、行の定義のファイルがないこと。
	RejectFileMissing RejectCause = "file-missing"
	// RejectLineMissing は、関数の中に、行の定義の行で実行する命令がないこと（コメントや空行、関数の外の行など）。
	RejectLineMissing RejectCause = "line-missing"
	// RejectVariableMissing は、条件か取り出す式が読む変数が、その位置で見えないこと。Variables に名前を持つ。
	RejectVariableMissing RejectCause = "variable-missing"
	// RejectBadExpression は、条件か取り出す式の書き方、フィールドの名前、型が合わないか、式の上限を超えたこと。
	RejectBadExpression RejectCause = "bad-expression"
	// RejectTooManyProbes は、同じアドレスに付ける定義か、1つのプロセスで観測する位置の合計が多すぎること。
	RejectTooManyProbes RejectCause = "too-many-probes"
)

// RejectError は、定義を観測できないエラー Err に、原因の種類を付けたもの。追跡の方式が、原因が分かったところで包む。
type RejectError struct {
	Cause     RejectCause
	Variables []string
	Err       error
}

func (e *RejectError) Error() string { return e.Err.Error() }
func (e *RejectError) Unwrap() error { return e.Err }

// WithRejectCause は、err に原因の種類 cause を付ける。もう原因が付いていれば、より詳しいところで付けたものなので、そのまま返す。
// nil には nil を返す。
func WithRejectCause(err error, cause RejectCause) error {
	var known *RejectError
	if err == nil || errors.As(err, &known) {
		return err
	}
	return &RejectError{Cause: cause, Err: err}
}

// RejectedProbe は、追跡の方式（port.TraceSession.SetProbes）が観測できないので外した定義と、その理由。
type RejectedProbe struct {
	ID ProbeID
	// Reason は、外した理由の説明（元のエラーの文）。空にしない。
	Reason string
	// Cause は、外した原因の種類。分からなければ空。
	Cause RejectCause
	// Variables は、Cause が RejectVariableMissing のときの、見えない変数の名前。
	Variables []string
}

// NewRejectedProbe は、定義 id を観測できないエラー err から、外した定義を作る。err に原因が付いていれば（RejectError）コピーする。
func NewRejectedProbe(id ProbeID, err error) RejectedProbe {
	r := RejectedProbe{ID: id, Reason: err.Error()}
	var known *RejectError
	if errors.As(err, &known) {
		r.Cause, r.Variables = known.Cause, slices.Clone(known.Variables)
	}
	return r
}

// SplitRejected は、SetProbes に渡した probes を、rejected で外されなかった定義と、外された定義に分ける。どちらも probes の
// 順。probes は書き換えない。
func SplitRejected(probes []Probe, rejected []RejectedProbe) (accepted []Probe, unplaced []UnplacedProbe) {
	byID := make(map[ProbeID]RejectedProbe, len(rejected))
	for _, r := range rejected {
		byID[r.ID] = r
	}
	for _, p := range probes {
		if r, ok := byID[p.ID]; ok {
			unplaced = append(unplaced, UnplacedProbe{
				Probe: p, Point: p.Point(), Reason: UnplacedRejected, Detail: r.Reason, Cause: r.Cause, Variables: slices.Clone(r.Variables),
			})
			continue
		}
		accepted = append(accepted, p)
	}
	return accepted, unplaced
}
