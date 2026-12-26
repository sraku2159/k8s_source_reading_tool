package ebpf

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// recordSize は bpf/natwatch.bpf.c の struct record の大きさ。C の側は _Static_assert で同じ値を確かめる。
const recordSize = 40

// rawRecord は bpf/natwatch.bpf.c の struct record。IP と port はネットワークのバイト順のまま持つ。
type rawRecord struct {
	TimeNs     uint64
	Hook       uint32
	Proto      uint32
	OrigSrc    [4]byte
	OrigDst    [4]byte
	ReplySrc   [4]byte
	ReplyDst   [4]byte
	OrigSport  [2]byte
	OrigDport  [2]byte
	ReplySport [2]byte
	ReplyDport [2]byte
}

// decodeRecord は ring buffer の1件を読む。大きさが合わなければエラーを返す。
func decodeRecord(b []byte) (rawRecord, error) {
	if len(b) != recordSize {
		return rawRecord{}, fmt.Errorf("netobserver ebpf: bad record size %d", len(b))
	}
	le := binary.LittleEndian
	var r rawRecord
	r.TimeNs = le.Uint64(b[0:8])
	r.Hook = le.Uint32(b[8:12])
	r.Proto = le.Uint32(b[12:16])
	copy(r.OrigSrc[:], b[16:20])
	copy(r.OrigDst[:], b[20:24])
	copy(r.ReplySrc[:], b[24:28])
	copy(r.ReplyDst[:], b[28:32])
	copy(r.OrigSport[:], b[32:34])
	copy(r.OrigDport[:], b[34:36])
	copy(r.ReplySport[:], b[36:38])
	copy(r.ReplyDport[:], b[38:40])
	return r, nil
}

// protocols は IP のプロトコルの番号から domain.FlowProtocol を引く。
var protocols = map[uint32]domain.FlowProtocol{
	6:   domain.FlowTCP,
	17:  domain.FlowUDP,
	132: domain.FlowSCTP,
}

// hooks は netfilter のフックの番号（enum nf_inet_hooks）から domain.FlowHook を引く。
var hooks = map[uint32]domain.FlowHook{
	0: domain.FlowPrerouting,
	3: domain.FlowLocalOut,
}

// flowOf は記録を接続の組に直す。プロトコルかフックが domain.FlowFacts で表せないものなら false を返す。
func flowOf(r rawRecord) (domain.FlowFacts, bool) {
	proto, ok := protocols[r.Proto]
	if !ok {
		return domain.FlowFacts{}, false
	}
	hook, ok := hooks[r.Hook]
	if !ok {
		return domain.FlowFacts{}, false
	}
	return domain.FlowFacts{
		Protocol: proto,
		Hook:     hook,
		Original: tupleOf(r.OrigSrc, r.OrigSport, r.OrigDst, r.OrigDport),
		Reply:    tupleOf(r.ReplySrc, r.ReplySport, r.ReplyDst, r.ReplyDport),
	}, true
}

func tupleOf(src [4]byte, sport [2]byte, dst [4]byte, dport [2]byte) domain.FlowTuple {
	return domain.FlowTuple{
		SrcIP:   netip.AddrFrom4(src).String(),
		SrcPort: int(binary.BigEndian.Uint16(sport[:])),
		DstIP:   netip.AddrFrom4(dst).String(),
		DstPort: int(binary.BigEndian.Uint16(dport[:])),
	}
}

// clock は、CLOCK_MONOTONIC のナノ秒を壁時計の時刻に直す。直した時刻は、前に返したものより前にしない
// （port.NetSession.Events の決まり。ring buffer の記録は CPU をまたぐと時刻が前後することがある）。
type clock struct {
	offset int64 // CLOCK_MONOTONIC のナノ秒に足すと壁時計のナノ秒になる差
	last   time.Time
}

func (c *clock) wall(monotonicNs uint64) time.Time {
	t := time.Unix(0, int64(monotonicNs)+c.offset)
	if t.Before(c.last) {
		t = c.last
	}
	c.last = t
	return t
}

// withinLoopback は、書き換えた先がループバック（127.0.0.0/8）の接続か。Service の届く先はループバックにならない（Kubernetes が
// Endpoint の IP として受け付けない）ので、これは Service へのアクセスではない。Docker がコンテナの中に置く名前解決の
// サーバー（127.0.0.11:53 を、同じ IP の別のポートに書き換える）などが当たる。元の宛先では決めない（127.0.0.1 の NodePort は、Pod に届く
// アクセスなので）。
func withinLoopback(r rawRecord) bool {
	return netip.AddrFrom4(r.ReplySrc).IsLoopback()
}

// netEvent は記録を Access の観測にする。表せない接続と、Service へのアクセスでないもの（withinLoopback）なら false。
func netEvent(component domain.ComponentName, c *clock, r rawRecord) (domain.NetEvent, bool) {
	flow, ok := flowOf(r)
	if !ok || withinLoopback(r) || flow.Validate() != nil {
		return domain.NetEvent{}, false
	}
	return domain.NetEvent{Access: &domain.Access{Component: component, Time: c.wall(r.TimeNs), Flow: flow}}, true
}
