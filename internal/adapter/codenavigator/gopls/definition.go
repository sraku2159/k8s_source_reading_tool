package gopls

import (
	_ "embed"
	"fmt"
	"path"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/definitions"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/catalogpb"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/sourcefacts"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	catalogv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/catalog/v1"
)

// builtinYAML は、組み込みの定義（api/catalog/v1/gopls.proto の GoplsDefinition を YAML で書いたもの）。
//
//go:embed gopls.yaml
var builtinYAML []byte

// Definition は、gopls の使い方のうち参照先のバージョンで変わる所（docs/decisions/0036-dynamic-capabilities.md）。項目の意味は
// api/catalog/v1/gopls.proto の GoplsDefinition と同じ。Builtin か LoadDefinition で作る。
type Definition struct {
	// OldestGo は、PATH に置く go コマンドのバージョンのうち、gopls が受け付けるいちばん古いもの。
	OldestGo string
	// ImportPaths は、参照先の直下の import パスを読む行を、試す順に並べたもの。
	ImportPaths []ImportPathLine
	// Readings は、参照先の読ませ方の候補を、試す順に並べたもの。
	Readings []domain.Candidate[Reading]
}

// ImportPathLine は、File の中の、Prefix で始まる行に import パスがあること。
type ImportPathLine struct{ File, Prefix string }

// Reading は、参照先を gopls に読ませる方法。
type Reading struct {
	Mode Mode
	// ImportPath は、参照先の直下の import パス。ModeGOPATH で空なら、Definition.ImportPaths で読む。
	ImportPath string
	// VendorDir は、ModeGOPATHVendor で GOPATH の src にする、参照先の中のディレクトリ。
	VendorDir string
}

// Mode は、読ませ方の実装の名前。
type Mode string

const (
	// ModeModule は、参照先をそのまま、モジュールモードで開く。
	ModeModule Mode = "module"
	// ModeGOPATH は、GOPATH の src/<import パス> を参照先へのシンボリックリンクにして開く。
	ModeGOPATH Mode = "gopath"
	// ModeGOPATHVendor は、GOPATH の src を参照先の VendorDir へのシンボリックリンクにして開く。
	ModeGOPATHVendor Mode = "gopath-vendor"
)

// 読ませ方の候補の条件に書ける事実の種類。ほかに、参照先のファイルかディレクトリ（sourcefacts.File）も書ける。
const (
	factLinks      domain.FactKind = "links"       // glob に合う、参照先の中を指すシンボリックリンク
	factImportPath domain.FactKind = "import-path" // 参照先の直下の import パス。対象は root だけ
)

// Builtin は、組み込みの定義（gopls.yaml）を返す。呼ぶたびに新しい値を返す。組み込みの定義が読めないのはプログラムの
// エラーなので（テストで確かめる）、そのときは panic する。
func Builtin() Definition {
	d, err := LoadDefinition(builtinYAML)
	if err != nil {
		panic(fmt.Sprintf("built-in gopls definition (gopls.yaml): %v", err))
	}
	return d
}

// Kind は、この定義を外のファイル（ディレクトリの gopls/*.yaml）で置き換えるときの決まり（docs/decisions/0036-dynamic-capabilities.md の
// 「外部注入」）。
func Kind() definitions.Kind[Definition] {
	return definitions.Whole("gopls", Builtin, LoadDefinition)
}

// LoadDefinition は、GoplsDefinition を YAML か JSON（protojson）で書いたファイルの中身を、定義に直す。知らない項目、知らない
// 事実、参照先の外を指すパスはエラーにする。
func LoadDefinition(b []byte) (Definition, error) {
	var p catalogv1.GoplsDefinition
	if err := catalogpb.Unmarshal(b, &p); err != nil {
		return Definition{}, fmt.Errorf("gopls definition: %w", err)
	}
	d := Definition{OldestGo: p.GetOldestGo()}
	for _, l := range p.GetImportPaths() {
		d.ImportPaths = append(d.ImportPaths, ImportPathLine{File: l.GetFile(), Prefix: l.GetPrefix()})
	}
	for i, r := range p.GetReadings() {
		when, err := catalogpb.Conditions(r.GetConditions())
		if err != nil {
			return Definition{}, fmt.Errorf("gopls definition: readings[%d] %q: %w", i, r.GetId(), err)
		}
		d.Readings = append(d.Readings, domain.Candidate[Reading]{
			ID: r.GetId(), When: when,
			Value: Reading{Mode: Mode(r.GetMode()), ImportPath: r.GetImportPath(), VendorDir: r.GetVendorDir()},
		})
	}
	if err := d.validate(); err != nil {
		return Definition{}, fmt.Errorf("gopls definition: %w", err)
	}
	return d, nil
}

