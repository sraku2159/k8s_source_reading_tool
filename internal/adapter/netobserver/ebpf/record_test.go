package ebpf

import (
	"encoding/binary"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// encode は rawRecord を bpf/natwatch.bpf.c の struct record の並びにする。
func encode(r rawRecord) []byte {
	b := make([]byte, recordSize)
	le := binary.LittleEndian
	le.PutUint64(b[0:8], r.TimeNs)
	le.PutUint32(b[8:12], r.Hook)
	le.PutUint32(b[12:16], r.Proto)
	copy(b[16:20], r.OrigSrc[:])
	copy(b[20:24], r.OrigDst[:])
	copy(b[24:28], r.ReplySrc[:])
	copy(b[28:32], r.ReplyDst[:])
	copy(b[32:34], r.OrigSport[:])
	copy(b[34:36], r.OrigDport[:])
	copy(b[36:38], r.ReplySport[:])
	copy(b[38:40], r.ReplyDport[:])
	return b
}

func be16(p uint16) [2]byte {
	var b [2]byte
	binary.BigEndian.PutUint16(b[:], p)
	return b
}

// serviceRecord は、10.244.0.5:40000 から ClusterIP の 10.96.0.100:80 への接続が 10.244.0.7:8080 に書き換わった記録。
func serviceRecord() rawRecord {
	return rawRecord{
		TimeNs: 1_000, Hook: 0, Proto: 6,
		OrigSrc: [4]byte{10, 244, 0, 5}, OrigSport: be16(40000),
		OrigDst: [4]byte{10, 96, 0, 100}, OrigDport: be16(80),
		ReplySrc: [4]byte{10, 244, 0, 7}, ReplySport: be16(8080),
		ReplyDst: [4]byte{10, 244, 0, 5}, ReplyDport: be16(40000),
	}
}

func TestDecodeRecordRoundTrip(t *testing.T) {
	want := serviceRecord()
	got, err := decodeRecord(encode(want))
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if _, err := decodeRecord(make([]byte, recordSize-1)); err == nil {
		t.Error("a short record must be an error")
	}
}

func TestFlowOf(t *testing.T) {
	got, ok := flowOf(serviceRecord())
	if !ok {
		t.Fatal("flowOf rejected a TCP record at PREROUTING")
	}
	want := domain.FlowFacts{
		Protocol: domain.FlowTCP,
		Hook:     domain.FlowPrerouting,
		Original: domain.FlowTuple{SrcIP: "10.244.0.5", SrcPort: 40000, DstIP: "10.96.0.100", DstPort: 80},
		Reply:    domain.FlowTuple{SrcIP: "10.244.0.7", SrcPort: 8080, DstIP: "10.244.0.5", DstPort: 40000},
	}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	for _, tc := range []struct {
		name   string
		mutate func(*rawRecord)
		ok     bool
		check  func(domain.FlowFacts) bool
	}{
		{"udp", func(r *rawRecord) { r.Proto = 17 }, true, func(f domain.FlowFacts) bool { return f.Protocol == domain.FlowUDP }},
		{"sctp", func(r *rawRecord) { r.Proto = 132 }, true, func(f domain.FlowFacts) bool { return f.Protocol == domain.FlowSCTP }},
		{"local-out", func(r *rawRecord) { r.Hook = 3 }, true, func(f domain.FlowFacts) bool { return f.Hook == domain.FlowLocalOut }},
		{"icmp", func(r *rawRecord) { r.Proto = 1 }, false, nil},
		{"forward hook", func(r *rawRecord) { r.Hook = 2 }, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := serviceRecord()
			tc.mutate(&r)
			f, ok := flowOf(r)
			if ok != tc.ok {
				t.Fatalf("ok = %v, want %v", ok, tc.ok)
			}
			if ok && !tc.check(f) {
				t.Errorf("got %+v", f)
			}
		})
	}
}

func TestClockNeverGoesBack(t *testing.T) {
	c := clock{offset: 5_000}
	first := c.wall(2_000)
	if want := time.Unix(0, 7_000); !first.Equal(want) {
		t.Fatalf("first = %v, want %v", first, want)
	}
	if second := c.wall(1_000); second.Before(first) {
		t.Errorf("second %v is before first %v", second, first)
	}
	if third := c.wall(3_000); !third.Equal(time.Unix(0, 8_000)) {
		t.Errorf("third = %v, want %v", third, time.Unix(0, 8_000))
	}
}

func TestNetEvent(t *testing.T) {
	c := clock{}
	e, ok := netEvent("kube-proxy-0", &c, serviceRecord())
	if !ok {
		t.Fatal("netEvent rejected a service record")
	}
	if err := e.Validate(); err != nil {
		t.Fatal(err)
	}
	if e.Access.Component != "kube-proxy-0" || !e.Access.Time.Equal(time.Unix(0, 1_000)) {
		t.Errorf("got %+v", *e.Access)
	}
	r := serviceRecord()
	r.OrigSport = be16(0) // port 0 は domain.FlowFacts.Validate を通らない
	if _, ok := netEvent("kube-proxy-0", &c, r); ok {
		t.Error("netEvent accepted a record with port 0")
	}
}

func TestNetEventSkipsWhatStaysOnLoopback(t *testing.T) {
	loopback := func(last byte) [4]byte { return [4]byte{127, 0, 0, last} }
	for _, tc := range []struct {
		name   string
		mutate func(*rawRecord)
		want   bool
	}{
		// Docker の名前解決。127.0.0.11:53 への問い合わせを、同じ IP の別のポートに書き換える。
		{"the DNS server of Docker", func(r *rawRecord) {
			r.Hook, r.Proto = 3, 17
			r.OrigSrc, r.OrigDst, r.OrigDport = loopback(1), loopback(11), be16(53)
			r.ReplySrc, r.ReplySport, r.ReplyDst = loopback(11), be16(41234), loopback(1)
		}, false},
		{"a NodePort on loopback", func(r *rawRecord) {
			r.Hook = 3
			r.OrigSrc, r.OrigDst, r.OrigDport = loopback(1), loopback(1), be16(30080)
		}, true},
		{"the DNS Service", func(r *rawRecord) { r.Proto, r.OrigDport, r.ReplySport = 17, be16(53), be16(53) }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := serviceRecord()
			tc.mutate(&r)
			if _, got := netEvent("kube-proxy-0", &clock{}, r); got != tc.want {
				t.Errorf("netEvent = %v, want %v", got, tc.want)
			}
		})
	}
}
