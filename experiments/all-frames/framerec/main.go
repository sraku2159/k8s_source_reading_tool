// framerec は、Go のプログラムの関数の入口に uprobe を付け、止めずに、スタックのすべてのフレームの
// 引数とローカル変数を記録する。実験 #123 用の使い捨ての道具。
//
// 使い方:
//
//	framerec -bin <バイナリ> -sym <記号名> -mode frames|raw|kernel [-pid N] [-dur 30s] [-out events.jsonl] [-keep 200]
//
// mode:
//
//	frames  フレームの番地だけ（関数名と位置）
//	raw     スタックを丸ごと写し、ユーザー空間で DWARF の位置から値を読む。string などの中身はスタックの外なので読めない
//	kernel  関数ごとの変数の位置の表を map に入れ、カーネルが各フレームの決まった場所を読む。string は中身も読む
//	deep    kernel に加え、値の中のポインタを型の表に沿って -depth の深さまでカーネルの中でたどる（#372 の試作）
package main

import (
	"bytes"
	"debug/elf"
	"debug/gosym"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"math"
	"os"
	"os/signal"
	"sort"
	"strings"
	"time"

	"github.com/cilium/ebpf"
	"github.com/cilium/ebpf/link"
	"github.com/cilium/ebpf/ringbuf"
)

//go:embed frames.bpf.o
var bpfObj []byte

const (
	maxF    = 64
	nv      = 32
	maxV    = 512
	vmax    = 32
	smax    = 32
	copyMax = 64 * 1024
	noTbl   = 0xffffffff
)

type cfgT struct {
	Mode       uint32
	NFuncs     uint32
	RBFlags    uint64
	StackHiOff uint64
	MaxDepth   uint32
	NEnt       uint32
	Ent        [8]entT
}

type fnT struct {
	Start uint64
	Tbl   uint32
	_     uint32
}

type slotT struct {
	Off  int32
	Size uint16
	Kind uint8
	_    uint8
	Tid  uint32
	_    uint32
}

type tblT struct {
	N uint32
	_ uint32
	S [nv]slotT
}

type hdrT struct {
	TS        uint64
	G         uint64
	Regs      [9]uint64
	RSP       uint64
	StackHi   uint64
	Mode      uint32
	NFrames   uint32
	Truncated uint32
	NVals     uint32
	Copied    uint32
	NWork     uint32
	DurNS     uint64
	Followed  uint32
	AtDepth   uint32
	CutWFull  uint32
	CutSize   uint32
	CutNP     uint32
	CutType   uint32
	CutSlice  uint32
	ReadErr   uint32
	NilP      uint32
	_         uint32
	PC        [maxF]uint64
	CFA       [maxF]uint64
}

type valT struct {
	Frame uint16
	Slot  uint16
	Err   int16
	SLen  uint16
	Data  [vmax]byte
	Str   [smax]byte
}

// DWARF のレジスタの番号 → hdr.Regs の添字（AX, BX, CX, DI, SI, R8, R9, R10, R11）
var dwarfReg = map[int]int{0: 0, 3: 1, 2: 2, 5: 3, 4: 4, 8: 5, 9: 6, 10: 7, 11: 8}

