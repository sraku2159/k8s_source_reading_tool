//go:build linux

package ebpf

import (
	"errors"
	"fmt"
	"slices"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/binfo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/expr"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/uprobe"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// plan は、観測する箇所 p を置くアドレスと、アドレスごとの読む手順を決める。どこに付けるか（targets）を決めてから、
// 付ける箇所ごとに読む手順を組む。
func (s *session) plan(p domain.Probe) ([]planned, error) {
	if err := p.ValidatePoint(); err != nil {
		return nil, fmt.Errorf("ebpf: probe %q: %w", p.ID, err)
	}
	if err := p.ValidateExprs(); err != nil {
		return nil, domain.WithRejectCause(fmt.Errorf("ebpf: probe %q: %w", p.ID, err), domain.RejectBadExpression)
	}
	ts, err := s.targets(p)
	if err != nil {
		return nil, err
	}
	exprs := extractExprs(p)
	var opts []expr.ValuesOption
	if p.Detail == domain.DetailFull {
		// 詳しく記録する関数の観測は、ポインタの先をディープコピーする（#598、0009 の「追記: 詳しく記録する関数の値」）。
		opts = append(opts, expr.Deep())
	}
	out := make([]planned, 0, len(ts))
	for _, t := range ts {
		prog, err := expr.CompileWithValues(s.bin, t.vars, p.Condition, exprs, opts...)
		if err != nil {
			err = fmt.Errorf("ebpf: probe %q: %w", p.ID, err)
			if t.inlined != nil {
				err = fmt.Errorf("%w (inlined in %s at %#x)", err, t.inlined.Caller.Name, t.inlined.PC)
			}
			if errors.Is(err, domain.ErrInvalidArgument) {
				err = domain.WithRejectCause(err, domain.RejectBadExpression)
			}
			return nil, err
		}
		out = append(out, planned{addr: t.addr, flags: t.flags, site: site{probe: p, prog: prog, pushAt: t.pushAt, inlined: t.inlined}})
	}
	return out, nil
}

// planAll は、probes のうち対象のコンポーネントの定義を付けるアドレスと読む手順を決める。決められない定義と、置ける数を超える定義は、
// 理由と一緒に外す。
func (s *session) planAll(probes []domain.Probe) (plan []planned, rejected []domain.RejectedProbe) {
	used := usage{perAddr: map[uint64]int{}}
	for _, p := range probes {
		if p.Component != s.process.Component {
			continue
		}
		ps, err := s.plan(p)
		if err == nil {
			err = used.add(p.ID, ps)
		}
		if err != nil {
			rejected = append(rejected, domain.NewRejectedProbe(p.ID, err))
			continue
		}
		plan = append(plan, ps...)
	}
	return plan, rejected
}

// usage は、置くと決めた観測の数。
type usage struct {
	total   int
	perAddr map[uint64]int
}

// add は、定義 id の観測 ps の分を足す。合計が uprobe.MaxProbes を、1つのアドレスで uprobe.MaxPerAddress を超えるなら、何も足さずに
// エラーを返す。
func (u *usage) add(id domain.ProbeID, ps []planned) error {
	if u.total+len(ps) > uprobe.MaxProbes {
		err := fmt.Errorf("ebpf: probe %q: needs %d places, but %d of the %d places in one process are used: %w",
			id, len(ps), u.total, uprobe.MaxProbes, domain.ErrInvalidArgument)
		return domain.WithRejectCause(err, domain.RejectTooManyProbes)
	}
	added := map[uint64]int{}
	for _, x := range ps {
		if added[x.addr]++; u.perAddr[x.addr]+added[x.addr] > uprobe.MaxPerAddress {
			err := fmt.Errorf("ebpf: probe %q: more than %d probes at %#x: %w", id, uprobe.MaxPerAddress, x.addr, domain.ErrInvalidArgument)
			return domain.WithRejectCause(err, domain.RejectTooManyProbes)
		}
	}
	for addr, n := range added {
		u.perAddr[addr] += n
	}
	u.total += len(ps)
	return nil
}

// target は、1つの観測を付ける1つのアドレスと、そこで読める変数。
type target struct {
	addr    uint64
	flags   uint32
	vars    []binfo.Var
	pushAt  bool
	inlined *binfo.InlinedSite
}

// targets は、観測の種類ごとに、p を付けるアドレスとそこで読める変数を決める。
func (s *session) targets(p domain.Probe) ([]target, error) {
	var inlined []binfo.InlinedSite
	if p.Point() == domain.ProbeEntry {
		// 埋め込まれた関数は本体の入口を通らないので、呼び出し側に埋め込まれた箇所にも付ける（0007）。
		inlined = s.bin.InlinedSites(p.Function)
	}
	fs, err := s.bin.Funcs(p.Function)
	if err != nil && (!errors.Is(err, binfo.ErrNotFound) || len(inlined) == 0) {
		return nil, s.lookupError(p, err)
	}
	switch p.Point() {
	case domain.ProbeLine:
		return s.lineTargets(p, fs)
	case domain.ProbeReturn:
		return s.returnTargets(p, fs)
	default:
		return s.entryTargets(p, fs, inlined)
	}
}

// lineTargets は、行の観測を、関数（型引数のある関数では形の関数も）の中のその行のアドレスに付ける。
func (s *session) lineTargets(p domain.Probe, fs []*binfo.Func) ([]target, error) {
	file, err := s.resolveFile(p)
	if err != nil {
		return nil, err
	}
	// 型引数のある関数は、本体のコードが形（shape）ごとの関数にあり、型ごとの関数はそれを呼ぶだけ。
	if shape, ok := shapeName(p.Function); ok {
		if sf, err := s.bin.Funcs(shape); err == nil {
			fs = append(fs[:len(fs):len(fs)], sf...)
		}
	}
	var out []target
	for _, f := range fs {
		addr, err := s.bin.LineAddr(f, file, p.Line)
		if errors.Is(err, binfo.ErrNotFound) {
			continue
		}
		if err == nil {
			// 中断した goroutine がやり直しても2回発火しないアドレスに付ける。
			addr, err = s.bin.OnceAddr(f, addr)
		}
		if err != nil {
			return nil, fmt.Errorf("ebpf: probe %q: %w", p.ID, err)
		}
		t, err := s.funcTarget(p, f, addr, p.Line, 0)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	if len(out) == 0 {
		err := fmt.Errorf("ebpf: probe %q: %s:%d has no code in %s: %w", p.ID, p.File, p.Line, p.Function, domain.ErrInvalidArgument)
		return nil, domain.WithRejectCause(err, domain.RejectLineMissing)
	}
	return out, nil
}

// returnTargets は、戻りの観測を、関数の RET のアドレスごとに付ける。
func (s *session) returnTargets(p domain.Probe, fs []*binfo.Func) ([]target, error) {
	var out []target
	for _, f := range fs {
		rets, err := s.bin.Rets(f)
		if err != nil {
			return nil, fmt.Errorf("ebpf: probe %q: returns of %s: %w", p.ID, f.Name, err)
		}
		for _, r := range rets {
			t, err := s.funcTarget(p, f, r, 0, uprobe.FlagReturnAddress)
			if err != nil {
				return nil, err
			}
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("ebpf: probe %q: %s has no return: %w", p.ID, p.Function, domain.ErrInvalidArgument)
	}
	return out, nil
}

// entryTargets は、入口の観測を、関数の入口（スタックの確かめの次）と、呼び出し側に埋め込まれた箇所に付ける。
// 入口で読むのは引数だけにする（entryVars）。
func (s *session) entryTargets(p domain.Probe, fs []*binfo.Func, inlined []binfo.InlinedSite) ([]target, error) {
	var out []target
	for _, f := range fs {
		// スタックを伸ばした呼び出しで2回発火しないよう、スタックの確かめの次に付ける。
		addr, err := s.bin.EntryAfterStackCheck(f)
		if err != nil {
			return nil, fmt.Errorf("ebpf: probe %q: entry of %s: %w", p.ID, f.Name, err)
		}
		t, err := s.funcTarget(p, f, addr, 0, uprobe.FlagReturnAddress)
		if err != nil {
			return nil, err
		}
		t.vars = entryVars(t.vars)
		t.pushAt = s.bin.PushesFramePointer(f, addr)
		out = append(out, t)
	}
	for i := range inlined {
		in := &inlined[i]
		vars, err := s.bin.InlinedVars(*in)
		if err != nil {
			return nil, fmt.Errorf("ebpf: probe %q: variables of %s inlined at %#x: %w", p.ID, p.Function, in.PC, err)
		}
		addr, err := s.bin.OnceAddr(in.Caller, in.PC)
		if err != nil {
			return nil, fmt.Errorf("ebpf: probe %q: %s inlined at %#x: %w", p.ID, p.Function, in.PC, err)
		}
		// 呼び出しの命令はないので、戻りアドレスは読まない（スタックの2番目のフレームは呼び出し側のフレームを足す）。
		out = append(out, target{addr: addr, vars: entryVars(vars), inlined: in})
	}
	return out, nil
}

// funcTarget は、関数 f のアドレス addr（行の観測では line 行）に付ける箇所を、そこで読める変数とともに返す。
func (s *session) funcTarget(p domain.Probe, f *binfo.Func, addr uint64, line int, flags uint32) (target, error) {
	vars, err := s.bin.Vars(f, addr)
	if err != nil {
		return target{}, fmt.Errorf("ebpf: probe %q: variables of %s at %#x: %w", p.ID, f.Name, addr, err)
	}
	at := s.momentOf(p, addr, line)
	literal := isLiteral(f.Name)
	var src *declarations
	if needsSource(vars, at, literal) {
		src = declarationsOf(s.bin, f)
	}
	vars = settled(vars, at, src, literal)
	if p.Point() == domain.ProbeLine {
		// まだ代入していない変数を読む式は、定義のエラーとして断る。戻りでは、RET ごとに読める変数が違うので断らない
		// （途中の return でだけ値のない変数を読む定義も、そのまま観測する）。
		vars = slices.DeleteFunc(vars, func(v binfo.Var) bool { return v.Unassigned })
	}
	return target{addr: addr, flags: flags, vars: vars}, nil
}

// momentOf は、アドレス addr の観測で、関数のどこまで実行し終えているか。line は行の観測の行。
func (s *session) momentOf(p domain.Probe, addr uint64, line int) moment {
	if p.Point() == domain.ProbeReturn {
		at, _ := s.bin.PCToFrame(addr)
		return moment{line: at.Line, done: true}
	}
	return moment{line: line}
}

// entryVars は、vars から関数の入口で読む変数だけ、つまり引数（名前のある戻り値を除く）を残した新しいスライスを
// 返す。vars は書き換えない。入口ではローカル変数にも名前のある戻り値にもまだ値が入っていない。DWARF の場所は
// 関数の全体で有効と書かれていることが多いので、場所が読めても、そこにはスタックに残った前の呼び出しの値がある
// （#597、docs/decisions/0009-ebpf-frame-values.md の「追記: 関数の入口のローカル変数」）。
func entryVars(vars []binfo.Var) []binfo.Var {
	out := make([]binfo.Var, 0, len(vars))
	for _, v := range vars {
		if v.Param && !v.Return {
			out = append(out, v)
		}
	}
	return out
}

// extractExprs は、観測で取り出す式を定義の順に返す。
func extractExprs(p domain.Probe) []string {
	out := make([]string, len(p.Extract))
	for i, x := range p.Extract {
		out[i] = x.Expr
	}
	return out
}
