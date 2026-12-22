package builtin_test

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	etcdbuilder "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/builder/etcd"
	kubebuilder "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/builder/kubernetes"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/builtin"
	sourcebuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourcecatalog/builtin"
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

// components.yaml に文字列で書いた名前と値が、Go の側の名前（コンポーネント、ソース、ビルドの方法、ポート）と合う。
func TestDataMatchesGoNames(t *testing.T) {
	want := map[domain.ComponentName]struct {
		source  domain.SourceName
		builder string
	}{
		builtin.Etcd:                  {sourcebuiltin.SourceEtcd, etcdbuilder.Name},
		builtin.KubeAPIServer:         {sourcebuiltin.SourceKubernetes, kubebuilder.Name},
		builtin.KubeControllerManager: {sourcebuiltin.SourceKubernetes, kubebuilder.Name},
		builtin.KubeScheduler:         {sourcebuiltin.SourceKubernetes, kubebuilder.Name},
		builtin.KubeProxy:             {sourcebuiltin.SourceKubernetes, kubebuilder.Name},
	}
	defs := builtin.ControlPlane()
	if len(defs) != len(want) {
		t.Fatalf("got %d components, want %d", len(defs), len(want))
	}
	for _, d := range defs {
		w, ok := want[d.Name]
		if !ok {
			t.Errorf("unexpected component %q", d.Name)
			continue
		}
		if d.Source != w.source || d.Builder != w.builder {
			t.Errorf("%s: source %q, builder %q; want %q, %q", d.Name, d.Source, d.Builder, w.source, w.builder)
		}
		if d.Name == builtin.Etcd && d.BuildTarget != etcdbuilder.Target {
			t.Errorf("etcd build target %q, want %q", d.BuildTarget, etcdbuilder.Target)
		}
		if d.Name == builtin.KubeAPIServer {
			port := fmt.Sprintf("--secure-port=%d", builtin.KubeAPIServerSecurePort)
			if !slices.Contains(d.Args, port) || !strings.Contains(d.ReadyURL, fmt.Sprintf(":%d/", builtin.KubeAPIServerSecurePort)) {
				t.Errorf("kube-apiserver does not listen on KubeAPIServerSecurePort (%d)", builtin.KubeAPIServerSecurePort)
			}
		}
	}
}

func TestControlPlaneFresh(t *testing.T) {
	a := builtin.ControlPlane()
	a[0].Args[0] = "changed"
	if builtin.ControlPlane()[0].Args[0] == "changed" {
		t.Error("ControlPlane returns shared slices")
	}
}

func TestLoad(t *testing.T) {
	yamlDoc := `components:
  - name: x
    source: s
    builder: b
    buildTarget: t
    args: ["--a"]
    extraArgs:
      - {id: e, conditions: [{fact: "flag:--b", op: present}], args: ["--b=1"], reason: r}
    env:
      - {id: v, conditions: [{fact: "help:output", op: contains, value: needs}], vars: {A: "1"}, reason: r}
    dependsOn: [dep]
    readyUrl: http://127.0.0.1/ready
    readyFallbackUrls: [http://127.0.0.1/healthz]
    certificates:
      - {name: c, commonName: cn, organizations: [o], dnsNames: [d], ipAddresses: [127.0.0.1], usage: client}
    connections:
      - {to: dep, label: l}
    probeSet: p
`
	jsonDoc := `{"components":[{"name":"x","source":"s","builder":"b","buildTarget":"t","args":["--a"],
"extraArgs":[{"id":"e","conditions":[{"fact":"flag:--b","op":"present"}],"args":["--b=1"],"reason":"r"}],
"env":[{"id":"v","conditions":[{"fact":"help:output","op":"contains","value":"needs"}],"vars":{"A":"1"},"reason":"r"}],"dependsOn":["dep"],
"readyUrl":"http://127.0.0.1/ready","readyFallbackUrls":["http://127.0.0.1/healthz"],"certificates":[{"name":"c","commonName":"cn","organizations":["o"],"dnsNames":["d"],
"ipAddresses":["127.0.0.1"],"usage":"client"}],"connections":[{"to":"dep","label":"l"}],"probeSet":"p"}]}`
	want := []domain.ComponentDefinition{{
		Name: "x", Source: "s", Builder: "b", BuildTarget: "t", Args: []string{"--a"}, DependsOn: []domain.ComponentName{"dep"},
		ExtraArgs: []domain.Candidate[domain.ExtraArgs]{{ID: "e", When: []domain.Condition{{Fact: "flag:--b", Op: domain.OpPresent}},
			Value: domain.ExtraArgs{Args: []string{"--b=1"}, Reason: "r"}}},
		Env: []domain.Candidate[domain.LaunchEnv]{{ID: "v", When: []domain.Condition{{Fact: domain.FactHelpOutput, Op: domain.OpContains, Value: "needs"}},
			Value: domain.LaunchEnv{Vars: map[string]string{"A": "1"}, Reason: "r"}}},
		ReadyURL: "http://127.0.0.1/ready", ReadyFallbackURLs: []string{"http://127.0.0.1/healthz"},
		Certificates: []domain.CertificateRequest{{Name: "c", CommonName: "cn", Organizations: []string{"o"}, DNSNames: []string{"d"},
			IPAddresses: []string{"127.0.0.1"}, Usage: domain.CertificateClient}},
		Connections: []domain.Connection{{To: "dep", Label: "l"}},
		ProbeSet:    "p",
	}}
	for name, doc := range map[string]string{"yaml": yamlDoc, "json": jsonDoc} {
		got, err := builtin.Load([]byte(doc))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %+v, want %+v", name, got, want)
		}
	}
}

