package fake

import (
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 追跡のイベントの値は開けないので Ref を外す。渡された値そのものは変えない。
func TestUnopenableKeepsTheInput(t *testing.T) {
	in := []domain.FrameValues{{
		Args:   []domain.Value{{Name: "d", Ref: "d", Children: []domain.Value{{Name: "Spec", Ref: "d.Spec"}}}},
		Locals: []domain.Value{{Name: "n", Text: "1"}},
	}}
	out := unopenable(in)
	if out[0].Args[0].Ref != "" || out[0].Args[0].Children[0].Ref != "" {
		t.Errorf("unopenable left a Ref: %+v", out)
	}
	if out[0].Locals[0].Text != "1" || out[0].Args[0].Children[0].Name != "Spec" {
		t.Errorf("unopenable lost a value: %+v", out)
	}
	if in[0].Args[0].Ref != "d" || in[0].Args[0].Children[0].Ref != "d.Spec" {
		t.Errorf("unopenable changed its input: %+v", in)
	}
	if unopenable(nil) != nil {
		t.Error("unopenable(nil) must be nil")
	}
}
