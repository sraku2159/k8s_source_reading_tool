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
		{fmt.Errorf("set breakpoint: %w", domain.ErrFunctionNotInBinary), connect.CodeNotFound, "function-not-in-binary"},
		{fmt.Errorf("set breakpoint: %w", domain.ErrFileNotInBinary), connect.CodeNotFound, "file-not-in-binary"},
		{fmt.Errorf("set breakpoint: %w", domain.ErrLineNotInBinary), connect.CodeNotFound, "line-not-in-binary"},
		{fmt.Errorf("trace %q: %w", "t1", domain.ErrTraceFinished), connect.CodeFailedPrecondition, "trace-finished"},
		{domain.ErrInvalidPath, connect.CodeInvalidArgument, "invalid-path"},
		{domain.ErrTracingPermission, connect.CodePermissionDenied, "tracing-permission"},
		{domain.ErrConflict, connect.CodeAborted, "conflict"},
		{fmt.Errorf("etcd: %w", domain.ErrComponentNotRunning), connect.CodeFailedPrecondition, "component-not-running"},
		{fmt.Errorf("etcd: %w", domain.ErrDebuggerAttached), connect.CodeFailedPrecondition, "debugger-attached"},
		{domain.ErrNotReady, connect.CodeFailedPrecondition, "not-ready"},
		// 追跡をアタッチできなかった理由は、ほかのエラーと一緒に包まれていても理由のほうを返す。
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

// New は対応表のエラーに名前を載せ、Name で同じ種類に戻せる。取り消し・期限切れと表にないエラーには載せない。
func TestNew(t *testing.T) {
	for _, k := range connecterr.Kinds() {
		ce := connecterr.New(fmt.Errorf("op: %w", k.Err), connect.CodeInternal)
		if ce.Code() != k.Code || ce.Meta().Get(connecterr.Header) != k.Name {
			t.Errorf("New(%v) = %v %q, want %v %q", k.Err, ce.Code(), ce.Meta().Get(connecterr.Header), k.Code, k.Name)
		}
		if back, ok := connecterr.Name(ce); !ok || back.Err != k.Err {
			t.Errorf("Name(New(%v)) = %+v, %v, want %v", k.Err, back, ok, k.Err)
		}
	}
	for _, c := range []struct {
		err  error
		code connect.Code
	}{
		{context.Canceled, connect.CodeCanceled},
		{errors.Join(context.DeadlineExceeded, domain.ErrNotFound), connect.CodeDeadlineExceeded},
		{errors.New("disk full"), connect.CodeUnknown},
	} {
		ce := connecterr.New(c.err, connect.CodeUnknown)
		if ce.Code() != c.code || ce.Meta().Get(connecterr.Header) != "" {
			t.Errorf("New(%v) = %v %q, want %v and no name", c.err, ce.Code(), ce.Meta().Get(connecterr.Header), c.code)
		}
		if k, ok := connecterr.Name(ce); ok {
			t.Errorf("Name(New(%v)) = %+v, want false", c.err, k)
		}
	}
	unknown := connect.NewError(connect.CodeFailedPrecondition, errors.New("x"))
	unknown.Meta().Set(connecterr.Header, "no-such-kind")
	if k, ok := connecterr.Name(unknown); ok {
		t.Errorf("Name(an unknown name) = %+v, want false", k)
	}
}
