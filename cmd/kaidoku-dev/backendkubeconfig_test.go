package main

import (
	"crypto/x509"
	"encoding/pem"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"k8s.io/client-go/tools/clientcmd"

	componentbuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/builtin"
	catalogfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/process"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestSecurePort(t *testing.T) {
	for _, tc := range []struct {
		name    string
		args    []string
		want    int
		wantErr bool
	}{
		{"default", []string{"--bind-address=0.0.0.0"}, 6443, false},
		{"given", []string{"--secure-port=7443"}, 7443, false},
		{"not a number", []string{"--secure-port=x"}, 0, true},
		{"out of range", []string{"--secure-port=70000"}, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := securePort(tc.args)
			if (err != nil) != tc.wantErr || got != tc.want {
				t.Errorf("securePort(%q) = %d, %v, want %d (error %v)", tc.args, got, err, tc.want, tc.wantErr)
			}
		})
	}
}

func builtinKubeAPIServer(t *testing.T) domain.ComponentDefinition {
	t.Helper()
	for _, d := range componentbuiltin.ControlPlane() {
		if d.Name == componentbuiltin.KubeAPIServer {
			return d
		}
	}
	t.Fatal("no kube-apiserver in the builtin catalog")
	return domain.ComponentDefinition{}
}

// admin の証明書は、kube-apiserver の定義が頼むもの（system:masters）のまま作り、server は kube-apiserver の箱の
// 名前と --secure-port にする。
func TestPlanAdminKubeconfig(t *testing.T) {
	plan, ok, err := planAdminKubeconfig(builtinKubeAPIServer(t), "kube-apiserver-0")
	if err != nil || !ok {
		t.Fatalf("planAdminKubeconfig = %v, %v, want a plan", ok, err)
	}
	if plan.server != "https://kube-apiserver-0:6443" {
		t.Errorf("server = %q, want https://kube-apiserver-0:6443", plan.server)
	}
	if r := plan.request; r.Name != "admin" || r.CommonName != "system:admin" || !slices.Equal(r.Organizations, []string{"system:masters"}) || r.Usage != domain.CertificateClient {
		t.Errorf("request = %+v, want the admin client certificate in system:masters", r)
	}
	if _, ok, err := planAdminKubeconfig(builtinKubeAPIServer(t), ""); err == nil || ok {
		t.Errorf("planAdminKubeconfig without a box = %v, %v, want an error", ok, err)
	}
	if _, ok, err := planAdminKubeconfig(domain.ComponentDefinition{Name: "kube-apiserver"}, "kube-apiserver-0"); err != nil || ok {
		t.Errorf("planAdminKubeconfig without an admin request = %v, %v, want nothing to issue", ok, err)
	}
}

// placedCA は、Mac の側と同じ process.X509Issuer で作った認証局を、箱に置かれた形（ファイルの名前から中身）で返す。
func placedCA(t *testing.T) map[string][]byte {
	t.Helper()
	issuer, err := process.NewX509Issuer(process.X509IssuerConfig{})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := issuer.Issue(t.Context(), "kubernetes", nil, dir); err != nil {
		t.Fatal(err)
	}
	placed := map[string][]byte{}
	for _, name := range []string{"ca.crt", "ca.key"} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		placed[name] = b
	}
	return placed
}

