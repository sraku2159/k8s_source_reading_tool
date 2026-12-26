package diff

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// Share は、files の差分を、合わせて limit バイトに収まるように分け合い、files と同じ順に返す。score の高いファイルほど多く分け、使い
// 切らなかった分はほかのファイルに回す。既存のファイルの変更を先に、少なくとも limit の6割まで入れる。全部は入らないファイルは、score の
// 高い変更から入れ、名前を2つ目に返す。
func Share(files []File, limit int, score func(File) int) ([]string, []string) {
	var known, added []int
	size := map[bool]int{}
	for i, f := range files {
		size[f.New] += len(f.Text)
		if f.New {
			added = append(added, i)
		} else {
			known = append(known, i)
		}
	}
	out := make([]string, len(files))
	var omitted []string
	used := 0
	fill := func(group []int, limit int) {
		weight, sum := map[int]int{}, 0
		for _, i := range group {
			weight[i] = 1 + min(score(files[i]), 9)
			sum += weight[i]
		}
		// 重みに比べて小さいものから入れ、余りをあとのものに回す。
		slices.SortStableFunc(group, func(a, b int) int { return cmp.Compare(len(files[a].Text)*weight[b], len(files[b].Text)*weight[a]) })
		left := limit
		for _, i := range group {
			t := cut(files[i], left*weight[i]/sum, score)
			if len(t) < len(files[i].Text) {
				omitted = append(omitted, files[i].Name)
			}
			out[i] = t
			left -= len(t)
			used += len(t)
			sum -= weight[i]
		}
	}
	fill(known, max(limit-size[true], limit*3/5))
	fill(added, limit-used)
	return out, omitted
}

// hunks は、差分 f を、見出しと、変更のまとまりに分ける。新しいファイルは1つのまとまりなので、いちばん外側の宣言ごとに分ける。
func hunks(f File) (string, []string) {
	at := strings.Index(f.Text, "\n@@")
	if at < 0 {
		return f.Text, nil
	}
	head, body := f.Text[:at+1], f.Text[at+1:]
	var out []string
	if !f.New {
		for h := range strings.SplitSeq("\n"+strings.TrimSuffix(body, "\n"), "\n@@") {
			if h != "" {
				out = append(out, "@@"+h+"\n")
			}
		}
		return head, out
	}
	first := 0
	for i, a := range f.Added {
		if last := i == len(f.Added)-1; last || strings.HasPrefix(a.Text, "}") || strings.HasPrefix(a.Text, ")") {
			var b strings.Builder
			fmt.Fprintf(&b, "@@ -0,0 +%d,%d @@\n", f.Added[first].N, i+1-first)
			for _, l := range f.Added[first : i+1] {
				b.WriteString("+" + l.Text + "\n")
			}
			out = append(out, b.String())
			first = i + 1
		}
	}
	return head, out
}

// cut は、差分 f から、limit バイトに入る変更を、score の高いものから選び、もとの順に返す。1つも入らなければ、最初に選んだ変更を
// 途中の行まで入れる。
func cut(f File, limit int, score func(File) int) string {
	if len(f.Text) <= limit {
		return f.Text
	}
	head, hs := hunks(f)
	order, points := make([]int, len(hs)), make([]int, len(hs))
	for i, h := range hs {
		order[i] = i
		added, removed := changes(h)
		points[i] = score(File{Name: f.Name, New: f.New, Added: added, Removed: removed})
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(points[b], points[a]) })
	left := limit - len(head)
	keep := map[int]string{}
	for _, i := range order {
		if len(hs[i]) <= left {
			keep[i] = hs[i]
			left -= len(hs[i])
		} else if len(keep) == 0 && left > 0 {
			t := hs[i][:left]
			if n := strings.LastIndexByte(t, '\n'); n > strings.IndexByte(hs[i], '\n') {
				keep[i] = t[:n+1]
				left -= n + 1
			}
		}
	}
	if len(keep) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(head)
	for i := range hs {
		b.WriteString(keep[i])
	}
	return b.String()
}
