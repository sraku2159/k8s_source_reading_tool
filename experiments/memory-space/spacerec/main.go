// spacerec は、Go のプログラムの関数の入口に uprobe を付け、引数のレジスタの値がどの空間を指すかを
// カーネルの中で決めて記録する。実験 #555 用の使い捨ての道具。
//
// 使い方:
//
//	spacerec -bin <バイナリ> -sym <記号名> -mode entry|stack|full|hybrid [-pid N] [-dur 30s] [-out events.jsonl]
//
// mode:
//
//	entry   レジスタを写すだけ（比べるため）
//	stack   カーネルが g のスタックとセクションで決める。ヒープのアリーナは引かない
//	full    カーネルが、ヒープのアリーナで span を引き、state まで見て決める
//	hybrid  カーネルは stack と同じ。stack で other になった値を、ユーザー空間が対象の /proc/<pid>/mem から
//	        mheap_.arenas の表を読んで、アリーナの中ならヒープとする（span の state は見ない）
//
// runtime の構造体のフィールドの位置は、対象のバイナリの DWARF から読む。セクションの範囲は ELF から読む
// （PIE でないバイナリの前提で、読み込みの位置のずれは 0 とする）。
package main

import (
	"bytes"
	"debug/dwarf"
	"debug/elf"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"sort"
	"strings"
	"time"

	"github.com/cilium/ebpf"
	"github.com/cilium/ebpf/link"
	"github.com/cilium/ebpf/ringbuf"
)

//go:embed space.bpf.o
var bpfObj []byte

const (
	nArgs = 9
	nSec  = 8
)

// bpf/space.bpf.c の enum と同じ順。
var className = []string{"other", "nil", "stack", "heap", "manual", "data", "bss", "rodata", "text", "arena-free", "read-error"}

const (
	clsData   = 5
	clsBss    = 6
	clsRodata = 7
	clsText   = 8
)

type secT struct{ Lo, Hi, Cls uint64 }

type cfgT struct {
	Mode          uint32
	NSec          uint32
	GStackOff     uint64
	ArenasAddr    uint64
	ArenaBase     uint64
	ArenaShift    uint64
	L2Entries     uint64
	PageShift     uint64
	PagesPerArena uint64
	SpansOff      uint64
	StartOff      uint64
	NPagesOff     uint64
	StateOff      uint64
	Sec           [nSec]secT
}

type eventT struct {
	TS, DurNS, PidTgid uint64
	G, Lo, Hi          uint64
	Regs               [nArgs]uint64
	Cls                [nArgs]uint8
	_                  [7]uint8
}

type outRow struct {
	Seq   int       `json:"seq"`
	DurNS uint64    `json:"dur_ns"`
	G     string    `json:"g"`
	Lo    string    `json:"stack_lo"`
	Hi    string    `json:"stack_hi"`
	Addrs [9]string `json:"addrs"`
	Cls   [9]string `json:"classes"`
}

func hex(v uint64) string { return fmt.Sprintf("0x%x", v) }

// fieldOffset は、DWARF の構造体 typ のフィールド field の位置を返す。
func fieldOffset(d *dwarf.Data, typ, field string) (uint64, error) {
	r := d.Reader()
	for {
		e, err := r.Next()
		if err != nil {
			return 0, err
		}
		if e == nil {
			return 0, fmt.Errorf("DWARF に %s がない", typ)
		}
		if e.Tag != dwarf.TagStructType || e.Val(dwarf.AttrName) != typ {
			continue
		}
		t, err := d.Type(e.Offset)
		if err != nil {
			return 0, err
		}
		st, ok := t.(*dwarf.StructType)
		if !ok {
			return 0, fmt.Errorf("%s は構造体でない", typ)
		}
		for _, f := range st.Field {
			if f.Name == field {
				return uint64(f.ByteOffset), nil
			}
		}
		return 0, fmt.Errorf("%s に %s がない", typ, field)
	}
}

