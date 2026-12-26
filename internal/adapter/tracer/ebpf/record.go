//go:build linux

package ebpf

import (
	"slices"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/binfo"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/sourcepath"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/uprobe"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 記録をイベントに直す、引数だけで決まる関数。どれも受け取ったスライスを書き換えない。

// frameResolver はアドレスを関数と行に直す（*binfo.Binary が満たす）。分からなければ ok が false。
type frameResolver interface {
	PCToFrame(pc uint64) (binfo.Frame, bool)
}

// stack は記録のスタックを関数とソースの位置に直す。bias は実行時のアドレスからバイナリのアドレスを引く差、tree は
// ソースのパスとリポジトリからの相対パスの対応。
func stack(rec uprobe.Record, st site, bias uint64, tree sourcepath.Tree, r frameResolver) []domain.Frame {
	frames := resolveFrames(stackPCs(rec, st.pushAt), bias, tree, r)
	return withInlinedCalls(withProbeFrame(frames, st.probe), st.inlined, tree)
}

// stackPCs は、記録のスタックのアドレスを観測したアドレスから順に返す。入口と戻りでは、フレームポインタをたどった
// スタックに呼び出し元が抜けるので、スタックポインタから読んだ戻りアドレスを2番目のフレームに足す。ただし、カーネルがもう
// 戻りアドレスを2番目のフレームに入れたなら（pushAt で、2番目のフレームが同じアドレス）足さない（入口で、同じ呼び出しの行から直接の再帰を
// しているときは、修正のないカーネルでも同じアドレスが並ぶのでフレームが1つ少なく見える）。
func stackPCs(rec uprobe.Record, pushAt bool) []uint64 {
	pcs := rec.Stack
	if len(pcs) == 0 {
		pcs = []uint64{rec.IP}
	}
	if rec.RetAddr == 0 || (pushAt && len(pcs) > 1 && pcs[1] == rec.RetAddr) {
		return pcs
	}
	return slices.Concat(pcs[:1], []uint64{rec.RetAddr}, pcs[1:])
}

// resolveFrames は実行時のアドレスを関数と行に直す。2番目のフレームからは戻りアドレス（呼び出しの次の命令）なので、1つ前のアドレスで
// 呼び出しの命令の行にする。分からないアドレスは空のフレームにする。
func resolveFrames(pcs []uint64, bias uint64, tree sourcepath.Tree, r frameResolver) []domain.Frame {
	frames := make([]domain.Frame, 0, len(pcs))
	for i, pc := range pcs {
		addr := pc - bias
		if i > 0 {
			addr--
		}
		fr, _ := r.PCToFrame(addr)
		frames = append(frames, domain.Frame{Function: fr.Function, File: tree.Rel(fr.File), Line: fr.Line})
	}
	return frames
}

// withProbeFrame は、先頭のフレームを観測した関数で表した新しい並びを返す。行の観測では、定義の File と Line で表す
// （port.TraceSession.Events）。frames は空でない。
func withProbeFrame(frames []domain.Frame, p domain.Probe) []domain.Frame {
	out := slices.Clone(frames)
	out[0].Function = p.Function
	if p.Point() == domain.ProbeLine {
		out[0].File, out[0].Line = p.File, p.Line
	}
	return out
}

// withInlinedCalls は、埋め込まれた箇所に付けた観測のとき、埋め込んだ側のフレーム（入れ子なら内側から順に）を2番目のフレーム
// から足した新しい並びを返す。アドレスは呼び出し側の本体にあるので、その先はいちばん外の本体の呼び出し元。
func withInlinedCalls(frames []domain.Frame, in *binfo.InlinedSite, tree sourcepath.Tree) []domain.Frame {
	if in == nil {
		return frames
	}
	calls := make([]domain.Frame, len(in.Calls))
	for i, c := range in.Calls {
		calls[i] = domain.Frame{Function: c.Function, File: tree.Rel(c.File), Line: c.Line}
	}
	return slices.Concat(frames[:1], calls, frames[1:])
}

// extractedByName は、取り出した値を定義の名前に結ぶ。取り出す式がなければ nil。
func extractedByName(extract []domain.Extraction, values []string) map[string]string {
	if len(extract) == 0 {
		return nil
	}
	out := make(map[string]string, len(extract))
	for i, x := range extract {
		out[x.Name] = values[i]
	}
	return out
}
