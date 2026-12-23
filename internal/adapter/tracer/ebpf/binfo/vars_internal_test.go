package binfo

import "testing"

// コンパイラが名前を付けた戻り値だけを、名前で見分ける。
func TestUnnamedResult(t *testing.T) {
	for name, want := range map[string]bool{"~r0": true, "~b1": true, "n": false, "r0": false, "~p0": false} {
		if got := unnamedResult(name); got != want {
			t.Errorf("unnamedResult(%q) = %v, want %v", name, got, want)
		}
	}
}
