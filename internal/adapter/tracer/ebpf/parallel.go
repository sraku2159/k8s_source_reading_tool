//go:build linux

package ebpf

import "sync"

// mapInOrder は in の要素ごとに f を呼び、結果を in の順に返す。workers 個までの goroutine で並べて呼ぶ（in を
// workers 個のかたまりに分ける）。f は並行に呼ばれてよいものにする。in が短いときは、goroutine を起こす手間の方が
// 大きいので、呼び出した goroutine だけで呼ぶ。
func mapInOrder[T, U any](in []T, workers int, f func(T) U) []U {
	out := make([]U, len(in))
	workers = min(workers, len(in)/minPerWorker)
	if workers <= 1 {
		for i, x := range in {
			out[i] = f(x)
		}
		return out
	}
	size := (len(in) + workers - 1) / workers
	var wg sync.WaitGroup
	for lo := 0; lo < len(in); lo += size {
		hi := min(lo+size, len(in))
		wg.Go(func() {
			for i := lo; i < hi; i++ {
				out[i] = f(in[i])
			}
		})
	}
	wg.Wait()
	return out
}

// minPerWorker は、mapInOrder が1つの goroutine に任せる要素の数の下限。
const minPerWorker = 16
