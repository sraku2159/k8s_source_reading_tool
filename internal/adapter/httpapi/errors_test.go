package httpapi

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/connecterr"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 画面の API は、エージェントの API と同じ対応でエラーを返す。対応表にないエラーだけを internal にする（Issue #480）。
func TestToConnectError(t *testing.T) {
	// name は、エラーのメタデータに載る種類の名前。画面は failed_precondition のどれかをこれで見分ける。
	for _, c := range []struct {
		err  error
		want connect.Code
		name string
	}{
		{context.Canceled, connect.CodeCanceled, ""},
		{fmt.Errorf("list: %w", context.DeadlineExceeded), connect.CodeDeadlineExceeded, ""},
		{domain.ErrNotFound, connect.CodeNotFound, "not-found"},
		{domain.ErrAlreadyExists, connect.CodeAlreadyExists, "already-exists"},
		{domain.ErrInvalidArgument, connect.CodeInvalidArgument, "invalid-argument"},
		{domain.ErrInvalidPath, connect.CodeInvalidArgument, "invalid-path"},
		{domain.ErrNotReady, connect.CodeFailedPrecondition, "not-ready"},
		{fmt.Errorf("trace %q: %w", "t1", domain.ErrTraceFinished), connect.CodeFailedPrecondition, "trace-finished"},
		{domain.ErrTracefsMissing, connect.CodeFailedPrecondition, "tracefs-missing"},
		{domain.ErrTracingPermission, connect.CodePermissionDenied, "tracing-permission"},
		{fmt.Errorf("goal g1: %w", domain.ErrConflict), connect.CodeAborted, "conflict"},
		{errors.New("disk full"), connect.CodeInternal, ""},
	} {
		got := toConnectError(c.err)
		if code := connect.CodeOf(got); code != c.want {
			t.Errorf("toConnectError(%v) = %v, want %v", c.err, code, c.want)
		}
		var ce *connect.Error
		if !errors.As(got, &ce) {
			t.Fatalf("toConnectError(%v) = %T, want *connect.Error", c.err, got)
		}
		if name := ce.Meta().Get(connecterr.Header); name != c.name {
			t.Errorf("toConnectError(%v): %s = %q, want %q", c.err, connecterr.Header, name, c.name)
		}
	}
}
