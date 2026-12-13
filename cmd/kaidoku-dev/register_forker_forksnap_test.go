//go:build linux && (amd64 || arm64)

package main

import "testing"

// -use forker=forksnap で、ヘルパーを使う作り方を選べる（作るだけではヘルパーを起動しない）。
func TestForkerForksnap(t *testing.T) {
	f, err := forkers.Select(Env{}, map[string]string{"forker": "forksnap"})
	if err != nil {
		t.Fatal(err)
	}
	if f == nil {
		t.Fatal("-use forker=forksnap gave nil")
	}
}
