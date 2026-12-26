package delve

import (
	_ "embed"
	"fmt"
	"regexp"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/catalogpb"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	catalogv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/catalog/v1"
)

// builtinYAML は、組み込みの定義（api/catalog/v1/delve.proto の DelveDefinition を YAML で書いたもの）。
//
//go:embed delve.yaml
var builtinYAML []byte

// Definition は、使う Delve のバージョンと、それが追える Go のバージョン、入れ方と動かし方。Builtin か LoadDefinition で作る。
type Definition struct {
	// versions は、試す順（新しい順）に並べた候補。ID は Delve のバージョン。
	versions []domain.Candidate[usage]
}

// usage は、Delve のバージョンごとの、入れ方と動かし方。
type usage struct {
	// Listen は待ち受け方。
	Listen listenKind
	// MinBuildGo は、dlv をビルドする Go の下限（例: 1.12.17）。空なら下限はない。
	MinBuildGo string
	// SkipGoVersionCheck は、Delve の Go のバージョンの検査を外すか。
	SkipGoVersionCheck bool
}

// args は、dlv に渡す引数。sock は待ち受けに使うソケットのパス（listenKind.args）。
func (u usage) args(sock string) []string {
	args := u.Listen.args(sock)
	if u.SkipGoVersionCheck {
		args = append(args, "--check-go-version=false")
	}
	return args
}

// buildGo は、参照先の Go goVersion（例: 1.26.2）のときに、dlv をビルドする Go を返す。
func (u usage) buildGo(goVersion string) string {
	if u.MinBuildGo != "" && domain.CompareGoVersions(goVersion, u.MinBuildGo) < 0 {
		return u.MinBuildGo
	}
	return goVersion
}

// Builtin は、組み込みの定義（delve.yaml）を返す。組み込みの定義が読めないのはプログラムのバグなので（テストで確かめる）、
// そのときは panic する。
func Builtin() Definition {
	d, err := LoadDefinition(builtinYAML)
	if err != nil {
		panic(fmt.Sprintf("built-in Delve definition (delve.yaml): %v", err))
	}
	return d
}

// Kind は、この定義を外のファイル（ディレクトリの delve/*.yaml）で置き換えるときの決まり（docs/decisions/0036-dynamic-capabilities.md の
// 「外部注入」）。
func Kind() definitions.Kind[Definition] {
	return definitions.Whole("delve", Builtin, LoadDefinition)
}

// LoadDefinition は、DelveDefinition を YAML か JSON（protojson）で書いたファイルの中身を、定義に直す。
func LoadDefinition(b []byte) (Definition, error) {
	var p catalogv1.DelveDefinition
	if err := catalogpb.Unmarshal(b, &p); err != nil {
		return Definition{}, fmt.Errorf("delve definition: %w", err)
	}
	var d Definition
	for i, v := range p.GetVersions() {
		when, err := catalogpb.Conditions(v.GetConditions())
		if err != nil {
			return Definition{}, fmt.Errorf("delve definition: versions[%d] %q: %w", i, v.GetVersion(), err)
		}
		d.versions = append(d.versions, domain.Candidate[usage]{ID: v.GetVersion(), When: when, Value: usage{
			Listen:             listenKind(v.GetListen()),
			MinBuildGo:         v.GetMinBuildGo(),
			SkipGoVersionCheck: v.GetSkipGoVersionCheck(),
		}})
	}
	if err := d.validate(); err != nil {
		return Definition{}, fmt.Errorf("delve definition: %w", err)
	}
	return d, nil
}

var (
	// versionPattern は、Delve のバージョンの形。バージョンは dlv を置くディレクトリの名前と go install の引数に使う。
	versionPattern = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)
	// goMinorPattern は、条件に書く Go のバージョンの形（マイナーバージョンまで）。
	goMinorPattern = regexp.MustCompile(`^1\.[0-9]+$`)
	// goPatchPattern は、dlv をビルドする Go の形（パッチバージョンまで）。mise の引数に使う。
	goPatchPattern = regexp.MustCompile(`^1\.[0-9]+\.[0-9]+$`)
)

// validate は、定義の形を確かめる。
func (d Definition) validate() error {
	if len(d.versions) == 0 {
		return fmt.Errorf("no versions: %w", domain.ErrInvalidArgument)
	}
	if err := domain.ValidateCandidates(d.versions); err != nil {
		return fmt.Errorf("versions: %w", err)
	}
	for _, v := range d.versions {
		if !versionPattern.MatchString(v.ID) {
			return fmt.Errorf("version %q is not in the form v1.2.3: %w", v.ID, domain.ErrInvalidArgument)
		}
		if len(v.When) == 0 {
			return fmt.Errorf("version %q: no conditions: %w", v.ID, domain.ErrInvalidArgument)
		}
		for _, w := range v.When {
			if w.Fact != domain.FactGoVersion || w.Op != domain.OpGoAtLeast && w.Op != domain.OpGoBelow || !goMinorPattern.MatchString(w.Value) {
				return fmt.Errorf("version %q: condition %q: write %s with go-at-least or go-below and a value like 1.26: %w", v.ID, w, domain.FactGoVersion, domain.ErrInvalidArgument)
			}
		}
		if u := v.Value; u.Listen != listenUnix && u.Listen != listenTCPLocalhost {
			return fmt.Errorf("version %q: unknown listen %q: %w", v.ID, u.Listen, domain.ErrInvalidArgument)
		}
		if g := v.Value.MinBuildGo; g != "" && !goPatchPattern.MatchString(g) {
			return fmt.Errorf("version %q: minBuildGo %q: write a value like 1.12.17: %w", v.ID, g, domain.ErrInvalidArgument)
		}
	}
	return nil
}
