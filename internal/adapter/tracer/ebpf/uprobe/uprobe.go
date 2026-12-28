//go:build linux

package uprobe

import (
	"bytes"
	_ "embed"
	"encoding/binary"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"time"

	"github.com/cilium/ebpf"
	"github.com/cilium/ebpf/ringbuf"
	"github.com/cilium/ebpf/rlimit"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/expr"
)

var (
	//go:embed probe_x86_bpfel.o
	objX86 []byte
	//go:embed probe_arm64_bpfel.o
	objARM64 []byte
)

// bpf/probe.bpf.c と同じ値。
const (
	maxDup   = 4
	maxProgs = 4096
	nstack   = 64
	maxOps   = 256
	nslots   = 256
	strHdr   = 8 // struct strhdr
	// recordHead は record の data より前の大きさ（ok まで）。
	recordHead = 8*3 + 4*2 + 8*3 + 8*(nslots/64)
	// strArea は record の data のうち文字列の部分の大きさ。
	strArea = expr.MaxStrings * (strHdr + expr.MaxBytes)
)

// MaxPerAddress は、1つのアドレスに置ける観測の数（Set の idx の上限）。
const MaxPerAddress = maxDup

// MaxProbes は、1つの Objects に置ける観測の数の合計（Set できる数）。1つの定義でも、戻りのアドレスや、呼び出し側に埋め込まれた
// 箇所の数だけ使う。
const MaxProbes = maxProgs

// FlagReturnAddress は、呼び出し元への戻りアドレス（x86 はスタックポインタの指す語、arm64 はリンクレジスタ）を読む（関数の
// 入口と RET のアドレスで使う。フレームポインタをたどるスタックでは、そこで呼び出し元が抜けるため）。
const FlagReturnAddress = 1

// Objects は、読み込んだ eBPF のプログラムとマップ。
type Objects struct {
	coll   *ebpf.Collection
	prog   *ebpf.Program
	progs  *ebpf.Map
	lost   *ebpf.Map
	reader *ringbuf.Reader
}

// Load は、このアーキテクチャの eBPF のプログラムを読み込む。CAP_BPF と CAP_PERFMON（か root）が要る。
func Load() (*Objects, error) {
	var obj []byte
	switch runtime.GOARCH {
	case "amd64":
		obj = objX86
	case "arm64":
		obj = objARM64
	default:
		return nil, fmt.Errorf("uprobe: unsupported architecture %s", runtime.GOARCH)
	}
	_ = rlimit.RemoveMemlock() // 5.11 より前のカーネルのため。失敗しても読み込みで分かる
	spec, err := ebpf.LoadCollectionSpecFromReader(bytes.NewReader(obj))
	if err != nil {
		return nil, fmt.Errorf("uprobe: load spec: %w", err)
	}
	coll, err := ebpf.NewCollection(spec)
	if err != nil {
		return nil, fmt.Errorf("uprobe: load programs: %w", err)
	}
	o := &Objects{coll: coll, prog: coll.Programs["probe"], progs: coll.Maps["progs"], lost: coll.Maps["lost"]}
	if o.reader, err = ringbuf.NewReader(coll.Maps["events"]); err != nil {
		coll.Close()
		return nil, fmt.Errorf("uprobe: ring buffer: %w", err)
	}
	return o, nil
}

// Close は、読んでいる Read を ringbuf.ErrClosed で返し、プログラムとマップを放す。付けた uprobe は先に閉じる。
func (o *Objects) Close() error {
	err := o.reader.Close()
	o.coll.Close()
	return err
}

type key struct {
	IP  uint64
	Idx uint32
	_   uint32
}

type op struct {
	Code, Dst, A, B, C, Size uint8
	_                        uint16
	Imm                      int64
}

type prog struct {
	Probe, Flags, NOps, NSlots uint32
	Ops                        [maxOps]op
}

// Set は、実行時のアドレス ip で idx 番目（0〜3）の観測の読む手順を置く。アドレスに付けた uprobe は、置いた観測ごとに
// 記録を1件送る。置き換えはその場で効き、プロセスは止まらない。
func (o *Objects) Set(ip uint64, idx int, probe, flags uint32, p *expr.Program) error {
	if idx < 0 || idx >= maxDup {
		return fmt.Errorf("uprobe: at most %d probes at one address", maxDup)
	}
	if len(p.Ops) > maxOps || p.NumSlots > nslots || p.NumStrings > expr.MaxStrings {
		return fmt.Errorf("uprobe: program too large")
	}
	v := prog{Probe: probe, Flags: flags, NOps: uint32(len(p.Ops)), NSlots: uint32(p.NumSlots)}
	for i, x := range p.Ops {
		v.Ops[i] = op{Code: uint8(x.Code), Dst: x.Dst, A: x.A, B: x.B, C: x.C, Size: x.Size, Imm: x.Imm}
	}
	return o.progs.Put(key{IP: ip, Idx: uint32(idx)}, &v)
}

// Delete は Set で置いた観測を外す。
func (o *Objects) Delete(ip uint64, idx int) error {
	err := o.progs.Delete(key{IP: ip, Idx: uint32(idx)})
	if errors.Is(err, ebpf.ErrKeyNotExist) {
		return nil
	}
	return err
}

