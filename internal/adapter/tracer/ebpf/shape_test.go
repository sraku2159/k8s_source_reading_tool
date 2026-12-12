//go:build linux

package ebpf

import "testing"

func TestShapeName(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"k8s.io/client-go/util/workqueue.(*Typed[string]).Add", "k8s.io/client-go/util/workqueue.(*Typed[go.shape.string]).Add"},
		{"main.pair[int,*main.owner]", "main.pair[go.shape.int,go.shape.*main.owner]"},
	} {
		if got, ok := shapeName(c.in); !ok || got != c.want {
			t.Errorf("shapeName(%q) = %q, %v, want %q", c.in, got, ok, c.want)
		}
	}
	// 名前だけでは形を決められない型引数と、型引数のない関数。
	for _, in := range []string{"main.(*queue[main.owner]).add", "main.handle"} {
		if got, ok := shapeName(in); ok {
			t.Errorf("shapeName(%q) = %q, true, want false", in, got)
		}
	}
}
