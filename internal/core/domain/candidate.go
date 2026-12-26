package domain

import (
	"fmt"
	"regexp"
	"strings"
)

// このファイルは、集めた事実から定義の候補を選ぶ決まり（docs/decisions/0036-dynamic-capabilities.md の案B）をまとめる。
// バージョンの番号で分けず、ソース・バイナリ・クラスタにあるもの（事実）で分ける。どの機能も同じ選び方にするので、
// 機能ごとの定義は、候補と条件を並べるだけにする。

// FactKey は事実の名前。出どころの種類（FactKind）と対象を「:」でつなぐ（例: file:server/go.mod、
// flag:--storage-backend、flag-default:--leader-elect-resource-lock、go:version、api:coordination.k8s.io/v1）。
type FactKey string

// Facts は、1つのコンポーネント（ビルドしたバイナリ）について集めた事実。値のある事実と、調べたがなかった事実と、
// 調べられなかった事実を分けて持つ。ゼロ値は、何も調べていない状態。
type Facts struct {
	values  map[FactKey]string
	absent  map[FactKey]bool
	unknown map[FactKey]unknownFact
}

// Set は、事実 key があり、値が value であることを記録する（ファイルがあるだけなら value は空）。
func (f *Facts) Set(key FactKey, value string) {
	f.forget(key)
	if f.values == nil {
		f.values = map[FactKey]string{}
	}
	f.values[key] = value
}

// SetAbsent は、事実 key を調べたが、なかったことを記録する。
func (f *Facts) SetAbsent(key FactKey) {
	f.forget(key)
	if f.absent == nil {
		f.absent = map[FactKey]bool{}
	}
	f.absent[key] = true
}

// SetUnknown は、事実 key を調べられなかったことを、理由と一緒に記録する（例: --help が終了コード 2 で終わった）。
func (f *Facts) SetUnknown(key FactKey, reason string) {
	f.setUnknown(key, unknownFact{reason: reason})
}

// SetUnknownError は、事実 key を、エラー err のために調べられなかったことを記録する。err に原因の種類が付いていれば
// （UnknownError）、UnknownCause で返せるように残す。
func (f *Facts) SetUnknownError(key FactKey, err error) { f.setUnknown(key, newUnknownFact(err)) }

func (f *Facts) setUnknown(key FactKey, u unknownFact) {
	f.forget(key)
	if f.unknown == nil {
		f.unknown = map[FactKey]unknownFact{}
	}
	f.unknown[key] = u
}

func (f *Facts) forget(key FactKey) {
	delete(f.values, key)
	delete(f.absent, key)
	delete(f.unknown, key)
}

// Get は、事実 key の値と、あるかを返す。なかった事実と調べていない事実は ok が false。
func (f Facts) Get(key FactKey) (value string, ok bool) {
	value, ok = f.values[key]
	return value, ok
}

// FactState は、1つの事実がどう分かっているか。
type FactState int

const (
	// FactNotChecked は、調べていないこと。
	FactNotChecked FactState = iota
	// FactPresent は、あったこと。
	FactPresent
	// FactAbsent は、調べたが、なかったこと。
	FactAbsent
	// FactUnknown は、調べようとしたが、分からなかったこと。
	FactUnknown
)

// State は、事実 key がどう分かっているかを返す。detail は、あったときの値か、分からなかったときの理由。
func (f Facts) State(key FactKey) (state FactState, detail string) {
	if v, ok := f.values[key]; ok {
		return FactPresent, v
	}
	if f.absent[key] {
		return FactAbsent, ""
	}
	if u, ok := f.unknown[key]; ok {
		return FactUnknown, u.reason
	}
	return FactNotChecked, ""
}

// UnknownCause は、事実 key を調べられなかった原因の種類を返す。原因の種類が分からないときと、調べられなかった事実で
// ないときは空。
func (f Facts) UnknownCause(key FactKey) UnknownCause { return f.unknown[key].cause }

// ConditionOp は、条件の比べ方。
type ConditionOp string

const (
	// OpPresent は、事実があること。
	OpPresent ConditionOp = "present"
	// OpAbsent は、事実を調べて、なかったこと（調べていないときや分からないときは成り立たない）。
	OpAbsent ConditionOp = "absent"
	// OpEquals は、事実の値が Value と同じこと。
	OpEquals ConditionOp = "equals"
	// OpContains は、事実の値が Value を含むこと。
	OpContains ConditionOp = "contains"
	// OpMatches は、事実の値が Value の正規表現（RE2）に合うこと。
	OpMatches ConditionOp = "matches"
	// OpGoAtLeast は、事実の値が Go のバージョンとして Value 以上であること（CompareGoVersions。先頭の go はあってもなくてもよい）。
	OpGoAtLeast ConditionOp = "go-at-least"
	// OpGoBelow は、事実の値が Go のバージョンとして Value より古いこと（CompareGoVersions）。
	OpGoBelow ConditionOp = "go-below"
)

