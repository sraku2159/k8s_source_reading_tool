package main

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"kaidoku-review/internal/diff"
)

// packImpactUI は、画面の影響範囲を out に足す。.proto と interface の変えた項目を使う場所、差分が消した言い方の残った文、変えた宣言を
// 使う場所の順に足し、前のものが上限を使い切らないようにする。
func packImpactUI(src, text string, changed map[string][]int, out *sheet) error {
	ix, err := loadUI(src)
	if err != nil {
		return err
	}
	touched := ix.touched(changed)
	users, all := ix.reverse()
	stored := storedTypes(src)
	limit := out.limit

	out.limit = limit * 11 / 20
	// where は、d の中で re に当たる、変えていない最初の行。
	where := func(d *decl, re *regexp.Regexp) []place {
		for i, l := range strings.Split(d.text, "\n") {
			if n := d.first + i; re.MatchString(l) && !commentLine.MatchString(l) && !slices.Contains(changed[d.file], n) {
				handles := func(d *decl) bool { return stored.MatchString(code(d.text)) }
				return []place{{file: d.file, line: n, owner: d.name, text: l, stored: handles(d) || slices.ContainsFunc(users[d], handles)}}
			}
		}
		return nil
	}
	for _, f := range usedFields(append(protoFields(src, changed), tsFields(touched, changed)...), all, where) {
		out.list(fmt.Sprintf("%s.%s（%s:%d %s）を使う場所", f.owner, f.name, f.file, f.line, cut(f.comment, maxLine)), f.places)
	}

	out.limit = limit * 9 / 10
	files, err := sentenceFiles(src)
	if err != nil {
		return err
	}
	for _, p := range oldPhrases(diff.Parse(text), files, changed) {
		out.list("差分が消した言い方「"+p.words+"」が残っている文", slices.Concat(p.shown, p.docs, p.comments))
	}

	out.limit = limit
	for _, d := range touched {
		if !strings.Contains(d.text, "export ") || !slices.ContainsFunc(users[d], func(u *decl) bool { return u.file != d.file }) {
			continue
		}
		var ps []place
		for _, u := range users[d] {
			if !slices.Contains(touched, u) {
				ps = append(ps, where(u, regexp.MustCompile(`\b`+regexp.QuoteMeta(d.name)+`\b`))...)
			}
		}
		out.list("変えた宣言 "+d.file+" "+d.name+" を使う場所", ps)
	}
	return nil
}

// reverse は、宣言からそれを使う宣言への対応と、画面の宣言のすべてを、ファイルの順に返す。ページの一覧と入口は、どのページを変えても出て
// くるので除く。
func (ix *uiIndex) reverse() (map[*decl][]*decl, []*decl) {
	users := map[*decl][]*decl{}
	var all []*decl
	for _, file := range slices.Sorted(maps.Keys(ix.modules)) {
		if strings.HasPrefix(file, uiGen) || strings.HasPrefix(file, uiRoot+"/testing/") || file == uiRoot+"/routes.tsx" || file == uiRoot+"/main.tsx" {
			continue
		}
		for _, d := range ix.modules[file].decls {
			all = append(all, d)
			for _, u := range ix.uses(d) {
				users[u] = append(users[u], d)
			}
		}
	}
	return users, all
}

var commentLine = regexp.MustCompile(`^\s*(//|/\*|\*|\{/\*)`)

// field は、変えた項目1つ。owner は、それを持つ message か interface、ts は TypeScript での名前。
type field struct {
	owner, name, ts, file, comment string
	line                           int
	places                         []place
}

// usedFields は、fs に、使っている宣言の場所を付け、広く使われているものから並べる。
func usedFields(fs []field, all []*decl, where func(*decl, *regexp.Regexp) []place) []field {
	for i, f := range fs {
		read := regexp.MustCompile(`\.` + f.ts + `\b`)
		named := regexp.MustCompile(`\b` + f.owner + `\b`)
		direct := regexp.MustCompile(`(?i)\b` + f.owner + `\.` + f.ts + `\b`) // trace.steps のように、型と同じ名前の変数から読む
		for _, d := range all {
			if c := code(d.text); direct.MatchString(c) {
				fs[i].places = append(fs[i].places, where(d, direct)...)
			} else if named.MatchString(c) {
				fs[i].places = append(fs[i].places, where(d, read)...)
			}
		}
	}
	slices.SortStableFunc(fs, func(a, b field) int { return len(b.places) - len(a.places) })
	return fs
}

var (
	protoMessage = regexp.MustCompile(`^message (\w+) \{`)
	protoField   = regexp.MustCompile(`^\s+(?:repeated |optional )?[\w.<>, ]+ (\w+) = \d+;`)
	protoComment = regexp.MustCompile(`^\s+// ?(.*)`)
	snake        = regexp.MustCompile(`_(\w)`)
	tsField      = regexp.MustCompile(`^  (?:readonly )?(\w+)\??: `)
)

