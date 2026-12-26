package main

import (
	"cmp"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// 画面（ui/src の TypeScript）のまわりを集める。npm のパッケージは入れず、動かしもしない。Prettier で整えたソースだけを相手に
// するので、いちばん外側の宣言は、行の頭の語で見分ける。

// uiRoot は、画面のソースのディレクトリ。生成した API の型は、その gen にある。
const (
	uiRoot = "ui/src"
	uiGen  = uiRoot + "/gen/"
)

// decl は、ファイルのいちばん外側の宣言1つ。text は、すぐ上のコメントを含む。
type decl struct {
	file, name string
	line       int // 宣言（コメントを除く）の最初の行
	first, end int // コメントを含む行の範囲（1から、両端を含む）
	text       string
}

func (d *decl) title(kind string) string {
	return fmt.Sprintf("%s %s:%d %s", kind, d.file, d.line, d.name)
}

type tsModule struct {
	text    string
	decls   []*decl
	imports map[string]ref // このファイルでの名前から、元の宣言
}

// ref は、ほかのファイルの宣言。name が空なら、ファイル全体（import * as）。
type ref struct{ file, name string }

type uiIndex struct {
	modules map[string]*tsModule
	tests   map[string]*tsModule
}

func loadUI(src string) (*uiIndex, error) {
	ix := &uiIndex{modules: map[string]*tsModule{}, tests: map[string]*tsModule{}}
	files, tests := map[string]string{}, map[string]string{}
	err := filepath.WalkDir(filepath.Join(src, uiRoot), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !tsFile.MatchString(p) {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		name, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		name = filepath.ToSlash(name)
		if testFile.MatchString(name) {
			tests[name] = string(b)
		} else {
			files[name] = string(b)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for name, text := range files {
		ix.modules[name] = &tsModule{text: text, decls: topLevel(name, text), imports: imports(name, text, files)}
	}
	for name, text := range tests {
		ix.tests[name] = &tsModule{text: text, imports: imports(name, text, files)}
	}
	return ix, nil
}

var (
	hookName  = regexp.MustCompile(`^use[A-Z]`)
	tsFile    = regexp.MustCompile(`\.tsx?$`)
	testFile  = regexp.MustCompile(`\.test\.tsx?$`)
	declStart = regexp.MustCompile(`^(?:export )?(?:default )?(?:declare )?(?:abstract )?(?:async )?(?:function\*?|const|let|class|interface|type|enum) (\w+)`)
	outside   = regexp.MustCompile(`^(?:export|import|function|async|const|let|class|interface|type|enum|abstract|declare|/\*|//)`)
	importing = regexp.MustCompile(`(?ms)^import (?:type )?([^;"]*?) from "(\.[^"]+)"`)
	word      = regexp.MustCompile(`[A-Za-z_$][\w$]*`)
)

// topLevel は、text のいちばん外側の宣言を返す。宣言は、次に外側の文かコメントが始まる行の前まで。
func topLevel(file, text string) []*decl {
	ls := strings.Split(text, "\n")
	var out []*decl
	comment := -1 // 宣言のすぐ上のコメントが始まる行
	for i := 0; i < len(ls); i++ {
		l := ls[i]
		switch {
		case strings.HasPrefix(l, "/*") || strings.HasPrefix(l, "//"):
			if comment < 0 {
				comment = i
			}
			for strings.HasPrefix(l, "/*") && !strings.Contains(ls[i], "*/") && i+1 < len(ls) {
				i++
			}
			continue
		case declStart.MatchString(l):
			first := i
			if comment >= 0 {
				first = comment
			}
			end := i
			for j := i + 1; j < len(ls) && !outside.MatchString(ls[j]); j++ {
				if strings.TrimSpace(ls[j]) != "" {
					end = j
				}
			}
			out = append(out, &decl{file: file, name: declStart.FindStringSubmatch(l)[1], line: i + 1, first: first + 1, end: end + 1,
				text: strings.Join(ls[first:end+1], "\n")})
			i = end
		}
		comment = -1
	}
	return out
}

// imports は、相対パスの import で入る名前を返す。files にないファイル（CSS など）は飛ばす。
func imports(file, text string, files map[string]string) map[string]ref {
	out := map[string]ref{}
	for _, m := range importing.FindAllStringSubmatch(text, -1) {
		from := path.Join(path.Dir(file), m[2])
		for _, ext := range []string{"", ".ts", ".tsx", "/index.ts", "/index.tsx"} {
			if _, ok := files[from+ext]; ok {
				from += ext
				break
			}
		}
		if _, ok := files[from]; !ok {
			continue
		}
		named, braced := m[1], ""
		if i := strings.Index(named, "{"); i >= 0 {
			named, braced = named[:i], strings.Trim(strings.TrimSpace(named[i:]), "{}")
		}
		if name, ok := strings.CutPrefix(strings.TrimSpace(named), "* as "); ok {
			out[name] = ref{file: from}
		} else if name := strings.Trim(named, " ,\n"); name != "" {
			out[name] = ref{file: from, name: "default"}
		}
		for item := range strings.SplitSeq(braced, ",") {
			name, as, renamed := strings.Cut(strings.TrimPrefix(strings.TrimSpace(item), "type "), " as ")
			if !renamed {
				as = name
			}
			if name != "" {
				out[as] = ref{file: from, name: name}
			}
		}
	}
	return out
}

func (ix *uiIndex) find(r ref) *decl {
	m := ix.modules[r.file]
	if m == nil {
		return nil
	}
	for _, d := range m.decls {
		if d.name == r.name || r.name == "default" && strings.Contains(d.text, "export default ") {
			return d
		}
	}
	return nil
}

// uses は、d が使っている、このリポジトリの画面の宣言を、出てくる順に返す。
func (ix *uiIndex) uses(d *decl) []*decl {
	m := ix.modules[d.file]
	var out []*decl
	for _, w := range word.FindAllString(code(d.text), -1) {
		r, ok := m.imports[w]
		if !ok {
			r = ref{file: d.file, name: w}
		}
		if strings.HasPrefix(r.file, uiGen) {
			r.name = strings.TrimSuffix(r.name, "Schema") // 生成した FooSchema は、型 Foo を見れば足りる
		}
		if u := ix.find(r); u != nil && u != d && !slices.Contains(out, u) {
			out = append(out, u)
		}
	}
	return out
}

var commentText = regexp.MustCompile(`(?s)/\*.*?\*/|(?m-s:^\s*//.*$)`)

// code は、text からコメントを除く。
func code(text string) string { return commentText.ReplaceAllString(text, "") }

// touched は、changed の行を含む宣言を返す。テスト、テストの道具、生成したコードは除く。
func (ix *uiIndex) touched(changed map[string][]int) []*decl {
	var out []*decl
	for _, file := range slices.Sorted(maps.Keys(changed)) {
		m := ix.modules[file]
		if m == nil || strings.HasPrefix(file, uiGen) || strings.HasPrefix(file, uiRoot+"/testing/") {
			continue
		}
		for _, d := range m.decls {
			if slices.ContainsFunc(changed[file], func(l int) bool { return d.first <= l && l <= d.end }) {
				out = append(out, d)
			}
		}
	}
	return out
}

const (
	maxTests     = 2  // 書き方の見本にするテストの数
	maxTestLines = 90 // 見本1つの行数
)

// packUI は、変えた宣言のまわりを out に足す。上限で切れるときに残すものから並べる。
func packUI(src string, changed map[string][]int, out *sheet) error {
	ix, err := loadUI(src)
	if err != nil {
		return err
	}
	touched := ix.touched(changed)
	var apis, others []*decl
	collect := func(from []*decl) {
		for _, d := range from {
			for _, u := range ix.uses(d) {
				switch {
				case slices.Contains(touched, u) || slices.Contains(apis, u) || slices.Contains(others, u):
				case strings.HasPrefix(u.file, uiGen):
					apis = append(apis, u)
				default:
					others = append(others, u)
				}
			}
		}
	}
	collect(touched)
	add := func(kind string, ds []*decl) {
		for _, d := range ds {
			body := d.text
			if ls := strings.Split(body, "\n"); len(ls) > maxBody {
				body = strings.Join(ls[:maxBody], "\n") + "\n// …"
			}
			out.add(d.title(kind), body)
		}
	}
	hook := func(d *decl) bool { return hookName.MatchString(d.name) }
	add("使っている hook", slices.DeleteFunc(slices.Clone(others), func(d *decl) bool { return !hook(d) }))
	add("使う側", ix.usersOf(touched))
	add("API の型", apis)
	ix.addTests(touched, out)
	add("使っているもの", slices.DeleteFunc(slices.Clone(others), hook))
	direct := len(apis)
	collect(slices.Concat(others, apis))
	add("API の型", apis[direct:])
	return nil
}

// usersOf は、ds のどれかを使っている、変えていない宣言を返す。
func (ix *uiIndex) usersOf(ds []*decl) []*decl {
	var out []*decl
	for _, file := range slices.Sorted(maps.Keys(ix.modules)) {
		// ページの一覧と入口は、どのページを変えても出てくるので除く。
		if strings.HasPrefix(file, uiGen) || file == uiRoot+"/routes.tsx" || file == uiRoot+"/main.tsx" {
			continue
		}
		for _, d := range ix.modules[file].decls {
			if !slices.Contains(ds, d) && slices.ContainsFunc(ix.uses(d), func(u *decl) bool { return slices.Contains(ds, u) }) {
				out = append(out, d)
			}
		}
	}
	return out
}

// addTests は、テストの書き方の見本を足す。変えた宣言を import するテストと、同じディレクトリの画面を描くテスト（.tsx。ページのテストは
// ルートから描くので、変えた宣言を import しない）から選ぶ。.tsx を先に、変えた宣言を多く使うものから並べる。
func (ix *uiIndex) addTests(touched []*decl, out *sheet) {
	hits := map[string]int{}
	for name, t := range ix.tests {
		if path.Ext(name) == ".tsx" && slices.ContainsFunc(touched, func(d *decl) bool { return path.Dir(d.file) == path.Dir(name) }) {
			hits[name] = 0
		}
		for _, r := range t.imports {
			if slices.ContainsFunc(touched, func(d *decl) bool { return d.file == r.file && d.name == r.name }) {
				hits[name]++
			}
		}
	}
	names := slices.SortedFunc(maps.Keys(hits), func(a, b string) int {
		return cmp.Or(strings.Compare(path.Ext(b), path.Ext(a)), hits[b]-hits[a], len(ix.tests[b].text)-len(ix.tests[a].text), strings.Compare(a, b))
	})
	for _, n := range names[:min(len(names), maxTests)] {
		ls := strings.Split(ix.tests[n].text, "\n")
		out.add("テストの見本 "+n+":1", strings.Join(ls[:min(len(ls), maxTestLines)], "\n"))
	}
}
