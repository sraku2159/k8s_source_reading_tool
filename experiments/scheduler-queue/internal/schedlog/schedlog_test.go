package schedlog

import (
	"strings"
	"testing"
)

// 行の形は、実機の kube-scheduler（--v=3）のログに合わせた。
func TestReadAllKeepsLinesWithPod(t *testing.T) {
	in := strings.Join([]string{
		`I1206 21:57:25.238685    1169 eventhandlers.go:214] "Add event for unscheduled pod" pod="sq/as1-6c8c59fb46-j9f7q"`,
		`I1206 21:57:25.240000    1169 eventhandlers.go:99] "Update event for node" node="sim-node-0"`,
		`I1206 21:57:25.256691    1169 schedule_one.go:481] "Successfully bound pod to node" pod="sq/as1-6c8c59fb46-j9f7q" node="sim-node-0" evaluatedNodes=1 feasibleNodes=1`,
		`not a klog line`,
	}, "\n")
	lines, err := ReadAll(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 2 {
		t.Fatalf("lines = %d, want 2: %+v", len(lines), lines)
	}
	got := lines[1]
	if got.No != 3 || got.Time != "1206 21:57:25.256691" || got.Source != "schedule_one.go:481" ||
		got.Message != "Successfully bound pod to node" || got.Pod != "sq/as1-6c8c59fb46-j9f7q" {
		t.Errorf("line = %+v", got)
	}
}
