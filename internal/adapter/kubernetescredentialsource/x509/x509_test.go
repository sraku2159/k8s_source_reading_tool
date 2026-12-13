package x509_test

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/process"
	kubex509 "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/kubernetescredentialsource/x509"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

var controlPlane = []domain.ComponentName{builtin.Etcd, builtin.KubeAPIServer, builtin.KubeControllerManager, builtin.KubeScheduler}

// definition は、コントロールプレーンの各コンポーネントと、バックエンドとビルドを別々のコンテナに置く定義を返す。
func definition() domain.RuntimeDefinition {
	box := func(name string, w domain.Workload) domain.Box {
		return domain.Box{Name: name, Kind: domain.BoxContainer, Provider: "container", Image: "kaidoku-dev:dev", Workloads: []domain.Workload{w}}
	}
	def := domain.RuntimeDefinition{
		Name:      "kaidoku",
		Topology:  domain.Topology{Replicas: map[domain.ComponentName]int{}},
		Network:   "kaidoku",
		AgentPort: 7070,
		UIPort:    8080,
	}
	for _, c := range controlPlane {
		def.Topology.Replicas[c] = 1
		def.Placement = append(def.Placement, box(string(c)+"-0", domain.ComponentWorkload(c, 0)))
	}
	def.Placement = append(def.Placement,
		box("backend", domain.Workload{Kind: domain.WorkloadBackend}),
		box("build", domain.Workload{Kind: domain.WorkloadBuild}))
	return def
}

func newSource(t *testing.T, defs ...domain.ComponentDefinition) *kubex509.Source {
	t.Helper()
	if defs == nil {
		defs = builtin.ControlPlane()
	}
	catalog, err := builtin.New(defs...)
	if err != nil {
		t.Fatal(err)
	}
	s, err := kubex509.New(kubex509.Config{Dir: t.TempDir(), Catalog: catalog})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestKubernetesCredentialSource(t *testing.T) {
	contract.RunKubernetesCredentialSource(t, func(t *testing.T) contract.KubernetesCredentialSourceFixture {
		return contract.KubernetesCredentialSourceFixture{Source: newSource(t), Definition: definition()}
	})
}

// 返すのは認証局と、kube-apiserver と kube-controller-manager が同じものを使うサービスアカウントの鍵だけ。
func TestFilesHoldTheCAAndTheServiceAccountKey(t *testing.T) {
	files, err := newSource(t).Files(t.Context(), definition())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"ca.crt", "ca.key", "service-account.crt", "service-account.key"}
	if got := slices.Sorted(maps.Keys(files)); !slices.Equal(got, want) {
		t.Errorf("files = %q, want %q", got, want)
	}
}

// 箱ごとの置き場に Files を置いて、それぞれの箱の X509Issuer がコンポーネントの証明書を作ると、どれも同じ認証局で
// 検証でき、サービスアカウントの鍵はどの箱でも同じ（0014 の「決めたこと」）。
func TestComponentsInSeparateBoxesShareTheCA(t *testing.T) {
	ctx := t.Context()
	files, err := newSource(t).Files(ctx, definition())
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(files["ca.crt"]) {
		t.Fatal("no CA certificate in ca.crt")
	}
	defs := map[domain.ComponentName]domain.ComponentDefinition{}
	for _, d := range builtin.ControlPlane() {
		defs[d.Name] = d
	}
	boxes := map[domain.ComponentName]string{}
	for _, c := range []domain.ComponentName{builtin.KubeAPIServer, builtin.KubeControllerManager, builtin.KubeScheduler} {
		dir := filepath.Join(t.TempDir(), "certs")
		issueInBox(ctx, t, dir, files, c, defs[c].Certificates)
		boxes[c] = dir
	}
	for c, dir := range boxes {
		if got := read(t, dir, "ca.crt"); !bytes.Equal(got, files["ca.crt"]) {
			t.Errorf("the box of %s made another CA", c)
		}
		for _, req := range defs[c].Certificates {
			cert := parse(t, read(t, dir, req.Name+".crt"))
			usage := x509.ExtKeyUsageServerAuth
			if req.Usage == domain.CertificateClient {
				usage = x509.ExtKeyUsageClientAuth
			}
			if _, err := cert.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{usage}}); err != nil {
				t.Errorf("%s of %s does not verify with the placed CA: %v", req.Name, c, err)
			}
		}
	}
	for _, c := range []domain.ComponentName{builtin.KubeAPIServer, builtin.KubeControllerManager} {
		if got := read(t, boxes[c], "service-account.key"); !bytes.Equal(got, files["service-account.key"]) {
			t.Errorf("the box of %s has another service account key", c)
		}
	}
}

