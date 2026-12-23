package kubeclient_test

import (
	"slices"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/kubeclient"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/kubeclient/kubeclienttest"
)

func newClients(t *testing.T, srv *kubeclienttest.FakeAPIServer) *kubeclient.Clients {
	t.Helper()
	conn, err := kubeclient.NewConnection(kubeclient.Config{Kubeconfig: srv.Kubeconfig(t)})
	if err != nil {
		t.Fatal(err)
	}
	cl, err := conn.Clients()
	if err != nil {
		t.Fatal(err)
	}
	return cl
}

// lists は、一覧の2つの求め方。
var lists = map[string]func(*kubeclient.Clients) ([]*metav1.APIResourceList, error){
	"ServerGroupsAndResources": func(cl *kubeclient.Clients) ([]*metav1.APIResourceList, error) {
		_, ls, err := cl.Discovery.ServerGroupsAndResources()
		return ls, err
	},
	"ServerPreferredResources": func(cl *kubeclient.Clients) ([]*metav1.APIResourceList, error) {
		return cl.Discovery.ServerPreferredResources()
	},
}

// aggregated discovery に 406 を返す古い kube-apiserver でも、以前の discovery で求め直して同じ一覧を返す。406 を返さない
// kube-apiserver への問い合わせの数は増やさない。
func TestDiscoveryFallsBackOnlyWhenNotAcceptable(t *testing.T) {
	for name, list := range lists {
		t.Run(name, func(t *testing.T) {
			current, old := kubeclienttest.NewFakeAPIServer(t), kubeclienttest.NewFakeAPIServer(t)
			old.BehaveLikeV1Dot6()
			want, err := list(newClients(t, current))
			if err != nil {
				t.Fatal(err)
			}
			got, err := list(newClients(t, old))
			if err != nil {
				t.Fatalf("from a server that answers 406: %v", err)
			}
			if g, w := groupVersions(got), groupVersions(want); !slices.Equal(g, w) || len(w) != 3 {
				t.Errorf("group versions = %q, want %q", g, w)
			}
			if n := count(current.ReceivedPaths(), "/api"); n != 1 {
				t.Errorf("asked /api of a current server %d times, want 1", n)
			}
			if n := count(old.ReceivedPaths(), "/api"); n != 2 {
				t.Errorf("asked /api of an old server %d times, want 2", n)
			}
		})
	}
}

func groupVersions(ls []*metav1.APIResourceList) []string {
	var out []string
	for _, l := range ls {
		out = append(out, l.GroupVersion)
	}
	slices.Sort(out)
	return out
}

func count(paths []string, path string) int {
	n := 0
	for _, p := range paths {
		if p == path {
			n++
		}
	}
	return n
}
