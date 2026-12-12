// Package binfo は、Go のプログラムのバイナリ（ELF）のデバッグ情報から、eBPF の uprobe を付ける番地と、値を読む場所を
// 引く。観測する箇所の定義にはレジスタも場所も書かず、毎回そのバイナリの DWARF と Go の版から引く
// （docs/decisions/0007-ebpf-main-tracing.md、Issue #118）。プロセスには触らず、ファイルだけを読む。
//
// 番地はどれもバイナリの中の仮想番地（リンクしたときの番地）で返す。PIE のように読み込んだ位置がずれるときの
// 足し引きは、取り付ける側が行う。
package binfo

import (
	"debug/buildinfo"
	"debug/dwarf"
	"debug/elf"
	"debug/gosym"
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/go-delve/delve/pkg/dwarf/frame"
	"github.com/go-delve/delve/pkg/dwarf/godwarf"
	"github.com/go-delve/delve/pkg/dwarf/loclist"
)

// ErrNotFound は、関数、行、型などがバイナリのデバッグ情報にないことを表す。
var ErrNotFound = errors.New("binfo: not found")

// Arch は対象のバイナリのアーキテクチャ。
type Arch string

const (
	AMD64 Arch = "amd64"
	ARM64 Arch = "arm64"
)

// GReg は、今の goroutine（runtime.g）を指すレジスタの DWARF の番号。Go の ABIInternal では、amd64 は R14、
// arm64 は R28。
func (a Arch) GReg() int {
	if a == ARM64 {
		return 28
	}
	return 14
}

// Binary は1つのバイナリのデバッグ情報。並行に読んでよい（Open のあとは書き換えない）。
type Binary struct {
	Arch Arch
	// GoVersion は、バイナリをビルドした Go の版（例: go1.26.2）。分からなければ空。
	GoVersion string

	f         *elf.File
	dw        *dwarf.Data
	frames    frame.FrameDescriptionEntries
	loc2      *loclist.Dwarf2Reader
	loc5      *loclist.Dwarf5Reader
	debugAddr *godwarf.DebugAddrSection
	pcln      *gosym.Table
	typesBase uint64
	typeMu    sync.Mutex // dw.Type を並行に呼ばないための錠（typeOf）

	funcs   map[string][]*Func       // DWARF の名前から、本体（埋め込まれていない関数）
	inlined map[string][]InlinedSite // 埋め込まれた関数の名前から、呼び出し側に埋め込まれた箇所
	types   map[string]dwarf.Offset
	rtypes  map[uint64]dwarf.Offset // 型の記述子の runtime.types からの位置から、その型の項目
	files   map[string]bool         // 行の表に出てくるファイルの絶対パス
}

// Func は、本体を持つ関数（埋め込まれていない関数）。
type Func struct {
	// Name は DWARF の名前。型引数のある関数では、型引数を shape で書いた名前（例: main.(*queue[go.shape.string]).add）。
	Name string
	// Entry は関数の入口の番地、End はその次の番地。
	Entry, End uint64

	offset dwarf.Offset
	cu     *unit
}

// InlinedSite は、関数が呼び出し側の本体に埋め込まれた1か所。
type InlinedSite struct {
	// PC は埋め込まれた本体の最初の番地。
	PC uint64
	// Caller は埋め込んだ側の本体（入れ子に埋め込まれたときは、いちばん外の本体）。
	Caller *Func
	// Calls は、埋め込んだ側の段を内側から順に並べたもの。最初の要素は、この関数を呼んだ関数とその呼び出しの位置で、
	// 最後の要素は Caller の段。入れ子に埋め込まれていなければ1つだけ。
	Calls []InlinedCall

	offset dwarf.Offset
}

// InlinedCall は、埋め込まれた呼び出しの1段。Function は呼んだ側の関数の名前、File と Line はその中の呼び出しの
// 位置（File はデバッグ情報のままの絶対パス。分からなければ空と 0）。
type InlinedCall struct {
	Function string
	File     string
	Line     int
}

// unit はコンパイル単位。location list の基準の番地を持つ。
type unit struct {
	version  int
	lowPC    uint64
	addrBase uint64
}

