package diff

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// Fit は、まず全部のファイルの変えた行 lines を limit バイトまでに分け合って入れ、残りで、score の高いファイルから順に、まわりの行も
// 含む whole に替える。全部は渡さないファイルの名前を、1行も入らなかったものから順に文の最後に書き、2つ目にも返す。
func Fit(whole, lines []File, limit int, score func(File) int) (string, []string) {
	share := func(limit int) ([]string, []string, string) {
		parts, omitted := Share(lines, limit, score)
		none := map[string]bool{}
		for i, f := range lines {
			none[f.Name] = parts[i] == ""
		}
		slices.SortStableFunc(omitted, func(a, b string) int {
			switch {
			case none[a] == none[b]:
				return 0
			case none[a]:
				return -1
			default:
				return 1
			}
		})
		return parts, omitted, omittedNote(omitted)
	}
	parts, omitted, note := share(limit)
	for room := limit; room+len(note) > limit; {
		room = limit - len(note)
		parts, omitted, note = share(room)
	}
	left := limit - len(note)
	for _, p := range parts {
		left -= len(p)
	}
	full := map[string]string{}
	for _, f := range whole {
		full[f.Name] = f.Text
	}
	order := make([]int, len(lines))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(score(lines[b]), score(lines[a])) })
	for _, i := range order {
		name := lines[i].Name
		if more := len(full[name]) - len(parts[i]); more > 0 && more <= left && !slices.Contains(omitted, name) {
			parts[i], left = full[name], left-more
		}
	}
	return strings.Join(parts, "") + note, omitted
}

// maxOmitted は、全部は入りきらなかったファイルのうち、名前を書く数。
const maxOmitted = 30

func omittedNote(names []string) string {
	if len(names) == 0 {
		return ""
	}
	more := ""
	if n := len(names) - maxOmitted; n > 0 {
		names, more = names[:maxOmitted], fmt.Sprintf("、ほか %d 個", n)
	}
	return "\n# 全部は入りきらなかったファイル: " + strings.Join(names, "、") + more + "\n"
}
