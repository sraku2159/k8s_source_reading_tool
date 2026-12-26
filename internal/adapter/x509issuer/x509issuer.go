// Package x509issuer は、crypto/x509 で、コンポーネントの証明書と鍵と kubeconfig を作る（docs/decisions/0001-tech-stack.md の
// 「決めたこと」の7）。鍵はすべて ECDSA P-256。渡されたディレクトリ（0700）に次のファイルを書く。ファイルはすべて 0600 にする。
//
//	ca.crt, ca.key                 自己署名の CA（10年。残りが1年を切ったら作り直す）
//	<Name>.crt, <Name>.key         定義の Certificates の1つずつ（CA が署名する。1年。残りが30日を切ったら作り直す）
//	<Name>.kubeconfig              Usage が client の証明書だけ
//
// <Name> は domain.CertificateRequest.Name で、英数字、'.'、'_'、'-' だけを使い、"ca" は使えない。
//
// Usage が server の証明書の ExtKeyUsage は ServerAuth、client は ClientAuth で、KeyUsage は
// DigitalSignature。Kubernetes のクライアントの証明書では、CommonName がユーザー名、Organizations がグループになる。
//
// Issue は、手元の証明書が今の CA の署名で、CommonName、Organizations、DNSNames、IPAddresses、Usage が要求と
// 同じで、期限が近くなければ書き直さない。CA を作り直すと、ほかの証明書と kubeconfig は、次にそれを頼む
// Issue で作り直される。
//
// kubeconfig の形は Kubernetes の hack/lib/util.sh の write_client_kubeconfig に合わせる。クラスタ、ユーザー、
// コンテキストを1つずつ持ち、クラスタとコンテキストの名前は kaidoku-dev、ユーザーの名前は <Name>。
// クラスタの certificate-authority-data に ca.crt の中身を埋め込み、ユーザーの client-certificate と
// client-key は <Name>.crt と <Name>.key の絶対パスで指す。server は Config.APIServerURL で
// 渡し、空なら DefaultAPIServerURL（https://localhost:6443。local-up-cluster.sh のデフォルト）にする。
package x509issuer

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/atomicfile"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

const (
	// DefaultAPIServerURL は、Config.APIServerURL のデフォルト。hack/local-up-cluster.sh のデフォルト
	// （API_HOST=localhost、API_SECURE_PORT=6443）に合わせる。
	DefaultAPIServerURL = "https://localhost:6443"

	caCertFile = "ca.crt"
	caKeyFile  = "ca.key"
	// kubeconfigCluster は、kubeconfig のクラスタとコンテキストの名前。
	kubeconfigCluster = "kaidoku-dev"

	caValidity   = 10 * 365 * 24 * time.Hour
	caRenew      = 365 * 24 * time.Hour
	certValidity = 365 * 24 * time.Hour
	certRenew    = 30 * 24 * time.Hour
	// clockSkew だけ NotBefore を前にずらす。
	clockSkew = time.Hour
)

// certName は、証明書の名前に使える形。ファイルの名前にするので、パスの区切りを含めない。
var certName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// Config は Issuer の設定。
type Config struct {
	// APIServerURL は、クライアントの証明書の kubeconfig に書く server。https の絶対 URL。
	// 空なら DefaultAPIServerURL。
	APIServerURL string
}

// Issuer は、CA と証明書と kubeconfig を書き出す。1つの値を、同じディレクトリを使うすべてのコンポーネントで共有する。
type Issuer struct {
	server string
	now    func() time.Time
	// mu は、同時に起動するコンポーネントが同じ CA を作り合わないように、Issue を1つずつにする。
	mu sync.Mutex
}

// New は、cfg の Issuer を返す。
func New(cfg Config) (*Issuer, error) {
	server := cfg.APIServerURL
	if server == "" {
		server = DefaultAPIServerURL
	}
	if u, err := url.Parse(server); err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, fmt.Errorf("x509 issuer: api server URL %q must be an absolute https URL: %w", server, domain.ErrInvalidArgument)
	}
	return &Issuer{server: server, now: time.Now}, nil
}

