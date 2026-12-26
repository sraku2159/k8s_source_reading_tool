// Package rule は、差分が決まりに反していないかを、モデルを使わずに確かめる。これまでのレビューで繰り返し出た指摘のうち、
// 機械で決められるものだけを置く。
package rule

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"kaidoku-review/internal/diff"
)

// Note は、見つけた違反。At は「パス:行」。
type Note struct {
	At   string `json:"at"`
	Text string `json:"text"`
}

// Check は、src（変えたあとのソース）と差分 files から、違反を返す。
func Check(src string, files []diff.File) []Note {
	return slices.Concat(brokenReferences(src, files), strayComments(src, files), mixedInterface(src, files))
}

var (
	repoPath = regexp.MustCompile(`(?:^|[^\w./-])((?:docs|internal|cmd|ui/src|ui/e2e|experiments|api)/[\w./-]*\w\.(?:md|go|tsx?|ya?ml|proto|sh|py))\b`)
	mdLink   = regexp.MustCompile(`\]\((\.{0,2}[\w./-]*\w\.md)(?:#[^)]*)?\)`)
)

// brokenReferences は、足した行が指す、リポジトリにないファイルを返す。
func brokenReferences(src string, files []diff.File) []Note {
	var out []Note
	for _, f := range files {
		if !regexp.MustCompile(`\.(go|tsx?|md|ya?ml|proto)$`).MatchString(f.Name) || generated(f.Name) || strings.Contains(f.Name, "/testdata/") || isTest(f.Name) {
			continue
		}
		for _, l := range f.Added {
			var refs []string
			for _, m := range repoPath.FindAllStringSubmatch(l.Text, -1) {
				refs = append(refs, m[1])
			}
			if strings.HasSuffix(f.Name, ".md") {
				for _, m := range mdLink.FindAllStringSubmatch(l.Text, -1) {
					refs = append(refs, path.Join(path.Dir(f.Name), m[1]))
				}
			}
			for _, r := range refs {
				if !filepath.IsLocal(r) || !knownDir(src, r) || exists(src, r) || exists(src, path.Join("ui", r)) || exists(src, path.Join(path.Dir(f.Name), r)) {
					continue
				}
				out = append(out, Note{at(f.Name, l.N), "`" + r + "` を指していますが、このファイルはリポジトリにありません"})
			}
		}
	}
	return out
}

// knownDir は、r のはじめの2つのディレクトリがリポジトリにあるかを返す。なければ、Go の標準ライブラリやほかのリポジトリのパスか、
// 例として書いた名前とみなす。
func knownDir(src, r string) bool {
	parts := strings.Split(path.Dir(r), "/")
	return exists(src, path.Join(parts[:min(2, len(parts))]...))
}

func exists(src, name string) bool {
	_, err := os.Stat(filepath.Join(src, name))
	return err == nil
}

// strayComments は、変えたところにある、別の宣言の説明になっているコメントを返す。宣言とその説明のあいだに新しい宣言を差し込むと、
// 起きる。
func strayComments(src string, files []diff.File) []Note {
	var out []Note
	for _, f := range files {
		if generated(f.Name) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(src, f.Name))
		if err != nil {
			continue
		}
		touched := func(from, to int) bool {
			return slices.ContainsFunc(f.Added, func(l diff.Line) bool { return from <= l.N && l.N <= to })
		}
		switch path.Ext(f.Name) {
		case ".go":
			out = append(out, strayGo(f.Name, b, touched)...)
		case ".ts", ".tsx":
			out = append(out, strayTS(f.Name, string(b), touched)...)
		}
	}
	return out
}

var firstWord = regexp.MustCompile(`^([A-Za-z_]\w*)`)

func strayGo(name string, src []byte, touched func(from, to int) bool) []Note {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, name, src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil
	}
	funcs := map[string]bool{}
	for _, d := range file.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok {
			funcs[fd.Name.Name] = true
		}
	}
	var out []Note
	for _, d := range file.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Doc == nil {
			continue
		}
		m := firstWord.FindStringSubmatch(fd.Doc.Text())
		from, line := fset.Position(fd.Doc.Pos()).Line, fset.Position(fd.Pos()).Line
		if m == nil || m[1] == fd.Name.Name || !funcs[m[1]] || !touched(from, line) {
			continue
		}
		out = append(out, Note{at(name, from), fmt.Sprintf("`%s` の説明が、`%s` の上にあります", m[1], fd.Name.Name)})
	}
	return out
}

func strayTS(name, src string, touched func(from, to int) bool) []Note {
	var out []Note
	ls := strings.Split(src, "\n")
	end := -1 // すぐ上の説明のコメントが終わる行
	start := 0
	for i := 0; i < len(ls); i++ {
		if !strings.HasPrefix(ls[i], "/**") {
			if strings.TrimSpace(ls[i]) != "" {
				end = -1
			}
			continue
		}
		from := i
		for !strings.Contains(ls[i], "*/") && i+1 < len(ls) {
			i++
		}
		// ファイルの頭のコメントは、ファイルの説明なので、続いていてよい。
		if end == from-1 && start > 0 && touched(start+1, i+2) {
			out = append(out, Note{at(name, start+1), "説明のコメントが2つ続いていて、上のものがどの宣言の説明にもなっていません"})
		}
		start, end = from, i
	}
	return out
}

var interfaceStart = regexp.MustCompile(`^type \w+ interface \{`)

// mixedInterface は、中心のパッケージに interface を足す変更と、その実装のパッケージを足す変更が、1つの PR に入っていれば返す
// （CLAUDE.md の「構造の決まり」）。フェイク実装は、archtest が同じ PR に求めるので数えない。いまある実装を合わせるだけの変更も数えない。
func mixedInterface(src string, files []diff.File) []Note {
	added := map[string]bool{}
	for _, f := range files {
		added[f.Name] = f.New
	}
	newPackage := func(name string) bool {
		all, _ := filepath.Glob(filepath.Join(src, path.Dir(name), "*.go"))
		return !slices.ContainsFunc(all, func(p string) bool { return !added[path.Join(path.Dir(name), filepath.Base(p))] })
	}
	var ports, impls []string
	for _, f := range files {
		switch {
		case strings.HasPrefix(f.Name, "internal/core/port/") && !isTest(f.Name):
			for _, l := range f.Added {
				if interfaceStart.MatchString(l.Text) {
					ports = append(ports, at(f.Name, l.N))
				}
			}
		case f.New && strings.HasPrefix(f.Name, "internal/adapter/") && strings.Count(f.Name, "/") >= 4 && strings.HasSuffix(f.Name, ".go") &&
			!isTest(f.Name) && !strings.Contains(f.Name, "/fake/") && !strings.Contains(strings.TrimPrefix(f.Name, "internal/"), "/internal/") && newPackage(f.Name):
			impls = append(impls, f.Name)
		}
	}
	if len(ports) == 0 || len(impls) == 0 {
		return nil
	}
	return []Note{{ports[0], "interface を足す変更と、実装を足す変更（`" + impls[0] + "`）が1つの PR に入っています。`CLAUDE.md` の「構造の決まり」は、分けて interface の PR を先にマージすると決めています"}}
}

func at(name string, line int) string { return fmt.Sprintf("%s:%d", name, line) }

func isTest(name string) bool {
	return strings.HasSuffix(name, "_test.go") || strings.Contains(name, ".test.")
}

func generated(name string) bool {
	return strings.HasPrefix(name, "internal/gen/") || strings.HasPrefix(name, "ui/src/gen/") || strings.HasSuffix(name, ".pb.go")
}
