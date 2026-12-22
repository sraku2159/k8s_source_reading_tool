package etcd

import (
	_ "embed"
	"fmt"
	"regexp"
	"slices"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/catalogpb"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/sourcefacts"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	catalogv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/catalog/v1"
)

// builtinYAML は、組み込みの定義（api/catalog/v1/etcdbuild.proto の EtcdBuildDefinition を YAML で書いたもの）。
//
//go:embed etcd.yaml
var builtinYAML []byte

// Definition は、etcd のビルドのうち、参照先のバージョンで変わる所。Builtin か LoadDefinition で作る。
type Definition struct {
	// Layouts は、etcd のリポジトリの形の候補を、試す順に並べたもの。
	Layouts []domain.Candidate[Layout]
}

// Layout は、etcd のリポジトリの形。
type Layout struct {
	// Dir は、サーバの main パッケージがあるディレクトリ（参照先の直下からの相対パス）。直下なら空。
	Dir string
	// GitSHAVariable は、version の表示に使うコミットの変数。
	GitSHAVariable string
	// Modules は、依存の読み方の実装の名前。
	Modules ModuleMode
}

// ModuleMode は、依存のモジュールの読み方の実装の名前。
type ModuleMode string

const (
	// ModulesDefault は、go のコマンドのデフォルトの読み方。
	ModulesDefault ModuleMode = ""
	// ModulesUnlistedVendor は、vendor/ があるのに、その一覧の vendor/modules.txt がないソースの読み方。Go 1.14 からの go build は、
	// go.mod の go の行が 1.14 以降なら vendor/ を使おうとし、一覧がないので止まる。どう避けるかは、ビルドに使う Go で決める
	// （Layout.moduleArgs）。
	ModulesUnlistedVendor ModuleMode = "unlisted-vendor"
	// ModulesListedVendor は、vendor/ と vendor/modules.txt があるソースの読み方。Go 1.14 からの go build は自分で vendor/ を使うが、それより
	// 前の Go は、頼まないと vendor/ を使わず、ソースの go.mod に依存を書き足すことがある。
	ModulesListedVendor ModuleMode = "listed-vendor"
)

// moduleModes は、定義に書ける ModuleMode。
var moduleModes = []ModuleMode{ModulesDefault, ModulesUnlistedVendor, ModulesListedVendor}

// Builtin は、組み込みの定義（etcd.yaml）を返す。呼ぶたびに新しい値を返す。組み込みの定義が読めないのはプログラムの誤りなので
// （テストで確かめる）、そのときは panic する。
func Builtin() Definition {
	d, err := LoadDefinition(builtinYAML)
	if err != nil {
		panic(fmt.Sprintf("built-in etcd build definition (etcd.yaml): %v", err))
	}
	return d
}

// Kind は、この定義を外のファイル（置き場の etcd-build/*.yaml）で置き換えるときの決まり（docs/decisions/0036-dynamic-capabilities.md の
// 「外部注入」）。
func Kind() definitions.Kind[Definition] {
	return definitions.Whole("etcd-build", Builtin, LoadDefinition)
}

// LoadDefinition は、EtcdBuildDefinition を YAML か JSON（protojson）で書いたファイルの中身を、定義に直す。知らない項目、知らない
// 事実、参照先の外を指すパスは誤りにする。
func LoadDefinition(b []byte) (Definition, error) {
	var p catalogv1.EtcdBuildDefinition
	if err := catalogpb.Unmarshal(b, &p); err != nil {
		return Definition{}, fmt.Errorf("etcd build definition: %w", err)
	}
	var d Definition
	for i, l := range p.GetLayouts() {
		when, err := catalogpb.Conditions(l.GetConditions())
		if err != nil {
			return Definition{}, fmt.Errorf("etcd build definition: layouts[%d] %q: %w", i, l.GetId(), err)
		}
		d.Layouts = append(d.Layouts, domain.Candidate[Layout]{
			ID: l.GetId(), When: when, Value: Layout{Dir: l.GetDir(), GitSHAVariable: l.GetGitShaVariable(), Modules: ModuleMode(l.GetModules())},
		})
	}
	if err := d.validate(); err != nil {
		return Definition{}, fmt.Errorf("etcd build definition: %w", err)
	}
	return d, nil
}

// variablePattern は、-ldflags の -X に渡す変数の形。-ldflags は空白と引用符で区切られるので、ほかの引数を足せる文字を除く。
var variablePattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_./~-]*\.[A-Za-z_][A-Za-z0-9_]*$`)

// validate は、定義の形を確かめる。
func (d Definition) validate() error {
	if len(d.Layouts) == 0 {
		return fmt.Errorf("no layouts: %w", domain.ErrInvalidArgument)
	}
	if err := sourcefacts.ValidateCandidates(d.Layouts); err != nil {
		return fmt.Errorf("layouts: %w", err)
	}
	for _, c := range d.Layouts {
		if l := c.Value; l.Dir != "" && !sourcefacts.ValidPath(l.Dir) {
			return fmt.Errorf("layout %q: dir %q is not a path inside the source: %w", c.ID, l.Dir, domain.ErrInvalidArgument)
		}
		if m := c.Value.Modules; !slices.Contains(moduleModes, m) {
			return fmt.Errorf("layout %q: unknown modules %q (known: %q): %w", c.ID, m, moduleModes, domain.ErrInvalidArgument)
		}
		if !variablePattern.MatchString(c.Value.GitSHAVariable) {
			return fmt.Errorf("layout %q: gitShaVariable %q is not in the form <import path>.<name>: %w", c.ID, c.Value.GitSHAVariable, domain.ErrInvalidArgument)
		}
	}
	return nil
}