// バックエンドの箱は、置かれた認証局で admin の証明書と kubeconfig を箱の中のディレクトリに作り、kubeconfig は
// kube-apiserver の箱を指す。認証局は作り直さない。
func TestIssueBackendKubeconfig(t *testing.T) {
	catalog, err := componentbuiltin.New(componentbuiltin.ControlPlane()...)
	if err != nil {
		t.Fatal(err)
	}
	placed := placedCA(t)
	dir := filepath.Join(t.TempDir(), "kube")
	boxes := map[domain.ComponentName]string{"etcd": "etcd-0", "kube-apiserver": "kube-apiserver-0"}
	path, err := issueBackendKubeconfig(t.Context(), catalog, boxes, placed, dir)
	if err != nil {
		t.Fatal(err)
	}
	if path != filepath.Join(dir, "admin.kubeconfig") {
		t.Errorf("kubeconfig = %q, want admin.kubeconfig in %s", path, dir)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	rc, err := clientcmd.RESTConfigFromKubeConfig(b)
	if err != nil {
		t.Fatal(err)
	}
	if rc.Host != "https://kube-apiserver-0:6443" {
		t.Errorf("server = %q, want https://kube-apiserver-0:6443", rc.Host)
	}
	if rc.CertFile != filepath.Join(dir, "admin.crt") || rc.KeyFile != filepath.Join(dir, "admin.key") {
		t.Errorf("client certificate %q and key %q, want them in %s", rc.CertFile, rc.KeyFile, dir)
	}

	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(placed["ca.crt"]) {
		t.Fatal("no placed CA certificate")
	}
	if !slices.Equal(rc.CAData, placed["ca.crt"]) {
		t.Error("the kubeconfig does not trust the placed CA")
	}
	certPEM, err := os.ReadFile(rc.CertFile)
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(certPEM)
	if block == nil {
		t.Fatal("admin.crt is not PEM")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cert.Verify(x509.VerifyOptions{Roots: pool, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		t.Errorf("admin.crt is not a client certificate of the placed CA: %v", err)
	}
	if cert.Subject.CommonName != "system:admin" || !slices.Equal(cert.Subject.Organization, []string{"system:masters"}) {
		t.Errorf("admin.crt subject = %v, want system:admin in system:masters", cert.Subject)
	}
	for _, name := range []string{"ca.crt", "ca.key"} {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || !slices.Equal(got, placed[name]) {
			t.Errorf("%s in %s is not the placed one (err %v)", name, dir, err)
		}
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Errorf("%s mode = %v, want 0700", dir, info.Mode().Perm())
	}
	for _, name := range []string{"ca.key", "admin.key"} {
		if info, err := os.Stat(filepath.Join(dir, name)); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v, %v, want mode 0600", name, info, err)
		}
	}
	// 2度目の起動でも、同じ置き場で作り直せる。
	if again, err := issueBackendKubeconfig(t.Context(), catalog, boxes, placed, dir); err != nil || again != path {
		t.Errorf("second issue = %q, %v, want %q", again, err, path)
	}
}

func TestIssueBackendKubeconfigRejectsMissingInputs(t *testing.T) {
	builtin, err := componentbuiltin.New(componentbuiltin.ControlPlane()...)
	if err != nil {
		t.Fatal(err)
	}
	placed := placedCA(t)
	boxes := map[domain.ComponentName]string{"kube-apiserver": "kube-apiserver-0"}
	for name, tc := range map[string]struct {
		boxes  map[domain.ComponentName]string
		placed map[string][]byte
	}{
		"no placed CA":          {boxes, nil},
		"no CA key":             {boxes, map[string][]byte{"ca.crt": placed["ca.crt"]}},
		"no kube-apiserver box": {map[domain.ComponentName]string{"etcd": "etcd-0"}, placed},
	} {
		if _, err := issueBackendKubeconfig(t.Context(), builtin, tc.boxes, tc.placed, filepath.Join(t.TempDir(), "kube")); err == nil {
			t.Errorf("%s: issueBackendKubeconfig succeeded, want an error", name)
		}
	}
}

// kube-apiserver の定義が admin を頼まなければ（偽のカタログ）、何も作らず、デフォルトの場所のままにする。
func TestIssueBackendKubeconfigWithoutAdminRequest(t *testing.T) {
	catalog, err := catalogfake.New(catalogfake.ControlPlane()...)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "kube")
	path, err := issueBackendKubeconfig(t.Context(), catalog, map[domain.ComponentName]string{"kube-apiserver": "kube-apiserver-0"}, nil, dir)
	if err != nil || path != "" {
		t.Errorf("issueBackendKubeconfig = %q, %v, want nothing", path, err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("%s was created: %v", dir, err)
	}
}

// 1つのプロセスのときは、これまでどおり componentruntime/process が書く admin.kubeconfig を読む。
func TestKubernetesConfig(t *testing.T) {
	if got, want := kubernetesConfig(Env{WorkDir: "/w"}).Kubeconfig, "/w/components/certs/admin.kubeconfig"; got != want {
		t.Errorf("without a kubeconfig: %q, want %q", got, want)
	}
	if got := kubernetesConfig(Env{WorkDir: "/w", Kubeconfig: "/k/admin.kubeconfig"}).Kubeconfig; got != "/k/admin.kubeconfig" {
		t.Errorf("with a kubeconfig: %q, want /k/admin.kubeconfig", got)
	}
}

// バックエンドの箱の指定から、選んだカタログ（デフォルトは builtin）の kube-apiserver の定義で、-kube-dir に作る。
func TestBackendKubeconfigFromOptions(t *testing.T) {
	kubeDir := filepath.Join(t.TempDir(), "kube")
	opts, err := parseBackendBoxOptions([]string{
		"-credentials", "/c", "-workdir", t.TempDir(), "-kube-dir", kubeDir, "-build-box", "build",
		"-component-box", "kube-apiserver=kube-apiserver-0", "-use", "componentcatalog=builtin",
	}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	path, err := backendKubeconfig(t.Context(), opts, placedCA(t))
	if err != nil {
		t.Fatal(err)
	}
	if path != filepath.Join(kubeDir, "admin.kubeconfig") {
		t.Errorf("kubeconfig = %q, want admin.kubeconfig in %s", path, kubeDir)
	}
}
