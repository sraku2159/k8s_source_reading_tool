package ebpf

import (
	"fmt"
	"io"
	"os"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/binfo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/space"
)

// classifier は、プロセス pid のアドレスの空間を決める部品を作る（docs/experiments/0027-memory-space.md の案B）。
// バイナリのセクションは bias を足して実行時のアドレスにする。ヒープのアリーナの表は、対象の /proc/<pid>/mem から読む。
// メモリを開けないか、表の形が分からなければ、セクションに入らないアドレスは分からないままにする（値の記録は続ける）。
// 返す io.Closer は、取り外すときに閉じる。
func classifier(bin *binfo.Binary, pid int, bias uint64) (space.Classifier, io.Closer) {
	var c space.Classifier
	for _, s := range bin.Sections() {
		c.Sections = append(c.Sections, space.Section{Range: space.Range{Lo: s.Lo + bias, Hi: s.Hi + bias}, Space: s.Space})
	}
	h, err := bin.HeapArenas()
	if err != nil {
		return c, nopCloser{}
	}
	mem, err := os.Open(fmt.Sprintf("/proc/%d/mem", pid))
	if err != nil {
		return c, nopCloser{}
	}
	c.Arenas = space.NewMemArenas(mem, space.HeapArenas{L1: h.L1 + bias, Base: h.Base, Shift: h.Shift, L2Entries: h.L2Entries})
	return c, mem
}

type nopCloser struct{}

func (nopCloser) Close() error { return nil }
