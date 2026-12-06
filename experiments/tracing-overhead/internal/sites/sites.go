// Package sites は、Go の linux/arm64 の ELF のバイナリから、観測する関数と、
// 関数ごとに追跡を置く位置（プロローグの後の PC と、ret の命令の PC）を求める。
//
// 案A（Delve）と案C（自作の eBPF）は、ここで求めた同じ位置に取り付ける。
// 位置を同じにすることで、命中回数を案のあいだで比べられるようにする。
package sites

import (
	"debug/dwarf"
	"debug/elf"
	"debug/gosym"
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"strings"

	"golang.org/x/arch/arm64/arm64asm"
)

// Func は観測する関数1つと、追跡を置く位置。
type Func struct {
	// Name は pclntab と ELF のシンボルの名前（generics はインスタンスごとの名前）。
	Name string `json:"name"`
	// File は関数の入口の行のソースのファイル。
	File string `json:"file"`
	// Entry と End は関数の範囲 [Entry, End)。
	Entry uint64 `json:"entry"`
	End   uint64 `json:"end"`
	// Probe は入口の追跡を置く位置。DWARF の行の表で prologue_end が付いた最初の PC。
	// prologue_end がない関数では Entry にする（ProbeAtEntry が true）。
	Probe        uint64 `json:"probe"`
	ProbeAtEntry bool   `json:"probeAtEntry,omitempty"`
	// Rets は関数の中の ret の命令の PC。1回の呼び出しで、どれか1つを1回だけ通る。
	// Delve の FunctionReturnLocations と違い、runtime.deferreturn の呼び出しは含めない。
	Rets []uint64 `json:"rets"`
	// Depth は根の関数からの呼び出しの深さ（根は0）。
	Depth int `json:"depth"`
}

// Set は1つのプロセス（バイナリ）で観測する関数の一覧。
type Set struct {
	Process string `json:"process"`
	Binary  string `json:"binary"`
	// GoidOffset は runtime.g の goid のオフセット。案C で goroutine の ID を読むのに使う。
	GoidOffset uint64 `json:"goidOffset"`
	Funcs      []Func `json:"funcs"`
}

// Probes は、Set のすべての追跡の位置の数（入口と ret の合計）。
func (s Set) Probes() int {
	n := 0
	for _, f := range s.Funcs {
		n += 1 + len(f.Rets)
	}
	return n
}

// Binary は解析のために読み込んだバイナリ。
type Binary struct {
	elf   *elf.File
	dwarf *dwarf.Data
	tab   *gosym.Table
	text  *elf.Section
	code  []byte
	// funcs は Entry の昇順。
	funcs []*gosym.Func
}

// Open はバイナリを読み込む。linux/arm64 の Go のバイナリだけを受け付ける。
func Open(path string) (*Binary, error) {
	f, err := elf.Open(path)
	if err != nil {
		return nil, err
	}
	if f.Machine != elf.EM_AARCH64 {
		return nil, fmt.Errorf("%s: machine %s is not supported (arm64 only)", path, f.Machine)
	}
	text := f.Section(".text")
	pcln := f.Section(".gopclntab")
	if text == nil || pcln == nil {
		return nil, fmt.Errorf("%s: .text or .gopclntab not found", path)
	}
	code, err := text.Data()
	if err != nil {
		return nil, err
	}
	pclnData, err := pcln.Data()
	if err != nil {
		return nil, err
	}
	tab, err := gosym.NewTable(nil, gosym.NewLineTable(pclnData, text.Addr))
	if err != nil {
		return nil, err
	}
	d, err := f.DWARF()
	if err != nil {
		return nil, fmt.Errorf("%s: DWARF: %w (build with DBG=1)", path, err)
	}
	b := &Binary{elf: f, dwarf: d, tab: tab, text: text, code: code}
	for i := range tab.Funcs {
		b.funcs = append(b.funcs, &tab.Funcs[i])
	}
	sort.Slice(b.funcs, func(i, j int) bool { return b.funcs[i].Entry < b.funcs[j].Entry })
	return b, nil
}

// Close はバイナリを閉じる。
func (b *Binary) Close() error { return b.elf.Close() }

