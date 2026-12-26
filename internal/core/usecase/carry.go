package usecase

import "github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"

// probeRole は、観測する箇所のイベントを、記録でどう扱うか。
type probeRole struct {
	// kind はステップの種類（domain.Probe.StepKind）。
	kind string
	// carryTo が空でなければ、ステップにせず、取り出した値をこの観測する箇所のイベントに渡す（domain.Probe.CarryTo）。
	carryTo domain.ProbeID
}

func roleOf(p domain.Probe) probeRole { return probeRole{kind: p.StepKind, carryTo: p.CarryTo} }

// carryRef は、値を渡す相手。goroutine の ID はプロセスが変わると同じ番号をまた使うので、アタッチしたセッション（1つのプロセス）
// ごとに分ける。
type carryRef struct {
	session   *boundSession
	goroutine domain.GoroutineID
	to        domain.ProbeID
}

// carriedValues は、domain.Probe.CarryTo の定義が取り出した値のうち、まだ渡していないもの。同じ goroutine のイベントは起きた順に
// 届くので、相手ごとに最後の値だけを持つ。相手のイベントが来なかった値は、記録が終わるまで残る。ゼロ値で使える。1つの
// goroutine（記録の書き手）だけが使う。
type carriedValues struct {
	pending map[carryRef]map[string]string
}

// hold は、セッション s のイベント e が取り出した値を、同じ goroutine の to の次のイベントのために覚える。
func (c *carriedValues) hold(s *boundSession, e domain.Event, to domain.ProbeID) {
	if c.pending == nil {
		c.pending = map[carryRef]map[string]string{}
	}
	c.pending[carryRef{s, e.Goroutine, to}] = e.Extracted
}

// give は、セッション s のイベント e のために覚えた値を足した e を返し、その値を忘れる。
func (c *carriedValues) give(s *boundSession, e domain.Event) domain.Event {
	ref := carryRef{s, e.Goroutine, e.Probe}
	values := c.pending[ref]
	delete(c.pending, ref)
	return e.Carried(values)
}
