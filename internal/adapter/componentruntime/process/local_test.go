//go:build linux

package process_test

import (
	"errors"
	"testing"

	catalogfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/process"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// Start が DependsOn を確かめるのは、この Runtime が受け持つコンポーネント（Config.Components）への依存だけ。
// コンテナに分けたとき、ほかのコンテナに置いた依存の相手は、この Runtime では動いていなくても Start を止めない（#325）。
// Components が空なら、今までどおり Catalog のすべてへの依存を確かめる。
func TestStartChecksOnlyLocalDependencies(t *testing.T) {
	for _, tc := range []struct {
		name       string
		components []domain.ComponentName
		want       error
	}{
		{"no components (one machine)", nil, domain.ErrNotReady},
		{"the dependency is local", []domain.ComponentName{"upstream", "dependent"}, domain.ErrNotReady},
		{"the dependency is in another box", []domain.ComponentName{"dependent"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := testContext(t)
			upstream := definition(t, "upstream")
			dependent := definition(t, "dependent")
			dependent.DependsOn = []domain.ComponentName{upstream.Name}
			r := newRuntime(t, process.Config{Components: tc.components}, upstream, dependent)
			must(t, r.Build(ctx, dependent.Name, plan(dependent.Name, goodSource(t)), domain.Settings{}), "Build")
			_, err := r.Start(ctx, dependent.Name)
			if !errors.Is(err, tc.want) {
				t.Fatalf("Start = %v, want %v", err, tc.want)
			}
			want := domain.StateRunning
			if tc.want != nil {
				want = domain.StateStopped
			}
			if st, _ := r.State(ctx, dependent.Name); st != want {
				t.Errorf("State = %q, want %q", st, want)
			}
		})
	}
}

func TestComponentsMustBeInTheCatalog(t *testing.T) {
	catalog, err := catalogfake.New(definition(t, "upstream"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = process.New(process.Config{Dir: t.TempDir(), Catalog: catalog, Components: []domain.ComponentName{"missing"}})
	if !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("New = %v, want ErrNotFound", err)
	}
}