// sections は、ELF のセクションを分類ごとにまとめた範囲を返す。隣り合う同じ分類はつなぐ。
func sections(f *elf.File) ([]secT, map[string][2]uint64) {
	classes := map[string]uint64{
		".text": clsText, ".rodata": clsRodata, ".typelink": clsRodata, ".itablink": clsRodata,
		".gosymtab": clsRodata, ".gopclntab": clsRodata, ".go.buildinfo": clsData, ".go.fipsinfo": clsData,
		".noptrdata": clsData, ".data": clsData, ".bss": clsBss, ".noptrbss": clsBss,
	}
	var out []secT
	raw := map[string][2]uint64{}
	for _, s := range f.Sections {
		c, ok := classes[s.Name]
		if !ok || s.Addr == 0 || s.Flags&elf.SHF_ALLOC == 0 {
			continue
		}
		raw[s.Name] = [2]uint64{s.Addr, s.Addr + s.Size}
		out = append(out, secT{Lo: s.Addr, Hi: s.Addr + s.Size, Cls: c})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Lo < out[j].Lo })
	var merged []secT
	for _, s := range out {
		if n := len(merged); n > 0 && merged[n-1].Cls == s.Cls && s.Lo-merged[n-1].Hi < 4096 {
			merged[n-1].Hi = s.Hi
			continue
		}
		merged = append(merged, s)
	}
	return merged, raw
}

func symbolAddr(f *elf.File, name string) (uint64, error) {
	syms, err := f.Symbols()
	if err != nil {
		return 0, err
	}
	for _, s := range syms {
		if s.Name == name {
			return s.Value, nil
		}
	}
	return 0, fmt.Errorf("記号 %s がない", name)
}

func buildCfg(bin, mode string) (cfgT, map[string]any, error) {
	var c cfgT
	switch mode {
	case "entry":
		c.Mode = 0
	case "stack":
		c.Mode = 1
	case "full":
		c.Mode = 2
	case "hybrid":
		c.Mode = 1
	default:
		return c, nil, fmt.Errorf("mode %q は知らない", mode)
	}
	f, err := elf.Open(bin)
	if err != nil {
		return c, nil, err
	}
	defer f.Close()
	if f.Type != elf.ET_EXEC {
		return c, nil, errors.New("PIE（ET_DYN）は扱わない")
	}
	d, err := f.DWARF()
	if err != nil {
		return c, nil, err
	}
	get := func(typ, field string) uint64 {
		if err != nil {
			return 0
		}
		var v uint64
		v, err = fieldOffset(d, typ, field)
		return v
	}
	c.GStackOff = get("runtime.g", "stack")
	arenasOff := get("runtime.mheap", "arenas")
	c.SpansOff = get("runtime.heapArena", "spans")
	c.StartOff = get("runtime.mspan", "startAddr")
	c.NPagesOff = get("runtime.mspan", "npages")
	stateOff := get("runtime.mspan", "state")
	boxOff := get("runtime.mSpanStateBox", "s") // atomic.Uint8 の中の値（Uint8 の value は +0）
	if err != nil {
		return c, nil, err
	}
	c.StateOff = stateOff + boxOff
	mheap, err := symbolAddr(f, "runtime.mheap_")
	if err != nil {
		return c, nil, err
	}
	c.ArenasAddr = mheap + arenasOff
	// linux/amd64 の値。Go の src/runtime/malloc.go の heapArenaBytes、arenaL2Bits、arenaBaseOffset と
	// src/runtime/sizeclasses.go の _PageShift。
	c.ArenaBase = 0xffff800000000000
	c.ArenaShift = 26
	c.L2Entries = 1 << (48 - 26)
	c.PageShift = 13
	c.PagesPerArena = 1 << (26 - 13)
	secs, raw := sections(f)
	if len(secs) > nSec {
		return c, nil, fmt.Errorf("セクションの範囲が %d 個で多すぎる", len(secs))
	}
	c.NSec = uint32(len(secs))
	copy(c.Sec[:], secs)
	info := map[string]any{"g_stack_off": c.GStackOff, "mheap_": hex(mheap), "arenas_off": arenasOff,
		"spans_off": c.SpansOff, "start_off": c.StartOff, "npages_off": c.NPagesOff, "state_off": c.StateOff}
	rs := map[string]string{}
	for k, v := range raw {
		rs[k] = hex(v[0]) + "-" + hex(v[1])
	}
	info["sections"] = rs
	return c, info, nil
}

