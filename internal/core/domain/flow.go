package domain

// FlowProtocol は接続のプロトコル。
type FlowProtocol string

const (
	FlowTCP  FlowProtocol = "tcp"
	FlowUDP  FlowProtocol = "udp"
	FlowSCTP FlowProtocol = "sctp"
)

// FlowHook は、接続を観測した netfilter のフック。
type FlowHook string

const (
	// FlowPrerouting は、Node の外（Pod や別の Node）から来た接続。
	FlowPrerouting FlowHook = "prerouting"
	// FlowLocalOut は、Node の中のプロセスから出た接続。
	FlowLocalOut FlowHook = "local-out"
)

// FlowTuple は、片方の向きの送り元と宛先。IP は文字列の表記（例: 10.96.0.100）。
type FlowTuple struct {
	SrcIP   string
	SrcPort int
	DstIP   string
	DstPort int
}

// FlowFacts は、宛先が書き換わった接続の最初のパケットで観測したこと（docs/decisions/0030-service-access-events.md）。
// Original の宛先が元の宛先（ClusterIP:port など）、Reply の送り元が書き換えた先（届いた Pod の IP:port）。
// 当たったルールの名前は持たない。関連付けのルールが Original と Reply から求める。
type FlowFacts struct {
	Protocol FlowProtocol
	Hook     FlowHook
	Original FlowTuple
	Reply    FlowTuple
}
