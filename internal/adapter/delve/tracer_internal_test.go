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

// dlv が返した誤りは定義の誤り（ErrInvalidArgument）として包み、接続の誤りはそのまま返す。
func TestLocationError(t *testing.T) {
	if err := locationError(rpc.ServerError("could not find function main.nope")); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("locationError(ServerError) = %v, want ErrInvalidArgument", err)
	}
	if err := locationError(rpc.ErrShutdown); errors.Is(err, domain.ErrInvalidArgument) || !errors.Is(err, rpc.ErrShutdown) {
		t.Errorf("locationError(ErrShutdown) = %v, want ErrShutdown without ErrInvalidArgument", err)
	}
}
