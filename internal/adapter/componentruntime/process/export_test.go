package process

import (
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// SetIssuerClock は、テストで X509Issuer の時計を差し替える。
func SetIssuerClock(i *X509Issuer, now func() time.Time) { i.now = now }

// ExpandDefinition は、cfg の Runtime が def を起動するときの引数と、書き出させる証明書の要求を返す。
func ExpandDefinition(cfg Config, def domain.ComponentDefinition) ([]string, []domain.CertificateRequest, error) {
	r := &Runtime{cfg: cfg}
	lookup := r.placeholders(def.Name)
	args, err := expandArgs(def.Args, lookup)
	if err != nil {
		return nil, nil, err
	}
	reqs, err := expandRequests(def.Certificates, lookup)
	return args, reqs, err
}
