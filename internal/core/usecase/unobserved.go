package usecase

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// NotObservedError は、記録の途中に替えた定義を反映したときに、新しく観測しなくなった定義か、取り出さなくなった値があること。
// domain.ErrInvalidArgument を包む。
type NotObservedError struct {
	// Unplaced は、読む項目がバイナリにないか、追跡の方式が断ったので外した定義。
	Unplaced []domain.UnplacedProbe
	// Missing は、読む項目がバイナリにないので取り出さない値。
	Missing []domain.MissingValue
	// Other は、ほかに反映できなかったもののエラー（アタッチの失敗など）。なければ nil。
	Other error
	text  string
}

func (e *NotObservedError) Error() string {
	if e.Other != nil {
		return e.Other.Error() + "\n" + e.text
	}
	return e.text
}

func (e *NotObservedError) Unwrap() []error {
	if e.Other != nil {
		return []error{e.Other, domain.ErrInvalidArgument}
	}
	return []error{domain.ErrInvalidArgument}
}

// notObserved は、新しく外した値と定義 unread と、ほかのエラー other をまとめたエラーを返す。unread がなければ other を返す。
// 純粋な関数。
func notObserved(unread []unreadPart, other error) error {
	if len(unread) == 0 {
		return other
	}
	return newNotObservedError(unread, other)
}

// newNotObservedError は、外した値と定義 unread と、ほかのエラー other からエラーを作る。domain.ErrInvalidArgument は Unwrap で
// 返し、文には足さない。追跡の方式の理由（domain.UnplacedProbe.Detail）の末尾にもう入っていることがあり、重なるため。
func newNotObservedError(unread []unreadPart, other error) *NotObservedError {
	e := &NotObservedError{Other: other}
	texts := make([]string, len(unread))
	for i, p := range unread {
		texts[i] = fmt.Sprintf("%s: %s", p.component, p.text)
		if p.unplaced != nil {
			e.Unplaced = append(e.Unplaced, *p.unplaced)
		}
		if p.missing != nil {
			e.Missing = append(e.Missing, *p.missing)
		}
	}
	e.text = strings.Join(texts, "; ")
	return e
}

// allUnreadParts は、すべてのコンポーネントの外した値と定義を、コンポーネントの名前の順に並べて返す。純粋な関数。
func allUnreadParts(fitted map[domain.ComponentName]domain.FittedProbes) []unreadPart {
	var parts []unreadPart
	for _, c := range slices.Sorted(maps.Keys(fitted)) {
		parts = append(parts, unreadParts(c, fitted[c])...)
	}
	return parts
}

// changedUnplaced は、観測しない定義の移り変わり unplaced のうち、declared から変わったコンポーネントの分を返す。変わったものが
// なければ nil。純粋な関数。
func changedUnplaced(declared, unplaced map[domain.ComponentName][]domain.UnplacedProbe) map[domain.ComponentName][]domain.UnplacedProbe {
	same := func(a, b domain.UnplacedProbe) bool {
		return a.Probe.ID == b.Probe.ID && a.Reason == b.Reason && a.Detail == b.Detail && slices.Equal(a.Lines, b.Lines) &&
			slices.Equal(a.Variables, b.Variables) && a.Since.Equal(b.Since) && a.Until.Equal(b.Until)
	}
	var out map[domain.ComponentName][]domain.UnplacedProbe
	for c, us := range unplaced {
		if slices.EqualFunc(declared[c], us, same) {
			continue
		}
		if out == nil {
			out = map[domain.ComponentName][]domain.UnplacedProbe{}
		}
		out[c] = us
	}
	return out
}

// unreadPart は、読む項目がバイナリにないか、追跡の方式が断ったので外した、1つの定義（unplaced）か値（missing）と、その説明の文。
type unreadPart struct {
	component domain.ComponentName
	text      string
	unplaced  *domain.UnplacedProbe
	missing   *domain.MissingValue
}

// same は、p が、前に知らせた k と同じものか。同じエラーのままでも、定義を直して置き直したら、まだ観測できないことを知らせる
// ために、違うものとみなす。
func (p unreadPart) same(k unreadPart) bool {
	return p.text == k.text && (p.unplaced == nil || k.unplaced == nil || reflect.DeepEqual(p.unplaced.Probe, k.unplaced.Probe))
}

// unreadParts は、component の定義を直した結果 f で外した値と定義を返す。純粋な関数。
func unreadParts(component domain.ComponentName, f domain.FittedProbes) []unreadPart {
	out := make([]unreadPart, 0, len(f.Missing)+len(f.Unplaced))
	for _, m := range f.Missing {
		text := fmt.Sprintf("probe %q does not read %q: the binary has no %s", m.Probe, m.Name, m.Expr)
		out = append(out, unreadPart{component: component, text: text, missing: &m})
	}
	for _, u := range f.Unplaced {
		text := fmt.Sprintf("probe %q is not placed: the binary has no %s", u.Probe.ID, strings.Join(u.Variables, ", "))
		if u.Reason == domain.UnplacedRejected {
			text = fmt.Sprintf("probe %q is not observed: %s", u.Probe.ID, u.Detail)
		}
		out = append(out, unreadPart{component: component, text: text, unplaced: &u})
	}
	return out
}
