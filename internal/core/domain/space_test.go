package domain_test

import (
	"errors"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

func TestSpaceKnown(t *testing.T) {
	for _, s := range append(domain.Spaces(), domain.SpaceUnknown) {
		if !s.Known() {
			t.Errorf("%q.Known() = false, want true", s)
		}
	}
	for _, s := range []domain.Space{"Heap", "runtime", "?"} {
		if s.Known() {
			t.Errorf("%q.Known() = true, want false", s)
		}
	}
}

func TestValueCheckSpaces(t *testing.T) {
	ok := []domain.Value{
		{Name: "old"}, // 古い記録: すべて分からない
		{Name: "r", Space: domain.SpaceRegister, PointsTo: domain.SpaceHeap},
		{Name: "s", Space: domain.SpaceStack, Address: 0xc000010000, PointsTo: domain.SpaceRodata},
		{Name: "a", Address: 0x7f0000000000}, // アドレスは分かるが空間を決められない
		{Name: "u", Space: domain.SpaceStack, Address: 0xc000010008, Unreadable: "memory"},
		{Name: "p", Space: domain.SpaceRegister, PointsTo: domain.SpaceHeap, Children: []domain.Value{
			{Name: "f", Space: domain.SpaceHeap, Address: 0xc000200000, PointsTo: domain.SpaceData},
		}},
	}
	for _, v := range ok {
		if err := v.CheckSpaces(); err != nil {
			t.Errorf("%q: CheckSpaces() = %v, want nil", v.Name, err)
		}
	}
	bad := []domain.Value{
		{Name: "unknown space", Space: "runtime"},
		{Name: "unknown target", PointsTo: "runtime"},
		{Name: "points to register", PointsTo: domain.SpaceRegister},
		{Name: "register with address", Space: domain.SpaceRegister, Address: 0x10},
		{Name: "unreadable points", Unreadable: "memory", PointsTo: domain.SpaceHeap},
		{Name: "bad child", Space: domain.SpaceHeap, Children: []domain.Value{{Name: "c", Space: "Heap"}}},
	}
	for _, v := range bad {
		if err := v.CheckSpaces(); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("%q: CheckSpaces() = %v, want ErrInvalidArgument", v.Name, err)
		}
	}
	f := domain.FrameValues{Args: []domain.Value{ok[1]}, Locals: []domain.Value{bad[0]}}
	if err := f.CheckSpaces(); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("FrameValues.CheckSpaces() = %v, want ErrInvalidArgument from a local", err)
	}
}