// maxPatternLength は、OpMatches の正規表現の長さの上限。外から渡す定義にも使うので、長いものはエラーにする。
const maxPatternLength = 512

// Condition は、候補を使うための条件1つ。
type Condition struct {
	Fact  FactKey
	Op    ConditionOp
	Value string
}

// Validate は、条件の形を確かめる。
func (c Condition) Validate() error {
	if c.Fact == "" {
		return fmt.Errorf("condition has no fact: %w", ErrInvalidArgument)
	}
	switch c.Op {
	case OpPresent, OpAbsent:
		if c.Value != "" {
			return fmt.Errorf("condition %s %s takes no value: %w", c.Fact, c.Op, ErrInvalidArgument)
		}
	case OpEquals, OpContains:
	case OpMatches:
		if len(c.Value) > maxPatternLength {
			return fmt.Errorf("condition %s: pattern is longer than %d bytes: %w", c.Fact, maxPatternLength, ErrInvalidArgument)
		}
		if _, err := regexp.Compile(c.Value); err != nil {
			return fmt.Errorf("condition %s: %v: %w", c.Fact, err, ErrInvalidArgument)
		}
	case OpGoAtLeast, OpGoBelow:
		if _, err := parseGoVersion(strings.TrimPrefix(c.Value, "go")); err != nil {
			return fmt.Errorf("condition %s: %q is not a Go version: %w", c.Fact, c.Value, ErrInvalidArgument)
		}
	default:
		return fmt.Errorf("condition %s: unknown operator %q: %w", c.Fact, c.Op, ErrInvalidArgument)
	}
	return nil
}

func (c Condition) String() string {
	if c.Value == "" {
		return string(c.Fact) + " " + string(c.Op)
	}
	return fmt.Sprintf("%s %s %q", c.Fact, c.Op, c.Value)
}

// ConditionResult は、条件1つを事実で確かめた結果。
type ConditionResult struct {
	Condition Condition
	// Holds は、条件が成り立つこと。
	Holds bool
	// State は、条件の事実がどう分かっていたか。Actual は、あったときの値か、分からなかったときの理由。
	State  FactState
	Actual string
}

// Reason は、成り立たなかった条件の理由を1行で返す（画面の「足りない事実」に出す）。
func (r ConditionResult) Reason() string {
	if r.Holds {
		return ""
	}
	switch r.State {
	case FactNotChecked:
		return fmt.Sprintf("needs %s, but %s was not checked", r.Condition, r.Condition.Fact)
	case FactUnknown:
		return fmt.Sprintf("needs %s, but %s could not be checked: %s", r.Condition, r.Condition.Fact, r.Actual)
	case FactAbsent:
		return fmt.Sprintf("needs %s, but %s is absent", r.Condition, r.Condition.Fact)
	}
	if actual := r.ShownActual(); actual == r.Actual {
		return fmt.Sprintf("needs %s, but %s is %q", r.Condition, r.Condition.Fact, actual)
	}
	return fmt.Sprintf("needs %s, but it does not hold for %s", r.Condition, r.Condition.Fact)
}

// ShownActual は、理由の文と画面に出す Actual を返す。FactFile の値はファイルの中身で、出しても読めないので空にする。
func (r ConditionResult) ShownActual() string {
	if kind, _ := r.Condition.Fact.Split(); kind == FactFile && r.State == FactPresent {
		return ""
	}
	return r.Actual
}

// Conclusive は、成り立たなかったことが確かであることを返す。調べていない・分からない事実では、成り立つかもしれない。
// 起動オプションが --help にないことも、使えないことの証拠にはならない（非推奨のものは、渡せても --help に出ない。FactFlag）。
func (r ConditionResult) Conclusive() bool {
	switch r.State {
	case FactPresent:
		return true
	case FactAbsent:
		kind, _ := r.Condition.Fact.Split()
		return kind != FactFlag && kind != FactFlagDefault
	default:
		return false
	}
}

// checked は、条件の事実を調べられたことを返す。
func (r ConditionResult) checked() bool { return r.State == FactPresent || r.State == FactAbsent }

