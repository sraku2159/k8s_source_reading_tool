//go:build linux

package process_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/process"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/x509issuer"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 準備の確認に自分の CA を信頼させるには、Config.Certificates に渡すものがどちらも満たす必要がある。
var (
	_ process.CertificateIssuer = (*x509issuer.Issuer)(nil)
	_ process.RootCAProvider    = (*x509issuer.Issuer)(nil)
)

var serverReq = domain.CertificateRequest{
	Name: "srv", CommonName: "srv", DNSNames: []string{"localhost"}, IPAddresses: []string{"127.0.0.1"},
	Usage: domain.CertificateServer,
}

func newIssuer(t *testing.T) *x509issuer.Issuer {
	t.Helper()
	i, err := x509issuer.New(x509issuer.Config{})
	must(t, err, "x509issuer.New")
	return i
}

// issueOnly は、x509issuer.Issuer の Issue だけを見せ、RootCAProvider を満たさない。
type issueOnly struct{ process.CertificateIssuer }

// 証明書を書き出してから、その CA で https の ReadyURL を確かめて起動する。
func TestStartWithCertificatesAndHTTPSReadyURL(t *testing.T) {
	ctx := testContext(t)
	src := goodSource(t)
	def := func(name domain.ComponentName) domain.ComponentDefinition {
		d := definition(t, name, "--tls-cert-file={{certs}}/srv.crt", "--tls-private-key-file={{certs}}/srv.key")
		d.ReadyURL = "https" + d.ReadyURL[len("http"):]
		d.Certificates = []domain.CertificateRequest{serverReq}
		return d
	}
	dir := t.TempDir()
	r := newRuntime(t, process.Config{Dir: dir, Certificates: newIssuer(t)}, def(good))
	must(t, r.Build(ctx, good, plan(good, src), domain.Settings{}), "Build")
	_, err := r.Start(ctx, good)
	must(t, err, "Start")
	if _, err := os.Stat(filepath.Join(dir, "certs", "srv.crt")); err != nil {
		t.Errorf("the certificate is not in the certs directory: %v", err)
	}

	// CA を信頼させなければ、システムの CA で確かめるので準備ができない。
	untrusted := newRuntime(t, process.Config{
		Certificates: issueOnly{newIssuer(t)}, ReadyTimeout: time.Second,
	}, def(other))
	must(t, untrusted.Build(ctx, other, plan(other, src), domain.Settings{}), "Build")
	if _, err := untrusted.Start(ctx, other); err == nil {
		t.Error("Start succeeded although the ready check does not trust the CA")
	}
}