// issueInBox は、箱の中のエージェントがすることをまねる。置かれたファイルを書き、箱のホスト名で置き換えた要求で証明書を作る。
func issueInBox(ctx context.Context, t *testing.T, dir string, files map[string][]byte, c domain.ComponentName, reqs []domain.CertificateRequest) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, b := range files {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	host := strings.NewReplacer("{{host:"+string(c)+"}}", string(c)+"-0")
	expanded := slices.Clone(reqs)
	for i, r := range expanded {
		r.DNSNames = slices.Clone(r.DNSNames)
		for j, n := range r.DNSNames {
			r.DNSNames[j] = host.Replace(n)
		}
		expanded[i] = r
	}
	issuer, err := process.NewX509Issuer(process.X509IssuerConfig{})
	if err != nil {
		t.Fatal(err)
	}
	if err := issuer.Issue(ctx, c, expanded, dir); err != nil {
		t.Fatalf("Issue in the box of %s: %v", c, err)
	}
}

func read(t *testing.T, dir, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func parse(t *testing.T, b []byte) *x509.Certificate {
	t.Helper()
	block, _ := pem.Decode(b)
	if block == nil {
		t.Fatal("no PEM block")
	}
	c, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// 同じ名前の証明書を違う中身で要求するコンポーネントや、箱ごとに変わる置き換えを含む共有の証明書は受け付けない。
func TestFilesRejectSharedCertificatesThatCannotBeShared(t *testing.T) {
	tests := map[string]struct {
		in     []domain.ComponentName
		change func(domain.CertificateRequest) domain.CertificateRequest
	}{
		"differing": {[]domain.ComponentName{builtin.KubeControllerManager}, func(r domain.CertificateRequest) domain.CertificateRequest {
			r.CommonName = "other"
			return r
		}},
		// 両方を同じに変えて、違いではなく置き換えで受け付けないことを確かめる。
		"placeholder": {[]domain.ComponentName{builtin.KubeAPIServer, builtin.KubeControllerManager}, func(r domain.CertificateRequest) domain.CertificateRequest {
			r.DNSNames = []string{"{{host:kube-controller-manager}}"}
			return r
		}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			defs := builtin.ControlPlane()
			for i, d := range defs {
				if !slices.Contains(tt.in, d.Name) {
					continue
				}
				d.Certificates = slices.Clone(d.Certificates)
				for j, r := range d.Certificates {
					if r.Name == "service-account" {
						d.Certificates[j] = tt.change(r)
					}
				}
				defs[i] = d
			}
			if _, err := newSource(t, defs...).Files(t.Context(), definition()); !errors.Is(err, domain.ErrInvalidArgument) {
				t.Errorf("Files = %v, want ErrInvalidArgument", err)
			}
		})
	}
}

func TestNewRejectsAnIncompleteConfig(t *testing.T) {
	catalog, err := builtin.New(builtin.ControlPlane()...)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := kubex509.New(kubex509.Config{Dir: "relative", Catalog: catalog}); !errors.Is(err, domain.ErrInvalidPath) {
		t.Errorf("New(relative dir) = %v, want ErrInvalidPath", err)
	}
	if _, err := kubex509.New(kubex509.Config{Dir: t.TempDir()}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("New(no catalog) = %v, want ErrInvalidArgument", err)
	}
}
