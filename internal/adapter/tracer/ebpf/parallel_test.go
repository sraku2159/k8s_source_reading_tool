//go:build linux

package ebpf

import (
	"slices"
	"sync/atomic"
	"testing"
)

func TestMapInOrderKeepsOrder(t *testing.T) {
	for _, n := range []int{0, 1, minPerWorker - 1, minPerWorker * 2, 1000, 1001} {
		for _, workers := range []int{0, 1, 3, 8} {
			in := make([]int, n)
			want := make([]int, n)
			for i := range in {
				in[i], want[i] = i, i*10
			}
			var calls atomic.Int64
			got := mapInOrder(in, workers, func(x int) int {
				calls.Add(1)
				return x * 10
			})
			if !slices.Equal(got, want) {
				t.Errorf("n=%d workers=%d: got %v, want %v", n, workers, got, want)
			}
			if calls.Load() != int64(n) {
				t.Errorf("n=%d workers=%d: f called %d times, want %d", n, workers, calls.Load(), n)
			}
		}
	}
}
