// Package binfo は、Go のプログラムのバイナリ（ELF）のデバッグ情報から、関数や行のアドレスと、値を読む場所を引く。
// eBPF の Tracer、Delve の Tracer と Debugger、fork でスナップショットを取る仕組みが共有する。
// 観測する箇所の定義にはレジスタも場所も書かず、毎回そのバイナリの DWARF と Go のバージョンから引く
// （docs/decisions/0007-ebpf-main-tracing.md、Issue #118）。プロセスには触らず、ファイルだけを読む。
//
// アドレスはどれもバイナリの中の仮想アドレス（リンクしたときのアドレス）で返す。PIE のように読み込んだ位置がずれるときの
// 足し引きは、アタッチする側が行う。
package binfo

import (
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

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/gobinary"
)

// ErrNotFound は、関数、行、型などがバイナリのデバッグ情報にないことを表す。
var ErrNotFound = errors.New("binfo: not found")

// Arch は対象のバイナリのアーキテクチャ。
type Arch string

const (
	AMD64 Arch = "amd64"
	ARM64 Arch = "arm64"
)

// Binary は1つのバイナリのデバッグ情報。並行に読んでよい（Open のあとは書き換えない）。
type Binary struct {
	Arch Arch
	// GoVersion は、バイナリをビルドした Go のバージョン（例: go1.26.2）。分からなければ空。
	GoVersion string

	defs      Definitions // 作ったあとは書き換えない
	f         *elf.File
	dw        *dwarf.Data
	frames    frame.FrameDescriptionEntries
	loc2      *loclist.Dwarf2Reader
	loc5      *loclist.Dwarf5Reader
	debugAddr *godwarf.DebugAddrSection
	pcln      *gosym.Table
	pclnMu    sync.Mutex // pcln を並行に引かないための錠（gosym.LineTable は引いた文字列を map に覚えるので、並行に引けない）
	typesBase uint64
	typeMu    sync.Mutex // dw.Type を並行に呼ばないための錠（typeOf）

	funcs   map[string][]*Func       // DWARF の名前から、本体（埋め込まれていない関数）
	inlined map[string][]InlinedSite // 埋め込まれた関数の名前から、呼び出し側に埋め込まれた箇所
	types   map[string]dwarf.Offset
	rtypes  map[uint64]dwarf.Offset // 型の記述子の runtime.types からの位置から、その型の項目
	files   map[string]bool         // 行の表に出てくるファイルの絶対パス
	// descriptors は、型の項目から、型の記述子の runtime.types からの位置。DW_AT_go_runtime_type のないバイナリでだけ作る
	// （descriptors.go）。
	descriptors map[dwarf.Offset]uint64
	// directMarks は、interface の data に値を直接置く型に立つビット、direct はその答え（directiface.go）。
	directMarks []descriptorBit
	direct      directCache
}

// Func は、本体を持つ関数（埋め込まれていない関数）。
type Func struct {
	// Name は DWARF の名前。型引数のある関数では、型引数を shape で書いた名前（例: main.(*queue[go.shape.string]).add）。
	Name string
	// Entry は関数の入口のアドレス、End はその次のアドレス。
	Entry, End uint64

	offset dwarf.Offset
	cu     *unit
}

// InlinedSite は、関数が呼び出し側の本体に埋め込まれた1か所。
type InlinedSite struct {
	// PC は埋め込まれた本体の最初のアドレス。
	PC uint64
	// Caller は埋め込んだ側の本体（入れ子に埋め込まれたときは、いちばん外の本体）。
	Caller *Func
	// Calls は、埋め込んだ側のフレームを内側から順に並べたもの。最初の要素は、この関数を呼んだ関数とその呼び出しの位置で、
	// 最後の要素は Caller のフレーム。入れ子に埋め込まれていなければ1つだけ。
	Calls []InlinedCall

	offset dwarf.Offset
}

// InlinedCall は、埋め込まれた呼び出しのフレーム1つ。Function は呼んだ側の関数の名前、File と Line はその中の呼び出しの
// 位置（File はデバッグ情報のままの絶対パス。分からなければ空と 0）。
type InlinedCall struct {
	Function string
	File     string
	Line     int
}

