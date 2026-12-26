package binfo

import (
	"debug/dwarf"
	"fmt"
	"sort"
)

// index は、DWARF から作る表。Open で1回だけ作り、そのあとは書き換えない。
type index struct {
	funcs   map[string][]*Func       // DWARF の名前から、本体（埋め込まれていない関数）
	inlined map[string][]InlinedSite // 埋め込まれた関数の名前から、呼び出し側に埋め込まれた箇所
	types   map[string]dwarf.Offset
	rtypes  map[uint64]dwarf.Offset // 型の記述子の runtime.types からの位置から、その型の項目
	files   map[string]bool         // 行の表に出てくるファイルの絶対パス
}

// buildIndex は DWARF を1回だけ読み、関数、埋め込まれた関数のアドレス、名前のある型、ファイルを表にする。b は
// 読むだけで書き換えない。
func (b *Binary) buildIndex() (index, error) {
	w := &indexWalk{
		b: b,
		ix: index{
			funcs: map[string][]*Func{}, inlined: map[string][]InlinedSite{},
			types: map[string]dwarf.Offset{}, rtypes: map[uint64]dwarf.Offset{}, files: map[string]bool{},
		},
		abstract: map[dwarf.Offset]string{},
	}
	r := b.dw.Reader()
	for {
		e, err := r.Next()
		if err != nil {
			return index{}, fmt.Errorf("read DWARF: %w", err)
		}
		if e == nil {
			break
		}
		w.entry(e)
	}
	return w.finish(), nil
}

// indexWalk は、buildIndex が DWARF の項目を順に読む間の状態。
type indexWalk struct {
	b  *Binary
	ix index

	// 読んでいる場所: いまのコンパイル単位、その行の表のファイル、いま中にいる本体、ツリーの階層。
	cu    *unit
	files []*dwarf.LineFile
	cur   *Func
	depth int
	// open は、いま中にいる埋め込まれた呼び出しの項目（外から順）。
	open []openCall

	// 抽象の項目はほかのコンパイル単位にあることもあるので、名前は読み終えてから引く（finish）。
	abstract  map[dwarf.Offset]string
	outOfLine []pendingFunc
	sites     []pendingSite
}

// openCall は、中にいる埋め込まれた呼び出しの項目。depth はその項目自身の階層。
type openCall struct {
	origin dwarf.Offset
	call   InlinedCall
	depth  int
}

// pendingFunc は、名前を抽象の項目から引く本体。
type pendingFunc struct {
	origin dwarf.Offset
	f      *Func
}

// pendingSite は、名前を抽象の項目から引く、埋め込まれた箇所。
type pendingSite struct {
	origin dwarf.Offset
	site   InlinedSite
	// parents は、呼んだ側の関数の抽象の項目（Calls と同じ順）。いちばん外の本体のフレームは 0。
	parents []dwarf.Offset
}

// entry は項目を1つ読む。
func (w *indexWalk) entry(e *dwarf.Entry) {
	if e.Tag == 0 {
		w.depth--
		return
	}
	for len(w.open) > 0 && w.open[len(w.open)-1].depth >= w.depth {
		w.open = w.open[:len(w.open)-1]
	}
	switch e.Tag {
	case dwarf.TagCompileUnit:
		w.compileUnit(e)
		return
	case dwarf.TagSubprogram:
		w.subprogram(e)
	case dwarf.TagInlinedSubroutine:
		w.inlinedSubroutine(e)
	case dwarf.TagStructType, dwarf.TagPointerType, dwarf.TagTypedef, dwarf.TagBaseType, dwarf.TagInterfaceType:
		if name, ok := e.Val(dwarf.AttrName).(string); ok && w.depth == 1 {
			if _, dup := w.ix.types[name]; !dup || e.Tag != dwarf.TagTypedef {
				w.ix.types[name] = e.Offset
			}
		}
	}
	if w.depth == 1 {
		if off, ok := runtimeTypeOffset(e); ok {
			if _, dup := w.ix.rtypes[off]; !dup {
				w.ix.rtypes[off] = e.Offset
			}
		}
	}
	if e.Children {
		w.depth++
	}
}

