package x509issuer_test

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/x509issuer"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

var (
	serverReq = domain.CertificateRequest{
		Name: "srv", CommonName: "srv", DNSNames: []string{"localhost"}, IPAddresses: []string{"127.0.0.1"},
		Usage: domain.CertificateServer,
	}
	clientReq = domain.CertificateRequest{
		Name: "admin", CommonName: "admin", Organizations: []string{"system:masters"}, Usage: domain.CertificateClient,
	}
)

func must(t *testing.T, err error, what string) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
}

func newIssuer(t *testing.T, cfg x509issuer.Config) *x509issuer.Issuer {
	t.Helper()
	i, err := x509issuer.New(cfg)
	must(t, err, "New")
	return i
}

// issue は、新しいディレクトリに serverReq と clientReq を書き出し、そのディレクトリを返す。
func issue(t *testing.T, i *x509issuer.Issuer) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "certs")
	must(t, i.Issue(t.Context(), "test", []domain.CertificateRequest{serverReq, clientReq}, dir), "Issue")
	return dir
}

func rootCAs(t *testing.T, i *x509issuer.Issuer, dir string) *x509.CertPool {
	t.Helper()
	pool, err := i.RootCAs(dir)
	must(t, err, "RootCAs")
	return pool
}

func loadPair(t *testing.T, dir, name string) tls.Certificate {
	t.Helper()
	c, err := tls.LoadX509KeyPair(filepath.Join(dir, name+".crt"), filepath.Join(dir, name+".key"))
	must(t, err, "load "+name)
	return c
}

// tlsServer は、dir の srv の証明書で 127.0.0.1 に待ち受け、クライアントの証明書の CommonName を返すサーバー。
// clientCAs が nil でなければ、クライアントの証明書を求めて clientCAs で確かめる。
func tlsServer(t *testing.T, dir string, clientCAs *x509.CertPool) *httptest.Server {
	t.Helper()
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.TLS.PeerCertificates) > 0 {
			_, _ = io.WriteString(w, r.TLS.PeerCertificates[0].Subject.CommonName)
		}
	}))
	s.TLS = &tls.Config{Certificates: []tls.Certificate{loadPair(t, dir, "srv")}}
	s.Config.ErrorLog = log.New(io.Discard, "", 0) // 失敗させる TLS のログを出さない。
	if clientCAs != nil {
		s.TLS.ClientAuth, s.TLS.ClientCAs = tls.RequireAndVerifyClientCert, clientCAs
	}
	s.StartTLS()
	t.Cleanup(s.Close)
	return s
}

func get(roots *x509.CertPool, url string, certs ...tls.Certificate) (string, error) {
	client := &http.Client{Transport: &http.Transport{Proxy: nil, TLSClientConfig: &tls.Config{RootCAs: roots, Certificates: certs}}}
	resp, err := client.Get(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return string(b), err
}

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	fi, err := os.Stat(path)
	must(t, err, "stat")
	return fi.Mode().Perm()
}

// サーバーの証明書で、CA を信頼するクライアントと TLS でつながる。鍵とディレクトリはほかの人から読めない。
func TestServerCertificate(t *testing.T) {
	i := newIssuer(t, x509issuer.Config{})
	dir := issue(t, i)
	s := tlsServer(t, dir, nil)
	if _, err := get(rootCAs(t, i, dir), s.URL); err != nil {
		t.Errorf("TLS with the issued server certificate: %v", err)
	}
	if _, err := get(x509.NewCertPool(), s.URL); err == nil {
		t.Error("TLS succeeded without trusting the CA")
	}
	if m := mode(t, dir); m != 0o700 {
		t.Errorf("mode of the directory = %o, want 700", m)
	}
	for _, f := range []string{"ca.crt", "ca.key", "srv.crt", "srv.key", "admin.crt", "admin.key", "admin.kubeconfig"} {
		if m := mode(t, filepath.Join(dir, f)); m != 0o600 {
			t.Errorf("mode of %s = %o, want 600", f, m)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "srv.kubeconfig")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a server certificate has a kubeconfig: %v", err)
	}
}

