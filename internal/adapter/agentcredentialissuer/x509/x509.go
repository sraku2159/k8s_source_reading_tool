// Package x509 は port.AgentCredentialIssuer の本物の実装。crypto/x509 で、構成ごとの認証局と、各箱のエージェントの
// サーバーの証明書、バックエンドのクライアントの証明書を作る（docs/decisions/0010-agent-api.md の「決めたこと」の2）。
// 認証局の秘密鍵はメモリの中だけで使い、返さず、どこにも書かない。
package x509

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
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は、この実装の登録の名前。
const Name = "x509"

const (
	// DefaultValidity は Config.Validity の既定。起動のたびに作り直すので、更新の仕組みは持たない。
	DefaultValidity = 365 * 24 * time.Hour
	// clockSkew だけ NotBefore を前にずらす（箱と Mac の時計のずれ）。
	clockSkew = time.Hour
)

// Config は Issuer の設定。
type Config struct {
	// Validity は証明書の有効な長さ。0 なら DefaultValidity。
	Validity time.Duration
	// Now は時刻。nil なら time.Now。
	Now func() time.Time
}

// Issuer は port.AgentCredentialIssuer の本物の実装。
type Issuer struct {
	validity time.Duration
	now      func() time.Time
}

var _ port.AgentCredentialIssuer = (*Issuer)(nil)

// New は cfg の Issuer を返す。
func New(cfg Config) *Issuer {
	i := &Issuer{validity: cfg.Validity, now: cfg.Now}
	if i.validity <= 0 {
		i.validity = DefaultValidity
	}
	if i.now == nil {
		i.now = time.Now
	}
	return i
}

// Issue は port.AgentCredentialIssuer.Issue。
func (i *Issuer) Issue(_ context.Context, def domain.RuntimeDefinition) (map[string]domain.AgentCredentials, error) {
	if err := def.Validate(); err != nil {
		return nil, fmt.Errorf("agent credentials: %w", err)
	}
	now := i.now()
	ca, caKey, caPEM, err := i.newCA(def.Name, now)
	if err != nil {
		return nil, err
	}
	out := map[string]domain.AgentCredentials{}
	for _, b := range def.Placement {
		cert, key, err := i.newLeaf(ca, caKey, b.Name, []string{b.Name}, x509.ExtKeyUsageServerAuth, now)
		if err != nil {
			return nil, fmt.Errorf("agent credentials for box %q: %w", b.Name, err)
		}
		c := domain.AgentCredentials{CA: caPEM, Cert: cert, Key: key}
		if b.Holds(domain.Workload{Kind: domain.WorkloadBackend}) {
			c.ClientCert, c.ClientKey, err = i.newLeaf(ca, caKey, domain.BackendClientName, nil, x509.ExtKeyUsageClientAuth, now)
			if err != nil {
				return nil, fmt.Errorf("backend client credentials: %w", err)
			}
		}
		out[b.Name] = c
	}
	return out, nil
}

func (i *Issuer) newCA(name string, now time.Time) (*x509.Certificate, *ecdsa.PrivateKey, []byte, error) {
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
		NotAfter:              now.Add(i.validity),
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

func (i *Issuer) newLeaf(ca *x509.Certificate, caKey *ecdsa.PrivateKey, cn string, dns []string, usage x509.ExtKeyUsage, now time.Time) (certPEM, keyPEM []byte, err error) {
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
		NotAfter:     now.Add(i.validity),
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
