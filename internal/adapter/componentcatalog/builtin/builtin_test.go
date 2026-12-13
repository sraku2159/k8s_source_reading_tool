package builtin_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestContract(t *testing.T) {
	contract.RunComponentCatalog(t, func(t *testing.T) contract.ComponentCatalogFixture {
		c, err := builtin.New(builtin.ControlPlane()...)
		if err != nil {
			t.Fatal(err)
		}
		return contract.ComponentCatalogFixture{Catalog: c}
	})
}

func TestStartOrder(t *testing.T) {
	order, err := domain.StartOrder(builtin.ControlPlane())
	if err != nil {
		t.Fatal(err)
	}
	if order[0] != builtin.Etcd || order[1] != builtin.KubeAPIServer {
		t.Errorf("start order = %v, want etcd and kube-apiserver first", order)
	}
}

// 起動の引数の {{certs}} のファイルは、process の X509Issuer が書く名前（ca.crt、ca.key、定義の Certificates の
// <Name>.crt と <Name>.key、client の <Name>.kubeconfig）のどれかを指す。
func TestArgsReferRequestedCertificates(t *testing.T) {
	for _, d := range builtin.ControlPlane() {
		files := []string{"ca.crt", "ca.key"}
		for _, c := range d.Certificates {
			files = append(files, c.Name+".crt", c.Name+".key")
			if c.Usage == domain.CertificateClient {
				files = append(files, c.Name+".kubeconfig")
			}
		}
		for _, a := range d.Args {
			_, file, ok := strings.Cut(a, "{{certs}}/")
			if ok && !slices.Contains(files, file) {
				t.Errorf("%s: argument %q refers to %q, which no certificate request of %s writes", d.Name, a, file, d.Name)
			}
		}
	}
}

// 同じ名前の証明書を複数のコンポーネントが頼むときは、同じ内容にする（違うと X509Issuer が書き直し、
// 先に起動したコンポーネントの鍵と合わなくなる）。
func TestSharedCertificatesAreIdentical(t *testing.T) {
	seen := map[string]domain.CertificateRequest{}
	for _, d := range builtin.ControlPlane() {
		for _, c := range d.Certificates {
			if prev, ok := seen[c.Name]; ok && !equalRequest(prev, c) {
				t.Errorf("certificate %q differs between components: %+v and %+v", c.Name, prev, c)
			}
			seen[c.Name] = c
		}
	}
}

func equalRequest(a, b domain.CertificateRequest) bool {
	return a.Name == b.Name && a.CommonName == b.CommonName && a.Usage == b.Usage &&
		slices.Equal(a.Organizations, b.Organizations) && slices.Equal(a.DNSNames, b.DNSNames) && slices.Equal(a.IPAddresses, b.IPAddresses)
}

// TestLeaderElection は、leader election に加わる kube-controller-manager と kube-scheduler だけが、既定の
// Lease（kube-system の自分の名前）と、リーダーを失ったときのログを持つことを確かめる。
func TestLeaderElection(t *testing.T) {
	for _, d := range builtin.ControlPlane() {
		le := d.LeaderElection
		switch d.Name {
		case builtin.KubeControllerManager, builtin.KubeScheduler:
			want := domain.LeaseRef{Namespace: "kube-system", Name: string(d.Name)}
			if le == nil || le.Lease != want || le.LostLog == "" {
				t.Errorf("%s: LeaderElection = %+v, want lease %v and a lost log", d.Name, le, want)
			}
		default:
			if le != nil {
				t.Errorf("%s: LeaderElection = %+v, want nil", d.Name, le)
			}
		}
	}
}