// protoFields は、.proto の項目のうち、宣言かすぐ上のコメントを変えたものを返す。
func protoFields(src string, changed map[string][]int) []field {
	var out []field
	for _, file := range slices.Sorted(maps.Keys(changed)) {
		if path.Ext(file) != ".proto" {
			continue
		}
		b, _ := os.ReadFile(filepath.Join(src, file)) // 消したファイルは、項目がないとみなす
		owner, first, comment := "", 0, ""
		for i, l := range strings.Split(string(b), "\n") {
			n := i + 1
			if m := protoComment.FindStringSubmatch(l); m != nil {
				if first == 0 {
					first, comment = n, ""
				}
				comment += m[1]
				continue
			}
			if m := protoMessage.FindStringSubmatch(l); m != nil {
				owner = m[1]
			} else if m := protoField.FindStringSubmatch(l); m != nil {
				if first == 0 {
					first, comment = n, ""
				}
				if within(changed[file], first, n) {
					ts := snake.ReplaceAllStringFunc(m[1], func(s string) string { return strings.ToUpper(s[1:]) })
					out = append(out, field{owner: owner, name: m[1], ts: ts, file: file, line: n, comment: comment})
				}
			}
			first = 0
		}
	}
	return out
}

// tsFields は、touched の interface の項目のうち、宣言かすぐ上のコメントを変えたものを返す。interface の上のコメントに「<項目> は」と
// 説明があれば、そのコメントを変えたときも含める。
func tsFields(touched []*decl, changed map[string][]int) []field {
	var out []field
	for _, d := range touched {
		if !strings.Contains(d.text, "interface "+d.name) {
			continue
		}
		ls := strings.Split(d.text, "\n")
		var comment strings.Builder
		for _, l := range ls[:d.line-d.first] {
			comment.WriteString(strings.Trim(l, " /*"))
		}
		first := 0
		for i, l := range ls[d.line-d.first+1:] {
			n := d.line + 1 + i
			if first == 0 {
				first = n
			}
			if commentLine.MatchString(l) {
				continue
			}
			if m := tsField.FindStringSubmatch(l); m != nil {
				explained := strings.Contains(comment.String(), m[1]+" は") && within(changed[d.file], d.first, d.line-1)
				if explained || within(changed[d.file], first, n) {
					out = append(out, field{owner: d.name, name: m[1], ts: m[1], file: d.file, line: n, comment: comment.String()})
				}
			}
			first = 0
		}
	}
	return out
}

func within(lines []int, first, last int) bool {
	return slices.ContainsFunc(lines, func(l int) bool { return first <= l && l <= last })
}

// phrase は、差分が消した言い方と、それが残っている場所。shown は画面に出る文、docs は文書、comments はコメント。
type phrase struct {
	words                 string
	shown, docs, comments []place
}

// japanese は、文の一部とみなす、日本語の続き。短いものは、変更と関係のない文にも当たる。
var japanese = regexp.MustCompile(`[\p{Han}\p{Hiragana}\p{Katakana}ー]{4,}`)

// oldPhrases は、差分が消した言い方のうち、差分のどこにも足しておらず、files の変えていない行に残っているものを、画面に出る文に多く残るもの
// から返す。よく使う言葉は、変更と関係がないので除く。
func oldPhrases(changes []diff.File, files map[string][]string, changed map[string][]int) []phrase {
	var added strings.Builder
	var gone []string
	for _, f := range changes {
		if !sentences(f.Name) && path.Ext(f.Name) != ".proto" {
			continue
		}
		for _, l := range f.Added {
			added.WriteString(l.Text + "\n")
		}
		for _, l := range f.Removed {
			gone = append(gone, japanese.FindAllString(l, -1)...)
		}
	}
	var out []phrase
	for i, w := range gone {
		if slices.Contains(gone[:i], w) || strings.Contains(added.String(), w) {
			continue
		}
		p := phrase{words: w}
		for _, name := range slices.Sorted(maps.Keys(files)) {
			for i, l := range files[name] {
				if !strings.Contains(l, w) || slices.Contains(changed[name], i+1) {
					continue
				}
				at := place{file: name, line: i + 1, text: l}
				switch {
				case strings.HasPrefix(name, "docs/"):
					p.docs = append(p.docs, at)
				case commentLine.MatchString(l):
					p.comments = append(p.comments, at)
				default:
					p.shown = append(p.shown, at)
				}
			}
		}
		if n := len(p.shown) + len(p.docs) + len(p.comments); n > 0 && n <= 2*maxPlaces {
			out = append(out, p)
		}
	}
	slices.SortStableFunc(out, func(a, b phrase) int { return len(b.shown) - len(a.shown) })
	return out
}

// sentences は、name が、古い言い方を探すファイル（画面のソースと文書）かを返す。
func sentences(name string) bool {
	return strings.HasPrefix(name, uiRoot+"/") && !strings.HasPrefix(name, uiGen) && tsFile.MatchString(name) && !testFile.MatchString(name) ||
		strings.HasPrefix(name, "docs/") && path.Ext(name) == ".md"
}

// sentenceFiles は、sentences に当たるファイルの行を返す。
func sentenceFiles(src string) (map[string][]string, error) {
	out := map[string][]string{}
	for _, root := range []string{uiRoot, "docs"} {
		err := filepath.WalkDir(filepath.Join(src, root), func(p string, d fs.DirEntry, err error) error {
			if os.IsNotExist(err) {
				return nil
			}
			if err != nil || d.IsDir() {
				return err
			}
			name, err := filepath.Rel(src, p)
			if err != nil || !sentences(filepath.ToSlash(name)) {
				return err
			}
			b, err := os.ReadFile(p)
			out[filepath.ToSlash(name)] = strings.Split(string(b), "\n")
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}
