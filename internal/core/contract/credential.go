package contract

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"maps"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// AgentCredentialIssuerFixture は AgentCredentialIssuer の契約テストの入力。
type AgentCredentialIssuerFixture struct {
	Issuer port.AgentCredentialIssuer
	// Definition は、Validate を通る構成の定義。箱は2つ以上で、そのうち1つにバックエンドを置く。
	Definition domain.RuntimeDefinition
}

// RunAgentCredentialIssuer は AgentCredentialIssuer の契約テスト。
func RunAgentCredentialIssuer(t *testing.T, newFixture func(t *testing.T) AgentCredentialIssuerFixture) {
	issue := func(t *testing.T) (AgentCredentialIssuerFixture, map[string]domain.AgentCredentials) {
		t.Helper()
		f := newFixture(t)
		if len(f.Definition.Placement) < 2 {
			t.Fatal("fixture: Definition needs two boxes or more")
		}
		creds, err := f.Issuer.Issue(testContext(t), f.Definition)
		must(t, err, "Issue")
		return f, creds
	}

	t.Run("EveryBoxGetsAServerCertificateForItsName", func(t *testing.T) {
		f, creds := issue(t)
		var names []string
		for _, b := range f.Definition.Placement {
			names = append(names, b.Name)
		}
		if got := slices.Sorted(maps.Keys(creds)); !slices.Equal(got, slices.Sorted(slices.Values(names))) {
			t.Fatalf("credentials for boxes %q, want %q", got, names)
		}
		ca := creds[names[0]].CA
		for _, name := range names {
			c := creds[name]
			if !bytes.Equal(c.CA, ca) {
				t.Errorf("box %q has another CA", name)
			}
			pool := caPool(t, c.CA, name)
			leaf := keyPairLeaf(t, c.Cert, c.Key, "server certificate of "+name)
			if _, err := leaf.Verify(x509.VerifyOptions{Roots: pool, DNSName: name, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}); err != nil {
				t.Errorf("server certificate of %q does not verify for its name: %v", name, err)
			}
			for _, other := range names {
				if other == name {
					continue
				}
				if _, err := leaf.Verify(x509.VerifyOptions{Roots: pool, DNSName: other, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}); err == nil {
					t.Errorf("server certificate of %q also verifies for %q", name, other)
				}
			}
		}
	})

	t.Run("OnlyTheBackendBoxGetsTheClientCertificate", func(t *testing.T) {
		f, creds := issue(t)
		backends := 0
		for _, b := range f.Definition.Placement {
			c := creds[b.Name]
			if !b.Holds(domain.Workload{Kind: domain.WorkloadBackend}) {
				if len(c.ClientCert) != 0 || len(c.ClientKey) != 0 {
					t.Errorf("box %q has a client certificate, but does not hold the backend", b.Name)
				}
				continue
			}
			backends++
			leaf := keyPairLeaf(t, c.ClientCert, c.ClientKey, "client certificate of "+b.Name)
			if leaf.Subject.CommonName != domain.BackendClientName {
				t.Errorf("client certificate is for %q, want %q", leaf.Subject.CommonName, domain.BackendClientName)
			}
			if _, err := leaf.Verify(x509.VerifyOptions{Roots: caPool(t, c.CA, b.Name), KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
				t.Errorf("client certificate does not verify for client authentication: %v", err)
			}
		}
		if backends != 1 {
			t.Fatalf("fixture: Definition must place the backend in one box, got %d", backends)
		}
	})

	t.Run("EachIssueMakesANewCA", func(t *testing.T) {
		f, first := issue(t)
		second, err := f.Issuer.Issue(testContext(t), f.Definition)
		must(t, err, "second Issue")
		name := f.Definition.Placement[0].Name
		if bytes.Equal(first[name].CA, second[name].CA) {
			t.Error("two Issue calls returned the same CA")
		}
	})

	t.Run("RejectInvalidDefinition", func(t *testing.T) {
		f := newFixture(t)
		def := f.Definition
		def.Name = ""
		_, err := f.Issuer.Issue(testContext(t), def)
		expectErrorIs(t, err, domain.ErrInvalidArgument, "Issue with an invalid definition")
	})
}

func caPool(t *testing.T, caPEM []byte, box string) *x509.CertPool {
	t.Helper()
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		t.Fatalf("box %q: CA is not a PEM certificate", box)
	}
	return pool
}

// keyPairLeaf は、certPEM と keyPEM が組になっていることを確かめ、証明書を返す。
func keyPairLeaf(t *testing.T, certPEM, keyPEM []byte, what string) *x509.Certificate {
	t.Helper()
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatalf("%s: certificate and key do not match: %v", what, err)
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
	return leaf
}
