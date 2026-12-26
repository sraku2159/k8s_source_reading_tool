// Package fake は port.AgentCredentialIssuer のフェイク実装。証明書は本物の実装（x509）で作り、渡された定義を覚え、失敗させることもできる。
// 証明書を作るのは標準ライブラリだけで速いので、フェイク実装でも本物の証明書を返し、mTLS の往復をテストで確かめられるようにする。
package fake

import (
	"context"
	"slices"
	"sync"

	agentx509 "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agentcredentialissuer/x509"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Issuer は port.AgentCredentialIssuer のフェイク実装。
type Issuer struct {
	real *agentx509.Issuer

	mu     sync.Mutex
	issued []string
	err    error
}

var _ port.AgentCredentialIssuer = (*Issuer)(nil)

// New は Issuer を返す。
func New() *Issuer { return &Issuer{real: agentx509.New(agentx509.Config{})} }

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
func (i *Issuer) Issue(ctx context.Context, def domain.RuntimeDefinition) (map[string]domain.AgentCredentials, error) {
	i.mu.Lock()
	err := i.err
	i.issued = append(i.issued, def.Name)
	i.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return i.real.Issue(ctx, def)
}
