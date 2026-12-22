package domain

// UnplacedReason は、観測する箇所の定義を参照先のソースに置けなかったか、追跡の方式が断った理由（#786）。バージョンによっては、関数や
// 処理そのものがない（消えた、名前が変わった、書き直された）。そのときは近い行や別の関数に付けず、理由と一緒に
// 置けなかったことを知らせる。
type UnplacedReason string

const (
	// UnplacedFileMissing は、定義のファイルが参照先にないこと。
	UnplacedFileMissing UnplacedReason = "file-missing"
	// UnplacedFunctionMissing は、定義の関数が参照先のソースにないこと。
	UnplacedFunctionMissing UnplacedReason = "function-missing"
	// UnplacedLineNotFound は、関数はあるが、行を探す手がかりを満たす行が関数の本体にないこと。
	UnplacedLineNotFound UnplacedReason = "line-not-found"
	// UnplacedLineAmbiguous は、行を探す手がかりを満たす行が関数の本体に2つ以上あること。どれか1つを推測しない。
	// UnplacedProbe.Lines に候補の行を持つ。
	UnplacedLineAmbiguous UnplacedReason = "line-ambiguous"
	// UnplacedVariableMissing は、条件か取り出す式が読む変数が、その位置で見えないこと（引数の名前が変わったなど）。
	// UnplacedProbe.Variables に見えない変数の名前を持つ。
	UnplacedVariableMissing UnplacedReason = "variable-missing"
	// UnplacedUncommittedChanges は、作業ツリーにコミットしていない変更があり、ビルドした行とコミットの行がずれうるので、
	// 行を探さなかったこと。
	UnplacedUncommittedChanges UnplacedReason = "uncommitted-changes"
	// UnplacedSourceUnreadable は、参照先のソースを読めなかったこと（読み直せば置けることがある）。
	UnplacedSourceUnreadable UnplacedReason = "source-unreadable"
	// UnplacedRejected は、追跡の方式が定義を観測できないと断ったこと（RejectedProbe）。式の誤りなど、ソースだけを見て
	// 決める ProbeCatalog では分からないもの。UnplacedProbe.Detail に追跡の方式の理由を持つ。
	UnplacedRejected UnplacedReason = "rejected"
)

// Known は、r がこのパッケージの決めた理由か。
func (r UnplacedReason) Known() bool {
	switch r {
	case UnplacedFileMissing, UnplacedFunctionMissing, UnplacedLineNotFound, UnplacedLineAmbiguous,
		UnplacedVariableMissing, UnplacedUncommittedChanges, UnplacedSourceUnreadable, UnplacedRejected:
		return true
	}
	return false
}

// UnplacedProbe は、参照先のソースに置けなかった観測する箇所の定義と、その理由。条件が読む runtime.curg の項目が、ビルドした
// バイナリにないので使わない定義（FitProbes）も UnplacedVariableMissing として、追跡の方式が断った定義も UnplacedRejected
// として表す。
type UnplacedProbe struct {
	// Probe は置けなかった定義。行の定義は、行が決まらないので Line が 0。
	Probe Probe
	// Point は、定義が観測するはずだった位置（行の定義は Line が 0 なので、Probe.Point では分からない）。
	Point  ProbePoint
	Reason UnplacedReason
	// Lines は、Reason が UnplacedLineAmbiguous のときの、手がかりを満たした行（1から数える、昇順）。
	Lines []int
	// Variables は、Reason が UnplacedVariableMissing のときの、見えない変数の名前（式に出てくる順）。
	Variables []string
	// Detail は、Reason が UnplacedRejected のときの、追跡の方式の理由（RejectedProbe.Reason）。
	Detail string
}

// RejectedProbe は、追跡の方式（port.TraceSession.SetProbes）が観測できないので外した定義と、その理由。
type RejectedProbe struct {
	ID ProbeID
	// Reason は、外した理由の説明。空にしない。
	Reason string
}

// SplitRejected は、SetProbes に渡した probes を、rejected で外されなかった定義と、外された定義に分ける。どちらも probes の
// 順。probes は書き換えない。
func SplitRejected(probes []Probe, rejected []RejectedProbe) (accepted []Probe, unplaced []UnplacedProbe) {
	reasons := make(map[ProbeID]string, len(rejected))
	for _, r := range rejected {
		reasons[r.ID] = r.Reason
	}
	for _, p := range probes {
		if reason, ok := reasons[p.ID]; ok {
			unplaced = append(unplaced, UnplacedProbe{Probe: p, Point: p.Point(), Reason: UnplacedRejected, Detail: reason})
			continue
		}
		accepted = append(accepted, p)
	}
	return accepted, unplaced
}
