package scipidx

import (
	"bytes"
	"context"
	"reflect"
	"testing"

	"github.com/scip-code/scip/bindings/go/scip"
	"google.golang.org/protobuf/proto"
)

const (
	iface  = "scip-go gomod example v1 `example`/Queue#"
	ifaceM = "scip-go gomod example v1 `example`/Queue#Add()."
	impl   = "scip-go gomod example v1 `example`/queue#"
	implM  = "scip-go gomod example v1 `example`/queue#Add()."
	worker = "scip-go gomod example v1 `example`/worker()."
)

func def(sym string, line, col, endCol int32, enc ...int32) *scip.Occurrence {
	return &scip.Occurrence{Symbol: sym, Range: []int32{line, col, endCol}, SymbolRoles: int32(scip.SymbolRole_Definition), EnclosingRange: enc}
}

func use(sym string, line, col, endCol int32) *scip.Occurrence {
	return &scip.Occurrence{Symbol: sym, Range: []int32{line, col, endCol}}
}

func testIndex(t *testing.T) *Index {
	t.Helper()
	idx := &scip.Index{Documents: []*scip.Document{{
		RelativePath: "a.go",
		Occurrences: []*scip.Occurrence{
			def(iface, 0, 5, 10),
			def(ifaceM, 1, 1, 4),
			def(impl, 4, 5, 10),
			def(implM, 6, 15, 18, 6, 0, 8, 1),
			def(worker, 10, 5, 11, 10, 0, 13, 1),
			use(ifaceM, 11, 3, 6),
		},
		Symbols: []*scip.SymbolInformation{
			{Symbol: impl, Relationships: []*scip.Relationship{{Symbol: iface, IsImplementation: true}}},
			{Symbol: implM, Relationships: []*scip.Relationship{{Symbol: ifaceM, IsImplementation: true}}},
		},
	}}}
	b, err := proto.Marshal(idx)
	if err != nil {
		t.Fatal(err)
	}
	x, err := Load(context.Background(), bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func TestNavigationQueries(t *testing.T) {
	x := testIndex(t)
	sym, ok := x.SymbolAt("a.go", 12, 4)
	if !ok || sym != ifaceM {
		t.Fatalf("SymbolAt = %q, %v", sym, ok)
	}
	if got := x.Definition(sym); !reflect.DeepEqual(got, []Loc{"a.go:2"}) {
		t.Errorf("Definition = %v", got)
	}
	if got := x.Implementations(iface); !reflect.DeepEqual(got, []Loc{"a.go:5"}) {
		t.Errorf("Implementations(iface) = %v", got)
	}
	if got := x.Implementations(ifaceM); !reflect.DeepEqual(got, []Loc{"a.go:7"}) {
		t.Errorf("Implementations(method) = %v", got)
	}
	if got := x.References(ifaceM); !reflect.DeepEqual(got, []Loc{"a.go:12"}) {
		t.Errorf("References = %v", got)
	}
	want := []Caller{{Func: worker, At: "a.go:12"}}
	if got := x.IncomingCalls(ifaceM); !reflect.DeepEqual(got, want) {
		t.Errorf("IncomingCalls = %v", got)
	}
}
