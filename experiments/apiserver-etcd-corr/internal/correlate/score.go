package correlate

import (
	"strconv"
)

// Write は送信した書き込み1つの正解。send が、REST の応答（binding は直後の GET）から記録した値で、
// 関連付けの規則の入力（tracepoint で読んだ値）とは別の観測である。
type Write struct {
	Round int    `json:"round"`
	Kind  string `json:"kind"`
	Name  string `json:"name"`
	Key   string `json:"key"`
	RV    string `json:"rv"`
}

// Row は書き込みの種類ごとの採点。
type Row struct {
	Kind string
	N    int
	// apiserver の書き込みのステップが、正解のキーと revision で1つだけ見つかった数
	ASFound int
	// 書き込み → etcd の受信、書き込み → etcd の保存、etcd の watch の通知 → apiserver の受信の関連付けが
	// 正しい相手1つにだけつながった数、つながらなかった数、正しくない相手か2つ以上の相手につながった数
	Recv, Save, Watch          int
	RecvNone, SaveNone, WNone  int
	RecvWrong, SaveWrong, WBad int
}

func (r Row) cells() []string {
	f := func(ok, none, bad int) string {
		return strconv.Itoa(ok) + "/" + strconv.Itoa(none) + "/" + strconv.Itoa(bad)
	}
	return []string{r.Kind, strconv.Itoa(r.N), strconv.Itoa(r.ASFound), f(r.Recv, r.RecvNone, r.RecvWrong),
		f(r.Save, r.SaveNone, r.SaveWrong), f(r.Watch, r.WNone, r.WBad)}
}

// Header は Rows の表の見出し。つながった/つながらなかった/正しくない（または2つ以上）の順。
var Header = []string{"kind", "N", "apiserver step", "write->etcd recv", "write->etcd save", "etcd watch->apiserver recv"}

// Score は送信した書き込みごとに、関連付けがつながったかを採点する。
// 正しさの判定には、相手のステップが etcd の側で読んだキー（と保存の revision）が正解と一致することを使う。
func Score(writes []Write, steps []Step, links []Link) []Row {
	byID := map[string]Step{}
	for _, s := range steps {
		byID[s.ID] = s
	}
	out := map[string][]Link{}
	for _, l := range links {
		out[l.From] = append(out[l.From], l)
	}
	rows := map[string]*Row{}
	var order []string
	for _, w := range writes {
		r := rows[w.Kind]
		if r == nil {
			r = &Row{Kind: w.Kind}
			rows[w.Kind] = r
			order = append(order, w.Kind)
		}
		r.N++
		rv, _ := strconv.ParseInt(w.RV, 10, 64)
		var as []Step
		for _, s := range steps {
			if s.Kind == ASWrite && s.Key == w.Key && s.Rev == rv && s.Succeeded {
				as = append(as, s)
			}
		}
		if len(as) != 1 {
			r.RecvNone++
			r.SaveNone++
			r.WNone++
			continue
		}
		r.ASFound++
		var recv, save []Step
		for _, l := range out[as[0].ID] {
			switch t := byID[l.To]; t.Kind {
			case EtcdRecv:
				recv = append(recv, t)
			case EtcdSave:
				save = append(save, t)
			}
		}
		judge := func(ts []Step, ok, none, bad *int, check func(Step) bool) {
			switch {
			case len(ts) == 0:
				*none++
			case len(ts) == 1 && check(ts[0]):
				*ok++
			default:
				*bad++
			}
		}
		judge(recv, &r.Recv, &r.RecvNone, &r.RecvWrong, func(s Step) bool { return s.Key == w.Key })
		judge(save, &r.Save, &r.SaveNone, &r.SaveWrong, func(s Step) bool { return s.Key == w.Key && s.Rev == rv })
		// watch: etcd の watch の通知のうち、正解のキーと revision を持つものから、apiserver の受信へのつながり
		var recvs []Step
		for _, s := range steps {
			if s.Kind != EtcdWatch || s.Key != w.Key || s.Rev != rv {
				continue
			}
			for _, l := range out[s.ID] {
				if t := byID[l.To]; t.Kind == ASWatchRecv {
					recvs = append(recvs, t)
				}
			}
		}
		judge(recvs, &r.Watch, &r.WNone, &r.WBad, func(s Step) bool { return s.Key == w.Key && s.Rev == rv })
	}
	var res []Row
	for _, k := range order {
		res = append(res, *rows[k])
	}
	return res
}

// Cells は表の1行を返す。
func Cells(r Row) []string { return r.cells() }