// unmetConditions は、when のうち、事実 f で成り立たない条件を、書いた順に返す。
func unmetConditions(when []Condition, f Facts) []ConditionResult {
	var unmet []ConditionResult
	for _, c := range when {
		if r := c.Check(f); !r.Holds {
			unmet = append(unmet, r)
		}
	}
	return unmet
}

// Check は、条件 c を事実 f で確かめる。c は Validate を通っている前提で、通らなければ成り立たないとする。
func (c Condition) Check(f Facts) ConditionResult {
	st, actual := f.State(c.Fact)
	r := ConditionResult{Condition: c, State: st, Actual: actual}
	if c.Op == OpAbsent {
		r.Holds = st == FactAbsent
		return r
	}
	if st != FactPresent {
		return r
	}
	switch c.Op {
	case OpPresent:
		r.Holds = true
	case OpEquals:
		r.Holds = actual == c.Value
	case OpContains:
		r.Holds = strings.Contains(actual, c.Value)
	case OpMatches:
		re, err := regexp.Compile(c.Value)
		r.Holds = err == nil && re.MatchString(actual)
	case OpGoAtLeast, OpGoBelow:
		have, want := goVersionOf(actual), goVersionOf(c.Value)
		if _, err := parseGoVersion(have); err != nil {
			return r
		}
		d := CompareGoVersions(have, want)
		r.Holds = (c.Op == OpGoAtLeast && d >= 0) || (c.Op == OpGoBelow && d < 0)
	}
	return r
}

// goVersionOf は、バイナリの Go のバージョンや条件の値から、先頭の go と、GOEXPERIMENT を付けたビルドの後ろの部分
// （go1.26.2 X:nodwarf5）を外す。
func goVersionOf(s string) string {
	v, _, _ := strings.Cut(strings.TrimPrefix(s, "go"), " ")
	return v
}

// Candidate は、定義の候補1つ。When の条件がすべて成り立つときに Value を使う。When が空なら、いつでも使える。
type Candidate[T any] struct {
	// ID は、候補の名前。選んだ候補を画面に出すのに使う。同じ定義の中で重ならない。
	ID    string
	When  []Condition
	Value T
}

// Selection は、候補を選んだ結果。
type Selection[T any] struct {
	// Chosen は、選んだ候補。どれも成り立たなければ nil。
	Chosen *Candidate[T]
	// Nearest は、どれも成り立たないときの、いちばん近い候補（成り立たない条件がいちばん少なく、同じなら先に書いた候補）。
	// 候補がなければ nil。
	Nearest *Candidate[T]
	// Missing は、Nearest の成り立たなかった条件。
	Missing []ConditionResult
}

// Reason は、どの候補も成り立たなかった理由を返す。選べたときと候補がないときは空。
func (s Selection[T]) Reason() string {
	if s.Chosen != nil || s.Nearest == nil {
		return ""
	}
	reasons := make([]string, len(s.Missing))
	for i, m := range s.Missing {
		reasons[i] = m.Reason()
	}
	return fmt.Sprintf("no candidate fits; the nearest is %q, which %s", s.Nearest.ID, strings.Join(reasons, "; "))
}

// ValidateCandidates は、候補の並びの形を確かめる（ID が空でなく重ならない、条件が Validate を通る）。
func ValidateCandidates[T any](cands []Candidate[T]) error {
	seen := make(map[string]bool, len(cands))
	for i, c := range cands {
		if c.ID == "" {
			return fmt.Errorf("candidate %d has no ID: %w", i, ErrInvalidArgument)
		}
		if seen[c.ID] {
			return fmt.Errorf("duplicate candidate ID %q: %w", c.ID, ErrInvalidArgument)
		}
		seen[c.ID] = true
		for _, w := range c.When {
			if err := w.Validate(); err != nil {
				return fmt.Errorf("candidate %q: %w", c.ID, err)
			}
		}
	}
	return nil
}

// SelectCandidate は、cands を書いた順に見て、条件がすべて成り立つ最初の候補を選ぶ。どれも成り立たなければ、
// いちばん近い候補と、その成り立たなかった条件を返す。
func SelectCandidate[T any](cands []Candidate[T], f Facts) Selection[T] {
	var s Selection[T]
	best := -1
	for i := range cands {
		c := &cands[i]
		missing := unmetConditions(c.When, f)
		if len(missing) == 0 {
			return Selection[T]{Chosen: c}
		}
		if best < 0 || len(missing) < best {
			best = len(missing)
			s.Nearest, s.Missing = c, missing
		}
	}
	return s
}