// クライアントの証明書で、クライアントの証明書を求めるサーバーにつながる。用途の違う証明書ではつながらない。
func TestClientCertificate(t *testing.T) {
	i := newIssuer(t, x509issuer.Config{})
	dir := issue(t, i)
	roots := rootCAs(t, i, dir)
	s := tlsServer(t, dir, roots)
	got, err := get(roots, s.URL, loadPair(t, dir, "admin"))
	if err != nil || got != "admin" {
		t.Errorf("TLS with the client certificate = %q, %v, want admin", got, err)
	}
	if _, err := get(roots, s.URL); err == nil {
		t.Error("TLS succeeded without a client certificate")
	}
	if _, err := get(roots, s.URL, loadPair(t, dir, "srv")); err == nil {
		t.Error("TLS succeeded with a server certificate as the client certificate")
	}
	leaf := loadPair(t, dir, "admin").Leaf
	if !slices.Equal(leaf.Subject.Organization, clientReq.Organizations) {
		t.Errorf("organizations = %q, want %q", leaf.Subject.Organization, clientReq.Organizations)
	}
}

// snapshot は、dir のファイルの FileInfo を名前ごとに返す。
func snapshot(t *testing.T, dir string) map[string]os.FileInfo {
	t.Helper()
	entries, err := os.ReadDir(dir)
	must(t, err, "read dir")
	out := map[string]os.FileInfo{}
	for _, e := range entries {
		fi, err := os.Stat(filepath.Join(dir, e.Name()))
		must(t, err, "stat")
		out[e.Name()] = fi
	}
	return out
}

