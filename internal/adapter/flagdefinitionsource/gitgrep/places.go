package gitgrep

import (
	_ "embed"
	"fmt"
	"slices"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/catalogpb"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/sourcefacts"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	catalogv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/catalog/v1"
)

// placesYAML は、組み込みの順（api/catalog/v1/flagdefinition.proto の FlagDefinitionPlaces を YAML で書いたもの）。
//
//go:embed places.yaml
var placesYAML []byte

// componentPlaceholder は、CommandDirs の中で、コンポーネントの名前に置き換わる部分。
const componentPlaceholder = "{component}"

// Places は、候補の行を並べる置き場所の順。CommandDirs の下、どちらでもない場所、LaterDirs の下の順に並べる。
type Places struct {
	// CommandDirs は、コンポーネントのコマンドのディレクトリ。{component} はコンポーネントの名前に置き換わる。
	CommandDirs []string
	// LaterDirs は、ほかのコマンド、テスト、開発用のツールなど、後ろに並べるディレクトリ。
	LaterDirs []string
}

// Kind は、起動オプションの定義の行を並べる順を外から置き換えるときの決まり（docs/decisions/0036-dynamic-capabilities.md の
// 「外部注入」）。1つのファイルで、デフォルトの順をまるごと置き換える。
func Kind() definitions.Kind[Places] {
	return definitions.Whole("flag-definitions", BuiltinPlaces, LoadPlaces)
}

// BuiltinPlaces は、組み込みの順（places.yaml）を返す。呼ぶたびに新しい値を返す。組み込みの定義が読めないのは
// プログラムのバグなので（テストで確かめる）、そのときは panic する。
func BuiltinPlaces() Places {
	p, err := LoadPlaces(placesYAML)
	if err != nil {
		panic(fmt.Sprintf("built-in flag definition places (places.yaml): %v", err))
	}
	return p
}

// LoadPlaces は、FlagDefinitionPlaces を YAML か JSON（protojson）で書いたファイルの中身を読み、確かめて返す。知らない項目は
// エラーにする。
func LoadPlaces(b []byte) (Places, error) {
	var c catalogv1.FlagDefinitionPlaces
	if err := catalogpb.Unmarshal(b, &c); err != nil {
		return Places{}, fmt.Errorf("flag definition places: %w", err)
	}
	p := Places{CommandDirs: slices.Clone(c.GetCommandDirs()), LaterDirs: slices.Clone(c.GetLaterDirs())}
	if err := p.validate(); err != nil {
		return Places{}, fmt.Errorf("flag definition places: %w", err)
	}
	return p, nil
}

func (p Places) validate() error {
	if len(p.CommandDirs) == 0 {
		return fmt.Errorf("commandDirs is required: %w", domain.ErrInvalidArgument)
	}
	for i, d := range p.CommandDirs {
		if !strings.Contains(d, componentPlaceholder) {
			return fmt.Errorf("commandDirs[%d] %q has no %s: %w", i, d, componentPlaceholder, domain.ErrInvalidArgument)
		}
	}
	for _, d := range slices.Concat(p.CommandDirs, p.LaterDirs) {
		if !sourcefacts.ValidPath(d) {
			return fmt.Errorf("%q is not a clean path inside the source: %w", d, domain.ErrInvalidPath)
		}
	}
	return nil
}

// order は、ファイルの置き場所の順。小さいほど前に並べる。
func (p Places) order(file, component string) int {
	switch {
	case slices.ContainsFunc(p.CommandDirs, func(d string) bool {
		return isUnder(file, strings.ReplaceAll(d, componentPlaceholder, component))
	}):
		return 0
	case slices.ContainsFunc(p.LaterDirs, func(d string) bool { return isUnder(file, d) }):
		return 2
	default:
		return 1
	}
}

// isUnder は、file がディレクトリ dir の下にあることを返す。
func isUnder(file, dir string) bool { return strings.HasPrefix(file, dir+"/") }
