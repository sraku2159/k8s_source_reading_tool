package domain

import "fmt"

// このファイルは、ビルドの対象を、参照先のソースに合わせて選ぶ決まりをまとめる
// （docs/decisions/0036-dynamic-capabilities.md の案B）。

// BuildTargetFactKeys は、def のビルドの対象を選ぶのに要る事実の名前を返す。
func BuildTargetFactKeys(def ComponentDefinition) []FactKey {
	return CandidateFactKeys(def.BuildTargets)
}

// ChooseBuildTarget は、事実 facts から、def のビルドの対象を選ぶ。BuildTargets のうち、条件がすべて成り立つ最初の候補を
// 使い、なければ BuildTarget を使う。条件が成り立つかが分からない候補が先にあれば、違うものをビルドしないように error を返す。
func ChooseBuildTarget(def ComponentDefinition, facts Facts) (string, error) {
	for _, c := range def.BuildTargets {
		holds, unknown := checkAll(c.When, facts)
		if holds {
			return c.Value, nil
		}
		if unknown != nil {
			return "", fmt.Errorf("build target %q of %s: %s: %w", c.ID, def.Name, unknown.reason, ErrNotReady)
		}
	}
	return def.BuildTarget, nil
}

// validateBuildTargets は、ビルドの対象の候補の形を確かめる。
func validateBuildTargets(cands []Candidate[string]) error {
	if err := ValidateCandidates(cands); err != nil {
		return err
	}
	for _, c := range cands {
		if c.Value == "" {
			return fmt.Errorf("%q has no target: %w", c.ID, ErrInvalidArgument)
		}
		for _, w := range c.When {
			if kind, _ := w.Fact.Split(); kind != FactFile {
				return fmt.Errorf("%q: condition on %s: only file: facts are known before the build: %w", c.ID, w.Fact, ErrInvalidArgument)
			}
		}
	}
	return nil
}