// Lost は、ring buffer があふれて送れなかった記録の数（これまでの合計）。
func (o *Objects) Lost() (uint64, error) {
	var n uint64
	err := o.lost.Lookup(uint32(0), &n)
	return n, err
}

// Record は観測の記録1件。
type Record struct {
	Time     uint64 // CLOCK_MONOTONIC のナノ秒
	PID, TID uint32 // ホストの PID 名前空間の値
	IP       uint64
	Probe    uint32
	RetAddr  uint64   // FlagReturnAddress のときの戻りアドレス
	Stack    []uint64 // フレームポインタをたどったスタック（観測したアドレスから）。取れなかったら空
	Frame    expr.Frame
}

// Size は、記録が持つデータのおおよそのバイト数（スタック、値の場所、コピーした文字列）。溜める量を決めるのに使う。
func (r Record) Size() int {
	n := 8*len(r.Stack) + 16*len(r.Frame.Slots) + 24*len(r.Frame.Strings)
	for _, b := range r.Frame.Strings {
		n += len(b)
	}
	return n
}

// SetDeadline は、Read が待つ期限を決める（ゼロの時刻なら期限なし）。期限を過ぎた Read は os.ErrDeadlineExceeded
// を包んだエラーを返す。
func (o *Objects) SetDeadline(t time.Time) { o.reader.SetDeadline(t) }

// Read は次の記録を待って返す。記録の文字列（Frame.Strings）は、ring buffer からコピーした記録のバイトをそのまま指す。Close のあとは ringbuf.ErrClosed を包んだエラーを返す。カーネルのプログラムは
// 読み手を起こさない（BPF_RB_NO_WAKEUP）ので、SetDeadline で期限を決めて呼ぶ。期限が来たときに溜まった記録が
// あればそれを返し、なければ os.ErrDeadlineExceeded を包んだエラーを返す。期限がないと、記録が来ても戻らないことがある。
func (o *Objects) Read() (Record, error) {
	raw, err := o.reader.Read()
	if err != nil {
		return Record{}, err
	}
	return decode(raw.RawSample)
}

func decode(b []byte) (Record, error) {
	if len(b) < recordHead {
		return Record{}, fmt.Errorf("uprobe: bad record size %d", len(b))
	}
	le := binary.LittleEndian
	u64 := func(off int) uint64 { return le.Uint64(b[off:]) }
	pidTgid := u64(8)
	r := Record{Time: u64(0), PID: uint32(pidTgid >> 32), TID: uint32(pidTgid), IP: u64(16), Probe: le.Uint32(b[24:]), RetAddr: u64(32)}
	// data には使った分だけが、スタック、文字列、値の場所の順に詰めて並ぶ。
	ns, used := int(le.Uint32(b[28:])), u64(48)
	stk := int64(u64(40)) // 負なら bpf_get_stack が失敗し、スタックはない
	if stk < 0 {
		stk = 0
	}
	if ns > nslots || stk > 8*nstack || stk%8 != 0 || used > strArea || uint64(len(b)-recordHead) != uint64(stk)+used+uint64(8*ns) {
		return Record{}, fmt.Errorf("uprobe: bad record: %d bytes with %d stack bytes, %d string bytes and %d slots", len(b), stk, used, ns)
	}
	strs := recordHead + int(stk)
	slots := strs + int(used)
	if stk > 0 {
		r.Stack = make([]uint64, 0, stk/8)
	}
	for off := recordHead; off < strs; off += 8 {
		r.Stack = append(r.Stack, u64(off))
	}
	okBits := recordHead - 8*(nslots/64)
	r.Frame.Slots = make([]expr.Slot, ns)
	for i := range r.Frame.Slots {
		r.Frame.Slots[i] = expr.Slot{V: u64(slots + 8*i), OK: u64(okBits+8*(i/64))>>(i%64)&1 == 1}
	}
	// コピーできた文字列だけが、見出し（番号と長さ）と中身の順に 8 バイトの境目で詰めて並ぶ。並ばない番号は読めなかった。
	// 中身はコピーせずに b を指す（b は記録ごとに別に取られ、ほかに書く者がいない）。Strings は、並んだいちばん大きい
	// 番号までの長さにする（それより先の番号は読めなかったのと同じ。expr は長さの外を nil として扱う）。
	var found [expr.MaxStrings][]byte
	n := 0
	for off := strs; off < slots; {
		if slots-off < strHdr {
			return Record{}, fmt.Errorf("uprobe: truncated string header at %d", off)
		}
		idx, size := int(le.Uint16(b[off:])), int(int32(le.Uint32(b[off+4:])))
		end := off + strHdr + size
		if idx >= expr.MaxStrings || size < 0 || size > expr.MaxBytes || end > slots {
			return Record{}, fmt.Errorf("uprobe: bad string %d of %d bytes at %d", idx, size, off)
		}
		found[idx] = b[off+strHdr : end : end]
		n = max(n, idx+1)
		off = off + strHdr + (size+7)&^7
	}
	r.Frame.Strings = slices.Clone(found[:n])
	return r, nil
}
