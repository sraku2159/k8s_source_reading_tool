package commitcache_test

import (
	"errors"
	"slices"
	"strconv"
	"sync"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/commitcache"
)

// 8件まで覚え、超えたら、先に覚えたものから忘れる。使っても順番は変わらない。
func TestLoadKeepsEightCommits(t *testing.T) {
	var c commitcache.Cache[string]
	var read []string
	load := func(commit string) {
		t.Helper()
		got, err := c.Load(commit, func() (string, error) {
			read = append(read, commit)
			return "value of " + commit, nil
		})
		if err != nil || got != "value of "+commit {
			t.Errorf("Load(%s) = %q, %v", commit, got, err)
		}
	}
	var first []string
	for i := range 8 {
		first = append(first, strconv.Itoa(i))
	}
	for _, commit := range slices.Concat(first, first) {
		load(commit)
	}
	if !slices.Equal(read, first) {
		t.Errorf("read %v, want %v once each", read, first)
	}
	read = nil
	for _, commit := range []string{"8", "1", "0", "1"} { // 8 で 0 を、0 で 1 を忘れる
		load(commit)
	}
	if want := []string{"8", "0", "1"}; !slices.Equal(read, want) {
		t.Errorf("read %v after the cache was full, want %v", read, want)
	}
}

func TestLoadDoesNotKeepErrors(t *testing.T) {
	var c commitcache.Cache[int]
	broken := errors.New("disk error")
	if got, err := c.Load("a", func() (int, error) { return 1, broken }); !errors.Is(err, broken) || got != 0 {
		t.Errorf("Load = %d, %v, want 0 and %v", got, err, broken)
	}
	if got, err := c.Load("a", func() (int, error) { return 2, nil }); err != nil || got != 2 {
		t.Errorf("Load after an error = %d, %v, want 2", got, err)
	}
}

// 同時に読み取っても、どの呼び出しにも、先に覚えた1つの値を返す。
func TestLoadConcurrently(t *testing.T) {
	const n = 4
	var c commitcache.Cache[*int]
	var started, done sync.WaitGroup
	started.Add(n)
	got := make([]*int, n)
	for i := range n {
		done.Go(func() {
			got[i], _ = c.Load("a", func() (*int, error) {
				started.Done()
				started.Wait() // すべての read が重なるまで待つ
				return &i, nil
			})
		})
	}
	done.Wait()
	for _, p := range got {
		if p != got[0] {
			t.Errorf("Load returned different values: %v", got)
		}
	}
}