// Open はバイナリを開いてデバッグ情報を読む。DWARF のないバイナリ（-ldflags=-w など）は誤りにする。
func Open(path string) (*Binary, error) {
	f, err := elf.Open(path)
	if err != nil {
		return nil, fmt.Errorf("binfo: open %s: %w", path, err)
	}
	b := &Binary{f: f, funcs: map[string][]*Func{}, inlined: map[string][]InlinedSite{}, types: map[string]dwarf.Offset{}, rtypes: map[uint64]dwarf.Offset{}, files: map[string]bool{}}
	if err := b.load(path); err != nil {
		f.Close()
		return nil, fmt.Errorf("binfo: %s: %w", path, err)
	}
	return b, nil
}

// Close はバイナリを閉じる。
func (b *Binary) Close() error { return b.f.Close() }

func (b *Binary) load(path string) error {
	switch b.f.Machine {
	case elf.EM_X86_64:
		b.Arch = AMD64
	case elf.EM_AARCH64:
		b.Arch = ARM64
	default:
		return fmt.Errorf("unsupported machine %s", b.f.Machine)
	}
	if info, err := buildinfo.ReadFile(path); err == nil {
		b.GoVersion = info.GoVersion
	}
	dw, err := b.f.DWARF()
	if err != nil {
		return fmt.Errorf("no DWARF (build without -ldflags=-w): %w", err)
	}
	b.dw = dw
	if data := b.section(".debug_frame"); data != nil {
		if b.frames, err = frame.Parse(data, binary.LittleEndian, 0, 8, 0); err != nil {
			return fmt.Errorf("parse .debug_frame: %w", err)
		}
	}
	if data := b.section(".debug_loc"); data != nil {
		b.loc2 = loclist.NewDwarf2Reader(data, 8)
	}
	if data := b.section(".debug_loclists"); data != nil {
		b.loc5 = loclist.NewDwarf5Reader(data)
	}
	if data := b.section(".debug_addr"); data != nil {
		b.debugAddr = godwarf.ParseAddr(data)
	}
	if err := b.loadPCLine(); err != nil {
		return err
	}
	if err := b.index(); err != nil {
		return err
	}
	if syms, err := b.f.Symbols(); err == nil {
		for _, s := range syms {
			if s.Name == "runtime.types" {
				b.typesBase = s.Value
			}
		}
	}
	return nil
}

// section は ELF の節の中身を返す（圧縮された DWARF の節は展開する）。ない節は nil。
func (b *Binary) section(name string) []byte {
	s := b.f.Section(name)
	if s == nil {
		return nil
	}
	data, err := s.Data()
	if err != nil {
		return nil
	}
	return data
}

func (b *Binary) loadPCLine() error {
	pcln := b.section(".gopclntab")
	text := b.f.Section(".text")
	if pcln == nil || text == nil {
		return errors.New("no .gopclntab or .text")
	}
	t, err := gosym.NewTable(nil, gosym.NewLineTable(pcln, text.Addr))
	if err != nil {
		return fmt.Errorf("read .gopclntab: %w", err)
	}
	b.pcln = t
	return nil
}

