package process_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/process"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func expanded(t *testing.T, cfg process.Config) map[domain.ComponentName]struct {
	args []string
	reqs []domain.CertificateRequest
} {
	t.Helper()
	out := map[domain.ComponentName]struct {
		args []string
		reqs []domain.CertificateRequest
	}{}
	for _, def := range builtin.ControlPlane() {
		args, reqs, err := process.ExpandDefinition(cfg, def)
		if err != nil {
			t.Fatalf("%s: %v", def.Name, err)
		}
		for _, a := range args {
			if strings.Contains(a, "{{") {
				t.Errorf("%s: argument %q still has a placeholder", def.Name, a)
			}
		}
		out[def.Name] = struct {
			args []string
			reqs []domain.CertificateRequest
		}{args, reqs}
	}
	return out
}

func request(reqs []domain.CertificateRequest, name string) domain.CertificateRequest {
	for _, r := range reqs {
		if r.Name == name {
			return r
		}
	}
	return domain.CertificateRequest{}
}

func wantArgs(t *testing.T, name domain.ComponentName, got []string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !slices.Contains(got, w) {
			t.Errorf("%s: arguments %q lack %q", name, got, w)
		}
	}
}

func wantSANs(t *testing.T, r domain.CertificateRequest, dns, ips []string) {
	t.Helper()
	if !slices.Equal(r.DNSNames, dns) || !slices.Equal(r.IPAddresses, ips) {
		t.Errorf("certificate %q: SANs = %q %q, want %q %q", r.Name, r.DNSNames, r.IPAddresses, dns, ips)
	}
}

// デフォルトの設定（1つのマシン）では、ひな形にした引数と証明書が、127.0.0.1 を直に書いていたときと同じになる。
// 変えた行（etcd の待ち受けとつなぎ先、kube-apiserver の etcd と待ち受けと知らせるアドレス、制御ループの待ち受け、
// サーバーの証明書の SAN）をすべて確かめる。
func TestBuiltinDefaultsKeepTheLoopbackAddresses(t *testing.T) {
	got := expanded(t, process.Config{Dir: "/work"})
	wantArgs(t, builtin.Etcd, got[builtin.Etcd].args,
		"--listen-client-urls=http://127.0.0.1:2379", "--advertise-client-urls=http://127.0.0.1:2379")
	api := got[builtin.KubeAPIServer]
	wantArgs(t, builtin.KubeAPIServer, api.args,
		"--etcd-servers=http://127.0.0.1:2379", "--bind-address=127.0.0.1", "--advertise-address=127.0.0.1")
	wantSANs(t, request(api.reqs, "kube-apiserver"),
		[]string{"kubernetes", "kubernetes.default", "kubernetes.default.svc", "kubernetes.default.svc.cluster.local", "localhost"},
		[]string{"127.0.0.1", "10.0.0.1"})
	for _, name := range []domain.ComponentName{builtin.KubeControllerManager, builtin.KubeScheduler} {
		wantArgs(t, name, got[name].args, "--bind-address=127.0.0.1")
		wantSANs(t, request(got[name].reqs, string(name)+"-serving"), []string{"localhost"}, []string{"127.0.0.1"})
	}
}

// コンポーネントをコンテナに分けた設定では、つなぎ先と証明書の SAN がコンテナの名前になり、待ち受けがすべてのアドレスになる。
func TestBuiltinInBoxesUsesTheBoxNames(t *testing.T) {
	cfg := process.Config{
		Dir: "/work",
		Hosts: map[domain.ComponentName]string{
			builtin.Etcd: "etcd-0", builtin.KubeAPIServer: "kube-apiserver-0",
			builtin.KubeControllerManager: "kube-controller-manager-0", builtin.KubeScheduler: "kube-scheduler-0",
		},
		BindAddress:      "0.0.0.0",
		AdvertiseAddress: "172.18.0.3",
	}
	got := expanded(t, cfg)
	wantArgs(t, builtin.Etcd, got[builtin.Etcd].args,
		"--listen-client-urls=http://0.0.0.0:2379", "--advertise-client-urls=http://etcd-0:2379")
	api := got[builtin.KubeAPIServer]
	wantArgs(t, builtin.KubeAPIServer, api.args,
		"--etcd-servers=http://etcd-0:2379", "--bind-address=0.0.0.0", "--advertise-address=172.18.0.3")
	wantSANs(t, request(api.reqs, "kube-apiserver"),
		[]string{"kubernetes", "kubernetes.default", "kubernetes.default.svc", "kubernetes.default.svc.cluster.local", "localhost", "kube-apiserver-0"},
		[]string{"127.0.0.1", "10.0.0.1"})
	for _, name := range []domain.ComponentName{builtin.KubeControllerManager, builtin.KubeScheduler} {
		wantArgs(t, name, got[name].args, "--bind-address=0.0.0.0")
		wantSANs(t, request(got[name].reqs, string(name)+"-serving"), []string{"localhost", string(name) + "-0"}, []string{"127.0.0.1"})
	}
}

func TestPlaceholdersThatCannotBeExpanded(t *testing.T) {
	for _, arg := range []string{"--x={{host:}}", "--x={{nope}}"} {
		def := domain.ComponentDefinition{Name: "c", Args: []string{arg}}
		if _, _, err := process.ExpandDefinition(process.Config{Dir: "/work"}, def); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("%s: err = %v, want ErrInvalidArgument", arg, err)
		}
	}
	def := domain.ComponentDefinition{Name: "c", Certificates: []domain.CertificateRequest{{Name: "c", DNSNames: []string{"{{nope}}"}}}}
	if _, _, err := process.ExpandDefinition(process.Config{Dir: "/work"}, def); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("certificate: err = %v, want ErrInvalidArgument", err)
	}
}
