package domain

import "slices"

// このファイルは、選んだ参照先で使える機能の一覧（docs/decisions/0036-dynamic-capabilities.md の「画面に出す一覧」、#844）を、
// 事実と候補から決める。I/O は持たない。

// Feature は、道具の機能のうち、参照先のバージョンで使えるかが変わるもの。
type Feature string

const (
	// FeatureBuild は、デバッグ用のビルド。
	FeatureBuild Feature = "build"
	// FeatureStart は、定義の引数での起動。
	FeatureStart Feature = "start"
	// FeatureReady は、準備ができたかの確認。
	FeatureReady Feature = "ready"
	// FeatureProbes は、観測する箇所の記録。
	FeatureProbes Feature = "probes"
	// FeatureDelve は、Delve のブレークポイント。
	FeatureDelve Feature = "delve"
	// FeatureDefinitions は、定義を読む（gopls の定義へのジャンプなど）。
	FeatureDefinitions Feature = "definitions"
	// FeatureUsage は、説明パネルの使い方のタブ（公式ドキュメント）。
	FeatureUsage Feature = "usage"
	// FeatureSubmit は、オブジェクトの送信。
	FeatureSubmit Feature = "submit"
)

// Features は、すべての機能を、一覧に並べる順に返す。
func Features() []Feature {
	return []Feature{
		FeatureBuild, FeatureStart, FeatureReady, FeatureProbes, FeatureDelve, FeatureDefinitions, FeatureUsage, FeatureSubmit,
	}
}

// FeatureUse は、機能の使い方の候補1つ（Candidate の Value）。
type FeatureUse struct {
	// Description は、この候補を使うと何をするか。画面に出す。
	Description string
	// NonDefault は、この候補が足す、デフォルトでない設定（例: --storage-backend=etcd3）。
	NonDefault []string
	// Wants は、成り立たなくても機能は使えるが、足りないものとして知らせる条件（例: 置けなかった観測する箇所がないこと）。
	Wants []Condition
}

// FeatureCandidates は、1つの機能の使い方の候補。
type FeatureCandidates struct {
	Feature Feature
	// Candidates は、使い方の候補を試す順に並べたもの。空なら、使えるかを決める候補がまだない。
	Candidates []Candidate[FeatureUse]
	// NotApplicable は、このコンポーネントには関係のない機能であること（例: kube-apiserver のほかでの送信）。
	NotApplicable bool
}

// FeatureState は、機能を使えるか。
type FeatureState string

const (
	// FeatureUsable は、使えること。
	FeatureUsable FeatureState = "usable"
	// FeatureUsableNonDefault は、デフォルトでない設定を足せば使えること。
	FeatureUsableNonDefault FeatureState = "usable-non-default"
	// FeatureUnusable は、使えないこと。
	FeatureUnusable FeatureState = "unusable"
	// FeatureUndetermined は、事実が足りず、まだ分からないこと（ビルドしていない、クラスタが動いていないなど）。
	FeatureUndetermined FeatureState = "undetermined"
	// FeatureNotApplicable は、このコンポーネントには関係のない機能であること。
	FeatureNotApplicable FeatureState = "not-applicable"
)

// FeatureStatus は、1つの機能について決めた結果。
type FeatureStatus struct {
	Feature Feature
	State   FeatureState
	// Candidate は、選んだ候補の ID。使えないときと分からないときは、いちばん近い候補の ID。候補がなければ空。
	Candidate string
	// Use は、Candidate の使い方。
	Use FeatureUse
	// Missing は、足りない事実。使えるときは Use.Wants のうち、そのほかでは Candidate の条件のうち、成り立たなかったもの。
	Missing []ConditionResult
}

// FactKeys は、c を決めるのに要る事実の名前（条件と Wants）を、重ならないように返す。
func (c FeatureCandidates) FactKeys() []FactKey {
	keys := CandidateFactKeys(c.Candidates)
	for _, cand := range c.Candidates {
		for _, w := range cand.Value.Wants {
			if !slices.Contains(keys, w.Fact) {
				keys = append(keys, w.Fact)
			}
		}
	}
	return keys
}

// Decide は、候補を事実 f で選び、機能を使えるかを決める。どの候補も成り立たないとき、確かでない条件
// （ConditionResult.Conclusive）だけが残る候補があれば FeatureUndetermined、なければ FeatureUnusable にする。成り立つ候補が
// あっても、それより前に、調べられなかった事実だけが残る候補があれば、どちらを使うか決まらないので FeatureUndetermined に
// する。
func (c FeatureCandidates) Decide(f Facts) FeatureStatus {
	out := FeatureStatus{Feature: c.Feature, State: FeatureUndetermined}
	if c.NotApplicable {
		out.State = FeatureNotApplicable
		return out
	}
	sel := SelectCandidate(c.Candidates, f)
	if sel.Chosen != nil {
		for _, cand := range c.Candidates {
			if cand.ID == sel.Chosen.ID {
				break
			}
			missing := unmetConditions(cand.When, f)
			if !slices.ContainsFunc(missing, ConditionResult.checked) {
				return out.with(cand, missing)
			}
		}
		out.State = FeatureUsable
		if len(sel.Chosen.Value.NonDefault) > 0 {
			out.State = FeatureUsableNonDefault
		}
		return out.with(*sel.Chosen, unmetConditions(sel.Chosen.Value.Wants, f))
	}
	for _, cand := range c.Candidates {
		missing := unmetConditions(cand.When, f)
		if !slices.ContainsFunc(missing, ConditionResult.Conclusive) {
			return out.with(cand, missing)
		}
	}
	if sel.Nearest == nil {
		return out
	}
	out.State = FeatureUnusable
	nearest, missing := *sel.Nearest, sel.Missing
	for _, cand := range c.Candidates {
		if m := unmetConditions(cand.When, f); len(m) == len(missing) && goDistance(m) < goDistance(missing) {
			nearest, missing = cand, m
		}
	}
	return out.with(nearest, missing)
}

// goDistance は、Go のバージョンの条件が、いまのバージョンからどれだけ離れているかを、マイナーバージョンの差の合計で返す。
// 足りない条件の数が同じ候補（Delve の表など）から、いちばん近いものを選ぶのに使う。
func goDistance(missing []ConditionResult) int {
	sum := 0
	for _, m := range missing {
		if m.Condition.Op != OpGoAtLeast && m.Condition.Op != OpGoBelow {
			continue
		}
		have, errHave := parseGoVersion(goVersionOf(m.Actual))
		want, errWant := parseGoVersion(goVersionOf(m.Condition.Value))
		if errHave == nil && errWant == nil {
			sum += abs(have.minor - want.minor)
		}
	}
	return sum
}

func (s FeatureStatus) with(c Candidate[FeatureUse], missing []ConditionResult) FeatureStatus {
	s.Candidate, s.Use, s.Missing = c.ID, c.Value, missing
	return s
}