func main() {
	bin := flag.String("bin", "", "対象のバイナリ")
	sym := flag.String("sym", "", "入口に付ける関数の記号名")
	mode := flag.String("mode", "kernel", "frames、raw、kernel")
	pid := flag.Int("pid", 0, "このプロセスだけに付ける")
	dur := flag.Duration("dur", 30*time.Second, "記録する時間")
	outPath := flag.String("out", "", "イベントを書く JSONL")
	keep := flag.Int("keep", 0, "JSONL に書くイベントの数（0 ならすべて）")
	noDecode := flag.Bool("nodecode", false, "イベントを数えるだけで読み解かない（カーネルの側の負荷を測る用）")
	noWake := flag.Bool("nowakeup", false, "ring buffer に出すたびに読み手を起こさず、読み手が 10 ミリ秒ごとに見に行く")
	noDecl := flag.Bool("no-decl-filter", false, "宣言の行より前の変数も読む（Delve と同じ隠し方をしない）")
	depth := flag.Int("depth", 1, "deep: ポインタをたどる深さ")
	check := flag.String("check", "", "deep: 入口の引数から文字列のフィールドをたどって記録に残す（例 d.ObjectMeta.Name）")
	flag.Parse()

	modes := map[string]uint32{"frames": 0, "raw": 1, "kernel": 2, "entry": 3, "deep": 4}
	m, ok := modes[*mode]
	if !ok {
		log.Fatalf("mode: %s", *mode)
	}
	t0 := time.Now()
	di, err := openVars(*bin)
	if err != nil {
		log.Fatal(err)
	}
	sy, err := openSymtab(*bin)
	if err != nil {
		log.Fatal(err)
	}
	if di.gStackHiOff < 0 {
		log.Fatal("runtime.g の stack が DWARF にない")
	}
	// 関数の表: gosym のすべての関数（アセンブリを含む）を start の昇順に並べ、DWARF の変数の表をつなぐ
	gf := append([]gosym.Func(nil), sy.t.Funcs...)
	sort.Slice(gf, func(i, j int) bool { return gf[i].Entry < gf[j].Entry })
	byLo := map[uint64]*function{}
	for _, f := range di.funcs {
		byLo[f.lo] = f
	}
	fns := make([]fnT, len(gf))
	var tbls []tblT
	slotOf := map[*variable]int{} // 変数 → 表の中の番号
	tblVars := 0
	notInTbl := 0
	tt := newTypeTable()
	for i, g := range gf {
		fns[i] = fnT{Start: g.Entry, Tbl: noTbl}
		f := byLo[g.Entry]
		if f == nil || !f.cfaFrame {
			continue
		}
		var t tblT
		for _, v := range f.vars {
			off, ok := v.stackSlot()
			if !ok || v.size <= 0 {
				continue
			}
			if t.N >= nv {
				notInTbl++
				continue
			}
			s := slotT{Off: int32(off), Size: uint16(min(v.size, vmax))}
			s.Tid = noTbl
			if v.tkind == "string" {
				s.Kind, s.Size = 1, 16
			} else if m == 4 {
				if id, ok := tt.tid(v.typ); ok && tt.hasPtr(id) {
					s.Tid = id
				}
			}
			slotOf[v] = int(t.N)
			t.S[t.N] = s
			t.N++
			tblVars++
		}
		if t.N > 0 {
			fns[i].Tbl = uint32(len(tbls))
			tbls = append(tbls, t)
		}
	}
	// deep: 入口のフレームの、レジスタにある引数と、インターフェースの中身の型
	var ents []entT
	entNames := map[string]int{}
	var rts map[uint64]uint32
	if m == 4 {
		var entry uint64
		for _, g := range gf {
			if g.Name == *sym {
				entry = g.Entry
			}
		}
		if f := byLo[entry]; f != nil {
			for _, v := range f.vars {
				if !v.param || v.ret {
					continue
				}
				lc, ok := v.at(entry)
				if !ok {
					continue
				}
				if e, ok := tt.entSlot(v, lc); ok && len(ents) < 8 {
					entNames[v.name] = len(ents)
					ents = append(ents, e)
				}
			}
		}
		base, err := typesBase(*bin)
		if err != nil {
			log.Fatal(err)
		}
		rts, err = tt.runtimeTypes(di.d, base)
		if err != nil {
			log.Fatal(err)
		}
	}
	prep := time.Since(t0)

	spec, err := ebpf.LoadCollectionSpecFromReader(bytes.NewReader(bpfObj))
	if err != nil {
		log.Fatal(err)
	}
	ncpu, err := ebpf.PossibleCPU()
	if err != nil {
		log.Fatal(err)
	}
	spec.Maps["bufs"].MaxEntries = uint32(ncpu)
	spec.Maps["funcs"].MaxEntries = uint32(max(len(fns), 1))
	spec.Maps["tables"].MaxEntries = uint32(max(len(tbls), 1))
	spec.Maps["types"].MaxEntries = uint32(max(len(tt.types), 1))
	spec.Maps["rtypes"].MaxEntries = uint32(max(len(rts), 1))
	coll, err := ebpf.NewCollectionWithOptions(spec, ebpf.CollectionOptions{Programs: ebpf.ProgramOptions{LogLevel: ebpf.LogLevelStats}})
	if err != nil {
		var ve *ebpf.VerifierError
		if errors.As(err, &ve) {
			log.Fatalf("%+v", ve)
		}
		log.Fatal(err)
	}
	defer coll.Close()
	verifierLog := coll.Programs["on_enter"].VerifierLog
	fmt.Fprintf(os.Stderr, "verifier: %s\n", strings.TrimSpace(verifierLog))
	c := cfgT{Mode: m, NFuncs: uint32(len(fns)), StackHiOff: uint64(di.gStackHiOff), MaxDepth: uint32(*depth), NEnt: uint32(len(ents))}
	copy(c.Ent[:], ents)
	if *noWake {
		c.RBFlags = 1 // BPF_RB_NO_WAKEUP
	}
	if err := coll.Maps["cfgmap"].Put(uint32(0), &c); err != nil {
		log.Fatal(err)
	}
	t1 := time.Now()
	if m == 4 {
		tk := make([]uint32, len(tt.types))
		for i := range tk {
			tk[i] = uint32(i)
		}
		if _, err := coll.Maps["types"].BatchUpdate(tk, tt.types, nil); err != nil {
			log.Fatal(err)
		}
		rk := make([]uint64, 0, len(rts))
		rv := make([]uint32, 0, len(rts))
		for k, v := range rts {
			rk = append(rk, k)
			rv = append(rv, v)
		}
		if len(rk) > 0 {
			if _, err := coll.Maps["rtypes"].BatchUpdate(rk, rv, nil); err != nil {
				log.Fatal(err)
			}
		}
	}
	if m == 2 || m == 4 {
		keys := make([]uint32, len(fns))
		for i := range keys {
			keys[i] = uint32(i)
		}
		if _, err := coll.Maps["funcs"].BatchUpdate(keys, fns, nil); err != nil {
			log.Fatal(err)
		}
		tk := make([]uint32, len(tbls))
		for i := range tk {
			tk[i] = uint32(i)
		}
		if len(tbls) > 0 {
			if _, err := coll.Maps["tables"].BatchUpdate(tk, tbls, nil); err != nil {
				log.Fatal(err)
			}
		}
	}
	load := time.Since(t1)
	ex, err := link.OpenExecutable(*bin)
	if err != nil {
		log.Fatal(err)
	}
	l, err := ex.Uprobe(*sym, coll.Programs["on_enter"], &link.UprobeOptions{PID: *pid})
	if err != nil {
		log.Fatal(err)
	}
	defer l.Close()
	fmt.Fprintf(os.Stderr, "funcs=%d tables=%d table_vars=%d not_in_table=%d prep=%s load=%s\n",
		len(fns), len(tbls), tblVars, notInTbl, prep, load)

	rd, err := ringbuf.NewReader(coll.Maps["events"])
	if err != nil {
		log.Fatal(err)
	}
	var w *json.Encoder
	if *outPath != "" {
		f, err := os.Create(*outPath)
		if err != nil {
			log.Fatal(err)
		}
		defer f.Close()
		w = json.NewEncoder(f)
		w.SetEscapeHTML(false)
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	end := time.Now().Add(*dur)
	go func() {
		select {
		case <-time.After(*dur):
		case <-stop:
		}
		end = time.Now()
		rd.Close()
	}()

	st := newStats()
	hsz := binary.Size(hdrT{})
	vsz := binary.Size(valT{})
	written := 0
	for {
		if *noWake {
			rd.SetDeadline(time.Now().Add(10 * time.Millisecond))
		}
		rec, err := rd.Read()
		if err != nil {
			if errors.Is(err, ringbuf.ErrClosed) {
				break
			}
			if errors.Is(err, os.ErrDeadlineExceeded) {
				if time.Now().After(end) {
					break
				}
				continue
			}
			log.Fatal(err)
		}
		raw := rec.RawSample
		if *noDecode {
			st.events++
			st.eventBytes = append(st.eventBytes, len(raw))
			continue
		}
		var h hdrT
		if err := binary.Read(bytes.NewReader(raw[:hsz]), binary.LittleEndian, &h); err != nil {
			log.Fatal(err)
		}
		body := raw[hsz:]
		vals := map[[2]int]valT{}
		if h.Mode == 2 || h.Mode == 4 {
			for i := 0; i < int(h.NVals) && (i+1)*vsz <= len(body); i++ {
				var v valT
				binary.Read(bytes.NewReader(body[i*vsz:(i+1)*vsz]), binary.LittleEndian, &v)
				vals[[2]int{int(v.Frame), int(v.Slot)}] = v
			}
		}
		ev := map[string]any{"ts_ns": h.TS, "g": fmt.Sprintf("%x", h.G), "nframes": h.NFrames, "truncated": h.Truncated == 1,
			"stack_bytes": int64(h.StackHi) - int64(h.RSP), "event_bytes": len(raw)}
		if h.Mode == 1 {
			ev["copied"] = h.Copied
		}
		ev["dur_ns"] = h.DurNS
		if h.Mode == 4 {
			hvs := parseHvals(body[maxV*vsz:], int(h.NWork))
			eff := hsz + int(h.NVals)*vsz + int(h.NWork)*binary.Size(hvalT{})
			ev["deep"] = map[string]any{"nwork": h.NWork, "followed": h.Followed, "at_depth": h.AtDepth, "cut_wfull": h.CutWFull,
				"cut_size": h.CutSize, "cut_np": h.CutNP, "cut_type": h.CutType, "cut_slice": h.CutSlice, "read_err": h.ReadErr,
				"nil": h.NilP, "effective_bytes": eff}
			st.deepEvent(&h, eff)
			var strs []string
			var errs []string
			for _, x := range hvs {
				if x.Tid == strTid && x.Err == 0 && len(strs) < 20 {
					strs = append(strs, fmt.Sprintf("%d:%s", x.Depth, x.Data[:x.Len]))
				}
				if x.Err != 0 && len(errs) < 10 {
					n := "string"
					if x.Tid != strTid {
						n = tt.names[x.Tid]
					}
					errs = append(errs, fmt.Sprintf("%d:%s@0x%x", x.Depth, n, x.Addr))
				}
			}
			ev["deep_strings"] = strs
			ev["deep_read_errors"] = errs
			if *check != "" {
				ev["check"] = checkPath(tt, ents, entNames, &h, hvs, *check)
			}
		}
		st.event(&h, len(raw))
		var frames []map[string]any
		for fi := 0; fi < int(h.NFrames) && fi < maxF; fi++ {
			pc := h.PC[fi]
			look := pc
			if fi > 0 {
				look = pc - 1 // 戻り番地の1つ前（呼び出しの命令）
			}
			file, line, gfn := sy.t.PCToLine(look)
			fr := map[string]any{}
			name := fmt.Sprintf("0x%x", pc)
			if gfn != nil {
				name = gfn.Name
				fr["pos"] = fmt.Sprintf("%s:%d", shortFile(file), line)
			}
			fr["fn"] = name
			fr["cfa"] = fmt.Sprintf("0x%x", h.CFA[fi])
			df := di.funcAt(look)
			if df == nil || !df.cfaFrame {
				st.frame("no_dwarf", name)
				fr["note"] = "DWARF の関数なし（関数名と位置だけ）"
				frames = append(frames, fr)
				continue
			}
			vars := map[string]any{}
			miss := map[string]string{}
			nread := 0
			for _, v := range df.vars {
				label := v.name
				if v.ret {
					label = v.name + "（戻り値）"
				}
				if !v.inScope(look) {
					st.v("out_of_scope")
					continue
				}
				if !*noDecl && !v.param && v.declLine > line {
					st.v("before_decl")
					continue
				}
				if h.Mode == 0 {
					st.v("not_read")
					continue
				}
				lc, ok := v.at(look)
				if !ok {
					miss[label] = "位置なし"
					st.v("no_location")
					continue
				}
				switch lc.kind {
				case "reg":
					if fi == 0 {
						vars[label] = fromRegs(v, lc, &h)
						nread++
						st.v("ok_reg_entry")
					} else {
						miss[label] = "レジスタ（呼び出しで壊れる）"
						st.v("register")
					}
					continue
				case "stack":
				default:
					miss[label] = "位置の式を読めない"
					st.v("other_expr")
					continue
				}
				addr := h.CFA[fi] + uint64(lc.off)
				switch h.Mode {
				case 1:
					o := int64(addr) - int64(h.RSP)
					sz := min(v.size, 64)
					if o < 0 || o+sz > int64(h.Copied) {
						miss[label] = "写した範囲の外"
						st.v("outside_copy")
						continue
					}
					vars[label] = decode(v, body[o:o+sz], nil, false)
					nread++
					st.v(okName(v))
				case 2, 4:
					si, ok := slotOf[v]
					if !ok {
						miss[label] = "表に入らない"
						st.v("not_in_table")
						continue
					}
					if fi == 0 {
						miss[label] = "入口ではまだ書かれていない"
						st.v("entry_unset")
						continue
					}
					x, ok := vals[[2]int{fi, si}]
					if !ok {
						miss[label] = "読む数の上限を超えた"
						st.v("over_maxv")
						continue
					}
					if x.Err == 1 {
						miss[label] = "読めなかった"
						st.v("read_err")
						continue
					}
					var s []byte
					if v.tkind == "string" {
						s = x.Str[:x.SLen]
					}
					vars[label] = decode(v, x.Data[:min(v.size, vmax)], s, x.Err == 2)
					nread++
					st.v(okName(v))
				}
			}
			if len(df.vars) == 0 {
				st.frame("no_vars", name)
			} else if len(miss) == 0 {
				st.frame("all_read", name)
			} else if nread > 0 {
				st.frame("some_read", name)
			} else {
				st.frame("none_read", name)
			}
			if len(vars) > 0 {
				fr["vars"] = vars
			}
			if len(miss) > 0 {
				fr["missing"] = miss
			}
			frames = append(frames, fr)
		}
		ev["frames"] = frames
		if w != nil && (*keep == 0 || written < *keep) {
			w.Encode(ev)
			written++
		}
	}
	sum := st.summary()
	var lostN uint64
	coll.Maps["lost"].Lookup(uint32(0), &lostN)
	sum["lost"] = lostN
	sum["mode"] = *mode
	sum["funcs"] = len(fns)
	sum["tables"] = len(tbls)
	sum["table_vars"] = tblVars
	sum["vars_not_in_table"] = notInTbl
	sum["prep_ms"] = prep.Milliseconds()
	sum["map_load_ms"] = load.Milliseconds()
	if m == 4 {
		sum["types"] = len(tt.types)
		sum["runtime_types"] = len(rts)
		sum["entry_args"] = len(ents)
		sum["verifier"] = strings.TrimSpace(verifierLog)
		sum["insns"] = len(spec.Programs["on_enter"].Instructions)
	}
	e := json.NewEncoder(os.Stdout)
	e.SetEscapeHTML(false)
	e.Encode(sum)
}

func okName(v *variable) string {
	if v.ret {
		return "ok_ret"
	}
	return "ok"
}

func shortFile(f string) string {
	for _, p := range []string{"/vendor/", "/src/"} {
		if i := strings.LastIndex(f, p); i >= 0 {
			return f[i+len(p):]
		}
	}
	return f
}

func fromRegs(v *variable, lc loc, h *hdrT) any {
	var words []uint64
	for _, r := range lc.regs {
		i, ok := dwarfReg[r]
		if !ok {
			return "<レジスタが記録の外>"
		}
		words = append(words, h.Regs[i])
	}
	b := make([]byte, 8*len(words))
	for i, x := range words {
		binary.LittleEndian.PutUint64(b[i*8:], x)
	}
	if v.tkind == "string" {
		return fmt.Sprintf("<string len=%d 中身は読んでいない>", binary.LittleEndian.Uint64(b[8:]))
	}
	return decode(v, b[:min(int64(len(b)), max(v.size, 0))], nil, false)
}

// decode は、型の種類に合わせて値を JSON に直す。
func decode(v *variable, b []byte, str []byte, strErr bool) any {
	u := func(n int) uint64 {
		var x uint64
		for i := 0; i < n && i < len(b) && i < 8; i++ {
			x |= uint64(b[i]) << (8 * i)
		}
		return x
	}
	switch v.tkind {
	case "int":
		n := int(v.size)
		x := u(n)
		if n < 8 && x&(1<<(8*n-1)) != 0 {
			x |= ^uint64(0) << (8 * n)
		}
		return int64(x)
	case "uint":
		return u(int(v.size))
	case "bool":
		return b[0] != 0
	case "float":
		if v.size == 4 {
			return float64(math.Float32frombits(uint32(u(4))))
		}
		return math.Float64frombits(u(8))
	case "ptr":
		return fmt.Sprintf("0x%x", u(8))
	case "string":
		if len(b) < 16 {
			return "<string 短い>"
		}
		n := binary.LittleEndian.Uint64(b[8:])
		if str == nil {
			return fmt.Sprintf("<string len=%d 中身はスタックの外>", n)
		}
		if strErr {
			return fmt.Sprintf("<string len=%d 中身を読めなかった>", n)
		}
		s := string(str)
		if n > uint64(len(str)) {
			s += "…"
		}
		return s
	case "slice":
		if len(b) < 24 {
			return fmt.Sprintf("<slice %d バイトだけ>", len(b))
		}
		return fmt.Sprintf("<slice len=%d cap=%d>", binary.LittleEndian.Uint64(b[8:]), binary.LittleEndian.Uint64(b[16:]))
	case "iface":
		if len(b) < 16 {
			return "<iface 短い>"
		}
		return fmt.Sprintf("<iface type=0x%x data=0x%x>", binary.LittleEndian.Uint64(b), binary.LittleEndian.Uint64(b[8:]))
	}
	t := ""
	if int64(len(b)) < v.size {
		t = " 途中まで"
	}
	return fmt.Sprintf("<%s %d バイト%s %x>", v.tkind, v.size, t, b)
}

type stats struct {
	durs, nworks, effs             []int
	deepSum                        map[string]int
	events, truncated              int
	frames, varsN                  map[string]int
	depths, stackBytes, eventBytes []int
	noDwarfFns                     map[string]int
}

func newStats() *stats {
	return &stats{frames: map[string]int{}, varsN: map[string]int{}, noDwarfFns: map[string]int{}}
}

func (s *stats) event(h *hdrT, n int) {
	s.events++
	if h.Truncated == 1 {
		s.truncated++
	}
	s.depths = append(s.depths, int(h.NFrames))
	s.durs = append(s.durs, int(h.DurNS))
	s.stackBytes = append(s.stackBytes, int(int64(h.StackHi)-int64(h.RSP)))
	s.eventBytes = append(s.eventBytes, n)
}

func (s *stats) frame(k, fn string) {
	s.frames[k]++
	if k == "no_dwarf" {
		s.noDwarfFns[fn]++
	}
}

func (s *stats) v(k string) { s.varsN[k]++ }

func dist(d []int) map[string]int {
	if len(d) == 0 {
		return nil
	}
	x := append([]int(nil), d...)
	sort.Ints(x)
	return map[string]int{"min": x[0], "p50": x[len(x)/2], "p99": x[len(x)*99/100], "max": x[len(x)-1]}
}

func (s *stats) summary() map[string]any {
	return map[string]any{"dur_ns": dist(s.durs), "nwork": dist(s.nworks), "effective_bytes": dist(s.effs), "deep_totals": s.deepSum,
		"events": s.events, "truncated_at_64_frames": s.truncated, "frames": s.frames, "vars": s.varsN,
		"depth": dist(s.depths), "stack_bytes": dist(s.stackBytes), "event_bytes": dist(s.eventBytes), "no_dwarf_funcs": s.noDwarfFns}
}

var _ = elf.Open

func (s *stats) deepEvent(h *hdrT, eff int) {
	if s.deepSum == nil {
		s.deepSum = map[string]int{}
	}
	s.nworks = append(s.nworks, int(h.NWork))
	s.effs = append(s.effs, eff)
	for k, v := range map[string]uint32{"followed": h.Followed, "at_depth": h.AtDepth, "cut_wfull": h.CutWFull, "cut_size": h.CutSize,
		"cut_np": h.CutNP, "cut_type": h.CutType, "cut_slice": h.CutSlice, "read_err": h.ReadErr, "nil": h.NilP} {
		s.deepSum[k] += int(v)
	}
}

func parseHvals(b []byte, n int) []hvalT {
	sz := binary.Size(hvalT{})
	out := make([]hvalT, 0, n)
	for i := 0; i < n && (i+1)*sz <= len(b); i++ {
		var v hvalT
		binary.Read(bytes.NewReader(b[i*sz:(i+1)*sz]), binary.LittleEndian, &v)
		out = append(out, v)
	}
	return out
}

// checkPath は、入口の引数（ポインタ）から、フィールドをたどって文字列を読み、記録の読んだ対象から中身を引く。
func checkPath(tt *typeTable, ents []entT, names map[string]int, h *hdrT, hvs []hvalT, path string) any {
	parts := strings.Split(path, ".")
	ei, ok := names[parts[0]]
	if !ok {
		return "<引数がない>"
	}
	e := ents[ei]
	addr := h.Regs[e.R0]
	var rec *hvalT
	for i := range hvs {
		if hvs[i].Depth == 1 && hvs[i].Addr == addr && hvs[i].Tid == e.Tid {
			rec = &hvs[i]
			break
		}
	}
	if rec == nil {
		return "<対象を読んでいない>"
	}
	tid, off := e.Tid, uint32(0)
	for _, f := range parts[1:] {
		fo, ok := tt.fields[tid][f]
		if !ok {
			return "<フィールドがない " + f + ">"
		}
		off += fo
		nt, ok := tt.tid(tt.ftype[tid][f])
		if !ok {
			return "<型がない>"
		}
		tid = nt
	}
	if off+16 > rec.Len {
		return "<読んだ範囲の外>"
	}
	p := binary.LittleEndian.Uint64(rec.Data[off:])
	n := binary.LittleEndian.Uint64(rec.Data[off+8:])
	for i := range hvs {
		if hvs[i].Tid == strTid && hvs[i].Addr == p {
			return string(hvs[i].Data[:hvs[i].Len])
		}
	}
	return fmt.Sprintf("<中身を読んでいない len=%d>", n)
}
