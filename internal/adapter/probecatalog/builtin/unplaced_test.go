package builtin

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestUnplacedOf(t *testing.T) {
	l := lineProbe{probe: domain.Probe{ID: "p", Component: "c", Function: "pkg.F", File: "f.go"}, fn: "F", anchor: lineAnchor{At: "x"}}
	for name, tc := range map[string]struct {
		err    error
		reason domain.UnplacedReason
		lines  []int
	}{
		"ambiguous":       {fmt.Errorf("probe: %w", ambiguousError{lines: []int{3, 9}}), domain.UnplacedLineAmbiguous, []int{3, 9}},
		"no line":         {fmt.Errorf("probe: %w", errAnchorNotFound), domain.UnplacedLineNotFound, nil},
		"no function":     {fmt.Errorf("probe: %w", errFuncNotFound), domain.UnplacedFunctionMissing, nil},
		"no file":         {fmt.Errorf("read: %w", domain.ErrNotFound), domain.UnplacedFileMissing, nil},
		"cannot read":     {errors.New("git: exit status 128"), domain.UnplacedSourceUnreadable, nil},
		"cannot parse go": {fmt.Errorf("parse: %w", errors.New("expected ')'")), domain.UnplacedSourceUnreadable, nil},
	} {
		u := unplacedOf(l, tc.err)
		if u.Reason != tc.reason || !slices.Equal(u.Lines, tc.lines) || u.Point != domain.ProbeLine || u.Probe.ID != "p" {
			t.Errorf("%s: unplacedOf() = %+v, want %s with lines %v", name, u, tc.reason, tc.lines)
		}
	}
}

func TestLocateLineAmbiguousLines(t *testing.T) {
	_, err := locateLine([]byte(locateSrc), "T", "M", lineAnchor{At: "q.push(item)"})
	var amb ambiguousError
	if !errors.As(err, &amb) || !slices.Equal(amb.lines, []int{13, 16}) {
		t.Errorf("locateLine() = %v, want lines [13 16]", err)
	}
}