func main() {
	bin := flag.String("bin", "", "対象のバイナリ")
	sym := flag.String("sym", "main.probe", "uprobe を付ける記号")
	mode := flag.String("mode", "full", "entry|stack|full")
	pid := flag.Int("pid", 0, "対象のプロセス（0 ならすべて）")
	dur := flag.Duration("dur", 30*time.Second, "記録する時間")
	outPath := flag.String("out", "", "記録を JSON Lines で書く場所（空なら書かない）")
	flag.Parse()

	cfg, info, err := buildCfg(*bin, *mode)
	if err != nil {
		log.Fatal(err)
	}
	spec, err := ebpf.LoadCollectionSpecFromReader(bytes.NewReader(bpfObj))
	if err != nil {
		log.Fatal(err)
	}
	coll, err := ebpf.NewCollection(spec)
	if err != nil {
		log.Fatal(err)
	}
	defer coll.Close()
	if err := coll.Maps["cfgs"].Put(uint32(0), cfg); err != nil {
		log.Fatal(err)
	}
	ex, err := link.OpenExecutable(*bin)
	if err != nil {
		log.Fatal(err)
	}
	l, err := ex.Uprobe(*sym, coll.Programs["on_enter"], &link.UprobeOptions{PID: *pid})
	if err != nil {
		log.Fatal(err)
	}
	defer l.Close()
	rd, err := ringbuf.NewReader(coll.Maps["events"])
	if err != nil {
		log.Fatal(err)
	}
	defer rd.Close()

	var w *json.Encoder
	if *outPath != "" {
		fo, err := os.Create(*outPath)
		if err != nil {
			log.Fatal(err)
		}
		defer fo.Close()
		w = json.NewEncoder(fo)
	}
	var arenas *arenaReader
	if *mode == "hybrid" {
		if arenas, err = openArenas(*pid, cfg); err != nil {
			log.Fatal(err)
		}
		defer arenas.close()
	}
	stop := time.Now().Add(*dur)
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	n := 0
	var durs, lookups []uint64
	counts := map[string]int{}
	for time.Now().Before(stop) {
		select {
		case <-sig:
			stop = time.Now()
			continue
		default:
		}
		rd.SetDeadline(time.Now().Add(10 * time.Millisecond))
		rec, err := rd.Read()
		if errors.Is(err, os.ErrDeadlineExceeded) {
			continue
		}
		if err != nil {
			log.Fatal(err)
		}
		var e eventT
		if err := binary.Read(bytes.NewReader(rec.RawSample), binary.LittleEndian, &e); err != nil {
			log.Fatal(err)
		}
		durs = append(durs, e.DurNS)
		r := outRow{Seq: n, DurNS: e.DurNS, G: hex(e.G), Lo: hex(e.Lo), Hi: hex(e.Hi)}
		for i := range nArgs {
			r.Addrs[i] = hex(e.Regs[i])
			r.Cls[i] = className[e.Cls[i]]
			if arenas != nil && e.Cls[i] == 0 {
				t0 := time.Now()
				if arenas.inArena(e.Regs[i]) {
					r.Cls[i] = "heap"
				}
				lookups = append(lookups, uint64(time.Since(t0).Nanoseconds()))
			}
			if cfg.Mode != 0 {
				counts[r.Cls[i]]++
			}
		}
		if w != nil {
			if err := w.Encode(r); err != nil {
				log.Fatal(err)
			}
		}
		n++
	}
	sort.Slice(durs, func(i, j int) bool { return durs[i] < durs[j] })
	sum := map[string]any{"mode": *mode, "events": n, "classes": counts, "layout": info}
	if len(durs) > 0 {
		sum["dur_ns"] = map[string]uint64{"p50": durs[len(durs)/2], "p99": durs[len(durs)*99/100], "max": durs[len(durs)-1]}
	}
	if len(lookups) > 0 {
		sort.Slice(lookups, func(i, j int) bool { return lookups[i] < lookups[j] })
		sum["user_lookup_ns"] = map[string]uint64{"n": uint64(len(lookups)), "p50": lookups[len(lookups)/2], "p99": lookups[len(lookups)*99/100], "max": lookups[len(lookups)-1]}
		sum["arena_reads"] = arenas.reads
	}
	b, _ := json.Marshal(sum)
	fmt.Println(strings.TrimSpace(string(b)))
}
