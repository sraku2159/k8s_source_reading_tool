package domain

import "slices"

// このファイルは、コンポーネントの定義の起動の引数を、ビルドしたバイナリに合わせる決まりをまとめる
// （docs/decisions/0036-dynamic-capabilities.md の「合わせて起動するか、そのまま起動するか」）。

// LaunchMode は、起動の引数の渡し方。
type LaunchMode string

const (
	// LaunchFitted は、定義の引数を、ビルドしたバイナリに合わせて変えて渡す（合わせて起動）。
	LaunchFitted LaunchMode = "fitted"
	// LaunchAsDefined は、定義の引数をそのまま渡す（そのまま起動）。バイナリが受け取らなければ、コンポーネントが失敗する。
	LaunchAsDefined LaunchMode = "as-defined"
)

// StartSpec は、クラスタの起動の指定。
type StartSpec struct {
	Pins SourcePins
	// Launch は、起動の引数の渡し方。空なら、コンポーネントごとに参照先を指定していれば LaunchAsDefined（合わないときの
	// 失敗を見られるように）、していなければ LaunchFitted にする。
	Launch LaunchMode
	// ResetData は、起動する前に、保存したデータ（etcd のデータなど）を消すこと。ゼロ値は残す。
	ResetData bool
	// ResetSettings は、変えた設定値（起動オプションと feature gate）をデフォルトに戻すコンポーネント。ほかは、参照先を変えても
	// 最後のビルドの設定値のまま起動する。
	ResetSettings []ComponentName
}

// LaunchMode は、指定がないときのデフォルトを補った、起動の引数の渡し方を返す。
func (s StartSpec) LaunchMode() LaunchMode {
	switch {
	case s.Launch != "":
		return s.Launch
	case len(s.Pins.Components) > 0:
		return LaunchAsDefined
	default:
		return LaunchFitted
	}
}

// ExtraArgs は、バイナリに合わせるときに、条件が成り立てば足す引数。
type ExtraArgs struct {
	// Args は、足す引数（--名前=値）。
	Args []string
	// Reason は、足す理由（画面に出す文）。
	Reason string
}

// ArgAction は、起動の引数か環境変数に、ツールがしたこと。
type ArgAction string

// ツールが変えたもの（ArgAdjustment）。
const (
	ArgRemoved ArgAction = "removed"
	ArgAdded   ArgAction = "added"
	// EnvSet は、定義の環境変数を渡したこと。
	EnvSet ArgAction = "env-set"
)

// 変えるかを決められず、変えなかったもの（UndecidedArgs）。
const (
	// ArgKept は、バイナリが受け取るかが分からず、外さずに渡したこと。
	ArgKept ArgAction = "kept"
	// ArgNotAdded は、足す条件が成り立つかが分からず、足さなかったこと。
	ArgNotAdded ArgAction = "not-added"
	// EnvNotSet は、渡す条件が成り立つかが分からず、環境変数を渡さなかったこと。
	EnvNotSet ArgAction = "env-not-set"
)

// ArgAdjustment は、ツールが変えた引数か環境変数1つ。
type ArgAdjustment struct {
	// Action は、ArgRemoved、ArgAdded、EnvSet のどれか。
	Action ArgAction
	// Arg は、外したか足した引数（ひな形のまま）か、渡した環境変数（NAME=value）。
	Arg string
	// Reason は、足した理由（ExtraArgs.Reason、LaunchEnv.Reason）。外したときは空で、理由はいつも、バイナリがその起動オプションを受け取らないこと。
	Reason string
}

// UndecidedArgs は、変えるかを決められず、変えなかった引数か環境変数と、その理由。
type UndecidedArgs struct {
	// Action は、実際にしたこと。ArgKept、ArgNotAdded、EnvNotSet のどれか。
	Action ArgAction
	Args   []string
	// Reason は、決められなかった理由の説明（元のエラーの文）。
	Reason string
	// Cause は、決められなかった原因の種類。分からなければ空。
	Cause UnknownCause
}

// ArgFit は、起動の引数と環境変数をバイナリに合わせた結果。ゼロ値は、何も変えないこと。
type ArgFit struct {
	Adjustments []ArgAdjustment
	Undecided   []UndecidedArgs
}

