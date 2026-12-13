package usecasetest_test

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

func detailed(component domain.ComponentName, function string, depth int) domain.DetailedFunction {
	return domain.DetailedFunction{Component: component, Function: function, Depth: depth}
}

func TestDetailedFunctionsSetListRemove(t *testing.T) {
	d := usecase.NewDetailedFunctions()
	if got := d.List(); len(got) != 0 {
		t.Fatalf("List of a new list = %v, want empty", got)
	}
	steps := []domain.DetailedFunction{
		detailed("kube-scheduler", "k8s.io/kubernetes/pkg/scheduler.(*Scheduler).schedulingCycle", 1),
		detailed("kube-controller-manager", fnSyncDeployment, 2),
	}
	for _, f := range steps {
		if err := d.Set(t.Context(), f); err != nil {
			t.Fatalf("Set(%+v): %v", f, err)
		}
	}
	want := []domain.DetailedFunction{steps[1], steps[0]} // コンポーネントの順
	if got := d.List(); !slices.Equal(got, want) {
		t.Errorf("List = %+v, want %+v", got, want)
	}

	// 同じ関数を Set すると深さだけ変わる。
	if err := d.Set(t.Context(), detailed("kube-controller-manager", fnSyncDeployment, 4)); err != nil {
		t.Fatal(err)
	}
	want[0].Depth = 4
	if got := d.List(); !slices.Equal(got, want) {
		t.Errorf("List after changing the depth = %+v, want %+v", got, want)
	}

	if err := d.Remove(t.Context(), "kube-controller-manager", fnSyncDeployment); err != nil {
		t.Fatal(err)
	}
	if got := d.List(); !slices.Equal(got, want[1:]) {
		t.Errorf("List after Remove = %+v, want %+v", got, want[1:])
	}
}

func TestDetailedFunctionsListIsACopy(t *testing.T) {
	d := usecase.NewDetailedFunctions()
	if err := d.Set(t.Context(), detailed("kube-controller-manager", fnSyncDeployment, 2)); err != nil {
		t.Fatal(err)
	}
	got := d.List()
	got[0].Depth = 5
	if d.List()[0].Depth != 2 {
		t.Error("changing the slice from List changed the list")
	}
}

func TestDetailedFunctionsErrors(t *testing.T) {
	d := usecase.NewDetailedFunctions()
	for _, f := range []domain.DetailedFunction{
		detailed("", fnSyncDeployment, 1),
		detailed("kube-controller-manager", "", 1),
		detailed("kube-controller-manager", fnSyncDeployment, domain.MinDetailDepth-1),
		detailed("kube-controller-manager", fnSyncDeployment, domain.MaxDetailDepth+1),
	} {
		if err := d.Set(t.Context(), f); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Errorf("Set(%+v) = %v, want ErrInvalidArgument", f, err)
		}
	}
	if got := d.List(); len(got) != 0 {
		t.Errorf("List after refused Sets = %v, want empty", got)
	}
	if err := d.Remove(t.Context(), "kube-controller-manager", fnSyncDeployment); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Remove of an unknown function = %v, want ErrNotFound", err)
	}
	if err := d.Remove(t.Context(), "", fnSyncDeployment); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Remove with an empty component = %v, want ErrInvalidArgument", err)
	}
}

func TestDetailedFunctionsConcurrentUse(t *testing.T) {
	d := usecase.NewDetailedFunctions()
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			fn := fnSyncDeployment + strings.Repeat("x", i)
			if err := d.Set(t.Context(), detailed("kube-controller-manager", fn, 1+i%domain.MaxDetailDepth)); err != nil {
				t.Error(err)
			}
			_ = d.List()
		})
	}
	wg.Wait()
	if got := len(d.List()); got != 20 {
		t.Errorf("len(List) = %d, want 20", got)
	}
}
