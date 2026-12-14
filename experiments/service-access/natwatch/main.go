// natwatch は、netfilter のフック（PREROUTING と LOCAL_OUT、DNAT のすぐあとの優先度）に BPF の
// プログラムを置き、宛先が書き換わった新しい接続を1行に1つの JSON で書き出す。元の宛先
// （Service の ClusterIP:port）と、書き換えたあとの宛先（Pod の IP:port）が分かる。
// 実験 #530 用の使い捨ての道具。
//
// 使い方:
//
//	natwatch [-dur 30s]
//
// root か CAP_BPF、CAP_PERFMON、CAP_NET_ADMIN と、カーネルの BTF（/sys/kernel/btf/vmlinux）が要る。
// 見えるのは natwatch を動かした network namespace のフックを通るパケットだけ。
package main

import (
	"bytes"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/netip"
	"os"
	"time"

	"github.com/cilium/ebpf"
	"github.com/cilium/ebpf/link"
	"github.com/cilium/ebpf/ringbuf"
)

//go:embed natwatch.bpf.o
var bpfObj []byte

// rawEvent は bpf/natwatch.bpf.c の struct event と同じ並び。
type rawEvent struct {
	TsNs       uint64
	Hook       uint32
	Reserved   uint32
	OrigSrc    [4]byte
	OrigDst    [4]byte
	ReplySrc   [4]byte
	ReplyDst   [4]byte
	OrigSport  [2]byte
	OrigDport  [2]byte
	ReplySport [2]byte
	ReplyDport [2]byte
	Proto      uint8
	Pad        [3]uint8
	Ret        int32
}

// Event は書き出す1行。
type Event struct {
	TsNs     uint64 `json:"tsNs"`
	Hook     string `json:"hook"`
	Proto    uint8  `json:"proto"`
	Original string `json:"original"` // 送り元 -> 元の宛先
	Reply    string `json:"reply"`    // 返事の送り元 -> 返事の宛先（DNAT なら送り元が Pod）
	Ret      int32  `json:"ret"`
}

func addrPort(ip [4]byte, port [2]byte) string {
	return netip.AddrPortFrom(netip.AddrFrom4(ip), binary.BigEndian.Uint16(port[:])).String()
}

func toEvent(r rawEvent) Event {
	hook := map[uint32]string{0: "prerouting", 3: "output"}[r.Hook]
	return Event{
		TsNs:     r.TsNs,
		Hook:     hook,
		Proto:    r.Proto,
		Original: addrPort(r.OrigSrc, r.OrigSport) + " -> " + addrPort(r.OrigDst, r.OrigDport),
		Reply:    addrPort(r.ReplySrc, r.ReplySport) + " -> " + addrPort(r.ReplyDst, r.ReplyDport),
		Ret:      r.Ret,
	}
}

func main() {
	dur := flag.Duration("dur", 30*time.Second, "受け取る時間")
	flag.Parse()
	if err := run(*dur); err != nil {
		log.Fatal(err)
	}
}

func run(dur time.Duration) error {
	spec, err := ebpf.LoadCollectionSpecFromReader(bytes.NewReader(bpfObj))
	if err != nil {
		return fmt.Errorf("load spec: %w", err)
	}
	var objs struct {
		Prog   *ebpf.Program `ebpf:"on_hook"`
		Events *ebpf.Map     `ebpf:"events"`
	}
	if err := spec.LoadAndAssign(&objs, &ebpf.CollectionOptions{Programs: ebpf.ProgramOptions{LogLevel: ebpf.LogLevelInstruction}}); err != nil {
		var ve *ebpf.VerifierError
		if errors.As(err, &ve) {
			fmt.Fprintf(os.Stderr, "%+v\n", ve)
		}
		return fmt.Errorf("load: %w", err)
	}
	defer objs.Prog.Close()
	defer objs.Events.Close()
	// DNAT（NF_IP_PRI_NAT_DST = -100）のすぐあと。
	for _, hook := range []link.NetfilterInetHook{link.NetfilterInetPreRouting, link.NetfilterInetLocalOut} {
		lk, err := link.AttachNetfilter(link.NetfilterOptions{
			Program: objs.Prog, ProtocolFamily: link.NetfilterProtoIPv4, Hook: hook, Priority: -99,
		})
		if err != nil {
			return fmt.Errorf("attach netfilter hook %d: %w", hook, err)
		}
		defer lk.Close()
	}
	rd, err := ringbuf.NewReader(objs.Events)
	if err != nil {
		return err
	}
	defer rd.Close()
	fmt.Fprintln(os.Stderr, "natwatch: attached netfilter prerouting/output at priority -99")
	go func() { time.Sleep(dur); rd.Close() }()
	enc := json.NewEncoder(os.Stdout)
	for {
		rec, err := rd.Read()
		if errors.Is(err, ringbuf.ErrClosed) {
			return nil
		}
		if err != nil {
			return err
		}
		var r rawEvent
		if err := binary.Read(bytes.NewReader(rec.RawSample), binary.LittleEndian, &r); err != nil {
			return err
		}
		if err := enc.Encode(toEvent(r)); err != nil {
			return err
		}
	}
}
