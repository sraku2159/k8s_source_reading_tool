// Package archtest は、CLAUDE.md の「構造の決まり」をテストで検査する。
//
//   - 依存の向き: 中心のパッケージ（internal/core 配下）が import するのは、標準ライブラリと
//     中心のパッケージだけにする。テストのファイルも同じ決まりに従う。
//   - ファイルやプロセスの操作: 中心のパッケージは os とその下（os/exec など）を import しない。必要な操作は、port の interface か
//     関数で受け取る（docs/development/code-style.md）。テストのファイルと、テストから呼ぶ internal/core/contract は除く。
//   - 拡張点ごとの3つのテスト: internal/core/port の interface ごとに、契約テストとフェイク実装がそろっている。
//   - 記録の番号: docs/decisions と docs/experiments のファイル名の頭の番号（NNNN）は、それぞれの中で重ならない。
//     並べて出した PR が同じ番号を使うと、番号で呼んだときにどちらか分からなくなるため。
package archtest

import (
	"fmt"
	"slices"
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

// forbidsOS は、パッケージが os とその下を import してはいけないかを返す。
func (r Rules) forbidsOS(importPath string) bool {
	return r.IsCore(importPath) && importPath != r.corePrefix()+"/contract"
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
			if r.forbidsOS(p.ImportPath) && (imp == "os" || strings.HasPrefix(imp, "os/")) {
				out = append(out, fmt.Sprintf("%s imports %s: take the operation as a port or a function", p.ImportPath, imp))
			}
		}
		for _, imp := range append(append([]string(nil), p.TestImports...), p.XTestImports...) {
			if !r.IsStandard(imp) && !r.IsCore(imp) {
				out = append(out, fmt.Sprintf("%s (test) imports %s", p.ImportPath, imp))
			}
		}
	}
	return out
}

// DuplicateRecordNumbers は、記録のファイル名（`NNNN-短い名前.md`）のうち、頭の番号が重なるものを番号ごとに返す。
// 番号の形でない名前（README.md など）は数えない。重なりがなければ空の map を返す。
func DuplicateRecordNumbers(names []string) map[string][]string {
	byNumber := map[string][]string{}
	for _, n := range names {
		num, _, ok := strings.Cut(n, "-")
		if !ok || len(num) != 4 || strings.Trim(num, "0123456789") != "" || !strings.HasSuffix(n, ".md") {
			continue
		}
		byNumber[num] = append(byNumber[num], n)
	}
	out := map[string][]string{}
	for num, ns := range byNumber {
		if len(ns) > 1 {
			slices.Sort(ns)
			out[num] = ns
		}
	}
	return out
}
