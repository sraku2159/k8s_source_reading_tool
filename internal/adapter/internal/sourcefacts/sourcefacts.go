// Package sourcefacts は、取り出したソースから事実を読み、定義の候補を選ぶ（docs/decisions/0036-dynamic-capabilities.md の
// 案B）。コンポーネントではなくソースごとに決まる違い（ビルドの方法など）に使う。
package sourcefacts

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"syscall"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// File は、ソースのファイルかディレクトリ（例: file:hack/lib/golang.sh）。値はファイルの中身で、ディレクトリでは空。
const File domain.FactKind = "file"

// Lookup は、事実 key の値を返す。調べて、なかったときは ok を false にする。
type Lookup func(key domain.FactKey) (value string, ok bool, err error)

// Files は、File の事実を tree から読む Lookup を返す。
func Files(tree fs.FS) Lookup {
	return func(key domain.FactKey) (string, bool, error) {
		if err := ValidateFile(key); err != nil {
			return "", false, err
		}
		_, name := key.Split()
		return ReadFile(tree, name)
	}
}

// ValidateFile は、key が、ソースの直下より下を指す File の事実であることを確かめる。
func ValidateFile(key domain.FactKey) error {
	if kind, name := key.Split(); kind != File || !ValidPath(name) {
		return fmt.Errorf("unknown fact %q (write file:<path inside the source>): %w", key, domain.ErrInvalidArgument)
	}
	return nil
}

// ValidateCandidates は、候補の並びの形（domain.ValidateCandidates）と、条件が File の事実だけを使うことを確かめる。
func ValidateCandidates[T any](cands []domain.Candidate[T]) error {
	if err := domain.ValidateCandidates(cands); err != nil {
		return err
	}
	for _, c := range cands {
		for _, w := range c.When {
			if err := ValidateFile(w.Fact); err != nil {
				return fmt.Errorf("candidate %q: %w", c.ID, err)
			}
		}
	}
	return nil
}

// ValidPath は、p がソースの直下より下を指す、/ 区切りの相対パス（.. を含まない）であることを返す。
func ValidPath(p string) bool { return fs.ValidPath(p) && p != "." }

// Select は、cands から、条件がすべて成り立つ最初の候補を選ぶ（domain.SelectCandidate）。事実は候補と条件の順に lookup で
// 集め、条件が1つ外れたら次の候補に移る。先に決まれば、残りの条件の事実は調べない。同じ事実は1回だけ調べる。調べられ
// なかった事実は「なかった」とみなさず、error にする。
func Select[T any](cands []domain.Candidate[T], lookup Lookup) (domain.Selection[T], error) {
	var (
		facts domain.Facts
		sel   domain.Selection[T]
	)
	for i, c := range cands {
		for _, w := range c.When {
			if state, _ := facts.State(w.Fact); state == domain.FactNotChecked {
				v, ok, err := lookup(w.Fact)
				switch {
				case err != nil:
					return domain.Selection[T]{}, fmt.Errorf("%s: %w", w.Fact, err)
				case ok:
					facts.Set(w.Fact, v)
				default:
					facts.SetAbsent(w.Fact)
				}
			}
			if !w.Check(facts).Holds {
				break
			}
		}
		if sel = domain.SelectCandidate(cands[:i+1], facts); sel.Chosen != nil {
			return sel, nil
		}
	}
	return sel, nil
}

// Reason は、どの候補も成り立たなかった理由を返す。File の事実の値はファイルの中身の全部なので、domain.Selection.Reason と違い、
// 値は書かない。
func Reason[T any](sel domain.Selection[T]) string {
	if sel.Chosen != nil || sel.Nearest == nil {
		return ""
	}
	reasons := make([]string, len(sel.Missing))
	for i, m := range sel.Missing {
		if m.State == domain.FactPresent {
			reasons[i] = m.Condition.String() + " does not hold"
			continue
		}
		reasons[i] = m.Reason()
	}
	return fmt.Sprintf("the nearest candidate is %q: %s", sel.Nearest.ID, strings.Join(reasons, "; "))
}

// ReadFile は、tree の name の中身を返す。ディレクトリの中身は空にする。name がなければ ok を false にする。途中のパスがディレクトリで
// なくファイルのとき（etcd 3.5 以前の build など）も、name はないとする。
func ReadFile(tree fs.FS, name string) (text string, ok bool, err error) {
	info, err := fs.Stat(tree, name)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if info.IsDir() {
		return "", true, nil
	}
	b, err := fs.ReadFile(tree, name)
	return string(b), err == nil, err
}
