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

// File は、1つのファイルの変更。Text は、そのファイルの差分の全体。消したファイルは含めない。
type File struct {
	Name    string
	New     bool
	Added   []Line
	Removed []string
	Text    string
}

var hunk = regexp.MustCompile(`^@@ -\S+ \+(\d+)`)

// Parse は、差分 text をファイルごとに分ける。
func Parse(text string) []File {
	var out []File
	for _, part := range strings.Split("\n"+text, "\ndiff --git ")[1:] {
		f := File{Text: "diff --git " + strings.TrimSuffix(part, "\n") + "\n"}
		n, body := 0, false
		for l := range strings.SplitSeq(f.Text, "\n") {
			switch m := hunk.FindStringSubmatch(l); {
			case m != nil:
				n, _ = strconv.Atoi(m[1])
				body = true
			case !body:
				if name, ok := strings.CutPrefix(l, "+++ b/"); ok {
					f.Name = name
				}
				f.New = f.New || strings.HasPrefix(l, "new file mode")
			case strings.HasPrefix(l, "+"):
				f.Added = append(f.Added, Line{n, l[1:]})
				n++
			case strings.HasPrefix(l, "-"):
				f.Removed = append(f.Removed, l[1:])
			case !strings.HasPrefix(l, `\`):
				n++
			}
		}
		if f.Name != "" {
			out = append(out, f)
		}
	}
	return out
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