// Join は、f のあとに g を並べた結果を返す。f と g は書き換えない。
func (f ArgFit) Join(g ArgFit) ArgFit {
	return ArgFit{
		Adjustments: slices.Concat(f.Adjustments, g.Adjustments),
		Undecided:   slices.Concat(f.Undecided, g.Undecided),
	}
}

// Changes は、定義の引数と環境変数に加える変更を返す。
func (f ArgFit) Changes() ArgChanges {
	var c ArgChanges
	for _, a := range f.Adjustments {
		switch a.Action {
		case ArgRemoved:
			if name, ok := FlagName(a.Arg); ok {
				c.Remove = append(c.Remove, name)
			}
		case ArgAdded:
			c.Add = append(c.Add, a.Arg)
		case EnvSet:
			c.Env = append(c.Env, a.Arg)
		}
	}
	return c
}

// ArgFitKeys は、def の引数を合わせるのに要る事実の名前を返す。
func ArgFitKeys(def ComponentDefinition) []FactKey {
	var keys []FactKey
	for _, arg := range def.Args {
		if name, ok := FlagName(arg); ok {
			keys = append(keys, acceptedKey(name))
		}
	}
	return append(keys, CandidateFactKeys(def.ExtraArgs)...)
}

func acceptedKey(name string) FactKey { return NewFactKey(FactFlagAccepted, "--"+name) }

// FitArgs は、事実 facts から、def の引数をバイナリに合わせる。
//   - バイナリが受け取らないと分かった起動オプションを外す。分からなければ外さず、理由を Undecided に残す。
//   - def.ExtraArgs のうち、条件がすべて成り立つものを足す（SelectCandidate と違い、最初の1つに限らない）。条件の事実が
//     分からないために成り立たなかったものは、足さずに理由を Undecided に残す。
func FitArgs(def ComponentDefinition, facts Facts) ArgFit {
	var fit ArgFit
	for _, arg := range def.Args {
		name, ok := FlagName(arg)
		if !ok {
			continue
		}
		switch state, _ := facts.State(acceptedKey(name)); state {
		case FactAbsent:
			fit.Adjustments = append(fit.Adjustments, ArgAdjustment{Action: ArgRemoved, Arg: arg})
		case FactUnknown:
			fit.undecided(ArgKept, facts.unknown[acceptedKey(name)], arg)
		}
	}
	for _, extra := range def.ExtraArgs {
		fit.addIfHolds(extra.When, facts, ArgAdded, ArgNotAdded, extra.Value.Args, extra.Value.Reason)
	}
	return fit
}

// addIfHolds は、条件 when がすべて成り立てば、args を理由 reason で足したこと（added）にする。成り立つかが分からなければ、
// 足さなかったこと（skipped）と、分からなかった理由を残す。
func (f *ArgFit) addIfHolds(when []Condition, facts Facts, added, skipped ArgAction, args []string, reason string) {
	switch holds, unknown := checkAll(when, facts); {
	case holds:
		for _, arg := range args {
			f.Adjustments = append(f.Adjustments, ArgAdjustment{Action: added, Arg: arg, Reason: reason})
		}
	case unknown != nil:
		f.undecided(skipped, *unknown, args...)
	}
}

// checkAll は、条件 when がすべて成り立つかを返す。成り立たないのが、事実の分からない条件だけのときは、最初に分からなかった
// 事実の理由を返す。そうでなければ unknown は nil。
func checkAll(when []Condition, facts Facts) (holds bool, unknown *unknownFact) {
	holds = true
	for _, w := range when {
		r := w.Check(facts)
		switch {
		case r.Holds:
		case r.State == FactUnknown:
			holds = false
			if unknown == nil {
				u := facts.unknown[w.Fact]
				unknown = &u
			}
		default:
			return false, nil
		}
	}
	return holds, unknown
}

// undecided は、why のために変えるかを決められず、action にした引数を足す。action と理由が同じものは1つにまとめる
// （--help が動かないときなど）。
func (f *ArgFit) undecided(action ArgAction, why unknownFact, args ...string) {
	i := slices.IndexFunc(f.Undecided, func(u UndecidedArgs) bool {
		return u.Action == action && u.Reason == why.reason && u.Cause == why.cause
	})
	if i < 0 {
		f.Undecided = append(f.Undecided, UndecidedArgs{Action: action, Reason: why.reason, Cause: why.cause})
		i = len(f.Undecided) - 1
	}
	f.Undecided[i].Args = append(f.Undecided[i].Args, args...)
}
