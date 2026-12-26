// Package claims は、PR の文、コメント、文書が言っていることを確かめるために読むものを、差分から集める。モデルは使わない。
//
// CLAUDE.md、REVIEW.md、docs/requirements.md は丸ごと渡さず、この差分に関係する決まり、受入条件の行、古くなるかもしれない文だけを
// 抜き出す。
package claims

import (
	"cmp"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"kaidoku-review/internal/diff"
)

const (
	requirements = "docs/requirements.md"
	maxStale     = 18  // 古くなるかもしれない文の数
	maxLine      = 700 // 抜き出す行の長さ（バイト）
	maxData      = 30  // 一覧に出す、実験のデータの数
)

// Sources は、視点に渡すもの。Rules は決まりと受入条件と文、Diff は差分、Omitted は上限のために全部は渡さないファイル、
// Coverage は変えた行のうち渡す分。
type Sources struct {
	Rules, Diff string
	Omitted     []string
	Coverage    diff.Coverage
}

// Collect は、src（変えたあとのソース）と差分 files、PR の本文 body から、渡すものを集める。差分は limit バイトまで。
func Collect(src string, files []diff.File, body string, limit int) Sources {
	all := files
	files = slices.DeleteFunc(slices.Clone(files), func(f diff.File) bool { return !Readable(f.Name) })
	var b strings.Builder
	section := func(title string, lines []string) {
		if len(lines) > 0 {
			fmt.Fprintf(&b, "\n## %s\n%s\n", title, strings.Join(lines, "\n"))
		}
	}
	rows := conditions(src, body)
	section("この差分に関係する決まり", clauses(src, files, Acceptance(body) != ""))
	section("PR が挙げた受入条件", rows)
	section("変えたものに触れている、この PR が変えていない文（古くなっているかもしれない）", stale(src, files))
	section("実験のデータ", data(src, all))
	d, omitted := pick(files, Acceptance(body) != "", limit)
	return Sources{b.String(), d, omitted, diff.Cover(files, d)}
}

// Readable は、name を差分として読ませるかを返す。生成したもの、lockfile、計測の生のデータは除く。
func Readable(name string) bool {
	for _, p := range []string{"internal/gen/", "ui/src/gen/"} {
		if strings.HasPrefix(name, p) {
			return false
		}
	}
	return !strings.Contains(name, "/results/") && !strings.Contains(name, "/testdata/") && !strings.HasSuffix(name, ".pb.go") && !strings.HasSuffix(name, ".sum") &&
		!strings.HasSuffix(name, "package-lock.json") && texts.MatchString(name)
}

var texts = regexp.MustCompile(`(\.(go|c|h|tsx?|css|md|ya?ml|proto|sh|py|toml|mod|json)|Dockerfile[\w.]*)$`)

// Experiment は、name が実験の記録かその道具かを返す。
func Experiment(name string) bool {
	return strings.HasPrefix(name, "docs/experiments/") || strings.HasPrefix(name, "experiments/")
}

var (
	heading = regexp.MustCompile(`(?ms)^## 対応する受入条件[ \t]*\r?\n(.*?)(?:^## |\z)`)
	comment = regexp.MustCompile(`(?s)<!--.*?-->`)
	noRows  = regexp.MustCompile("^[-*` ]*(なし|ない|該当なし|受入条件は変|[^\\n]{0,60}変え(ない|ません|ていない))")
)

// Acceptance は、PR の本文の「対応する受入条件」の中身を返す。対応するものがないと書いてあれば空。
func Acceptance(body string) string {
	m := heading.FindStringSubmatch(body)
	if m == nil {
		return ""
	}
	s := strings.TrimSpace(comment.ReplaceAllString(m[1], ""))
	if noRows.MatchString(s) {
		return ""
	}
	return s
}

var quoted = regexp.MustCompile(`「([^「」]{6,})」`)

// conditions は、PR が挙げた受入条件にあたる、要件の表の行を返す。
func conditions(src, body string) []string {
	said := Acceptance(body)
	if said == "" {
		return nil
	}
	var quotes []string
	for _, m := range quoted.FindAllStringSubmatch(said, -1) {
		quotes = append(quotes, m[1])
	}
	var out []string
	for i, l := range lines(src, requirements) {
		if !strings.HasPrefix(l, "|") {
			continue
		}
		first := strings.TrimSpace(strings.Split(l, "|")[1])
		if len(first) >= 18 && strings.Contains(said, first) || slices.ContainsFunc(quotes, func(q string) bool { return strings.Contains(l, q) }) {
			out = append(out, entry(requirements, i, l))
		}
	}
	return out
}

func entry(name string, i int, l string) string {
	l = strings.TrimSpace(l)
	if len(l) > maxLine {
		l = strings.ToValidUTF8(l[:maxLine], "") + "…"
	}
	return fmt.Sprintf("- %s:%d `%s`", name, i+1, strings.ReplaceAll(l, "`", ""))
}

