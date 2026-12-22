package gopls

import (
	"fmt"
	"io/fs"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// FactKinds は、読ませ方の候補の条件に書ける事実のうち、gopls の定義だけが使う種類を返す。値は Definition.Fact で読む。
func FactKinds() []domain.FactKind { return []domain.FactKind{factLinks, factImportPath} }

// Fact は、読ませ方の候補の条件に書ける事実 key の値を、作業ツリー tree から読む。なければ ok を false にする。
func (d Definition) Fact(tree fs.FS, key domain.FactKey) (value string, ok bool, err error) {
	return d.facts(tree)(key)
}

// FeatureCandidates は、使える機能の一覧に出す、定義を読む方法の候補を返す。参照先を開くときと同じ表（Readings）から作る。
func (d Definition) FeatureCandidates() []domain.Candidate[domain.FeatureUse] {
	out := make([]domain.Candidate[domain.FeatureUse], len(d.Readings))
	for i, r := range d.Readings {
		out[i] = domain.Candidate[domain.FeatureUse]{ID: r.ID, When: r.When, Value: domain.FeatureUse{Description: r.Value.description()}}
	}
	return out
}

func (r Reading) description() string {
	switch r.Mode {
	case ModeModule:
		return "gopls のモジュールモードで、参照先をそのまま開きます。"
	case ModeGOPATH:
		return "gopls の GOPATH モードで開きます（go.mod と vendor/ の形が古い参照先のため）。"
	case ModeGOPATHVendor:
		return fmt.Sprintf("gopls の GOPATH モードで、%s を GOPATH の src にして開きます。", r.VendorDir)
	default:
		return string(r.Mode)
	}
}
