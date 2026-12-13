package httpapi

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 画面の API は、エージェントの API と同じ対応で誤りを返す。対応表にない誤りだけを internal にする（Issue #480）。
func TestToConnectError(t *testing.T) {
	for _, c := range []struct {
		err  error
		want connect.Code
	}{
		{context.Canceled, connect.CodeCanceled},
		{fmt.Errorf("list: %w", context.DeadlineExceeded), connect.CodeDeadlineExceeded},
		{domain.ErrNotFound, connect.CodeNotFound},
		{domain.ErrAlreadyExists, connect.CodeAlreadyExists},
		{domain.ErrInvalidArgument, connect.CodeInvalidArgument},
		{domain.ErrInvalidPath, connect.CodeInvalidArgument},
		{domain.ErrNotReady, connect.CodeFailedPrecondition},
		{domain.ErrTraceFinished, connect.CodeFailedPrecondition},
		{domain.ErrTracefsMissing, connect.CodeFailedPrecondition},
		{domain.ErrTracingPermission, connect.CodePermissionDenied},
		{errors.New("disk full"), connect.CodeInternal},
	} {
		if got := connect.CodeOf(toConnectError(c.err)); got != c.want {
			t.Errorf("toConnectError(%v) = %v, want %v", c.err, got, c.want)
		}
	}
}