// changed は、before と after で書き直されたファイルの名前を返す（書き出しは名前の変更なので、別のファイルになる）。
func changed(before, after map[string]os.FileInfo) []string {
	var out []string
	for name, fi := range after {
		if b, ok := before[name]; !ok || !os.SameFile(b, fi) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// 同じ要求なら書き直さず、要求が変わるか期限が近づいた証明書だけを作り直す。
func TestReissuesOnlyWhenNeeded(t *testing.T) {
	ctx := t.Context()
	now := time.Now()
	i := newIssuer(t, x509issuer.Config{})
	x509issuer.SetClock(i, func() time.Time { return now })
	dir := issue(t, i)
	reqs := []domain.CertificateRequest{serverReq, clientReq}
	for _, tc := range []struct {
		name   string
		change func()
		want   []string
	}{
		{"same requests", func() {}, nil},
		{"changed DNS names", func() { reqs[0].DNSNames = []string{"localhost", "kube-apiserver"} }, []string{"srv.crt", "srv.key"}},
		{"changed organizations", func() { reqs[1].Organizations = nil }, []string{"admin.crt", "admin.key"}},
		{"changed usage", func() { reqs[1].Usage = domain.CertificateServer }, []string{"admin.crt", "admin.key"}},
		{"near expiry", func() { now = now.Add(340 * 24 * time.Hour) }, []string{"admin.crt", "admin.key", "srv.crt", "srv.key"}},
		// クライアントの証明書に戻すと、kubeconfig も新しい CA の中身で書き直す。
		{"CA near expiry", func() { now, reqs[1].Usage = now.Add(9*365*24*time.Hour), domain.CertificateClient },
			[]string{"admin.crt", "admin.key", "admin.kubeconfig", "ca.crt", "ca.key", "srv.crt", "srv.key"}},
	} {
		before := snapshot(t, dir)
		tc.change()
		must(t, i.Issue(ctx, "test", reqs, dir), "Issue")
		if got := changed(before, snapshot(t, dir)); !slices.Equal(got, tc.want) {
			t.Errorf("%s: rewritten files = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// kubeconfigValues は、kubeconfig の「キー: "値"」の行の値を、キーごとに返す。
func kubeconfigValues(t *testing.T, content string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, line := range strings.Split(content, "\n") {
		key, raw, ok := strings.Cut(strings.TrimSpace(line), ": ")
		if !ok || !strings.HasPrefix(raw, `"`) {
			continue
		}
		var v string
		must(t, json.Unmarshal([]byte(raw), &v), "unquote "+raw)
		out[strings.TrimPrefix(key, "- ")] = v
	}
	return out
}

// kubeconfig は CA の中身と server を持ち、クライアントの証明書と鍵のファイルを指す。kubeconfig の値だけで、
// server にクライアントの証明書でつながる。
func TestKubeconfig(t *testing.T) {
	ctx := t.Context()
	dir := issue(t, newIssuer(t, x509issuer.Config{}))
	s := tlsServer(t, dir, rootCAs(t, newIssuer(t, x509issuer.Config{}), dir))
	// server を変えて書き出し直すと、証明書はそのままで kubeconfig だけが変わる。
	before := snapshot(t, dir)
	i := newIssuer(t, x509issuer.Config{APIServerURL: s.URL})
	must(t, i.Issue(ctx, "test", []domain.CertificateRequest{serverReq, clientReq}, dir), "Issue")
	if got := changed(before, snapshot(t, dir)); !slices.Equal(got, []string{"admin.kubeconfig"}) {
		t.Errorf("rewritten files after changing the server = %q, want only the kubeconfig", got)
	}

	b, err := os.ReadFile(filepath.Join(dir, "admin.kubeconfig"))
	must(t, err, "read kubeconfig")
	caPEM, err := os.ReadFile(filepath.Join(dir, "ca.crt"))
	must(t, err, "read CA")
	want := `apiVersion: v1
kind: Config
clusters:
- name: "kaidoku-dev"
  cluster:
    server: ` + strconv.Quote(s.URL) + `
    certificate-authority-data: "` + base64.StdEncoding.EncodeToString(caPEM) + `"
users:
- name: "admin"
  user:
    client-certificate: ` + strconv.Quote(filepath.Join(dir, "admin.crt")) + `
    client-key: ` + strconv.Quote(filepath.Join(dir, "admin.key")) + `
contexts:
- name: "kaidoku-dev"
  context:
    cluster: "kaidoku-dev"
    user: "admin"
current-context: "kaidoku-dev"
`
	if string(b) != want {
		t.Errorf("kubeconfig =\n%s\nwant\n%s", b, want)
	}

	v := kubeconfigValues(t, string(b))
	ca, err := base64.StdEncoding.DecodeString(v["certificate-authority-data"])
	must(t, err, "decode certificate-authority-data")
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		t.Fatal("certificate-authority-data has no certificate")
	}
	pair, err := tls.LoadX509KeyPair(v["client-certificate"], v["client-key"])
	must(t, err, "load the client certificate of the kubeconfig")
	if got, err := get(roots, v["server"], pair); err != nil || got != "admin" {
		t.Errorf("TLS with the kubeconfig = %q, %v, want admin", got, err)
	}
}

func TestRejectsInvalidInput(t *testing.T) {
	if _, err := x509issuer.New(x509issuer.Config{APIServerURL: "http://localhost:8080"}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("New with an http URL = %v, want ErrInvalidArgument", err)
	}
	i := newIssuer(t, x509issuer.Config{})
	for name, reqs := range map[string][]domain.CertificateRequest{
		"path in the name": {{Name: "../x", Usage: domain.CertificateServer}},
		"name ca":          {{Name: "ca", Usage: domain.CertificateServer}},
		"duplicate":        {serverReq, serverReq},
		"unknown usage":    {{Name: "x", Usage: "peer"}},
		"invalid IP":       {{Name: "x", Usage: domain.CertificateServer, IPAddresses: []string{"localhost"}}},
	} {
		dir := filepath.Join(t.TempDir(), "certs")
		if err := i.Issue(t.Context(), "test", reqs, dir); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("%s: Issue = %v, want ErrInvalidArgument", name, err)
		}
		if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: Issue wrote %s for invalid requests", name, dir)
		}
	}
}