func TestLoadRejects(t *testing.T) {
	for name, doc := range map[string]string{
		"unknown field":  "components:\n  - name: x\n    image: y\n",
		"unknown usage":  "components:\n  - name: x\n    certificates:\n      - {name: c, usage: peer}\n",
		"wrong type":     "components:\n  - name: x\n    args: 3\n",
		"broken yaml":    "components: [\n",
		"unknown op":     "components:\n  - name: x\n    extraArgs:\n      - {id: e, conditions: [{fact: \"flag:--b\", op: guess}], args: [--b], reason: r}\n",
		"unknown env op": "components:\n  - name: x\n    env:\n      - {id: v, conditions: [{fact: \"help:output\", op: guess}], vars: {A: b}, reason: r}\n",
	} {
		if _, err := builtin.Load([]byte(doc)); err == nil {
			t.Errorf("%s: Load accepted %q", name, doc)
		}
	}
	_, err := builtin.Load([]byte("components:\n  - name: x\n    certificates:\n      - {name: c, usage: peer}\n"))
	if !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("unknown usage: error %v does not wrap ErrInvalidArgument", err)
	}
}

// TestStorageBackend は、--storage-backend のデフォルトが etcd2 の kube-apiserver にだけ、合わせて起動するときに etcd3 を
// 足すことを確かめる。説明文は、それぞれのバージョンの --help の文（ADR 0036 の「機能ごとの決め方」の表）。
func TestStorageBackend(t *testing.T) {
	defs := builtin.ControlPlane()
	def := defs[slices.IndexFunc(defs, func(d domain.ComponentDefinition) bool { return d.Name == builtin.KubeAPIServer })]
	for _, c := range []struct {
		version, usage string
		want           []string
	}{
		{"v1.2.0", "", nil},
		{"v1.5.0", "The storage backend for persistence. Options: 'etcd2' (default), 'etcd3'.", []string{"--storage-backend=etcd3"}},
		{"v1.6.0", "The storage backend for persistence. Options: 'etcd3' (default), 'etcd2'.", nil},
		{"v1.13.0", "The storage backend for persistence. Options: 'etcd3' (default).", nil},
	} {
		var facts domain.Facts
		for _, key := range domain.ArgFitKeys(def) {
			facts.Set(key, "")
		}
		if c.usage == "" {
			facts.SetAbsent("flag:--storage-backend")
		} else {
			facts.Set("flag:--storage-backend", c.usage)
		}
		if got := domain.FitArgs(def, facts).Changes(); !slices.Equal(got.Add, c.want) || len(got.Remove) != 0 {
			t.Errorf("%s: changes = %+v, want to add %q", c.version, got, c.want)
		}
	}
}

// TestUnsupportedArch は、環境変数がないと起動しない arm64 の etcd にだけ、ETCD_UNSUPPORTED_ARCH を渡すことを確かめる。答えの
// 文は、etcdmain/etcd.go の checkSupportArch が標準出力に出すもの（v3.2.32、v3.3.27、v3.4.39 は同じ文。v3.5.0 は arm64 では
// 出さない）。
func TestUnsupportedArch(t *testing.T) {
	defs := builtin.ControlPlane()
	def := defs[slices.IndexFunc(defs, func(d domain.ComponentDefinition) bool { return d.Name == builtin.Etcd })]
	for output, want := range map[string][]string{
		"etcd on unsupported platform without ETCD_UNSUPPORTED_ARCH=arm64 set\n": {"ETCD_UNSUPPORTED_ARCH=arm64"},
		"Usage:\n\n  etcd [flags]\n": nil,
	} {
		var facts domain.Facts
		facts.Set(domain.FactHelpOutput, output)
		if got := domain.FitEnv(def, facts).Changes(); !slices.Equal(got.Env, want) {
			t.Errorf("%q: environment = %q, want %q", output, got.Env, want)
		}
	}
}

// TestLeaderElection は、leader election に加わる kube-controller-manager と kube-scheduler にだけ、
// それぞれの Lease（kube-system/<名前>）と、リーダーを失ったときのログの文があることを確かめる（#124）。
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

// TestLongPauseFlags は、長く止めるときの設定値が、client-go の NewLeaderElector の確かめ（lease duration が
// renew deadline より長く、renew deadline が retry period の1.2倍より長く、どれも0より大きい）を通り、
// デフォルトの renew deadline（10秒）より長く止められることを確かめる（#124、0005 の案B）。
func TestLongPauseFlags(t *testing.T) {
	const jitterFactor = 1.2 // client-go の leaderelection.JitterFactor
	for _, d := range builtin.ControlPlane() {
		if d.LeaderElection == nil {
			continue
		}
		flags := d.LeaderElection.LongPauseFlags
		durations := map[string]time.Duration{}
		for _, name := range []string{"leader-elect-lease-duration", "leader-elect-renew-deadline", "leader-elect-retry-period"} {
			v, err := time.ParseDuration(flags[name])
			if err != nil || v <= 0 {
				t.Errorf("%s: --%s=%q, want a positive duration (%v)", d.Name, name, flags[name], err)
			}
			durations[name] = v
		}
		lease, renew, retry := durations["leader-elect-lease-duration"], durations["leader-elect-renew-deadline"], durations["leader-elect-retry-period"]
		if lease <= renew {
			t.Errorf("%s: lease duration %v must be longer than renew deadline %v", d.Name, lease, renew)
		}
		if renew <= time.Duration(jitterFactor*float64(retry)) {
			t.Errorf("%s: renew deadline %v must be longer than %v times retry period %v", d.Name, renew, jitterFactor, retry)
		}
		if renew <= 10*time.Second {
			t.Errorf("%s: renew deadline %v is not longer than the default 10s", d.Name, renew)
		}
	}
}
