package builtin

import (
	"errors"
	"slices"
	"testing"
)

const locateSrc = `package p

func F() {
	x := 1
	g(x)
}

type T[K comparable] struct{}

// M は、同じ文を2回持つ。
func (q *T[K]) M(item K) {
	if a {
		q.push(item)
	}
	q.touch(item)
	q.push(item)
}

func (q *T[K]) N(item K) {
	q.push(item)
}

func G() {
	h()
}
`

func TestLocateLine(t *testing.T) {
	for name, tc := range map[string]struct {
		recv, fn string
		a        lineAnchor
		want     int
		err      error
	}{
		"function":                 {"", "F", lineAnchor{At: "g(x)"}, 5, nil},
		"generic method":           {"T", "N", lineAnchor{At: "q.push(item)"}, 20, nil},
		"before picks one":         {"T", "M", lineAnchor{At: "q.push(item)", Before: "q.touch(item)"}, 16, nil},
		"two lines match":          {"T", "M", lineAnchor{At: "q.push(item)"}, 0, errAnchorAmbiguous},
		"only in another function": {"", "G", lineAnchor{At: "g(x)"}, 0, errAnchorNotFound},
		"before does not match":    {"", "F", lineAnchor{At: "g(x)", Before: "y := 1"}, 0, errAnchorNotFound},
		"signature is not body":    {"", "F", lineAnchor{At: "func F()"}, 0, errAnchorNotFound},
		"no such function":         {"", "H", lineAnchor{At: "h()"}, 0, errFuncNotFound},
		"wrong receiver":           {"U", "N", lineAnchor{At: "q.push(item)"}, 0, errFuncNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := locateLine([]byte(locateSrc), tc.recv, tc.fn, tc.a)
			if got != tc.want || !errors.Is(err, tc.err) {
				t.Errorf("locateLine() = %d, %v, want %d, %v", got, err, tc.want, tc.err)
			}
		})
	}
}

// 関数の外に行が増えても、同じ文を指す（行番号を持たない理由。#783）。
func TestLocateLineFollowsShiftedLines(t *testing.T) {
	shifted := "// 足した行\n// 足した行\n" + locateSrc
	got, err := locateLine([]byte(shifted), "", "F", lineAnchor{At: "g(x)"})
	if err != nil || got != 7 {
		t.Errorf("locateLine() = %d, %v, want 7", got, err)
	}
}

func TestLocateLineRejectsInvalidSource(t *testing.T) {
	if _, err := locateLine([]byte("package p\nfunc F( {"), "", "F", lineAnchor{At: "x"}); err == nil {
		t.Error("locateLine() of invalid Go succeeded")
	}
}

func TestSplitSymbol(t *testing.T) {
	for in, want := range map[string][3]string{
		"k8s.io/client-go/util/workqueue.(*Typed[string]).Add":                         {"k8s.io/client-go/util/workqueue", "Typed", "Add"},
		"k8s.io/kubernetes/pkg/controller.RealPodControl.createPods":                   {"k8s.io/kubernetes/pkg/controller", "RealPodControl", "createPods"},
		"go.etcd.io/etcd/server/v3/etcdserver/api/v3rpc.(*serverWatchStream).sendLoop": {"go.etcd.io/etcd/server/v3/etcdserver/api/v3rpc", "serverWatchStream", "sendLoop"},
		"main.main": {"main", "", "main"},
	} {
		pkg, recv, fn, ok := splitSymbol(in)
		if !ok || pkg != want[0] || recv != want[1] || fn != want[2] {
			t.Errorf("splitSymbol(%q) = %q, %q, %q, %v, want %v", in, pkg, recv, fn, ok, want)
		}
	}
	for _, in := range []string{"pkg", "a/b/pkg"} {
		if _, _, _, ok := splitSymbol(in); ok {
			t.Errorf("splitSymbol(%q) succeeded", in)
		}
	}
}

func TestPackageDirs(t *testing.T) {
	for in, want := range map[string][]string{
		"k8s.io/kubernetes/pkg/scheduler":      {"pkg/scheduler"},
		"k8s.io/client-go/util/workqueue":      {"staging/src/k8s.io/client-go/util/workqueue"},
		"go.etcd.io/etcd/server/v3/etcdserver": {"vendor/go.etcd.io/etcd/server/v3/etcdserver", "server/etcdserver"},
		"go.etcd.io/etcd/client/v3/kubernetes": {"vendor/go.etcd.io/etcd/client/v3/kubernetes", "client/v3/kubernetes"},
		"go.etcd.io/etcd/client/v3":            {"vendor/go.etcd.io/etcd/client/v3", "client/v3"},
		"go.etcd.io/etcd/server/v3x/a":         nil,
		"example.com/other":                    nil,
	} {
		if got := packageDirs(in); !slices.Equal(got, want) {
			t.Errorf("packageDirs(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestMissingVariables(t *testing.T) {
	got, err := missingVariables([]string{"", "len(x.a) > 0 && y == nil", "z.(*T).f[i]", "runtime.curg.goid", "x"}, []string{"x", "z"})
	if err != nil || !slices.Equal(got, []string{"y", "i"}) {
		t.Errorf("missingVariables() = %v, %v, want [y i]", got, err)
	}
	if _, err := missingVariables([]string{"f("}, nil); err == nil {
		t.Error("missingVariables() of an invalid expression succeeded")
	}
}
