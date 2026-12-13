// Package fake は port.AgentCredentialIssuer の偽の実装。渡された定義を覚え、失敗させることもできる。
// 証明書を作るのは標準ライブラリだけで速いので、偽の実装でも本物の証明書を返し、mTLS の往復をテストで確かめられるようにする。
// 認証局の秘密鍵はメモリの中だけで使い、返さない。
package fake

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"slices"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

const (
	// validity はテスト用の証明書の有効な長さ。
	validity = 24 * time.Hour
	// clockSkew だけ NotBefore を前にずらす。
	clockSkew = time.Hour
)

// Issuer は port.AgentCredentialIssuer の偽の実装。
type Issuer struct {
	mu     sync.Mutex
	issued []string
	err    error
}

var _ port.AgentCredentialIssuer = (*Issuer)(nil)

// New は Issuer を返す。
func New() *Issuer { return &Issuer{} }

// FailWith は、次からの Issue が err を返すようにする（nil で戻す）。
func (i *Issuer) FailWith(err error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.err = err
}

// Issued は、Issue に渡された定義の名前を、呼ばれた順に返す。
func (i *Issuer) Issued() []string {
	i.mu.Lock()
	defer i.mu.Unlock()
	return slices.Clone(i.issued)
}

// Issue は port.AgentCredentialIssuer.Issue。
func (i *Issuer) Issue(_ context.Context, def domain.RuntimeDefinition) (map[string]domain.AgentCredentials, error) {
	i.mu.Lock()
	err := i.err
	i.issued = append(i.issued, def.Name)
	i.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return issue(def)
}

func issue(def domain.RuntimeDefinition) (map[string]domain.AgentCredentials, error) {
	if err := def.Validate(); err != nil {
		return nil, fmt.Errorf("agent credentials: %w", err)
	}
	now := time.Now()
	ca, caKey, caPEM, err := newCA(def.Name, now)
	if err != nil {
		return nil, err
	}
	out := map[string]domain.AgentCredentials{}
	for _, b := range def.Placement {
		cert, key, err := newLeaf(ca, caKey, b.Name, []string{b.Name}, x509.ExtKeyUsageServerAuth, now)
		if err != nil {
			return nil, fmt.Errorf("agent credentials for box %q: %w", b.Name, err)
		}
		c := domain.AgentCredentials{CA: caPEM, Cert: cert, Key: key}
		if b.Holds(domain.Workload{Kind: domain.WorkloadBackend}) {
			c.ClientCert, c.ClientKey, err = newLeaf(ca, caKey, domain.BackendClientName, nil, x509.ExtKeyUsageClientAuth, now)
			if err != nil {
				return nil, fmt.Errorf("backend client credentials: %w", err)
			}
		}
		out[b.Name] = c
	}
	return out, nil
}

func newCA(name string, now time.Time) (*x509.Certificate, *ecdsa.PrivateKey, []byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, nil, err
	}
	serial, err := serialNumber()
	if err != nil {
		return nil, nil, nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "kaidoku-dev agent CA (" + name + ")"},
		NotBefore:             now.Add(-clockSkew),
		NotAfter:              now.Add(validity),
		IsCA:                  true,
		BasicConstraintsValid: true,
		MaxPathLenZero:        true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, nil, nil, err
	}
	return cert, key, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), nil
}

func newLeaf(ca *x509.Certificate, caKey *ecdsa.PrivateKey, cn string, dns []string, usage x509.ExtKeyUsage, now time.Time) (certPEM, keyPEM []byte, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	serial, err := serialNumber()
	if err != nil {
		return nil, nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: cn},
		DNSNames:     dns,
		NotBefore:    now.Add(-clockSkew),
		NotAfter:     now.Add(validity),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{usage},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, &key.PublicKey, caKey)
	if err != nil {
		return nil, nil, err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), nil
}

func serialNumber() (*big.Int, error) {
	return rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
}