// Issue は、component の求める証明書 reqs を dir に書き出す。CA と、reqs のうち手元にないか内容の違う証明書だけを書き出す。
func (i *Issuer) Issue(ctx context.Context, component domain.ComponentName, reqs []domain.CertificateRequest, dir string) error {
	if err := validateRequests(reqs); err != nil {
		return fmt.Errorf("x509 issuer: %q: %w", component, err)
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("x509 issuer: %w", err)
	}
	ca, err := i.ensureCA(dir)
	if err != nil {
		return fmt.Errorf("x509 issuer: CA: %w", err)
	}
	for _, req := range reqs {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := i.ensureCert(dir, ca, req); err != nil {
			return fmt.Errorf("x509 issuer: certificate %q of %q: %w", req.Name, component, err)
		}
		if req.Usage == domain.CertificateClient {
			if err := i.ensureKubeconfig(dir, ca, req.Name); err != nil {
				return fmt.Errorf("x509 issuer: kubeconfig %q of %q: %w", req.Name, component, err)
			}
		}
	}
	return nil
}

// RootCAs は、dir の CA を信頼する証明書のプールを返す。CA がまだなければ os.ErrNotExist を包んだエラーを返す。
func (i *Issuer) RootCAs(dir string) (*x509.CertPool, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	b, err := os.ReadFile(filepath.Join(dir, caCertFile))
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(b) {
		return nil, fmt.Errorf("x509 issuer: no certificate in %s", filepath.Join(dir, caCertFile))
	}
	return pool, nil
}

func validateRequests(reqs []domain.CertificateRequest) error {
	seen := map[string]bool{}
	for _, r := range reqs {
		if !certName.MatchString(r.Name) || r.Name == "ca" {
			return fmt.Errorf("certificate name %q must match %s and must not be \"ca\": %w", r.Name, certName, domain.ErrInvalidArgument)
		}
		if seen[r.Name] {
			return fmt.Errorf("certificate %q is requested twice: %w", r.Name, domain.ErrInvalidArgument)
		}
		seen[r.Name] = true
		if r.Usage != domain.CertificateServer && r.Usage != domain.CertificateClient {
			return fmt.Errorf("certificate %q has unknown usage %q: %w", r.Name, r.Usage, domain.ErrInvalidArgument)
		}
		if _, err := parseIPs(r.IPAddresses); err != nil {
			return fmt.Errorf("certificate %q: %w", r.Name, err)
		}
	}
	return nil
}

func parseIPs(raw []string) ([]net.IP, error) {
	ips := make([]net.IP, 0, len(raw))
	for _, s := range raw {
		ip := net.ParseIP(s)
		if ip == nil {
			return nil, fmt.Errorf("invalid IP address %q: %w", s, domain.ErrInvalidArgument)
		}
		ips = append(ips, ip)
	}
	return ips, nil
}

type keyPair struct {
	cert    *x509.Certificate
	certPEM []byte
	key     *ecdsa.PrivateKey
}

// ensureCA は、dir の CA を読む。ないか、壊れているか、期限が近ければ作り直す。
func (i *Issuer) ensureCA(dir string) (keyPair, error) {
	now := i.now()
	if kp, err := loadKeyPair(dir, "ca"); err == nil && kp.cert.IsCA && fresh(kp.cert, now, caRenew) &&
		kp.cert.CheckSignatureFrom(kp.cert) == nil {
		return kp, nil
	}
	tmpl := &x509.Certificate{
		Subject:               pkix.Name{CommonName: "kaidoku-dev-ca"},
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        true,
	}
	return i.create(dir, "ca", tmpl, nil, caValidity)
}

// ensureCert は、req の証明書と鍵が dir にあり、ca が署名し、内容が req と同じで、期限が近くなければ何もしない。
// そうでなければ作り直す。
func (i *Issuer) ensureCert(dir string, ca keyPair, req domain.CertificateRequest) error {
	ips, _ := parseIPs(req.IPAddresses) // validateRequests で確かめた。
	usage := x509.ExtKeyUsageServerAuth
	if req.Usage == domain.CertificateClient {
		usage = x509.ExtKeyUsageClientAuth
	}
	if kp, err := loadKeyPair(dir, req.Name); err == nil && fresh(kp.cert, i.now(), certRenew) &&
		kp.cert.CheckSignatureFrom(ca.cert) == nil && matches(kp.cert, req, ips, usage) {
		return nil
	}
	tmpl := &x509.Certificate{
		Subject:     pkix.Name{CommonName: req.CommonName, Organization: slices.Clone(req.Organizations)},
		DNSNames:    slices.Clone(req.DNSNames),
		IPAddresses: ips,
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{usage},
	}
	_, err := i.create(dir, req.Name, tmpl, &ca, certValidity)
	return err
}

func fresh(c *x509.Certificate, now time.Time, renew time.Duration) bool {
	return !now.Before(c.NotBefore) && now.Add(renew).Before(c.NotAfter)
}

