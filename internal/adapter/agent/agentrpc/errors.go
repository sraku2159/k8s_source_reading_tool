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

// domainErrorHeader は、誤りのメタデータで domain の誤りの種類（connecterr.Kind の Name）を運ぶ見出し。Connect の誤りの種類は、ほかの言語の
// クライアントのためのもの。Go のクライアントは、この見出しで同じ domain の誤りに戻す（ErrNotReady と
// ErrTraceFinished はどちらも failed_precondition になるため、種類だけでは戻せない）。
const domainErrorHeader = "Kaidoku-Domain-Error"

// toConnectError は、サーバーが返す誤りを Connect の誤りにする。nil は nil のまま。
func toConnectError(err error) error {
	if err == nil {
		return nil
	}
	if code, ok := connecterr.ContextCode(err); ok {
		return connect.NewError(code, err)
	}
	if k, ok := connecterr.Classify(err); ok {
		ce := connect.NewError(k.Code, err)
		ce.Meta().Set(domainErrorHeader, k.Name)
		return ce
	}
	return connect.NewError(connect.CodeUnknown, err)
}

// fromConnectError は、クライアントが受け取った誤りを、domain の誤りを包んだ誤りに戻す。nil は nil のまま。
// 見出しがなければ（ほかの実装のサーバーや、エージェントにつながらなかったときなど）、誤りの種類から戻す。
func fromConnectError(err error) error {
	if err == nil {
		return nil
	}
	var ce *connect.Error
	if !errors.As(err, &ce) {
		return err
	}
	if name := ce.Meta().Get(domainErrorHeader); name != "" {
		if k, ok := connecterr.ByName(name); ok {
			return wrapMessage(ce.Message(), k.Err)
		}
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

// wrapMessage は、サーバーの誤りの文 msg で sentinel を包む。サーバーの文はふつう sentinel を包んだ誤りの文なので、
// 末尾の sentinel の文は落とし、同じ言葉が2度並ばないようにする。
func wrapMessage(msg string, sentinel error) error {
	return fmt.Errorf("agent: %s: %w", strings.TrimSuffix(msg, ": "+sentinel.Error()), sentinel)
}
