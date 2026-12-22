package source

import (
	_ "embed"
	"fmt"
	"slices"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/catalogpb"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	catalogv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/catalog/v1"
)

// layoutsYAML は、組み込みの置き場所の定義（api/catalog/v1/featuregate.proto の FeatureGateCatalog を YAML で書いたもの）。
//
//go:embed layouts.yaml
var layoutsYAML []byte

// Layout は、1種類の参照先（リポジトリ）で feature gate を定義したファイルの置き場所。
type Layout struct {
	// Name は置き場所の名前。
	Name string
	// Conditions は、参照先がこの置き場所かを決める条件。事実は filePrefix のもの、比べ方は present か absent だけ。
	Conditions []domain.Condition
	// Files は、feature gate の定義を読むファイル。前にあるファイルの定義を優先する。参照先にないファイルは飛ばす。
	Files []string
}

// filePrefix は、参照先にファイルがあるかを表す事実の名前の頭。うしろに参照先の直下からの相対パスを付ける。
const filePrefix = "file:"

// Layouts は、組み込みの置き場所（layouts.yaml）を返す。呼ぶたびに新しい値を返す。組み込みの定義が読めないのは
// プログラムの誤りなので（テストで確かめる）、そのときは panic する。
func Layouts() []Layout {
	ls, err := LoadLayouts(layoutsYAML)
	if err != nil {
		panic(fmt.Sprintf("built-in feature gate layouts (layouts.yaml): %v", err))
	}
	return ls
}

// LoadLayouts は、FeatureGateCatalog を YAML か JSON（protojson）で書いたファイルの中身を、置き場所に直す。知らない項目は
// 誤りにする。置き場所の集まりの確かめ（名前、条件、パス）は New がする。
func LoadLayouts(b []byte) ([]Layout, error) {
	var c catalogv1.FeatureGateCatalog
	if err := catalogpb.UnmarshalYAML(b, &c); err != nil {
		return nil, fmt.Errorf("feature gate layouts: %w", err)
	}
	out := make([]Layout, len(c.GetLayouts()))
	for i, p := range c.GetLayouts() {
		conds, err := catalogpb.Conditions(p.GetConditions())
		if err != nil {
			return nil, fmt.Errorf("feature gate layouts[%d] %q: %w", i, p.GetName(), err)
		}
		out[i] = Layout{Name: p.GetName(), Conditions: conds, Files: slices.Clone(p.GetFiles())}
	}
	return out, nil
}

// candidates は、layouts を確かめて、書いた順の候補にする。
func candidates(layouts []Layout) ([]domain.Candidate[Layout], error) {
	out := make([]domain.Candidate[Layout], len(layouts))
	for i, l := range layouts {
		if err := l.validate(); err != nil {
			return nil, fmt.Errorf("layouts[%d] %q: %w", i, l.Name, err)
		}
		out[i] = domain.Candidate[Layout]{ID: l.Name, When: l.Conditions, Value: l}
	}
	if err := domain.ValidateCandidates(out); err != nil {
		return nil, err
	}
	return out, nil
}

func (l Layout) validate() error {
	// 条件がないと、どの参照先にも当てはまり、うしろの置き場所を使えなくなる。
	if len(l.Conditions) == 0 || len(l.Files) == 0 {
		return fmt.Errorf("conditions and files are required: %w", domain.ErrInvalidArgument)
	}
	for _, c := range l.Conditions {
		path, ok := strings.CutPrefix(string(c.Fact), filePrefix)
		if !ok || (c.Op != domain.OpPresent && c.Op != domain.OpAbsent) {
			return fmt.Errorf("condition %s: only present and absent of %s<path> can be used: %w", c, filePrefix, domain.ErrInvalidArgument)
		}
		if err := checkPath(path); err != nil {
			return err
		}
	}
	for _, f := range l.Files {
		if err := checkPath(f); err != nil {
			return err
		}
	}
	return nil
}

// checkPath は、p が参照先の中を指す、正規化した相対パスかを確かめる。
func checkPath(p string) error {
	c, err := domain.CleanRepoPath(p)
	if err != nil {
		return err
	}
	if c != p {
		return fmt.Errorf("path %q is not clean (want %q): %w", p, c, domain.ErrInvalidPath)
	}
	return nil
}
