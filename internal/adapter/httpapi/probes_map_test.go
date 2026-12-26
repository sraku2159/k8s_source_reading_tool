package httpapi

import (
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
)

// 一覧の1つの定義の状態を、それぞれ同じ名前の値に移す。書き換えのバージョンにない行の定義は、行を 0 のまま not_in_edit にする。
func TestListedProbeToProto(t *testing.T) {
	p := domain.Probe{ID: "l", Component: "kcm", Function: "pkg.F", File: "pkg/a.go", StepKind: "s"}
	cases := []struct {
		name string
		in   usecase.ListedProbe
		want *uiv1.ListedProbe
	}{
		{"builtin", usecase.ListedProbe{Probe: p}, &uiv1.ListedProbe{}},
		{"added and replacing", usecase.ListedProbe{Probe: p, Origin: usecase.ProbeAdded, Replaces: true}, &uiv1.ListedProbe{Added: true, Replaces: true}},
		{"removed", usecase.ListedProbe{Probe: p, Removed: true}, &uiv1.ListedProbe{Removed: true}},
		{"inactive", usecase.ListedProbe{Probe: p, Origin: usecase.ProbeAdded, Inactive: true}, &uiv1.ListedProbe{Added: true, Inactive: true}},
		{"not in the edit", usecase.ListedProbe{Probe: p, Origin: usecase.ProbeAdded, NotInEdit: true}, &uiv1.ListedProbe{Added: true, NotInEdit: true}},
		{"ambiguous line", usecase.ListedProbe{Probe: p, Unplaced: domain.UnplacedLineAmbiguous, UnplacedLines: []int{3, 9}},
			&uiv1.ListedProbe{Unplaced: uiv1.UnplacedReason_UNPLACED_REASON_LINE_AMBIGUOUS, UnplacedLines: []int64{3, 9}}},
		{"missing variable", usecase.ListedProbe{Probe: p, Removed: true, Unplaced: domain.UnplacedVariableMissing, UnplacedVariables: []string{"x"}},
			&uiv1.ListedProbe{Removed: true, Unplaced: uiv1.UnplacedReason_UNPLACED_REASON_VARIABLE_MISSING, UnplacedVariables: []string{"x"}}},
		{"unknown reason", usecase.ListedProbe{Probe: p, Unplaced: "new-reason"},
			&uiv1.ListedProbe{Unplaced: uiv1.UnplacedReason_UNPLACED_REASON_SOURCE_UNREADABLE}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.want.Definition = probeToProto(p)
			if got := listedProbeToProto(c.in); !proto.Equal(got, c.want) {
				t.Errorf("listedProbeToProto = %v, want %v", got, c.want)
			}
		})
	}
}