// index は DWARF を1回だけ読み、関数、埋め込まれた関数の番地、名前のある型、ファイルを表にする。
func (b *Binary) index() error {
	type pendingFunc struct {
		origin dwarf.Offset
		f      *Func
	}
	// open は、いま中にいる埋め込まれた呼び出しの項目（外から順）。depth はその項目自身の深さ。
	type openCall struct {
		origin dwarf.Offset
		call   InlinedCall
		depth  int
	}
	type pendingSite struct {
		origin dwarf.Offset
		site   InlinedSite
		// parents は、呼んだ側の関数の抽象の項目（Calls と同じ順）。いちばん外の本体の段は 0。
		parents []dwarf.Offset
	}
	var open []openCall
	abstract := map[dwarf.Offset]string{}
	var outOfLine []pendingFunc
	var sites []pendingSite
	r := b.dw.Reader()
	var cu *unit
	var files []*dwarf.LineFile
	var cur *Func
	var depth int
	for {
		e, err := r.Next()
		if err != nil {
			return fmt.Errorf("read DWARF: %w", err)
		}
		if e == nil {
			break
		}
		if e.Tag == 0 {
			depth--
			continue
		}
		for len(open) > 0 && open[len(open)-1].depth >= depth {
			open = open[:len(open)-1]
		}
		switch e.Tag {
		case dwarf.TagCompileUnit:
			cu = &unit{}
			cur = nil
			open = nil
			files = nil
			if v, ok := e.Val(dwarf.AttrLowpc).(uint64); ok {
				cu.lowPC = v
			}
			if v, ok := e.Val(dwarf.AttrAddrBase).(int64); ok {
				cu.addrBase = uint64(v)
			}
			cu.version = b.unitVersion()
			if lr, err := b.dw.LineReader(e); err == nil && lr != nil {
				files = lr.Files()
				for _, file := range files {
					if file != nil {
						b.files[file.Name] = true
					}
				}
			}
			if e.Children {
				depth = 1
			}
			continue
		case dwarf.TagSubprogram:
			name, _ := e.Val(dwarf.AttrName).(string)
			if _, isAbstract := e.Val(dwarf.AttrInline).(int64); isAbstract {
				abstract[e.Offset] = name
				break
			}
			cur = nil
			open = nil
			low, lok := e.Val(dwarf.AttrLowpc).(uint64)
			if !lok {
				break
			}
			f := &Func{Name: name, Entry: low, End: highPC(e, low), offset: e.Offset, cu: cu}
			if name != "" {
				b.funcs[name] = append(b.funcs[name], f)
				cur = f
				break
			}
			// ほかの箇所に埋め込まれた関数の、埋め込まれていない本体。名前は抽象の項目にある（最適化したビルド）。
			if origin, ok := e.Val(dwarf.AttrAbstractOrigin).(dwarf.Offset); ok {
				outOfLine = append(outOfLine, pendingFunc{origin, f})
				cur = f
			}
		case dwarf.TagInlinedSubroutine:
			origin, ok := e.Val(dwarf.AttrAbstractOrigin).(dwarf.Offset)
			if !ok || cur == nil {
				break
			}
			var call InlinedCall
			if i, ok := e.Val(dwarf.AttrCallFile).(int64); ok && i >= 0 && int(i) < len(files) && files[i] != nil {
				call.File = files[i].Name
			}
			if l, ok := e.Val(dwarf.AttrCallLine).(int64); ok {
				call.Line = int(l)
			}
			if pc, ok := b.siteStart(e); ok {
				// 呼んだ側の段を内側から並べる。この呼び出しの位置は直接の親の中、親の呼び出しの位置はその親の中。
				ps := pendingSite{origin: origin, site: InlinedSite{PC: pc, Caller: cur, offset: e.Offset}}
				c := call
				for i := len(open) - 1; i >= 0; i-- {
					ps.site.Calls = append(ps.site.Calls, c)
					ps.parents = append(ps.parents, open[i].origin)
					c = open[i].call
				}
				ps.site.Calls = append(ps.site.Calls, c)
				ps.parents = append(ps.parents, 0)
				sites = append(sites, ps)
			}
			if e.Children {
				open = append(open, openCall{origin: origin, call: call, depth: depth})
			}
		case dwarf.TagStructType, dwarf.TagPointerType, dwarf.TagTypedef, dwarf.TagBaseType, dwarf.TagInterfaceType:
			if name, ok := e.Val(dwarf.AttrName).(string); ok && depth == 1 {
				if _, dup := b.types[name]; !dup || e.Tag != dwarf.TagTypedef {
					b.types[name] = e.Offset
				}
			}
		}
		if depth == 1 {
			if off, ok := runtimeTypeOffset(e); ok {
				if _, dup := b.rtypes[off]; !dup {
					b.rtypes[off] = e.Offset
				}
			}
		}
		if e.Children {
			depth++
		}
	}
	// 抽象の項目はほかのコンパイル単位にあることもあるので、読み終えてから名前を引く。
	for _, p := range outOfLine {
		if name := abstract[p.origin]; name != "" {
			p.f.Name = name
			b.funcs[name] = append(b.funcs[name], p.f)
		}
	}
	for _, p := range sites {
		name := abstract[p.origin]
		if name == "" {
			continue
		}
		for i, parent := range p.parents {
			if parent == 0 {
				p.site.Calls[i].Function = p.site.Caller.Name
			} else {
				p.site.Calls[i].Function = abstract[parent]
			}
		}
		b.inlined[name] = append(b.inlined[name], p.site)
	}
	for _, ss := range b.inlined {
		sort.Slice(ss, func(i, j int) bool { return ss[i].PC < ss[j].PC })
	}
	for _, fs := range b.funcs {
		sort.Slice(fs, func(i, j int) bool { return fs[i].Entry < fs[j].Entry })
	}
	return nil
}

