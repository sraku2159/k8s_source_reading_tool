package agentrpc

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/connecterr"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// toConnectError は、サーバーが返すエラーを Connect のエラーにする。nil は nil のまま。Connect のエラーの種類は、ほかの言語の
// クライアントのためのもの。Go のクライアントは、エラーのメタデータの connecterr.Header で同じ domain のエラーに戻す
// （fromConnectError）。
func toConnectError(err error) error {
	if err == nil {
		return nil
	}
	return connecterr.New(err, connect.CodeUnknown)
}

// fromConnectError は、クライアントが受け取ったエラーを、domain のエラーを包んだエラーに戻す。nil は nil のまま。
// 見出しがなければ（ほかの実装のサーバーや、エージェントにつながらなかったときなど）、エラーの種類から戻す。
func fromConnectError(err error) error {
	if err == nil {
		return nil
	}
	var ce *connect.Error
	if !errors.As(err, &ce) {
		return err
	}
	if k, ok := connecterr.Name(ce); ok {
		return wrapMessage(ce.Message(), k.Err)
	}
	switch ce.Code() {
	case connect.CodeNotFound:
		return wrapMessage(ce.Message(), domain.ErrNotFound)
	case connect.CodeInvalidArgument:
		return wrapMessage(ce.Message(), domain.ErrInvalidArgument)
	case connect.CodeAlreadyExists:
		return wrapMessage(ce.Message(), domain.ErrAlreadyExists)
	case connect.CodeFailedPrecondition:
		return wrapMessage(ce.Message(), domain.ErrNotReady)
	case connect.CodeCanceled:
		return wrapMessage(ce.Message(), context.Canceled)
	case connect.CodeDeadlineExceeded:
		return wrapMessage(ce.Message(), context.DeadlineExceeded)
	case connect.CodeUnavailable:
		// Connect のクライアントは、つながらないとき（接続を断られた、名前を引けないなど）にこの種類を返す。
		return wrapMessage(ce.Message(), domain.ErrAgentUnreachable)
	}
	return fmt.Errorf("agent: %w", ce)
}

// fromCallError は、ctx で呼び出したときのエラーを、fromConnectError で戻す。Connect のクライアントは、エージェントが終わって、使い回して
// いた接続が切れたとき（EPIPE、ECONNRESET）にも、取り消された（CodeCanceled）と答える。取り消していないのに、エージェントからの答えでも
// ないなら、エージェントにつながらないエラー（domain.ErrAgentUnreachable）にする。
func fromCallError(ctx context.Context, err error) error {
	if connect.CodeOf(err) == connect.CodeCanceled && ctx.Err() == nil && !connect.IsWireError(err) {
		return wrapMessage(err.Error(), domain.ErrAgentUnreachable)
	}
	return fromConnectError(err)
}

// wrapMessage は、サーバーのエラーの文 msg で sentinel を包む。サーバーの文はふつう sentinel を包んだエラーの文なので、
// 末尾の sentinel の文は落とし、同じ言葉が2度並ばないようにする。
func wrapMessage(msg string, sentinel error) error {
	return fmt.Errorf("agent: %s: %w", strings.TrimSuffix(msg, ": "+sentinel.Error()), sentinel)
}