func lines(src, name string) []string {
	b, err := os.ReadFile(filepath.Join(src, name))
	if err != nil {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
}

// clause は、決まりの1行。File の中で Text から始まる箇条書き。When は、その決まりが差分に関係するか。
type clause struct {
	File, Text string
	When       func(files []diff.File, acceptance bool) bool
}

func anyFile(match func(string) bool) func([]diff.File, bool) bool {
	return func(files []diff.File, _ bool) bool {
		return slices.ContainsFunc(files, func(f diff.File) bool { return match(f.Name) })
	}
}

var kubernetes = regexp.MustCompile(`(//|#|\*).*(kube|Kubernetes|etcd|\bv1\.\d+)`)

var (
	withConditions = func(_ []diff.File, acceptance bool) bool { return acceptance }
	withCode       = anyFile(func(n string) bool { return !strings.HasSuffix(n, ".md") })
	withExperiment = anyFile(Experiment)
	withPort       = anyFile(func(n string) bool {
		return strings.HasPrefix(n, "internal/core/port/") || strings.HasPrefix(n, "internal/core/contract/")
	})
	withKubernetes = func(files []diff.File, _ bool) bool {
		return slices.ContainsFunc(files, func(f diff.File) bool {
			return !strings.HasSuffix(f.Name, ".md") && !strings.HasSuffix(f.Name, "_test.go") && !strings.HasPrefix(f.Name, "ui/") &&
				slices.ContainsFunc(f.Added, func(l diff.Line) bool { return kubernetes.MatchString(l.Text) })
		})
	}
)

const experimentRules = "docs/experiments/README.md"

// Clauses は、抜き出す決まり。文を変えて合わなくなったら、Missing が知らせる。
var Clauses = []clause{
	{"REVIEW.md", "PR 本文の「対応する受入条件」に挙げた行ごとに", withConditions},
	{"REVIEW.md", "要件（`docs/requirements.md`）の受入条件を満たさなくなる変更", withConditions},
	{"REVIEW.md", "コードの変更で `CLAUDE.md`、", withCode},
	{"REVIEW.md", "Kubernetes の挙動を前提にしたコード", withKubernetes},
	{"REVIEW.md", "拡張点を足したり変えたりしたのに", withPort},
	{experimentRules, "受入条件の判定は、要件の定義どおりに行う", withExperiment},
	{experimentRules, "正しさの根拠には、規則の入力とは別の観測を使う", withExperiment},
	{experimentRules, "受入条件を確かめるテストは、選んだ案の規則で動かす", withExperiment},
	{experimentRules, "記録の値は、`experiments/", withExperiment},
	{experimentRules, "推測と、下調べで見込んだことは", withExperiment},
}

func clauses(src string, files []diff.File, acceptance bool) []string {
	var out []string
	for _, c := range Clauses {
		if !c.When(files, acceptance) {
			continue
		}
		if i := c.find(src); i >= 0 {
			out = append(out, entry(c.File, i, lines(src, c.File)[i]))
		}
	}
	return out
}

func (c clause) find(src string) int {
	return slices.IndexFunc(lines(src, c.File), func(l string) bool { return strings.HasPrefix(l, "- "+c.Text) })
}

// Missing は、文書の文が変わって見つからなくなった決まりを返す。
func Missing(src string) []string {
	var out []string
	for _, c := range Clauses {
		if c.find(src) < 0 {
			out = append(out, c.File+": "+c.Text)
		}
	}
	return out
}

var token = regexp.MustCompile(`--[a-z][\w-]{2,}|[A-Za-z_][\w./-]{2,}\w|[ァ-ヶー]{3,}|\p{Han}{2,}`)

// stale は、変えたものに触れている文書の行のうち、この差分が変えていないものを、近い順に返す。珍しい語が重なるほど近いとみなす。
func stale(src string, files []diff.File) []string {
	type line struct {
		file   string
		n      int
		text   string
		tokens []string
	}
	var docs []line
	seen := map[string]int{} // 語が出てくる行の数
	changed := map[string]map[int]bool{}
	weight := map[string]float64{}
	referenced := map[string]bool{}
	for _, f := range files {
		if strings.HasSuffix(f.Name, ".md") {
			changed[f.Name] = map[int]bool{}
			for _, l := range f.Added {
				changed[f.Name][l.N] = true
			}
			if Experiment(f.Name) {
				continue
			}
		}
		weigh := func(text string, w float64) {
			for _, t := range token.FindAllString(text, -1) {
				weight[t] = max(weight[t], w)
			}
		}
		weigh(f.Name+" "+path.Dir(f.Name)+" "+path.Base(f.Name), 1.5)
		if strings.HasSuffix(f.Name, "_test.go") || strings.Contains(f.Name, ".test.") {
			continue
		}
		for _, l := range f.Added {
			weigh(l.Text, 1)
		}
		// 消した行の語は、文書のほうだけに残っていることが多い。
		for _, l := range f.Removed {
			weigh(l, 1.5)
		}
		for _, l := range lines(src, f.Name) {
			for _, m := range docName.FindAllString(l, -1) {
				referenced[m] = true
			}
		}
	}
	for _, name := range documents(src) {
		for i, l := range lines(src, name) {
			ts := token.FindAllString(l, -1)
			slices.Sort(ts)
			ts = slices.Compact(ts)
			for _, t := range ts {
				seen[t]++
			}
			if !changed[name][i+1] && prose.MatchString(l) {
				docs = append(docs, line{name, i, l, ts})
			}
		}
	}
	score := func(l line) float64 {
		s, hits := 0.0, 0
		for _, t := range l.tokens {
			if w, ok := weight[t]; ok && seen[t] <= 30 {
				s += w * math.Log(200/float64(seen[t]))
				hits++
			}
		}
		if hits < 2 {
			return 0
		}
		// 長い行は、語が多いだけで点が上がる。
		s /= math.Sqrt(math.Max(4, float64(len(l.tokens))))
		if referenced[l.file] {
			s *= 1.5
		}
		return s
	}
	scores := map[int]float64{}
	order := []int{}
	for i, l := range docs {
		if s := score(l); s > 3 {
			scores[i] = s
			order = append(order, i)
		}
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(scores[b], scores[a]) })
	var out []string
	for _, i := range order[:min(len(order), maxStale)] {
		out = append(out, entry(docs[i].file, docs[i].n, docs[i].text))
	}
	return out
}