// unit はコンパイル単位。location list の基準のアドレスを持つ。
type unit struct {
	version  int
	lowPC    uint64
	addrBase uint64
}

// Opener は、呼ばれたときの読み方を返す関数。バイナリを開く側に、外の定義を重ねた、いまの読み方（Kind の CurrentWhole）を
// 渡すのに使う。nil は組み込みの読み方。
type Opener func() Definitions

// Open は、いまの読み方で OpenWith と同じことをする。
func (o Opener) Open(path string) (*Binary, error) {
	if o == nil {
		return Open(path)
	}
	return OpenWith(path, o())
}

// Open は、組み込みの読み方で OpenWith と同じことをする。
func Open(path string) (*Binary, error) { return OpenWith(path, Builtin()) }

// OpenWith は、バイナリを開いて、読み方 defs でデバッグ情報を読む。DWARF のないバイナリ（-ldflags=-w など）はエラーにする。
func OpenWith(path string, defs Definitions) (*Binary, error) {
	f, err := elf.Open(path)
	if err != nil {
		return nil, fmt.Errorf("binfo: open %s: %w", path, err)
	}
	b := &Binary{defs: defs, f: f}
	if err := b.load(path); err != nil {
		f.Close()
		return nil, fmt.Errorf("binfo: %s: %w", path, err)
	}
	return b, nil
}

// Close はバイナリを閉じる。
func (b *Binary) Close() error { return b.f.Close() }

func (b *Binary) load(path string) error {
	arch, err := archOf(b.f.Machine)
	if err != nil {
		return err
	}
	b.Arch = arch
	if info, err := gobinary.ReadInfo(path); err == nil {
		b.GoVersion = info.GoVersion
	}
	if err := b.loadDWARF(); err != nil {
		return err
	}
	if err := b.loadPCLine(); err != nil {
		return err
	}
	ix, err := b.buildIndex()
	if err != nil {
		return err
	}
	b.funcs, b.inlined, b.types, b.rtypes, b.files = ix.funcs, ix.inlined, ix.types, ix.rtypes, ix.files
	if syms, err := b.f.Symbols(); err == nil {
		b.typesBase = symbolValue(syms, "runtime.types")
	}
	if b.typesBase != 0 && len(b.rtypes) == 0 {
		b.readDescriptors()
	}
	b.directMarks = b.directBits()
	return nil
}

// archOf は ELF の machine をアーキテクチャにする。amd64 と arm64 のほかはエラー。
func archOf(m elf.Machine) (Arch, error) {
	switch m {
	case elf.EM_X86_64:
		return AMD64, nil
	case elf.EM_AARCH64:
		return ARM64, nil
	default:
		return "", fmt.Errorf("unsupported machine %s", m)
	}
}

// loadDWARF は DWARF と、変数の場所や呼び出し元をたどるのに使うセクション（.debug_frame、.debug_loc、
// .debug_loclists、.debug_addr）を読む。DWARF のほかのセクションは、ないセクションを飛ばす。
func (b *Binary) loadDWARF() error {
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
	return nil
}

// symbolValue は name の記号の値を返す。同じ名前が複数あれば最後のもの、なければ 0。
func symbolValue(syms []elf.Symbol, name string) uint64 {
	var v uint64
	for _, s := range syms {
		if s.Name == name {
			v = s.Value
		}
	}
	return v
}

