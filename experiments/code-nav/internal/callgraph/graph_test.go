package callgraph

import (
	"reflect"
	"strings"
	"testing"
)

func TestCallersFollowBoundMethodWrapper(t *testing.T) {
	const tsv = "" +
		"(*dc).processNextWorkItem\tdynamic\tc.go:508\t(*dc).syncDeployment$bound\n" +
		"(*dc).syncDeployment$bound\tstatic\t-:0\t(*dc).syncDeployment\n" +
		"run_\tstatic\tc_test.go:228\t(*dc).syncDeployment\n" +
		"other\tstatic\tc.go:1\t(*dc).other\n"
	g, err := Load(strings.NewReader(tsv))
	if err != nil {
		t.Fatal(err)
	}
	want := []Edge{
		{Caller: "run_", At: "c_test.go:228"},
		{Caller: "(*dc).processNextWorkItem", Dynamic: true, At: "c.go:508"},
	}
	if got := g.Callers("(*dc).syncDeployment"); !reflect.DeepEqual(got, want) {
		t.Errorf("Callers = %+v", got)
	}
	if g.Edges != 4 {
		t.Errorf("Edges = %d", g.Edges)
	}
}