// unitVersion は、いま読んでいるコンパイル単位の DWARF の版を返す。std の debug/dwarf は版を公開しないので、
// .debug_loclists があれば 5、なければ 4 とみなす（Go は1つのバイナリで版を混ぜない）。
func (b *Binary) unitVersion() int {
	if b.loc5 != nil {
		return 5
	}
	return 4
}

func highPC(e *dwarf.Entry, low uint64) uint64 {
	switch v := e.Val(dwarf.AttrHighpc).(type) {
	case uint64:
		return v
	case int64:
		return low + uint64(v)
	}
	return low
}

// siteStart は、埋め込まれた関数の本体の最初の番地を返す。DW_AT_entry_pc があればそれ、なければ範囲のいちばん小さい番地。
func (b *Binary) siteStart(e *dwarf.Entry) (uint64, bool) {
	if v, ok := e.Val(dwarf.AttrEntrypc).(uint64); ok {
		return v, true
	}
	if v, ok := e.Val(dwarf.AttrLowpc).(uint64); ok {
		return v, true
	}
	ranges, err := b.dw.Ranges(e)
	if err != nil || len(ranges) == 0 {
		return 0, false
	}
	min := ranges[0][0]
	for _, rg := range ranges[1:] {
		if rg[0] < min {
			min = rg[0]
		}
	}
	return min, true
}

// Funcs は、関数のシンボルの名前に当たる本体を返す。name に型引数を書いた総称関数（例: pkg.(*T[...]).F や
// pkg.(*T[string]).F）は、型引数を除いた名前が同じ本体をすべて返す（shape ごとに本体が分かれるため）。
// 最適化したビルドで、ほかの箇所に埋め込まれた関数の埋め込まれていない本体も含める。本体がないとき（すべて
// 埋め込まれたときを含む）は ErrNotFound を包んだ誤りを返す。埋め込まれた箇所は InlinedSites で引く。
func (b *Binary) Funcs(name string) ([]*Func, error) {
	if fs := b.funcs[name]; len(fs) > 0 {
		return fs, nil
	}
	want := StripTypeArgs(name)
	var out []*Func
	for n, fs := range b.funcs {
		if strings.Contains(n, "[") && StripTypeArgs(n) == want {
			out = append(out, fs...)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("function %s: %w", name, ErrNotFound)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Entry < out[j].Entry })
	return out, nil
}

// InlinedSites は、関数が呼び出し側に埋め込まれた箇所を番地の順に返す。-N -l のビルドでは、ふつう空になる。
// 型引数のある関数は Funcs と同じく型引数を除いた名前で引く。
func (b *Binary) InlinedSites(name string) []InlinedSite {
	if ss := b.inlined[name]; len(ss) > 0 {
		return append([]InlinedSite(nil), ss...)
	}
	want := StripTypeArgs(name)
	var out []InlinedSite
	for n, ss := range b.inlined {
		if StripTypeArgs(n) == want {
			out = append(out, ss...)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PC < out[j].PC })
	return out
}

// StripTypeArgs は、関数のシンボルの名前から角括弧で囲んだ型引数を除く（pkg.(*T[go.shape.string]).F → pkg.(*T).F）。
func StripTypeArgs(name string) string {
	var sb strings.Builder
	depth := 0
	for _, r := range name {
		switch {
		case r == '[':
			depth++
		case r == ']' && depth > 0:
			depth--
		case depth == 0:
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

// FileOffset は、仮想番地を、バイナリのファイルの中の位置に直す（uprobe は位置で付ける）。
func (b *Binary) FileOffset(addr uint64) (uint64, error) {
	for _, p := range b.f.Progs {
		if p.Type == elf.PT_LOAD && p.Flags&elf.PF_X != 0 && addr >= p.Vaddr && addr < p.Vaddr+p.Memsz {
			return addr - p.Vaddr + p.Off, nil
		}
	}
	return 0, fmt.Errorf("address %#x is not in an executable segment: %w", addr, ErrNotFound)
}

// Frame は、番地をソースの関数と行に直したもの。
type Frame struct {
	Function string
	// File はデバッグ情報のままの絶対パス。
	File string
	Line int
}

// PCToFrame は番地を関数と行に直す。分からなければ ok が false。
func (b *Binary) PCToFrame(pc uint64) (Frame, bool) {
	file, line, fn := b.pcln.PCToLine(pc)
	if fn == nil {
		return Frame{}, false
	}
	return Frame{Function: fn.Name, File: file, Line: line}, true
}
