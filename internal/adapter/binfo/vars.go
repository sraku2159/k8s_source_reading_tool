package binfo

import (
	"bytes"
	"debug/dwarf"
	"errors"
	"fmt"
	"strings"

	"github.com/go-delve/delve/pkg/dwarf/frame"
	"github.com/go-delve/delve/pkg/dwarf/godwarf"
	"github.com/go-delve/delve/pkg/dwarf/leb128"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// ErrNoLocation は、変数がそのアドレスで場所を持たないこと（最適化で消えた、名前のない戻り値など）を表す。
var ErrNoLocation = errors.New("binfo: the variable has no location here")

// Var は、あるアドレスで見える引数かローカル変数。
type Var struct {
	Name string
	Type dwarf.Type
	// Param は引数（戻り値を含む）なら true。Return は戻り値なら true。
	Param, Return bool
	// MaybeReturn は、デバッグ情報から引数と戻り値を見分けられないとき（Go 1.9 以前の、名前のある変数）に true。
	MaybeReturn bool
	// DeclLine は、ローカル変数を宣言した行。デバッグ情報になければ（Go 1.9 以前）0。
	DeclLine int
	// Unassigned は、観測する箇所ではまだ代入していないこと。Doubt は、代入する前の値かもしれない理由。どちらも Vars は埋めず、
	// 観測する箇所を決める側（ebpf の visible）が埋める。
	Unassigned bool
	Doubt      domain.ValueDoubt
	// Loc はそのアドレスでの場所。LocErr が nil でないときは使わない（場所がないときは ErrNoLocation を包む）。
	Loc    Location
	LocErr error
}

// Location は値の場所。値が1か所にあるときは Pieces が1つで Size は 0。文字列やスライスのように
// レジスタに分けて置かれたときは、Pieces を並べた順につなぐ。
type Location struct {
	Pieces []Piece
}

// Piece は値の一部の場所。InReg なら Reg のレジスタの値そのもの、そうでなければ Reg のレジスタの値に Offset を
// 足したアドレスのメモリ。Reg は DWARF のレジスタの番号（amd64: 0 RAX, 1 RDX, 2 RCX, 3 RBX, 4 RSI, 5 RDI, 6 RBP,
// 7 RSP, 8〜15 R8〜R15。arm64: 0〜30 X0〜X30, 31 SP）。Size はこの部分のバイト数（0 なら値の全部）。
type Piece struct {
	InReg  bool
	Reg    int
	Offset int64
	Size   int
}

// Vars は、関数 f のアドレス pc で見える引数とローカル変数を、宣言の順に返す。スコープの中にあれば、まだ代入していない変数も返す。
func (b *Binary) Vars(f *Func, pc uint64) ([]Var, error) {
	if pc < f.Entry || pc >= f.End {
		return nil, fmt.Errorf("address %#x is outside %s", pc, f.Name)
	}
	r := b.dw.Reader()
	r.Seek(f.offset)
	fn, err := r.Next()
	if err != nil || fn == nil || !fn.Children {
		return nil, err
	}
	var out []Var
	if err := b.collect(r, f, pc, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// Unnumbered は、変数の名前 name から、コンパイラが付けた番号を除いた名前と、番号があったかを返す。Go 1.8 以前は、デバッグ情報に
// 変数のスコープがなく、1つの関数に同じ名前の変数が2つ以上あると、2つ目からの名前の末尾に #番号 を付ける。番号の順は宣言の順とは限らない。
func Unnumbered(name string) (string, bool) {
	name, _, numbered := strings.Cut(name, "#")
	return name, numbered
}

// InlinedVars は、埋め込まれた箇所 s の最初のアドレスで見える、埋め込まれた関数の引数とローカル変数を返す。
// 場所は埋め込んだ側の本体のもの（最適化したビルドなので、場所のない変数が多い）。
func (b *Binary) InlinedVars(s InlinedSite) ([]Var, error) {
	if s.Caller == nil || s.PC < s.Caller.Entry || s.PC >= s.Caller.End {
		return nil, fmt.Errorf("inlined site %#x is outside its caller", s.PC)
	}
	r := b.dw.Reader()
	r.Seek(s.offset)
	e, err := r.Next()
	if err != nil || e == nil || !e.Children {
		return nil, err
	}
	var out []Var
	if err := b.collect(r, s.Caller, s.PC, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// collect は、r の今の位置からの子（同じ階層の項目）を読み、見える変数を out に足す。字句のブロックは、pc を
// 含むときだけ中に入る。
func (b *Binary) collect(r *dwarf.Reader, f *Func, pc uint64, out *[]Var) error {
	for {
		e, err := r.Next()
		if err != nil {
			return err
		}
		if e == nil || e.Tag == 0 {
			return nil
		}
		switch e.Tag {
		case dwarf.TagFormalParameter, dwarf.TagVariable:
			v, ok, err := b.variable(e, f, pc)
			if err != nil {
				return err
			}
			if ok {
				*out = append(*out, v)
			}
		case dwarf.TagLexDwarfBlock:
			if b.blockContains(e, pc) {
				if err := b.collect(r, f, pc, out); err != nil {
					return err
				}
				continue
			}
		}
		if e.Children {
			r.SkipChildren()
		}
	}
}

func (b *Binary) blockContains(e *dwarf.Entry, pc uint64) bool {
	ranges, err := b.dw.Ranges(e)
	if err != nil {
		return false
	}
	for _, rg := range ranges {
		if pc >= rg[0] && pc < rg[1] {
			return true
		}
	}
	return false
}

// unnamedResult は、引数の項目の名前 name が、コンパイラが戻り値に付けた名前か。名前のない戻り値は ~r0、名前が _ の戻り値は
// ~b1 のようになる。Go 1.9 以前は、戻り値に DW_AT_variable_parameter を付けないので、名前で見分ける。名前のある戻り値は、
// Go 1.9 以前の DWARF では引数と見分けられない。
func unnamedResult(name string) bool {
	return strings.HasPrefix(name, "~r") || strings.HasPrefix(name, "~b")
}

func (b *Binary) variable(e *dwarf.Entry, f *Func, pc uint64) (Var, bool, error) {
	// 埋め込まれた関数や、その埋め込まれていない本体の変数は、名前と型を抽象の項目に持つ。
	decl := e
	if origin, ok := e.Val(dwarf.AttrAbstractOrigin).(dwarf.Offset); ok {
		r := b.dw.Reader()
		r.Seek(origin)
		o, err := r.Next()
		if err != nil || o == nil {
			return Var{}, false, fmt.Errorf("abstract origin of a variable in %s: %v", f.Name, err)
		}
		decl = o
	}
	name, _ := decl.Val(dwarf.AttrName).(string)
	off, ok := decl.Val(dwarf.AttrType).(dwarf.Offset)
	if name == "" || !ok {
		return Var{}, false, nil
	}
	v := Var{Name: name, Param: e.Tag == dwarf.TagFormalParameter}
	marked, known := decl.Val(dwarf.AttrVarParam).(bool)
	v.Return = marked || v.Param && unnamedResult(name)
	v.MaybeReturn = v.Param && !known && !v.Return
	if d, ok := decl.Val(dwarf.AttrDeclLine).(int64); ok && !v.Param {
		v.DeclLine = int(d)
	}
	t, err := b.typeOf(off)
	if err != nil {
		return Var{}, false, fmt.Errorf("type of %s in %s: %w", name, f.Name, err)
	}
	v.Type = t
	v.Loc, v.LocErr = b.location(e, f, pc)
	return v, true, nil
}

// location は、変数の項目の DW_AT_location を、アドレス pc での場所に直す。
func (b *Binary) location(e *dwarf.Entry, f *Func, pc uint64) (Location, error) {
	var expr []byte
	switch v := e.Val(dwarf.AttrLocation).(type) {
	case []byte:
		expr = v
	case int64:
		entry, err := b.findLoclist(int(v), f.cu, pc)
		if err != nil {
			return Location{}, err
		}
		if entry == nil {
			return Location{}, ErrNoLocation
		}
		expr = entry
	default:
		return Location{}, ErrNoLocation
	}
	return b.decode(expr, pc)
}

func (b *Binary) findLoclist(off int, cu *unit, pc uint64) ([]byte, error) {
	var da *godwarf.DebugAddr
	if b.debugAddr != nil {
		da = b.debugAddr.GetSubsection(cu.addrBase)
	}
	switch {
	case cu.version >= 5 && b.loc5 != nil:
		e, err := b.loc5.Find(off, 0, cu.lowPC, pc, da)
		if err != nil || e == nil {
			return nil, err
		}
		return e.Instr, nil
	case b.loc2 != nil:
		e, err := b.loc2.Find(off, 0, cu.lowPC, pc, da)
		if err != nil || e == nil {
			return nil, err
		}
		return e.Instr, nil
	}
	return nil, ErrNoLocation
}

// DWARF の式の演算子のうち、Go のコンパイラが変数の場所に出すもの。
const (
	opAddr         = 0x03
	opConsts       = 0x11
	opPlus         = 0x22
	opPlusUconst   = 0x23
	opReg0         = 0x50
	opReg31        = 0x6f
	opBreg0        = 0x70
	opBreg31       = 0x8f
	opRegx         = 0x90
	opFbreg        = 0x91
	opPiece        = 0x93
	opCallFrameCFA = 0x9c
)

// decode は場所の式を Pieces に直す。Go のコンパイラが出す形（レジスタ、フレームの基準からの位置、
// レジスタからの位置、それらを DW_OP_piece でつないだもの）だけを読み、ほかは ErrNoLocation にする。
// フレームの基準は、Go では常に DW_OP_call_frame_cfa なので、pc での CFA に直す。
func (b *Binary) decode(expr []byte, pc uint64) (Location, error) {
	return decodeLocation(expr, func() (int, int64, error) { return b.CFA(pc) })
}

// cfaFunc はフレームの基準（CFA）をレジスタと足す数で返す。decodeLocation は、式がフレームの基準を使うときだけ呼ぶ。
type cfaFunc func() (reg int, off int64, err error)

var (
	// errUnsupportedOp は decodeOp が知らない命令に出会ったこと、errUnsupportedForm は知っている命令が読めない形で
	// 並んでいることを表す。decodeLocation が式を添えた ErrNoLocation に直す。
	errUnsupportedOp   = errors.New("unsupported op")
	errUnsupportedForm = errors.New("unsupported form")
)

// decodeLocation は場所の式 expr を Pieces に直す。読み終えた部分は DW_OP_piece で区切り、最後に区切りのない
// 部分が1つだけ残るのは、値の全体が1か所にある式。
func decodeLocation(expr []byte, cfa cfaFunc) (Location, error) {
	buf := bytes.NewBuffer(expr)
	var loc Location
	var cur *Piece
	for buf.Len() > 0 {
		op, _ := buf.ReadByte()
		if op == opPiece {
			n, _ := leb128.DecodeUnsigned(buf)
			if cur == nil {
				// 場所のない部分（最適化で消えた一部）。値の全体を読めないので、場所がないとする。
				return Location{}, ErrNoLocation
			}
			p := *cur
			p.Size = int(n)
			loc.Pieces = append(loc.Pieces, p)
			cur = nil
			continue
		}
		next, err := decodeOp(op, buf, cur, cfa)
		switch {
		case errors.Is(err, errUnsupportedOp):
			return Location{}, fmt.Errorf("unsupported location expression %x (op %#x): %w", expr, op, ErrNoLocation)
		case errors.Is(err, errUnsupportedForm):
			return Location{}, fmt.Errorf("unsupported location expression %x: %w", expr, ErrNoLocation)
		case err != nil:
			return Location{}, err
		}
		cur = next
	}
	return finishLocation(expr, loc, cur)
}

// decodeOp は、DW_OP_piece 以外の命令 op を1つ読み、組み立て中の部分 cur から次の部分を返す。cur は変えない。
// op の引数は buf から読む。
func decodeOp(op byte, buf *bytes.Buffer, cur *Piece, cfa cfaFunc) (*Piece, error) {
	switch {
	case op >= opReg0 && op <= opReg31:
		return &Piece{InReg: true, Reg: int(op - opReg0)}, nil
	case op == opRegx:
		n, _ := leb128.DecodeUnsigned(buf)
		return &Piece{InReg: true, Reg: int(n)}, nil
	case op >= opBreg0 && op <= opBreg31:
		n, _ := leb128.DecodeSigned(buf)
		return &Piece{Reg: int(op - opBreg0), Offset: n}, nil
	case op == opFbreg || op == opCallFrameCFA:
		var n int64
		if op == opFbreg {
			n, _ = leb128.DecodeSigned(buf)
		}
		reg, off, err := cfa()
		if err != nil {
			return nil, err
		}
		return &Piece{Reg: reg, Offset: off + n}, nil
	case op == opConsts:
		n, _ := leb128.DecodeSigned(buf)
		if buf.Len() == 0 || buf.Next(1)[0] != opPlus {
			return nil, errUnsupportedForm
		}
		return addOffset(cur, n)
	case op == opPlusUconst:
		n, _ := leb128.DecodeUnsigned(buf)
		return addOffset(cur, int64(n))
	default:
		return nil, errUnsupportedOp
	}
}

// addOffset は、メモリにある部分 cur の位置を n だけずらした部分を返す。レジスタにある部分や、まだ部分がないときは
// 足せない。
func addOffset(cur *Piece, n int64) (*Piece, error) {
	if cur == nil || cur.InReg {
		return nil, errUnsupportedForm
	}
	p := *cur
	p.Offset += n
	return &p, nil
}

// finishLocation は、最後に区切りのない部分 cur が残っていればそれを足して、場所を仕上げる。区切った部分と
// 区切りのない部分が混ざる式や、部分が1つもない式は読まない。
func finishLocation(expr []byte, loc Location, cur *Piece) (Location, error) {
	if cur != nil {
		if len(loc.Pieces) > 0 {
			return Location{}, fmt.Errorf("location expression %x mixes pieces: %w", expr, ErrNoLocation)
		}
		loc.Pieces = append(loc.Pieces, *cur)
	}
	if len(loc.Pieces) == 0 {
		return Location{}, ErrNoLocation
	}
	return loc, nil
}

// CFA は、アドレス pc でのフレームの基準（CFA）を、レジスタの値と足す数で返す（CFA = reg の値 + off）。
// 呼び出し側のフレームの情報（.debug_frame）から引く。関数の入口では CFA は呼び出しの直後のスタックポインタ。
func (b *Binary) CFA(pc uint64) (reg int, off int64, err error) {
	if b.frames == nil {
		return 0, 0, fmt.Errorf("no .debug_frame: %w", ErrNoLocation)
	}
	fde, err := b.frames.FDEForPC(pc)
	if err != nil {
		return 0, 0, fmt.Errorf("frame of %#x: %w", pc, ErrNoLocation)
	}
	ctx, err := fde.EstablishFrame(pc)
	if err != nil {
		return 0, 0, fmt.Errorf("frame of %#x: %v: %w", pc, err, ErrNoLocation)
	}
	if ctx.CFA.Rule != frame.RuleCFA {
		return 0, 0, fmt.Errorf("frame of %#x: unsupported CFA rule %v: %w", pc, ctx.CFA.Rule, ErrNoLocation)
	}
	return int(ctx.CFA.Reg), ctx.CFA.Offset, nil
}
