package delve

import "github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"

// WithMove は、ブレークポイントのアドレスの直し方を move に替えた Debugger を返す。d は変えない。
// amd64 では eBPF の入口の uprobe とアドレスが重ならず置き直しが起きないので、テストで置き直しの道を通すために使う。
func (d *Debugger) WithMove(move func(addrs []uint64) ([]uint64, error)) *Debugger {
	c := *d
	c.movers = func(domain.Process) (addrMover, error) { return testMover(move), nil }
	return &c
}

// testMover は、関数を addrMover にする。
type testMover func(addrs []uint64) ([]uint64, error)

func (m testMover) move(addrs []uint64, _ bool) ([]uint64, error) { return m(addrs) }
func (testMover) close()                                          {}

// GoMinor は goMinor。
var GoMinor = goMinor

// ServerArgs は、Delve のバージョン version に渡す引数（usage.args）と、TCP で待ち受けるかを返す。
func ServerArgs(version string) (args []string, tcp bool) {
	u := usageOf(version)
	return u.args(""), u.Listen == listenTCPLocalhost
}

// ListenAddress は、dlv の出力 output に出た TCP のアドレスを返す。まだなければ空を返す。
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
