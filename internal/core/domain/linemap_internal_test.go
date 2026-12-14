package domain

import "testing"

// TestMatchLinesLimit は、行の差が上限を超えると組を返さず、上限の内なら返すことを確かめる。
func TestMatchLinesLimit(t *testing.T) {
	// 同じ行 "k" を中ほどに残し、前後の行をすべて変える。行の差は 2*(4+4) = 16。
	a := []string{"a1", "a2", "a3", "a4", "k", "a5", "a6", "a7", "a8"}
	b := []string{"b1", "b2", "b3", "b4", "k", "b5", "b6", "b7", "b8"}
	if got := matchLines(a, b, 15); got != nil {
		t.Errorf("matchLines with limit 15 = %v, want nil", got)
	}
	got := matchLines(a, b, 16)
	if len(got) != 1 || got[0] != [2]int{4, 4} {
		t.Errorf("matchLines with limit 16 = %v, want [[4 4]]", got)
	}
}
