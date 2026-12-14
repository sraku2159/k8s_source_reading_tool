package linemap

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestAgainstGit は、本物の git diff -U0 の出力で、変えていない行がすべて中身の同じ行に移ることを確かめる。
// 正しさは、行番号の計算とは別に、前後のファイルの行の中身を比べて確かめる。
func TestAgainstGit(t *testing.T) {
	before := []string{}
	for i := 1; i <= 40; i++ {
		before = append(before, "line "+strings.Repeat("x", i))
	}
	after := []string{}
	for i, l := range before {
		n := i + 1
		switch {
		case n == 3: // 1行を書き換える
			after = append(after, "changed")
		case n == 10: // 前に2行足す
			after = append(after, "added a", "added b", l)
		case n >= 20 && n <= 22: // 3行消す
		case n == 30: // 1行を2行にする
			after = append(after, "split 1", "split 2")
		default:
			after = append(after, l)
		}
	}
	after = append(after, "tail added")

	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.go"), filepath.Join(dir, "b.go")
	write := func(p string, ls []string) {
		if err := os.WriteFile(p, []byte(strings.Join(ls, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(a, before)
	write(b, after)
	out, err := exec.Command("git", "diff", "--no-index", "-U0", a, b).Output()
	if err != nil && len(out) == 0 {
		t.Fatalf("git diff: %v", err)
	}
	hunks, err := Parse(string(out))
	if err != nil {
		t.Fatal(err)
	}

	mapped, dropped := 0, 0
	for old := 1; old <= len(before); old++ {
		nw, ok := Forward(hunks, old)
		if !ok {
			dropped++
			continue
		}
		mapped++
		if after[nw-1] != before[old-1] {
			t.Errorf("Forward(%d) = %d: %q, want %q", old, nw, after[nw-1], before[old-1])
		}
		back, ok := Backward(hunks, nw)
		if !ok || back != old {
			t.Errorf("Backward(%d) = %d, %v, want %d", nw, back, ok, old)
		}
	}
	// 変えた行は 3、20〜22、30 の5行。
	if dropped != 5 || mapped != 35 {
		t.Errorf("mapped %d, dropped %d, want 35 and 5", mapped, dropped)
	}
	for _, added := range []int{10, 11, len(after)} { // 足した行には書き換えの前の行がない
		if _, ok := Backward(hunks, added); ok {
			t.Errorf("Backward(%d) should have no line before the edit (%q)", added, after[added-1])
		}
	}
}