// matches は、c の内容が req と同じかを返す。
func matches(c *x509.Certificate, req domain.CertificateRequest, ips []net.IP, usage x509.ExtKeyUsage) bool {
	return !c.IsCA && c.Subject.CommonName == req.CommonName &&
		slices.Equal(c.Subject.Organization, req.Organizations) &&
		slices.Equal(c.DNSNames, req.DNSNames) &&
		slices.EqualFunc(c.IPAddresses, ips, net.IP.Equal) &&
		slices.Equal(c.ExtKeyUsage, []x509.ExtKeyUsage{usage})
}

// create は、新しい鍵で tmpl の証明書を作り、parent（nil なら自己署名）で署名して、<name>.key と <name>.crt に書く。
func (i *Issuer) create(dir, name string, tmpl *x509.Certificate, parent *keyPair, validity time.Duration) (keyPair, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return keyPair{}, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return keyPair{}, err
	}
	now := i.now()
	tmpl.SerialNumber = serial
	tmpl.NotBefore = now.Add(-clockSkew)
	tmpl.NotAfter = now.Add(validity)
	issuer, signer := tmpl, crypto.Signer(key)
	if parent != nil {
		issuer, signer = parent.cert, parent.key
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, issuer, key.Public(), signer)
	if err != nil {
		return keyPair{}, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return keyPair{}, err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return keyPair{}, err
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	// 鍵を先に書く。証明書を書く前に止まっても、次の Issue で鍵と証明書が合わないので作り直す。
	if err := atomicfile.Write(filepath.Join(dir, name+".key"), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})); err != nil {
		return keyPair{}, err
	}
	if err := atomicfile.Write(filepath.Join(dir, name+".crt"), certPEM); err != nil {
		return keyPair{}, err
	}
	return keyPair{cert: cert, certPEM: certPEM, key: key}, nil
}

// loadKeyPair は <name>.crt と <name>.key を読み、鍵が証明書と合うかを確かめる。
func loadKeyPair(dir, name string) (keyPair, error) {
	certPEM, err := os.ReadFile(filepath.Join(dir, name+".crt"))
	if err != nil {
		return keyPair{}, err
	}
	keyPEM, err := os.ReadFile(filepath.Join(dir, name+".key"))
	if err != nil {
		return keyPair{}, err
	}
	cb, _ := pem.Decode(certPEM)
	kb, _ := pem.Decode(keyPEM)
	if cb == nil || cb.Type != "CERTIFICATE" || kb == nil || kb.Type != "EC PRIVATE KEY" {
		return keyPair{}, errors.New("not a PEM certificate and EC private key")
	}
	cert, err := x509.ParseCertificate(cb.Bytes)
	if err != nil {
		return keyPair{}, err
	}
	key, err := x509.ParseECPrivateKey(kb.Bytes)
	if err != nil {
		return keyPair{}, err
	}
	if pub, ok := cert.PublicKey.(*ecdsa.PublicKey); !ok || !pub.Equal(key.Public()) {
		return keyPair{}, errors.New("the key does not match the certificate")
	}
	return keyPair{cert: cert, certPEM: certPEM, key: key}, nil
}

// ensureKubeconfig は、クライアントの証明書 name の kubeconfig を <name>.kubeconfig に書く。中身が同じなら書かない。
// 形は Kubernetes の hack/lib/util.sh の write_client_kubeconfig に合わせ、CA は中身を埋め込み、
// クライアントの証明書と鍵はファイルの絶対パスで指す。
func (i *Issuer) ensureKubeconfig(dir string, ca keyPair, name string) error {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	q := func(s string) string {
		// JSON の文字列は YAML の二重引用符のスカラーとしても読める。
		b, _ := json.Marshal(s)
		return string(b)
	}
	content := fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- name: %[1]s
  cluster:
    server: %[2]s
    certificate-authority-data: %[3]s
users:
- name: %[4]s
  user:
    client-certificate: %[5]s
    client-key: %[6]s
contexts:
- name: %[1]s
  context:
    cluster: %[1]s
    user: %[4]s
current-context: %[1]s
`, q(kubeconfigCluster), q(i.server), q(base64.StdEncoding.EncodeToString(ca.certPEM)), q(name),
		q(filepath.Join(abs, name+".crt")), q(filepath.Join(abs, name+".key")))
	path := filepath.Join(dir, name+".kubeconfig")
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, []byte(content)) {
		return nil
	}
	return atomicfile.Write(path, []byte(content))
}
