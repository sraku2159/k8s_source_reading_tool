package delve

import "github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"

// WithProbeShifts は、関数の名前で置いたブレークポイントの番地の直し方を shifts に替えた Debugger を返す。d は変えない。
// amd64 では eBPF の入口の uprobe と番地が重ならず置き直しが起きないので、テストで置き直しの道を通すために使う。
func (d *Debugger) WithProbeShifts(shifts func(domain.Process, string) (func([]uint64) ([]uint64, bool), error)) *Debugger {
	c := *d
	c.shifts = func(p domain.Process, fn string) (shiftFunc, error) {
		f, err := shifts(p, fn)
		return f, err
	}
	return &c
}