// prose は、文のある行。コードや表の値だけの行は、事実を述べていないので見ない。
var prose = regexp.MustCompile(`\p{Hiragana}`)

var docName = regexp.MustCompile(`docs/[\w./-]+\.md`)

// documents は、コードの変更で古くなりうる文書を返す。実験の記録は、そのときの結果なので含めない。
func documents(src string) []string {
	out := []string{"CLAUDE.md", "README.md", requirements}
	for _, dir := range []string{"docs/decisions", "docs/development"} {
		found, _ := filepath.Glob(filepath.Join(src, dir, "*.md"))
		for _, p := range found {
			out = append(out, dir+"/"+filepath.Base(p))
		}
	}
	return out
}

var experimentDir = regexp.MustCompile(`\bexperiments/([\w-]+)`)

// data は、変えた実験の記録に関係する results/ の一覧を返す。この PR が変えたファイルを先に、残りはディレクトリごとに出す。中身は、
// モデルが要るものだけを読む。
func data(src string, files []diff.File) []string {
	var names, out []string
	add := func(text string) {
		for _, m := range experimentDir.FindAllStringSubmatch(text, -1) {
			if !slices.Contains(names, m[1]) {
				names = append(names, m[1])
			}
		}
	}
	for _, f := range files {
		switch {
		case strings.HasPrefix(f.Name, "experiments/"):
			add(f.Name)
			if strings.Contains(f.Name, "/results/") {
				out = append(out, "- src/"+f.Name+"（この PR が変えた）")
			}
		case strings.HasPrefix(f.Name, "docs/experiments/"):
			for _, l := range f.Added {
				add(strings.ReplaceAll(l.Text, "docs/experiments/", ""))
			}
		}
	}
	for _, n := range names {
		_ = filepath.WalkDir(filepath.Join(src, "experiments", n, "results"), func(p string, d fs.DirEntry, err error) error {
			if err != nil || !d.IsDir() {
				return nil
			}
			found, _ := os.ReadDir(p)
			if n := len(slices.DeleteFunc(found, fs.DirEntry.IsDir)); n > 0 {
				rel, _ := filepath.Rel(src, p)
				out = append(out, fmt.Sprintf("- src/%s/（%d ファイル）", filepath.ToSlash(rel), n))
			}
			return nil
		})
	}
	return out[:min(len(out), maxData)]
}

// pick は、files の差分を limit バイトまでつなぎ、全部は入らないファイルの名前を返す。実験の記録を先にし、確かめる受入条件があれば、
// 半分までをテストに使う。残りは、Kubernetes の動きを書いたファイルと中心のパッケージを先にする。
func pick(files []diff.File, acceptance bool, limit int) (string, []string) {
	var records, tests, code []diff.File
	for _, f := range files {
		switch n := f.Name; {
		case strings.HasPrefix(n, "docs/experiments/"):
			records = append(records, f)
		case strings.HasSuffix(n, "_test.go"), strings.Contains(n, ".test."), strings.Contains(n, "/contract/"), strings.HasPrefix(n, "ui/e2e/"):
			tests = append(tests, f)
		default:
			code = append(code, f)
		}
	}
	first := func(f diff.File) int {
		if withKubernetes([]diff.File{f}, false) || strings.HasPrefix(f.Name, "internal/core/") {
			return 0
		}
		return 1
	}
	size := func(a, b diff.File) int { return cmp.Compare(len(a.Text), len(b.Text)) }
	slices.SortStableFunc(tests, size)
	slices.SortStableFunc(code, func(a, b diff.File) int { return cmp.Or(cmp.Compare(first(a), first(b)), size(a, b)) })
	var b strings.Builder
	var omitted []string
	take := func(files []diff.File, limit int) {
		text, rest := diff.Fit(files, limit)
		b.WriteString(text)
		omitted = append(omitted, rest...)
	}
	take(records, limit)
	if acceptance {
		take(tests, (limit-b.Len())/2)
		take(code, limit-b.Len())
	} else {
		take(slices.Concat(code, tests), limit-b.Len())
	}
	return b.String(), omitted
}
