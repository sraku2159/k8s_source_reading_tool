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

// GoMinor は goMinor。
var GoMinor = goMinor

// ServerArgs は、Delve のバージョン version に渡す引数（usage.args）と、TCP で待ち受けるかを返す。
func ServerArgs(version string) (args []string, tcp bool) {
	u := usageOf(version)
	return u.args(""), u.Listen == listenTCPLocalhost
}

// ListenAddress は、dlv の出力 output に出た TCP の番地を返す。まだなければ空を返す。
func ListenAddress(version, output string) string {
	_, addr, _ := usageOf(version).Listen.address("", output)
	return addr
}

func usageOf(version string) usage {
	for _, v := range Builtin().versions {
		if v.ID == version {
			return v.Value
		}
	}
	return usage{}
}