// AcceptsGo は、version の go コマンドを gopls が受け付けることを返す。
func (d Definition) AcceptsGo(version string) bool {
	return domain.CompareGoVersions(version, d.OldestGo) >= 0
}

// validate は、定義の形を確かめる。
func (d Definition) validate() error {
	// Go のバージョンの形は、条件の値の検査と同じに確かめる。先頭の go は、CompareGoVersions が読めないのでエラーにする。
	oldest := domain.Condition{Fact: "go", Op: domain.OpGoAtLeast, Value: d.OldestGo}
	if oldest.Validate() != nil || strings.HasPrefix(d.OldestGo, "go") {
		return fmt.Errorf("oldestGo: %q is not a Go version: %w", d.OldestGo, domain.ErrInvalidArgument)
	}
	for i, l := range d.ImportPaths {
		if !sourcefacts.ValidPath(l.File) || l.Prefix == "" {
			return fmt.Errorf("importPaths[%d]: needs a file inside the source and a prefix: %w", i, domain.ErrInvalidArgument)
		}
	}
	if len(d.Readings) == 0 {
		return fmt.Errorf("no readings: %w", domain.ErrInvalidArgument)
	}
	if err := domain.ValidateCandidates(d.Readings); err != nil {
		return fmt.Errorf("readings: %w", err)
	}
	for _, c := range d.Readings {
		for _, w := range c.When {
			if err := validateFact(w.Fact); err != nil {
				return fmt.Errorf("reading %q: %w", c.ID, err)
			}
			if kind, _ := w.Fact.Split(); kind == factImportPath && len(d.ImportPaths) == 0 {
				return fmt.Errorf("reading %q: fact %q needs importPaths: %w", c.ID, w.Fact, domain.ErrInvalidArgument)
			}
		}
		if err := c.Value.validate(); err != nil {
			return fmt.Errorf("reading %q: %w", c.ID, err)
		}
		if c.Value.Mode == ModeGOPATH && c.Value.ImportPath == "" && len(d.ImportPaths) == 0 {
			return fmt.Errorf("reading %q: mode %s needs importPath or importPaths: %w", c.ID, ModeGOPATH, domain.ErrInvalidArgument)
		}
	}
	return nil
}

// validate は、読ませ方の実装の名前と、その実装が使う項目だけが書いてあることを確かめる。
func (r Reading) validate() error {
	ok := false
	switch r.Mode {
	case ModeModule:
		ok = r.ImportPath == "" && r.VendorDir == ""
	case ModeGOPATH:
		ok = (r.ImportPath == "" || sourcefacts.ValidPath(r.ImportPath)) && r.VendorDir == ""
	case ModeGOPATHVendor:
		ok = sourcefacts.ValidPath(r.ImportPath) && sourcefacts.ValidPath(r.VendorDir)
	default:
		return fmt.Errorf("unknown mode %q: %w", r.Mode, domain.ErrInvalidArgument)
	}
	if !ok {
		return fmt.Errorf("mode %s does not take importPath %q with vendorDir %q: %w", r.Mode, r.ImportPath, r.VendorDir, domain.ErrInvalidArgument)
	}
	return nil
}

// validateFact は、読ませ方の候補の条件に書ける事実であることを確かめる。
func validateFact(key domain.FactKey) error {
	kind, subject := key.Split()
	ok := false
	switch kind {
	case sourcefacts.File:
		return sourcefacts.ValidateFile(key)
	case factLinks:
		_, err := path.Match(subject, "")
		ok = sourcefacts.ValidPath(subject) && err == nil
	case factImportPath:
		ok = subject == "root"
	}
	if !ok {
		return fmt.Errorf("unknown fact %q: %w", key, domain.ErrInvalidArgument)
	}
	return nil
}
