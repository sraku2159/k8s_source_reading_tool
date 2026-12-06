// Package archtest は、CLAUDE.md の「構造の決まり」をテストで検査する。
//
//   - 依存の向き: 中心のパッケージ（internal/core 配下）が import するのは、標準ライブラリと
//     中心のパッケージだけにする。テストのファイルに限って、偽の実装（internal/adapter/<名前>/fake）も
//     import してよい（偽の実装で残りの部分が動くことを確かめるため）。
//   - 拡張点ごとの3つのテスト: internal/core/port の interface ごとに、契約テストと偽の実装がそろっている。
package archtest

import (
	"fmt"
	"strings"
)

// Package は `go list -json` の出力のうち、検査に使う部分。
type Package struct {
	ImportPath   string
	Imports      []string
	TestImports  []string
	XTestImports []string
}

// Rules は依存の向きの決まり。
type Rules struct {
	// Module はモジュールのパス。
	Module string
	// IsStandard は、import のパスが標準ライブラリかを返す。
	IsStandard func(importPath string) bool
}

func (r Rules) corePrefix() string { return r.Module + "/internal/core" }

// IsCore は、パッケージが中心のパッケージかを返す。
func (r Rules) IsCore(importPath string) bool {
	p := r.corePrefix()
	return importPath == p || strings.HasPrefix(importPath, p+"/")
}

// IsFake は、パッケージが偽の実装（internal/adapter/<名前>/fake）かを返す。
func (r Rules) IsFake(importPath string) bool {
	rest, ok := strings.CutPrefix(importPath, r.Module+"/internal/adapter/")
	if !ok {
		return false
	}
	name, sub, ok := strings.Cut(rest, "/")
	return ok && name != "" && sub == "fake"
}

// Violations は、中心のパッケージから許されない import を返す。中心でないパッケージは調べない。
func (r Rules) Violations(pkgs []Package) []string {
	var out []string
	for _, p := range pkgs {
		if !r.IsCore(p.ImportPath) {
			continue
		}
		for _, imp := range p.Imports {
			if !r.IsStandard(imp) && !r.IsCore(imp) {
				out = append(out, fmt.Sprintf("%s imports %s", p.ImportPath, imp))
			}
		}
		for _, imp := range append(append([]string(nil), p.TestImports...), p.XTestImports...) {
			if !r.IsStandard(imp) && !r.IsCore(imp) && !r.IsFake(imp) {
				out = append(out, fmt.Sprintf("%s (test) imports %s", p.ImportPath, imp))
			}
		}
	}
	return out
}