// compileUnit は、コンパイル単位の項目で読む場所を初めに戻し、行の表のファイルを覚える。
func (w *indexWalk) compileUnit(e *dwarf.Entry) {
	cu := &unit{version: w.b.unitVersion()}
	if v, ok := e.Val(dwarf.AttrLowpc).(uint64); ok {
		cu.lowPC = v
	}
	if v, ok := e.Val(dwarf.AttrAddrBase).(int64); ok {
		cu.addrBase = uint64(v)
	}
	w.cu, w.cur, w.open, w.files = cu, nil, nil, nil
	if lr, err := w.b.dw.LineReader(e); err == nil && lr != nil {
		w.files = lr.Files()
		for _, file := range w.files {
			if file != nil {
				w.ix.files[file.Name] = true
			}
		}
	}
	if e.Children {
		w.depth = 1
	}
}

// subprogram は関数の項目を読む。抽象の項目は名前だけを覚え、本体は表に入れて、その中にいることにする。
func (w *indexWalk) subprogram(e *dwarf.Entry) {
	name, _ := e.Val(dwarf.AttrName).(string)
	if _, isAbstract := e.Val(dwarf.AttrInline).(int64); isAbstract {
		w.abstract[e.Offset] = name
		return
	}
	w.cur, w.open = nil, nil
	low, ok := e.Val(dwarf.AttrLowpc).(uint64)
	if !ok {
		return
	}
	f := &Func{Name: name, Entry: low, End: highPC(e, low), offset: e.Offset, cu: w.cu}
	if name != "" {
		w.ix.funcs[name] = append(w.ix.funcs[name], f)
		w.cur = f
		return
	}
	// ほかの箇所に埋め込まれた関数の、埋め込まれていない本体。名前は抽象の項目にある（最適化したビルド）。
	if origin, ok := e.Val(dwarf.AttrAbstractOrigin).(dwarf.Offset); ok {
		w.outOfLine = append(w.outOfLine, pendingFunc{origin, f})
		w.cur = f
	}
}

// inlinedSubroutine は、いまの本体に埋め込まれた呼び出しの項目を読む。
func (w *indexWalk) inlinedSubroutine(e *dwarf.Entry) {
	origin, ok := e.Val(dwarf.AttrAbstractOrigin).(dwarf.Offset)
	if !ok || w.cur == nil {
		return
	}
	var call InlinedCall
	if i, ok := e.Val(dwarf.AttrCallFile).(int64); ok && i >= 0 && int(i) < len(w.files) && w.files[i] != nil {
		call.File = w.files[i].Name
	}
	if l, ok := e.Val(dwarf.AttrCallLine).(int64); ok {
		call.Line = int(l)
	}
	if pc, ok := w.b.siteStart(e); ok {
		w.sites = append(w.sites, w.pendingSite(e, origin, pc, call))
	}
	if e.Children {
		w.open = append(w.open, openCall{origin: origin, call: call, depth: w.depth})
	}
}

// pendingSite は、埋め込まれた箇所を、呼んだ側のフレームを内側から並べて作る。この呼び出しの位置は直接の親の中、
// 親の呼び出しの位置はその親の中。
func (w *indexWalk) pendingSite(e *dwarf.Entry, origin dwarf.Offset, pc uint64, call InlinedCall) pendingSite {
	ps := pendingSite{origin: origin, site: InlinedSite{PC: pc, Caller: w.cur, offset: e.Offset}}
	c := call
	for i := len(w.open) - 1; i >= 0; i-- {
		ps.site.Calls = append(ps.site.Calls, c)
		ps.parents = append(ps.parents, w.open[i].origin)
		c = w.open[i].call
	}
	ps.site.Calls = append(ps.site.Calls, c)
	ps.parents = append(ps.parents, 0)
	return ps
}

// finish は、読み終えてから抽象の項目の名前を引き、表をアドレスの順に並べて返す。
func (w *indexWalk) finish() index {
	for _, p := range w.outOfLine {
		if name := w.abstract[p.origin]; name != "" {
			p.f.Name = name
			w.ix.funcs[name] = append(w.ix.funcs[name], p.f)
		}
	}
	for _, p := range w.sites {
		name := w.abstract[p.origin]
		if name == "" {
			continue
		}
		for i, parent := range p.parents {
			if parent == 0 {
				p.site.Calls[i].Function = p.site.Caller.Name
			} else {
				p.site.Calls[i].Function = w.abstract[parent]
			}
		}
		w.ix.inlined[name] = append(w.ix.inlined[name], p.site)
	}
	for _, ss := range w.ix.inlined {
		sort.Slice(ss, func(i, j int) bool { return ss[i].PC < ss[j].PC })
	}
	for _, fs := range w.ix.funcs {
		sort.Slice(fs, func(i, j int) bool { return fs[i].Entry < fs[j].Entry })
	}
	return w.ix
}
