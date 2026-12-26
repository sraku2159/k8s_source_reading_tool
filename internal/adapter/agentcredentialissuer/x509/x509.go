// Package x509 は port.AgentCredentialIssuer の本物の実装。crypto/x509 で、構成ごとの認証局と、各コンテナのエージェントの
// サーバーの証明書、バックエンドのクライアントの証明書を作る（docs/decisions/0010-agent-api.md の「決めたこと」の2）。
//
// Config.Dir があれば、作った認証局と証明書と鍵を、その下の構成の名前のディレクトリに権限 0600 のファイルで置き、
// 次の呼び出しで使い回す。期限まで Config.Renew より短いもの、壊れたもの、定義と合わないものだけを作り直す。
// 同じ構成で2回 `up` してもコンテナに渡す証明書が変わらないので、動いているコンテナを起動し直さずに済む（Issue #443）。
// Config.Dir がなければ、呼ぶたびにメモリの中だけで作り、どこにも書かない（テストとフェイク実装のため）。
package x509

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/atomicfile"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は、この実装の登録の名前。
const Name = "x509"

const (
	// DefaultValidity は Config.Validity のデフォルト。
	DefaultValidity = 365 * 24 * time.Hour
	// DefaultRenew は Config.Renew のデフォルト。期限までこれより短くなったら作り直す。
	DefaultRenew = 30 * 24 * time.Hour
	// clockSkew だけ NotBefore を前にずらす（コンテナと Mac の時計のずれ）。
	clockSkew = time.Hour
)

// ファイルの名前（.crt と .key を付ける）。コンテナの名前と重ならないように、コンテナの証明書には前に box- を付ける。
const (
	caFile     = "ca"
	boxPrefix  = "box-"
	clientFile = "client-" + domain.BackendClientName
)

// Config は Issuer の設定。
type Config struct {
	// Dir は、構成ごとの認証局と証明書と鍵を置くディレクトリ（絶対パス）。構成の名前のディレクトリをこの下に作る。
	// 空なら、どこにも置かず、呼ぶたびに作る。
	Dir string
	// Validity は証明書の有効な長さ。0 なら DefaultValidity。
	Validity time.Duration
	// Renew は、置いてあるものを作り直す、期限までの残りの長さ。0 なら DefaultRenew。
	Renew time.Duration
	// Now は時刻。nil なら time.Now。
	Now func() time.Time
}

// Issuer は port.AgentCredentialIssuer の本物の実装。
type Issuer struct {
	dir      string
	validity time.Duration
	renew    time.Duration
	now      func() time.Time
}

var _ port.AgentCredentialIssuer = (*Issuer)(nil)

