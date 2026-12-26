package delve

import (
	"errors"
	"net/rpc"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// Delve が返す関数の名前は型引数を除いているので、定義の型引数を除いて比べる。
func TestSameFunction(t *testing.T) {
	for _, c := range []struct {
		got, want string
		same      bool
	}{
		{"main.handle", "main.handle", true},
		{"", "main.handle", true},
		{"main.main", "main.handle", false},
		{"pkg.F", "pkg.F[...]", true},
		{"pkg.(*T).M", "pkg.(*T[go.shape.int]).M", true},
		{"pkg.(*T).M", "pkg.(*T[K, V]).M[X]", true},
		{"pkg.(*T).N", "pkg.(*T[K]).M", false},
	} {
		if got := sameFunction(c.got, c.want); got != c.same {
			t.Errorf("sameFunction(%q, %q) = %v, want %v", c.got, c.want, got, c.same)
		}
	}
}

// dlv が返したエラーは定義のエラー（ErrInvalidArgument）として包み、接続のエラーはそのまま返す。
func TestLocationError(t *testing.T) {
	if err := locationError(rpc.ServerError("could not find function main.nope")); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("locationError(ServerError) = %v, want ErrInvalidArgument", err)
	}
	if err := locationError(rpc.ErrShutdown); errors.Is(err, domain.ErrInvalidArgument) || !errors.Is(err, rpc.ErrShutdown) {
		t.Errorf("locationError(ErrShutdown) = %v, want ErrShutdown without ErrInvalidArgument", err)
	}
}

// どの箇所の観測にも、条件、式、goroutine とスタックを読む指定が入り、置く場所は空のまま返る。
func TestBreakpointRequest(t *testing.T) {
	p := domain.Probe{
		ID: "h", Function: "main.handle", Condition: "r.N > 1",
		Extract: []domain.Extraction{{Name: "name", Expr: "r.Name"}, {Name: "n", Expr: "r.N"}},
	}
	req := breakpointRequest(p)
	if req.Cond != "r.N > 1" || !req.Tracepoint || !req.Goroutine || req.Stacktrace != stackDepth {
		t.Errorf("request = %+v", req)
	}
	if len(req.Variables) != 2 || req.Variables[0] != "r.Name" || req.Variables[1] != "r.N" {
		t.Errorf("Variables = %v, want [r.Name r.N]", req.Variables)
	}
	if req.LoadArgs == nil || *req.LoadArgs != loadConfig || req.LoadLocals == nil || *req.LoadLocals != loadConfig {
		t.Errorf("LoadArgs = %v, LoadLocals = %v, want %v", req.LoadArgs, req.LoadLocals, loadConfig)
	}
	if req.LoadArgs == &loadConfig {
		t.Error("LoadArgs points at the shared loadConfig")
	}
	if req.FunctionName != "" || req.File != "" || req.Line != 0 || req.Addr != 0 || req.TraceReturn {
		t.Errorf("request has a place set: %+v", req)
	}
}