// section は ELF のセクションの中身を返す（圧縮された DWARF のセクションは展開する）。ないセクション、読めないセクションは nil。
func (b *Binary) section(name string) []byte {
	data, err := findSection(b.defs.sections, name, func(n string) ([]byte, bool, error) {
		s := b.f.Section(n)
		if s == nil {
			return nil, false, nil
		}
		data, err := s.Data() // 圧縮したセクションは debug/elf が展開する（decodePlain）。
		return data, true, err
	})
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

// unitVersion は、いま読んでいるコンパイル単位の DWARF のバージョンを返す。std の debug/dwarf はバージョンを公開しないので、
// .debug_loclists があれば 5、なければ 4 とみなす（Go は1つのバイナリでバージョンを混ぜない）。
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

// siteStart は、埋め込まれた関数の本体の最初のアドレスを返す。DW_AT_entry_pc があればそれ、なければ範囲のいちばん小さいアドレス。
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
// vendor の下のパッケージの名前が頭の付いた形のバイナリでは、頭を除いた名前が同じ本体を返す（unvendored）。
// 最適化したビルドで、ほかの箇所に埋め込まれた関数の埋め込まれていない本体も含める。本体がないとき（すべて
// 埋め込まれたときを含む）は ErrNotFound を包んだエラーを返す。埋め込まれた箇所は InlinedSites で引く。
func (b *Binary) Funcs(name string) ([]*Func, error) {
	if fs := b.funcs[name]; len(fs) > 0 {
		return fs, nil
	}
	want := StripTypeArgs(name)
	var out []*Func
	for n, fs := range b.funcs {
		if short := unvendored(n); (short != n || strings.Contains(n, "[")) && StripTypeArgs(short) == want {
			out = append(out, fs...)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("function %s: %w", name, ErrNotFound)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Entry < out[j].Entry })
	return out, nil
}

// FuncAt は、アドレス pc を含む関数の本体を返す。どの本体にも入っていなければ false を返す。
func (b *Binary) FuncAt(pc uint64) (*Func, bool) {
	for _, fs := range b.funcs {
		for _, f := range fs {
			if f.Entry <= pc && pc < f.End {
				return f, true
			}
		}
	}
	return nil, false
}

// InlinedSites は、関数が呼び出し側に埋め込まれた箇所をアドレスの順に返す。-N -l のビルドでは、ふつう空になる。
// 型引数のある関数と vendor の下の関数は、Funcs と同じく、型引数と頭を除いた名前で引く。
func (b *Binary) InlinedSites(name string) []InlinedSite {
	if ss := b.inlined[name]; len(ss) > 0 {
		return append([]InlinedSite(nil), ss...)
	}
	want := StripTypeArgs(name)
	var out []InlinedSite
	for n, ss := range b.inlined {
		if StripTypeArgs(unvendored(n)) == want {
			out = append(out, ss...)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PC < out[j].PC })
	return out
}

// unvendored は、関数のシンボルの名前から、vendor の下のパッケージのパスに付く頭（<vendor のある所>/vendor/）を除く。
// Go は、GOPATH の形のビルドで、vendor の下のパッケージのパスをディレクトリのとおりに書く。Kubernetes の v1.24 以前
// （k8s.io/kubernetes/vendor/k8s.io/client-go/...）と etcd の 3.3（github.com/coreos/etcd/cmd/vendor/...）がこの形。
// 標準ライブラリの中の vendor（頭に / のない vendor/golang.org/x/...）は除かない。純粋な関数。
func unvendored(name string) string {
	pkg := name
	if i := strings.IndexAny(name, "(["); i >= 0 {
		pkg = name[:i]
	}
	const dir = "/vendor/"
	if i := strings.LastIndex(pkg, dir); i >= 0 {
		return name[i+len(dir):]
	}
	return name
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

// FileOffset は、仮想アドレスを、バイナリのファイルの中の位置に直す（uprobe は位置で付ける）。
func (b *Binary) FileOffset(addr uint64) (uint64, error) {
	for _, p := range b.f.Progs {
		if p.Type == elf.PT_LOAD && p.Flags&elf.PF_X != 0 && addr >= p.Vaddr && addr < p.Vaddr+p.Memsz {
			return addr - p.Vaddr + p.Off, nil
		}
	}
	return 0, fmt.Errorf("address %#x is not in an executable segment: %w", addr, ErrNotFound)
}

// Frame は、アドレスをソースの関数と行に直したもの。
type Frame struct {
	Function string
	// File はデバッグ情報のままの絶対パス。
	File string
	Line int
}

// PCToFrame はアドレスを関数と行に直す。分からなければ ok が false。並行に呼んでよい。
func (b *Binary) PCToFrame(pc uint64) (Frame, bool) {
	b.pclnMu.Lock()
	file, line, fn := b.pcln.PCToLine(pc)
	b.pclnMu.Unlock()
	if fn == nil {
		return Frame{}, false
	}
	return Frame{Function: fn.Name, File: file, Line: line}, true
}
