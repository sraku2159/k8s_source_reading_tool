package connecterr_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/connecterr"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestClassify(t *testing.T) {
	for _, c := range []struct {
		err  error
		code connect.Code
		name string
	}{
		{domain.ErrNotFound, connect.CodeNotFound, "not-found"},
		{fmt.Errorf("trace %q: %w", "t1", domain.ErrTraceFinished), connect.CodeFailedPrecondition, "trace-finished"},
		{domain.ErrInvalidPath, connect.CodeInvalidArgument, "invalid-path"},
		{domain.ErrTracingPermission, connect.CodePermissionDenied, "tracing-permission"},
		// 追跡を取り付けられなかった理由は、ほかの誤りと一緒に包まれていても理由のほうを返す。
		{errors.Join(domain.ErrNotFound, domain.ErrTracefsMissing), connect.CodeFailedPrecondition, "tracefs-missing"},
	} {
		k, ok := connecterr.Classify(c.err)
		if !ok || k.Code != c.code || k.Name != c.name {
			t.Errorf("Classify(%v) = %+v, %v, want %v %q", c.err, k, ok, c.code, c.name)
		}
		if back, ok := connecterr.ByName(k.Name); !ok || !errors.Is(c.err, back.Err) {
			t.Errorf("ByName(%q) = %+v, %v, want the kind of %v", k.Name, back, ok, c.err)
		}
	}
	if k, ok := connecterr.Classify(errors.New("disk full")); ok {
		t.Errorf("Classify(an unknown error) = %+v, want false", k)
	}
	if k, ok := connecterr.ByName("no-such-kind"); ok {
		t.Errorf("ByName(an unknown name) = %+v, want false", k)
	}
}

func TestContextCode(t *testing.T) {
	for _, c := range []struct {
		err  error
		code connect.Code
		ok   bool
	}{
		{context.Canceled, connect.CodeCanceled, true},
		{fmt.Errorf("list: %w", context.DeadlineExceeded), connect.CodeDeadlineExceeded, true},
		{domain.ErrNotFound, 0, false},
	} {
		if code, ok := connecterr.ContextCode(c.err); code != c.code || ok != c.ok {
			t.Errorf("ContextCode(%v) = %v, %v, want %v, %v", c.err, code, ok, c.code, c.ok)
		}
	}
}
