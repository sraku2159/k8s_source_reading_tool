// Package connecterr は、domain のエラーと Connect のエラーの種類の対応を1つにまとめる。画面の API（httpapi）と
// エージェントの API（agent/agentrpc）が同じ対応でエラーを返すように、両方がこれを使う（Issue #480）。
// アダプターの中だけで使う（internal）。
//
// Connect のエラーの種類だけでは、同じ種類になるエラー（ErrNotReady、ErrTraceFinished、ErrTracefsMissing はどれも
// failed_precondition）を見分けられない。そこで、エラーのメタデータの Header に Kind の Name を載せる。受け取る側
// （エージェントの Go のクライアントや画面）は、文ではなくこの名前で見分ける。
package connecterr

import (
	"context"
	"errors"
	"slices"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// Header は、エラーのメタデータで domain のエラーの種類（Kind の Name）を運ぶ見出し。
const Header = "Kaidoku-Domain-Error"

// Kind は、domain のエラー1つと、それを表す Connect のエラーの種類、エラーのメタデータで運ぶときの名前。
type Kind struct {
	Err  error
	Code connect.Code
	Name string
}

// kinds は対応表。上から順に調べるので、ほかのエラーと一緒に包まれていても落としたくない理由を先に置く。
var kinds = []Kind{
	// 追跡をアタッチできなかった理由（docs/decisions/0020-submit-when-recording-fails.md）。
	{domain.ErrTracefsMissing, connect.CodeFailedPrecondition, "tracefs-missing"},
	{domain.ErrTracingPermission, connect.CodePermissionDenied, "tracing-permission"},
	// ErrNotFound の1つなので、ErrNotFound より先に調べる。
	{domain.ErrProcessExited, connect.CodeNotFound, "process-exited"},
	{domain.ErrFunctionNotInBinary, connect.CodeNotFound, "function-not-in-binary"},
	{domain.ErrFileNotInBinary, connect.CodeNotFound, "file-not-in-binary"},
	{domain.ErrLineNotInBinary, connect.CodeNotFound, "line-not-in-binary"},
	{domain.ErrNotFound, connect.CodeNotFound, "not-found"},
	{domain.ErrInvalidArgument, connect.CodeInvalidArgument, "invalid-argument"},
	{domain.ErrInvalidPath, connect.CodeInvalidArgument, "invalid-path"},
	{domain.ErrAlreadyExists, connect.CodeAlreadyExists, "already-exists"},
	// ErrNotReady の1つなので、ErrNotReady より先に調べる。
	{domain.ErrComponentNotRunning, connect.CodeFailedPrecondition, "component-not-running"},
	{domain.ErrDebuggerAttached, connect.CodeFailedPrecondition, "debugger-attached"},
	{domain.ErrHistoryIncomplete, connect.CodeFailedPrecondition, "history-incomplete"},
	{domain.ErrUnfinishedStop, connect.CodeFailedPrecondition, "unfinished-stop"},
	{domain.ErrSourceUnreachable, connect.CodeFailedPrecondition, "source-unreachable"},
	{domain.ErrNotReady, connect.CodeFailedPrecondition, "not-ready"},
	{domain.ErrTraceFinished, connect.CodeFailedPrecondition, "trace-finished"},
	{domain.ErrConflict, connect.CodeAborted, "conflict"},
}

// Kinds は、対応表のコピーを返す（テストで全部を回すため）。
func Kinds() []Kind {
	return slices.Clone(kinds)
}

// Classify は、err が包んでいる domain のエラーの Kind を返す。対応表にあるエラーを包んでいなければ false。
func Classify(err error) (Kind, bool) {
	for _, k := range kinds {
		if errors.Is(err, k.Err) {
			return k, true
		}
	}
	return Kind{}, false
}

// ByName は、名前が name の Kind を返す。知らない名前なら false。
func ByName(name string) (Kind, bool) {
	for _, k := range kinds {
		if k.Name == name {
			return k, true
		}
	}
	return Kind{}, false
}

// ContextCode は、err が呼び出しの取り消しか期限切れなら、その Connect のエラーの種類を返す。どちらでもなければ false。
// domain のエラーより先に調べる（取り消された呼び出しのエラーが、ほかのエラーを包んでいても取り消しとして返す）。
func ContextCode(err error) (connect.Code, bool) {
	switch {
	case errors.Is(err, context.Canceled):
		return connect.CodeCanceled, true
	case errors.Is(err, context.DeadlineExceeded):
		return connect.CodeDeadlineExceeded, true
	}
	return 0, false
}

// New は、err を Connect のエラーにする。取り消しと期限切れはその種類に、対応表にあるエラーは表の種類にして Header に
// 名前を載せる。どちらでもなければ fallback の種類にする（画面の API は internal、エージェントの API は unknown）。
func New(err error, fallback connect.Code) *connect.Error {
	if code, ok := ContextCode(err); ok {
		return connect.NewError(code, err)
	}
	k, ok := Classify(err)
	if !ok {
		return connect.NewError(fallback, err)
	}
	ce := connect.NewError(k.Code, err)
	ce.Meta().Set(Header, k.Name)
	return ce
}

// Name は、Connect のエラー ce の Header に載った名前の Kind を返す。名前がないか、知らない名前なら false。
func Name(ce *connect.Error) (Kind, bool) {
	name := ce.Meta().Get(Header)
	if name == "" {
		return Kind{}, false
	}
	return ByName(name)
}