// Lookup は名前が完全に一致する関数を返す。
func (b *Binary) Lookup(name string) *gosym.Func {
	return b.tab.LookupFunc(name)
}

// FuncAt は pc を含む関数を返す。
func (b *Binary) FuncAt(pc uint64) *gosym.Func {
	i := sort.Search(len(b.funcs), func(i int) bool { return b.funcs[i].Entry > pc }) - 1
	if i < 0 || pc >= b.funcs[i].End {
		return nil
	}
	return b.funcs[i]
}

// FileOf は関数の入口の行のファイルを返す。
func (b *Binary) FileOf(fn *gosym.Func) string {
	file, _, _ := b.tab.PCToLine(fn.Entry)
	return file
}

// insts は関数の命令を順に返す。
func (b *Binary) insts(fn *gosym.Func) ([]inst, error) {
	if fn.Entry < b.text.Addr || fn.End > b.text.Addr+uint64(len(b.code)) {
		return nil, fmt.Errorf("%s: outside .text", fn.Name)
	}
	var out []inst
	for pc := fn.Entry; pc+4 <= fn.End; pc += 4 {
		off := pc - b.text.Addr
		word := b.code[off : off+4]
		in, err := arm64asm.Decode(word)
		if err != nil {
			// 関数の中のデータ（定数のプールなど）は読み飛ばす。
			out = append(out, inst{pc: pc, bad: true, raw: binary.LittleEndian.Uint32(word)})
			continue
		}
		out = append(out, inst{pc: pc, in: in})
	}
	return out, nil
}

type inst struct {
	pc  uint64
	in  arm64asm.Inst
	bad bool
	raw uint32
}

// Rets は関数の中の ret の命令の PC を返す。
func (b *Binary) Rets(fn *gosym.Func) ([]uint64, error) {
	ins, err := b.insts(fn)
	if err != nil {
		return nil, err
	}
	var rets []uint64
	for _, in := range ins {
		if !in.bad && in.in.Op == arm64asm.RET {
			rets = append(rets, in.pc)
		}
	}
	return rets, nil
}

// Callees は関数の中の bl の命令の呼び先の関数を、命令の順に返す（重複は除く）。
// interface のメソッドや関数の値の呼び出し（blr）は、呼び先が静的に分からないので含めない。
func (b *Binary) Callees(fn *gosym.Func) ([]*gosym.Func, error) {
	ins, err := b.insts(fn)
	if err != nil {
		return nil, err
	}
	seen := map[uint64]bool{}
	var out []*gosym.Func
	for _, in := range ins {
		if in.bad || in.in.Op != arm64asm.BL {
			continue
		}
		rel, ok := in.in.Args[0].(arm64asm.PCRel)
		if !ok {
			continue
		}
		target := uint64(int64(in.pc) + int64(rel))
		callee := b.FuncAt(target)
		if callee == nil || callee.Entry != target || seen[callee.Entry] {
			continue
		}
		seen[callee.Entry] = true
		out = append(out, callee)
	}
	return out, nil
}

// ProbePC は入口の追跡を置く位置を返す。DWARF の行の表で、関数の範囲の中で最初に
// prologue_end が付いた行の PC にする。Delve の FirstPCAfterPrologue と同じ規則
// （pkg/proc/bininfo.go#L389、pkg/dwarf/line/state_machine.go#L330）。
// prologue_end がないときは entry と false を返す。
func (b *Binary) ProbePC(fn *gosym.Func) (uint64, bool, error) {
	r := b.dwarf.Reader()
	cu, err := r.SeekPC(fn.Entry)
	if err != nil {
		return fn.Entry, false, fmt.Errorf("%s: compile unit: %w", fn.Name, err)
	}
	lr, err := b.dwarf.LineReader(cu)
	if err != nil || lr == nil {
		return fn.Entry, false, fmt.Errorf("%s: line reader: %v", fn.Name, err)
	}
	var le dwarf.LineEntry
	if err := lr.SeekPC(fn.Entry, &le); err != nil {
		return fn.Entry, false, fmt.Errorf("%s: seek line: %w", fn.Name, err)
	}
	for {
		if le.Address >= fn.End || le.EndSequence {
			return fn.Entry, false, nil
		}
		if le.Address >= fn.Entry && le.PrologueEnd {
			return le.Address, true, nil
		}
		if err := lr.Next(&le); err != nil {
			return fn.Entry, false, nil
		}
	}
}

