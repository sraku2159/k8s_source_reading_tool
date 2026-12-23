package domain

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// このファイルは、コンポーネントに渡す環境変数を、ビルドしたバイナリに合わせて決める決まりをまとめる
// （docs/decisions/0036-dynamic-capabilities.md の「環境変数」）。
//
// 起動の引数（FitArgs）と違い、起動の引数の渡し方（LaunchMode）によらず渡す。ここで渡すのは、動かすマシンの都合で要る
// もの（例: etcd v3.4 を arm64 で動かすときの ETCD_UNSUPPORTED_ARCH）で、バージョンの違うコンポーネントを混ぜたときの
// 失敗を見えなくしないため。

// LaunchEnv は、条件が成り立てば渡す環境変数。
type LaunchEnv struct {
	// Vars は、環境変数の名前から値へ。値はそのまま渡す（起動の引数のひな形は使えない）。
	Vars map[string]string
	// Reason は、渡す理由（画面に出す文）。
	Reason string
}

// list は、Vars を NAME=value の形で、名前の順に返す。
func (e LaunchEnv) list() []string {
	out := make([]string, 0, len(e.Vars))
	for _, name := range slices.Sorted(maps.Keys(e.Vars)) {
		out = append(out, name+"="+e.Vars[name])
	}
	return out
}

func (e LaunchEnv) validate() error {
	if len(e.Vars) == 0 || e.Reason == "" {
		return fmt.Errorf("need variables and a reason: %w", ErrInvalidArgument)
	}
	return ArgChanges{Env: e.list()}.Validate()
}

// envFactKinds は、環境変数の条件に書ける事実の種類。起動オプションの事実は、決めた環境変数を渡してバイナリを実行して
// 調べるので書けない（決める順が循環する）。クラスタの事実は、起動する前なので分からない。
var envFactKinds = []FactKind{FactHelp, FactFile, FactKube, FactGo, FactDWARFType, FactDWARFField}

// validateLaunchEnv は、環境変数の候補の形を確かめる。
func validateLaunchEnv(cands []Candidate[LaunchEnv]) error {
	if err := ValidateCandidates(cands); err != nil {
		return err
	}
	for _, c := range cands {
		if err := c.Value.validate(); err != nil {
			return fmt.Errorf("%q: %w", c.ID, err)
		}
		for _, w := range c.When {
			if kind, _ := w.Fact.Split(); !slices.Contains(envFactKinds, kind) {
				return fmt.Errorf("%q: condition on %s: facts of kind %q are not known before the environment is decided: %w", c.ID, w.Fact, kind, ErrInvalidArgument)
			}
		}
	}
	return nil
}

// EnvFitKeys は、def の環境変数を決めるのに要る事実の名前を返す。
func EnvFitKeys(def ComponentDefinition) []FactKey { return CandidateFactKeys(def.Env) }

// FitEnv は、事実 facts から、def.Env のうち条件がすべて成り立つものを渡すことにする。条件の事実が分からないために
// 成り立たなかったものは、渡さずに理由を Undecided に残す。
func FitEnv(def ComponentDefinition, facts Facts) ArgFit {
	var fit ArgFit
	for _, c := range def.Env {
		fit.addIfHolds(c.When, facts, EnvSet, EnvNotSet, c.Value.list(), c.Value.Reason)
	}
	return fit
}

// envName は、環境変数の名前の形（POSIX の移植できる名前）。
var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// validateEnv は、NAME=value の形の環境変数を確かめる。動的リンカーの変数（LD_ で始まるもの）は、任意のコードを
// 読み込ませられるので渡さない（0036 の「定義に、シェルや任意のコマンドは書かせない」）。
func validateEnv(entry string) error {
	name, value, ok := strings.Cut(entry, "=")
	switch {
	case !ok || !envName.MatchString(name):
		return fmt.Errorf("environment variable %q is not NAME=value: %w", entry, ErrInvalidArgument)
	case strings.HasPrefix(name, "LD_"):
		return fmt.Errorf("environment variable %s changes what the dynamic linker loads: %w", name, ErrInvalidArgument)
	case strings.ContainsRune(value, 0):
		return fmt.Errorf("environment variable %s has a NUL in its value: %w", name, ErrInvalidArgument)
	}
	return nil
}
