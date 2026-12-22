package catalogpb_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/catalogpb"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	catalogv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/catalog/v1"
)

func TestConditions(t *testing.T) {
	got, err := catalogpb.Conditions([]*catalogv1.Condition{
		{Fact: "file:server/go.mod", Op: "present"},
		{Fact: "go:version", Op: "go-at-least", Value: "1.20"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []domain.Condition{
		{Fact: "file:server/go.mod", Op: domain.OpPresent},
		{Fact: "go:version", Op: domain.OpGoAtLeast, Value: "1.20"},
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("Conditions = %+v, want %+v", got, want)
	}
	if got, err := catalogpb.Conditions(nil); got != nil || err != nil {
		t.Errorf("Conditions(nil) = %v, %v, want nil, nil", got, err)
	}
}

func TestConditionsRejectsInvalidOnes(t *testing.T) {
	_, err := catalogpb.Conditions([]*catalogv1.Condition{{Fact: "go:version", Op: "present"}, {Fact: "go:version", Op: "newer-than"}})
	if !errors.Is(err, domain.ErrInvalidArgument) || !strings.Contains(err.Error(), "conditions[1]") {
		t.Errorf("Conditions = %v, want ErrInvalidArgument for conditions[1]", err)
	}
}
