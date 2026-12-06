package query

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Remap は、oldRoot の行を指す問い合わせを newRoot の行に置き換える。
// 同じファイルの中で、文字列が同じ行のうち元の行番号に一番近いものを選ぶ。
func Remap(qs []Query, oldRoot, newRoot string) ([]Query, error) {
	cache := map[string][]string{}
	lines := func(root, rel string) ([]string, error) {
		key := root + "\x00" + rel
		if ls, ok := cache[key]; ok {
			return ls, nil
		}
		b, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			return nil, err
		}
		ls := strings.Split(string(b), "\n")
		cache[key] = ls
		return ls, nil
	}
	mapLine := func(rel string, line int) (int, error) {
		old, err := lines(oldRoot, rel)
		if err != nil {
			return 0, err
		}
		if line < 1 || line > len(old) {
			return 0, fmt.Errorf("%s:%d out of range", rel, line)
		}
		nw, err := lines(newRoot, rel)
		if err != nil {
			return 0, err
		}
		return nearestSame(nw, old[line-1], line)
	}
	out := make([]Query, 0, len(qs))
	for _, q := range qs {
		n, err := mapLine(q.File, q.Line)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", q.Name, err)
		}
		q.Line = n
		mapLocs := func(locs []string) ([]string, error) {
			if locs == nil {
				return nil, nil
			}
			out := make([]string, 0, len(locs))
			for _, w := range locs {
				i := strings.LastIndex(w, ":")
				l, err := strconv.Atoi(w[i+1:])
				if err != nil {
					return nil, fmt.Errorf("%s: bad location %q", q.Name, w)
				}
				n, err := mapLine(w[:i], l)
				if err != nil {
					return nil, fmt.Errorf("%s: %w", q.Name, err)
				}
				out = append(out, fmt.Sprintf("%s:%d", w[:i], n))
			}
			return out, nil
		}
		if q.Want, err = mapLocs(q.Want); err != nil {
			return nil, err
		}
		if q.Via, err = mapLocs(q.Via); err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, nil
}

// nearestSame は text と同じ行を探す。見つからなければ、"{" より前の部分が同じ行を探す
// （"type T struct {" が "type T struct{}" に変わった場合など）。
func nearestSame(lines []string, text string, near int) (int, error) {
	if n, err := nearest(lines, near, func(l string) bool { return l == text }); err == nil {
		return n, nil
	}
	head := declHead(text)
	n, err := nearest(lines, near, func(l string) bool { return declHead(l) == head })
	if err != nil {
		return 0, fmt.Errorf("line %q not found", text)
	}
	return n, nil
}

func declHead(s string) string {
	if i := strings.Index(s, "{"); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

func nearest(lines []string, near int, match func(string) bool) (int, error) {
	best, dist := 0, -1
	for i, l := range lines {
		if !match(l) {
			continue
		}
		d := i + 1 - near
		if d < 0 {
			d = -d
		}
		if dist < 0 || d < dist {
			best, dist = i+1, d
		}
	}
	if dist < 0 {
		return 0, fmt.Errorf("not found")
	}
	return best, nil
}