// GoidOffset は runtime.g の goid のオフセットを DWARF から求める。
func (b *Binary) GoidOffset() (uint64, error) {
	r := b.dwarf.Reader()
	for {
		e, err := r.Next()
		if err != nil {
			return 0, err
		}
		if e == nil {
			return 0, errors.New("runtime.g not found in DWARF")
		}
		if e.Tag != dwarf.TagStructType || e.Val(dwarf.AttrName) != "runtime.g" {
			if e.Tag == dwarf.TagCompileUnit || !e.Children {
				continue
			}
			r.SkipChildren()
			continue
		}
		for {
			c, err := r.Next()
			if err != nil {
				return 0, err
			}
			if c == nil || c.Tag == 0 {
				return 0, errors.New("runtime.g.goid not found")
			}
			if c.Tag == dwarf.TagMember && c.Val(dwarf.AttrName) == "goid" {
				off, ok := c.Val(dwarf.AttrDataMemberLoc).(int64)
				if !ok {
					return 0, errors.New("runtime.g.goid: no data_member_location")
				}
				return uint64(off), nil
			}
			if c.Children {
				r.SkipChildren()
			}
		}
	}
}

// Site は関数1つの追跡の位置を求める。
func (b *Binary) Site(fn *gosym.Func, depth int) (Func, error) {
	probe, ok, err := b.ProbePC(fn)
	if err != nil {
		return Func{}, err
	}
	rets, err := b.Rets(fn)
	if err != nil {
		return Func{}, err
	}
	return Func{
		Name:         fn.Name,
		File:         b.FileOf(fn),
		Entry:        fn.Entry,
		End:          fn.End,
		Probe:        probe,
		ProbeAtEntry: !ok,
		Rets:         rets,
		Depth:        depth,
	}, nil
}

// Select は根の関数から始めて、bl の呼び先を幅優先でたどり、keep が true を返す関数を
// 根を含めて quota 個まで選ぶ。順序は、根の順、同じ深さでは呼び出しの命令の順。
func (b *Binary) Select(roots []string, quota int, keep func(name, file string) bool) ([]Func, error) {
	type item struct {
		fn    *gosym.Func
		depth int
	}
	var queue []item
	seen := map[uint64]bool{}
	var out []Func
	for _, name := range roots {
		fn := b.Lookup(name)
		if fn == nil {
			return nil, fmt.Errorf("root %q not found", name)
		}
		if seen[fn.Entry] {
			continue
		}
		seen[fn.Entry] = true
		queue = append(queue, item{fn, 0})
	}
	if quota < len(queue) {
		return nil, fmt.Errorf("quota %d is smaller than the number of roots %d", quota, len(queue))
	}
	for i := 0; i < len(queue) && len(out) < quota; i++ {
		it := queue[i]
		site, err := b.Site(it.fn, it.depth)
		if err != nil {
			return nil, err
		}
		out = append(out, site)
		callees, err := b.Callees(it.fn)
		if err != nil {
			return nil, err
		}
		for _, c := range callees {
			if seen[c.Entry] || !keep(c.Name, b.FileOf(c)) {
				continue
			}
			seen[c.Entry] = true
			queue = append(queue, item{c, it.depth + 1})
		}
	}
	return out, nil
}

// InRepo は、ファイルが Kubernetes のリポジトリの中（vendor を除く）にあり、
// コンパイラが作った関数（ラッパーなど）でないときに true を返す。
func InRepo(repo string) func(name, file string) bool {
	repo = strings.TrimSuffix(repo, "/") + "/"
	return func(name, file string) bool {
		if !strings.HasPrefix(file, repo) || strings.HasPrefix(file, repo+"vendor/") {
			return false
		}
		// defer と go の文のためにコンパイラが作る関数は除く。
		for _, s := range []string{".deferwrap", ".gowrap", "-fm"} {
			if strings.Contains(name, s) {
				return false
			}
		}
		return true
	}
}
