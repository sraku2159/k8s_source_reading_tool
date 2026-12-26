// Package x509 は port.KubernetesCredentialSource の本物の実装（docs/decisions/0014-cluster-ca-across-boxes.md の
// 案A）。Mac の作業用のディレクトリに、構成ごとの Kubernetes の認証局と、複数のコンポーネントが同じものを使う証明書と鍵
// （サービスアカウントの鍵）を作り、新しいうちは使い回す。作るのはコンテナの中と同じ x509issuer なので、コンテナの中の
// x509issuer は置かれた認証局をそのまま使い、各コンポーネントの証明書だけを自分で作る。
package x509

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/x509issuer"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Name は、この実装の登録の名前。
const Name = "x509"

// caName は、認証局の証明書と鍵のファイルの名前（.crt と .key を付ける）。x509issuer と同じ。
const caName = "ca"

// Issuer は、認証局と、component の求める証明書 reqs を dir に書き出す。
type Issuer interface {
	Issue(ctx context.Context, component domain.ComponentName, reqs []domain.CertificateRequest, dir string) error
}

// Config は Source の設定。
type Config struct {
	// Dir は、構成ごとの認証局と鍵を置くディレクトリ（絶対パス）。構成の名前のディレクトリをこの下に作る。
	Dir string
	// Catalog は、コンポーネントの定義（証明書の要求）を引く。
	Catalog port.ComponentCatalog
	// Issuer は、認証局と証明書を作るもの。nil なら x509issuer のデフォルト。
	Issuer Issuer
}

// Source は port.KubernetesCredentialSource の本物の実装。
type Source struct {
	dir     string
	catalog port.ComponentCatalog
	issuer  Issuer
}

var _ port.KubernetesCredentialSource = (*Source)(nil)

// New は cfg の Source を返す。
func New(cfg Config) (*Source, error) {
	if !filepath.IsAbs(cfg.Dir) {
		return nil, fmt.Errorf("kubernetes credentials: dir %q is not absolute: %w", cfg.Dir, domain.ErrInvalidPath)
	}
	if cfg.Catalog == nil {
		return nil, fmt.Errorf("kubernetes credentials: no component catalog: %w", domain.ErrInvalidArgument)
	}
	issuer := cfg.Issuer
	if issuer == nil {
		var err error
		if issuer, err = x509issuer.New(x509issuer.Config{}); err != nil {
			return nil, fmt.Errorf("kubernetes credentials: %w", err)
		}
	}
	return &Source{dir: cfg.Dir, catalog: cfg.Catalog, issuer: issuer}, nil
}

// Files は port.KubernetesCredentialSource.Files。認証局の証明書と鍵と、構成のコンポーネントのうち2つ以上が
// 要求する証明書と鍵を返す。クライアントの kubeconfig は返さない（コンテナの中で、置かれた認証局から作る）。
func (s *Source) Files(ctx context.Context, def domain.RuntimeDefinition) (map[string][]byte, error) {
	if err := def.Validate(); err != nil {
		return nil, fmt.Errorf("kubernetes credentials: %w", err)
	}
	shared, err := s.sharedRequests(ctx, def)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(s.dir, def.Name)
	if err := s.issuer.Issue(ctx, "kubernetes", shared, dir); err != nil {
		return nil, fmt.Errorf("kubernetes credentials: %w", err)
	}
	names := append([]string{caName}, requestNames(shared)...)
	files := make(map[string][]byte, 2*len(names))
	for _, n := range names {
		for _, ext := range []string{".crt", ".key"} {
			b, err := os.ReadFile(filepath.Join(dir, n+ext))
			if err != nil {
				return nil, fmt.Errorf("kubernetes credentials: %w", err)
			}
			files[n+ext] = b
		}
	}
	return files, nil
}

// sharedRequests は、構成のコンポーネントのうち2つ以上が同じ名前で要求する証明書を、名前の順に返す。同じ名前で
// 違う中身を要求するものや、コンテナごとに変わる置き換え（{{...}}）を含むものは、どのコンテナでも同じものにできないので受け付けない。
func (s *Source) sharedRequests(ctx context.Context, def domain.RuntimeDefinition) ([]domain.CertificateRequest, error) {
	byName := map[string]domain.CertificateRequest{}
	users := map[string]int{}
	for _, name := range slices.Sorted(maps.Keys(def.Topology.Replicas)) {
		d, err := s.catalog.Get(ctx, name)
		if err != nil {
			return nil, fmt.Errorf("kubernetes credentials: component %q: %w", name, err)
		}
		for _, req := range d.Certificates {
			if prev, ok := byName[req.Name]; ok && !reflect.DeepEqual(prev, req) {
				return nil, fmt.Errorf("kubernetes credentials: certificate %q differs between components: %w", req.Name, domain.ErrInvalidArgument)
			}
			byName[req.Name] = req
			users[req.Name]++
		}
	}
	var shared []domain.CertificateRequest
	for name, req := range byName {
		if users[name] < 2 {
			continue
		}
		if hasPlaceholder(req) {
			return nil, fmt.Errorf("kubernetes credentials: shared certificate %q depends on the box: %w", name, domain.ErrInvalidArgument)
		}
		shared = append(shared, req)
	}
	slices.SortFunc(shared, func(a, b domain.CertificateRequest) int { return cmp.Compare(a.Name, b.Name) })
	return shared, nil
}

func hasPlaceholder(req domain.CertificateRequest) bool {
	fields := append([]string{req.CommonName}, req.Organizations...)
	fields = append(fields, req.DNSNames...)
	fields = append(fields, req.IPAddresses...)
	return slices.ContainsFunc(fields, func(f string) bool { return strings.Contains(f, "{{") })
}

func requestNames(reqs []domain.CertificateRequest) []string {
	names := make([]string, len(reqs))
	for i, r := range reqs {
		names[i] = r.Name
	}
	return names
}
