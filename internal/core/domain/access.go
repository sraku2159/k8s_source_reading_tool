package domain

import (
	"fmt"
	"net/netip"
	"time"
)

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
	// FlowPrerouting は、Node に入ってきた接続。Node の上の Pod から veth を通って入るものと、別の Node や外から来るもの。
	FlowPrerouting FlowHook = "prerouting"
	// FlowLocalOut は、Node の中のプロセスから出た接続。
	FlowLocalOut FlowHook = "local-out"
)

// FlowTuple は、片方の向きの送り元と宛先。IP は netip.Addr の文字列の表記（例: 10.96.0.100）。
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

// Validate は、プロトコルとフックが決まった値で、組の IP と port が読めることを確かめる。
// 満たさないときは ErrInvalidArgument を包んで返す。
func (f FlowFacts) Validate() error {
	switch f.Protocol {
	case FlowTCP, FlowUDP, FlowSCTP:
	default:
		return fmt.Errorf("flow protocol %q: %w", f.Protocol, ErrInvalidArgument)
	}
	switch f.Hook {
	case FlowPrerouting, FlowLocalOut:
	default:
		return fmt.Errorf("flow hook %q: %w", f.Hook, ErrInvalidArgument)
	}
	if err := f.Original.validate(); err != nil {
		return fmt.Errorf("flow original: %w", err)
	}
	if err := f.Reply.validate(); err != nil {
		return fmt.Errorf("flow reply: %w", err)
	}
	return nil
}

func (t FlowTuple) validate() error {
	for _, ep := range []struct {
		ip   string
		port int
	}{{t.SrcIP, t.SrcPort}, {t.DstIP, t.DstPort}} {
		if _, err := endpointOf(ep.ip, ep.port); err != nil {
			return err
		}
	}
	return nil
}

// endpointOf は IP と port を「IP:port」の表記にする（IPv6 は角括弧で囲む）。
func endpointOf(ip string, port int) (string, error) {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return "", fmt.Errorf("ip %q: %w", ip, ErrInvalidArgument)
	}
	if port < 1 || port > 65535 {
		return "", fmt.Errorf("port %d: %w", port, ErrInvalidArgument)
	}
	return netip.AddrPortFrom(addr, uint16(port)).String(), nil
}

// Keys は、接続から求まる関連付けのキーを返す。KeyServicePort は元の向きの宛先（Service の IP:port）、
// KeyEndpoint は返事の向きの送り元（届いた Pod の IP:port）。値は「プロトコル/IP:port」の表記にする
// （例: tcp/10.96.0.100:80）。Validate を通らない接続には何も返さない。
func (f FlowFacts) Keys() []CorrelationKey {
	if f.Validate() != nil {
		return nil
	}
	service, _ := endpointOf(f.Original.DstIP, f.Original.DstPort)
	endpoint, _ := endpointOf(f.Reply.SrcIP, f.Reply.SrcPort)
	prefix := string(f.Protocol) + "/"
	return []CorrelationKey{
		{Kind: KeyServicePort, Value: prefix + service},
		{Kind: KeyEndpoint, Value: prefix + endpoint},
	}
}

// Access は、Service へのアクセスなど、宛先が書き換わった接続を1つ観測したこと
// （docs/decisions/0030-service-access-events.md の案D）。プロセスがソースのある位置を実行したことを表す Event や
// Step とは別の型にする。ソースの位置、goroutine、スタック、値を持たない。
type Access struct {
	// Component は、観測した network namespace を持つコンポーネント（kube-proxy を置いた Node のコンテナなど）。
	Component ComponentName
	Time      time.Time
	Flow      FlowFacts
}

// LostEvents は、観測した側が読み手の遅れで溜めきれずに捨てた数の知らせ。Count は1以上。
type LostEvents struct {
	Component ComponentName
	Time      time.Time
	Count     int
}

// NetEvent は、接続の観測（port.NetSession）が流すもの。Access と Lost のどちらか1つだけを持つ。
type NetEvent struct {
	Access *Access
	Lost   *LostEvents
}

// Validate は、Access と Lost のどちらか1つだけを持ち、中身が決まりを満たすことを確かめる。
// 満たさないときは ErrInvalidArgument を包んで返す。
func (e NetEvent) Validate() error {
	switch {
	case (e.Access == nil) == (e.Lost == nil):
		return fmt.Errorf("net event must carry exactly one of Access and Lost: %w", ErrInvalidArgument)
	case e.Access != nil:
		return e.Access.Flow.Validate()
	case e.Lost.Count < 1:
		return fmt.Errorf("lost count %d: %w", e.Lost.Count, ErrInvalidArgument)
	}
	return nil
}
