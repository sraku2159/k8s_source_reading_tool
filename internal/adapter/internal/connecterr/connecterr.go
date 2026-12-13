// Package connecterr は、domain の誤りと Connect の誤りの種類の対応を1つにまとめる。画面の API（httpapi）と
// エージェントの API（agent/agentrpc）が同じ対応で誤りを返すように、両方がこれを使う（Issue #480）。
// アダプターの中だけで使う（internal）。
package connecterr

import (
	"context"
	"errors"
	"slices"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// Kind は、domain の誤り1つと、それを表す Connect の誤りの種類、誤りのメタデータで運ぶときの名前。
type Kind struct {
	Err  error
	Code connect.Code
	Name string
}

// kinds は対応表。上から順に調べるので、ほかの誤りと一緒に包まれていても落としたくない理由を先に置く。
var kinds = []Kind{
	// 追跡を取り付けられなかった理由（docs/decisions/0017-submit-when-recording-fails.md）。
	{domain.ErrTracefsMissing, connect.CodeFailedPrecondition, "tracefs-missing"},
	{domain.ErrTracingPermission, connect.CodePermissionDenied, "tracing-permission"},
	{domain.ErrNotFound, connect.CodeNotFound, "not-found"},
	{domain.ErrInvalidArgument, connect.CodeInvalidArgument, "invalid-argument"},
	{domain.ErrInvalidPath, connect.CodeInvalidArgument, "invalid-path"},
	{domain.ErrAlreadyExists, connect.CodeAlreadyExists, "already-exists"},
	{domain.ErrNotReady, connect.CodeFailedPrecondition, "not-ready"},
	{domain.ErrTraceFinished, connect.CodeFailedPrecondition, "trace-finished"},
}

// Kinds は、対応表のコピーを返す（テストで全部を回すため）。
func Kinds() []Kind {
	return slices.Clone(kinds)
}

// Classify は、err が包んでいる domain の誤りの Kind を返す。対応表にある誤りを包んでいなければ false。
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

// ContextCode は、err が呼び出しの取り消しか期限切れなら、その Connect の誤りの種類を返す。どちらでもなければ false。
// domain の誤りより先に調べる（取り消された呼び出しの誤りが、ほかの誤りを包んでいても取り消しとして返す）。
func ContextCode(err error) (connect.Code, bool) {
	switch {
	case errors.Is(err, context.Canceled):
		return connect.CodeCanceled, true
	case errors.Is(err, context.DeadlineExceeded):
		return connect.CodeDeadlineExceeded, true
	}
	return 0, false
}