// New は cfg の Issuer を返す。Dir が絶対パスでなければ、Issue が domain.ErrInvalidPath を返す。
func New(cfg Config) *Issuer {
	i := &Issuer{dir: cfg.Dir, validity: cfg.Validity, renew: cfg.Renew, now: cfg.Now}
	if i.validity <= 0 {
		i.validity = DefaultValidity
	}
	if i.renew <= 0 {
		i.renew = DefaultRenew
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
	st, err := i.store(def.Name)
	if err != nil {
		return nil, err
	}
	now := i.now()
	ca, err := i.ensureCA(st, def.Name, now)
	if err != nil {
		return nil, fmt.Errorf("agent credentials: CA: %w", err)
	}
	out := map[string]domain.AgentCredentials{}
	for _, b := range def.Placement {
		server, err := i.ensureLeaf(st, ca, boxPrefix+b.Name, leafSpec{cn: b.Name, dns: []string{b.Name}, usage: x509.ExtKeyUsageServerAuth}, now)
		if err != nil {
			return nil, fmt.Errorf("agent credentials for box %q: %w", b.Name, err)
		}
		c := domain.AgentCredentials{CA: ca.certPEM, Cert: server.certPEM, Key: server.keyPEM}
		if b.Holds(domain.Workload{Kind: domain.WorkloadBackend}) {
			client, err := i.ensureLeaf(st, ca, clientFile, leafSpec{cn: domain.BackendClientName, usage: x509.ExtKeyUsageClientAuth}, now)
			if err != nil {
				return nil, fmt.Errorf("backend client credentials: %w", err)
			}
			c.ClientCert, c.ClientKey = client.certPEM, client.keyPEM
		}
		out[b.Name] = c
	}
	return out, nil
}

// store は、構成 name のディレクトリを返す。Dir がなければ、何も読まず何も書かないディレクトリ。
func (i *Issuer) store(name string) (store, error) {
	if i.dir == "" {
		return store{}, nil
	}
	if !filepath.IsAbs(i.dir) {
		return store{}, fmt.Errorf("agent credentials: dir %q is not absolute: %w", i.dir, domain.ErrInvalidPath)
	}
	dir := filepath.Join(i.dir, name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return store{}, fmt.Errorf("agent credentials: %w", err)
	}
	return store{dir: dir}, nil
}

// keyPair は、証明書と鍵（PEM と、読んだもの）。
type keyPair struct {
	cert            *x509.Certificate
	key             *ecdsa.PrivateKey
	certPEM, keyPEM []byte
}

// leafSpec は、コンテナやバックエンドの証明書に求める中身。
type leafSpec struct {
	cn    string
	dns   []string
	usage x509.ExtKeyUsage
}

func (s leafSpec) matches(c *x509.Certificate) bool {
	return c.Subject.CommonName == s.cn && slices.Equal(c.DNSNames, s.dns) && slices.Equal(c.ExtKeyUsage, []x509.ExtKeyUsage{s.usage})
}

// ensureCA は、置いてある認証局が使えればそれを、なければ新しく作って置いたものを返す。
func (i *Issuer) ensureCA(st store, name string, now time.Time) (keyPair, error) {
	if kp, err := st.load(caFile); err == nil && kp.cert.IsCA && i.fresh(kp.cert, now) {
		return kp, nil
	}
	tmpl := &x509.Certificate{
		Subject:               pkix.Name{CommonName: "kaidoku-dev agent CA (" + name + ")"},
		NotBefore:             now.Add(-clockSkew),
		NotAfter:              now.Add(i.validity),
		IsCA:                  true,
		BasicConstraintsValid: true,
		MaxPathLenZero:        true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	kp, err := create(tmpl, nil)
	if err != nil {
		return keyPair{}, err
	}
	return kp, st.save(caFile, kp)
}

// ensureLeaf は、置いてある証明書が ca の発行したもので、spec と合い、期限まで余裕があればそれを、そうでなければ
// 新しく作って置いたものを返す。期限は ca の期限を越えないようにする（認証局と一緒に作り直すため）。
func (i *Issuer) ensureLeaf(st store, ca keyPair, file string, spec leafSpec, now time.Time) (keyPair, error) {
	if kp, err := st.load(file); err == nil && kp.cert.CheckSignatureFrom(ca.cert) == nil && spec.matches(kp.cert) && i.fresh(kp.cert, now) {
		return kp, nil
	}
	tmpl := &x509.Certificate{
		Subject:     pkix.Name{CommonName: spec.cn},
		DNSNames:    spec.dns,
		NotBefore:   now.Add(-clockSkew),
		NotAfter:    minTime(now.Add(i.validity), ca.cert.NotAfter),
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{spec.usage},
	}
	kp, err := create(tmpl, &ca)
	if err != nil {
		return keyPair{}, err
	}
	return kp, st.save(file, kp)
}

// fresh は、c がいま有効で、期限まで renew より長く残っているかを返す。
func (i *Issuer) fresh(c *x509.Certificate, now time.Time) bool {
	return !now.Before(c.NotBefore) && now.Add(i.renew).Before(c.NotAfter)
}

// create は、新しい鍵で tmpl の証明書を作る。parent が nil なら自己署名（認証局）にする。
func create(tmpl *x509.Certificate, parent *keyPair) (keyPair, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return keyPair{}, err
	}
	if tmpl.SerialNumber, err = serialNumber(); err != nil {
		return keyPair{}, err
	}
	issuer, signer := tmpl, key
	if parent != nil {
		issuer, signer = parent.cert, parent.key
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, issuer, &key.PublicKey, signer)
	if err != nil {
		return keyPair{}, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return keyPair{}, err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return keyPair{}, err
	}
	return keyPair{
		cert:    cert,
		key:     key,
		certPEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		keyPEM:  pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}),
	}, nil
}

func serialNumber() (*big.Int, error) {
	return rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// store は、証明書と鍵のファイルのディレクトリ。dir が空なら、何も読まず（load はいつも失敗する）、何も書かない。
type store struct{ dir string }

var errNoStore = errors.New("no directory")

// load は name の証明書と鍵を読む。読めない、形が違う、鍵と証明書が合わないときはエラーを返す（作り直す）。
func (s store) load(name string) (keyPair, error) {
	if s.dir == "" {
		return keyPair{}, errNoStore
	}
	certPEM, err := os.ReadFile(filepath.Join(s.dir, name+".crt"))
	if err != nil {
		return keyPair{}, err
	}
	keyPEM, err := os.ReadFile(filepath.Join(s.dir, name+".key"))
	if err != nil {
		return keyPair{}, err
	}
	cert, err := parseCert(certPEM)
	if err != nil {
		return keyPair{}, err
	}
	key, err := parseKey(keyPEM)
	if err != nil {
		return keyPair{}, err
	}
	if !key.PublicKey.Equal(cert.PublicKey) {
		return keyPair{}, errors.New("the key does not match the certificate")
	}
	return keyPair{cert: cert, key: key, certPEM: certPEM, keyPEM: keyPEM}, nil
}

// save は kp を name のファイルに、権限 0600 で置き換える。
func (s store) save(name string, kp keyPair) error {
	if s.dir == "" {
		return nil
	}
	if err := atomicfile.Write(filepath.Join(s.dir, name+".key"), kp.keyPEM); err != nil {
		return err
	}
	return atomicfile.Write(filepath.Join(s.dir, name+".crt"), kp.certPEM)
}

func parseCert(data []byte) (*x509.Certificate, error) {
	b, rest := pem.Decode(data)
	if b == nil || b.Type != "CERTIFICATE" || len(bytes.TrimSpace(rest)) != 0 {
		return nil, errors.New("not one PEM certificate")
	}
	return x509.ParseCertificate(b.Bytes)
}

func parseKey(data []byte) (*ecdsa.PrivateKey, error) {
	b, rest := pem.Decode(data)
	if b == nil || b.Type != "PRIVATE KEY" || len(bytes.TrimSpace(rest)) != 0 {
		return nil, errors.New("not one PEM private key")
	}
	k, err := x509.ParsePKCS8PrivateKey(b.Bytes)
	if err != nil {
		return nil, err
	}
	key, ok := k.(*ecdsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("private key is %T, want ECDSA", k)
	}
	return key, nil
}
