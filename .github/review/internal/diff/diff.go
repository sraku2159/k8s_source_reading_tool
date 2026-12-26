// Package diff は、git diff の出力を、ファイルごとの足した行と消した行に分ける。
package diff

import (
	"regexp"
	"strconv"
	"strings"
)

// Line は、変えたあとのファイルの行番号と、その行。
type Line struct {
	N    int
	Text string
}

// File は、1つのファイルの変更。Text は、モデルに渡すための差分の全体。git の見出し（4〜5行）は、渡せる行を減らすので、名前の1行に
// 縮める。消したファイルは含めない。
type File struct {
	Name    string
	New     bool
	Added   []Line
	Removed []string
	Text    string
}

var hunk = regexp.MustCompile(`^@@ -\S+ \+(\d+)`)

// Text の見出しで、ファイルの名前の前と、名前を変えたファイルの前の名前の前に付くもの。
const (
	nameMark = "+++ b/"
	oldMark  = " （前の名前: "
)

// Parse は、git diff の出力 text をファイルごとに分ける。
func Parse(text string) []File {
	var out []File
	for _, part := range strings.Split("\n"+text, "\ndiff --git ")[1:] {
		head, body, _ := strings.Cut(strings.TrimSuffix(part, "\n")+"\n", "\n@@")
		f, old := File{}, ""
		for l := range strings.SplitSeq(head, "\n") {
			if name, ok := strings.CutPrefix(l, nameMark); ok {
				f.Name = name
			}
			if name, ok := strings.CutPrefix(l, "rename from "); ok {
				old = oldMark + name + "）"
			}
			f.New = f.New || strings.HasPrefix(l, "new file mode")
		}
		if f.Name == "" {
			continue
		}
		f.Added, f.Removed = changes("@@" + body)
		f.Text = nameMark + f.Name + old + "\n@@" + body
		out = append(out, f)
	}
	return out
}

// changes は、変更のまとまり（@@ から始まるもの）を並べた body の、足した行と消した行を返す。
func changes(body string) (added []Line, removed []string) {
	n := 0
	for l := range strings.SplitSeq(body, "\n") {
		switch m := hunk.FindStringSubmatch(l); {
		case m != nil:
			n, _ = strconv.Atoi(m[1])
		case strings.HasPrefix(l, "+"):
			added = append(added, Line{n, l[1:]})
			n++
		case strings.HasPrefix(l, "-"):
			removed = append(removed, l[1:])
		case !strings.HasPrefix(l, `\`):
			n++
		}
	}
	return added, removed
}

// Changed は、足した行と消した行の数を返す。
func (f File) Changed() int { return len(f.Added) + len(f.Removed) }

// Coverage は、変えた行のうち、モデルに渡した分。Missing は、変えた行を1行も渡していないファイルの数。
type Coverage struct {
	Files   int `json:"files"`
	Missing int `json:"missing"`
	Lines   int `json:"lines"`
	Given   int `json:"given"`
}

// Cover は、files のうち、Text をつないだ文 text に入っている分を数える。
func Cover(files []File, text string) Coverage {
	given := map[string]int{}
	for part := range strings.SplitSeq("\n"+text, "\n"+nameMark) {
		head, body, _ := strings.Cut(part, "\n@@")
		name, _, _ := strings.Cut(head, oldMark)
		added, removed := changes("@@" + body)
		given[name] = len(added) + len(removed)
	}
	c := Coverage{Files: len(files)}
	for _, f := range files {
		c.Lines += f.Changed()
		c.Given += given[f.Name]
		if given[f.Name] == 0 && f.Changed() > 0 {
			c.Missing++
		}
	}
	return c
}

// Fit は、files の差分を、並んだ順に limit バイトまでつなぎ、入りきらずに全部は渡さないファイルの名前を返す。残りに入らないファイルは、
// 入るところまでの変更（@@ のまとまり）だけを入れる。
func Fit(files []File, limit int) (string, []string) {
	var b strings.Builder
	var omitted []string
	for _, f := range files {
		if b.Len()+len(f.Text) <= limit {
			b.WriteString(f.Text)
			continue
		}
		omitted = append(omitted, f.Name)
		hunks := strings.SplitAfter(f.Text, "\n")
		head, used, last := 0, 0, 0
		for i, l := range hunks {
			if strings.HasPrefix(l, "@@") {
				if head == 0 {
					head = i
				}
				last = i
			}
			if used += len(l); b.Len()+used > limit {
				break
			}
		}
		if last > head {
			b.WriteString(strings.Join(hunks[:last], ""))
		}
	}
	return b.String(), omitted
}
