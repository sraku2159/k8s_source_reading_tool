package binfo

import "testing"

func TestUnvendored(t *testing.T) {
	for in, want := range map[string]string{
		"k8s.io/kubernetes/vendor/k8s.io/client-go/util/workqueue.(*Type).Add":                  "k8s.io/client-go/util/workqueue.(*Type).Add",
		"github.com/coreos/etcd/cmd/vendor/github.com/coreos/etcd/etcdserver.(*EtcdServer).Txn": "github.com/coreos/etcd/etcdserver.(*EtcdServer).Txn",
		"k8s.io/kubernetes/pkg/controller.F":                                                    "k8s.io/kubernetes/pkg/controller.F",
		"vendor/golang.org/x/net/http/httpguts.F":                                               "vendor/golang.org/x/net/http/httpguts.F",
		"example.com/a.(*T[example.com/app/vendor/example.com/b.K]).F":                          "example.com/a.(*T[example.com/app/vendor/example.com/b.K]).F",
		"example.com/app/vendor/example.com/a.(*T[example.com/app/vendor/example.com/b.K]).F":   "example.com/a.(*T[example.com/app/vendor/example.com/b.K]).F",
	} {
		if got := unvendored(in); got != want {
			t.Errorf("unvendored(%q) = %q, want %q", in, got, want)
		}
	}
}
