package process

import "github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"

// ExpandDefinition は、cfg の Runtime が def を起動するときの引数（ビルドのときの設定値を除く）と、書き出させる
// 証明書の要求を返す。起動と同じ launchArgs を使う。
func ExpandDefinition(cfg Config, def domain.ComponentDefinition) ([]string, []domain.CertificateRequest, error) {
	r := &Runtime{cfg: cfg}
	return launchArgs(def, domain.ArgChanges{}, domain.Settings{}, r.placeholders(def.Name))
}

// UnfinishedError は unfinishedError。
var UnfinishedError = unfinishedError
